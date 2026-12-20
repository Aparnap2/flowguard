// Package contract implements Workflow Contract management, rule validation,
// evaluation against input/output samples, and regression detection.
package contract

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/evaluator"
	"github.com/Aparnap2/flowguard/internal/storage"
)

// Validation bounds protecting the evaluator and PostgreSQL from oversized inputs.
const (
	MaxRulesBytes  = 256 << 10 // 256 KiB
	MaxSampleBytes = 1 << 20   // 1 MiB
)

// Validation errors returned by the contract service.
var (
	ErrInvalidName   = errors.New("contract name is required and must be at most 120 characters")
	ErrInvalidRules  = errors.New("invalid contract rules")
	ErrInvalidSample = errors.New("invalid JSON sample")
)

// Store is the persistence surface required by Service.
type Store interface {
	CreateContract(ctx context.Context, p storage.CreateContractParams) (domain.Contract, domain.ContractVersion, error)
	UpdateContract(ctx context.Context, p storage.UpdateContractParams) (domain.Contract, domain.ContractVersion, error)
	DeleteContract(ctx context.Context, p storage.DeleteContractParams) error
	GetContract(ctx context.Context, id uuid.UUID) (domain.Contract, error)
	ListContracts(ctx context.Context) ([]domain.Contract, error)
	GetLatestContractVersion(ctx context.Context, contractID uuid.UUID) (domain.ContractVersion, error)
	ListContractVersions(ctx context.Context, contractID uuid.UUID) ([]domain.ContractVersion, error)
	CreateContractRun(ctx context.Context, p storage.CreateContractRunParams) (domain.ContractRun, error)
	GetContractRun(ctx context.Context, id uuid.UUID) (domain.ContractRun, error)
	ListContractRuns(ctx context.Context, contractID uuid.UUID, limit int) ([]domain.ContractRun, error)
	GetLastPassingContractRun(ctx context.Context, contractID, versionID uuid.UUID) (domain.ContractRun, error)
}

// Actor identifies the operator triggering a contract mutation or run.
type Actor struct {
	UserID    *uuid.UUID
	IP        string
	RequestID string
}

// ListItem pairs a Contract with its most recent run (if any).
type ListItem struct {
	Contract  domain.Contract
	LatestRun *domain.ContractRun
}

// Detail aggregates a Contract, its latest version, version history, and
// recent runs.
type Detail struct {
	Contract      domain.Contract
	LatestVersion domain.ContractVersion
	Versions      []domain.ContractVersion
	Runs          []domain.ContractRun
}

// CreateInput holds the fields to create a new contract.
type CreateInput struct {
	Name               string
	Description        string
	WorkflowExternalID string
	RulesJSON          string
}

// UpdateInput holds the fields to update a contract and publish a new version.
type UpdateInput struct {
	ID                 uuid.UUID
	Name               string
	Description        string
	WorkflowExternalID string
	RulesJSON          string
}

// Service manages contracts, rule evaluation, and regression detection.
type Service struct {
	store    Store
	registry *evaluator.Registry
	log      *slog.Logger
}

// NewService constructs a contract Service. Pass evaluator.WithJudge(judge) to
// enable optional llm_judge rules; without it, llm_judge rules fail closed.
func NewService(store Store, logger *slog.Logger, evalOpts ...evaluator.Option) (*Service, error) {
	if store == nil {
		return nil, errors.New("contract: store is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		store:    store,
		registry: evaluator.NewRegistry(evalOpts...),
		log:      logger,
	}, nil
}

// Create validates and persists a new contract and its initial version.
func (s *Service) Create(ctx context.Context, actor Actor, in CreateInput) (domain.Contract, domain.ContractVersion, error) {
	name, desc, wfID, err := validateMeta(in.Name, in.Description, in.WorkflowExternalID)
	if err != nil {
		return domain.Contract{}, domain.ContractVersion{}, err
	}
	_, canonicalRules, hash, err := ParseAndValidateRules(in.RulesJSON)
	if err != nil {
		return domain.Contract{}, domain.ContractVersion{}, err
	}
	return s.store.CreateContract(ctx, storage.CreateContractParams{
		ID:                 uuid.New(),
		VersionID:          uuid.New(),
		Name:               name,
		Description:        desc,
		WorkflowExternalID: wfID,
		Rules:              canonicalRules,
		ContentHash:        hash,
		CreatedBy:          actor.UserID,
		Audit: domain.AuditEvent{
			ActorUserID: actor.UserID,
			Action:      "contract.created",
			Metadata:    mustAuditMeta(map[string]any{"name": name, "version": 1}),
			IP:          actor.IP,
			RequestID:   actor.RequestID,
		},
	})
}

// Update validates and persists updated contract metadata and a new immutable version.
func (s *Service) Update(ctx context.Context, actor Actor, in UpdateInput) (domain.Contract, domain.ContractVersion, error) {
	name, desc, wfID, err := validateMeta(in.Name, in.Description, in.WorkflowExternalID)
	if err != nil {
		return domain.Contract{}, domain.ContractVersion{}, err
	}
	_, canonicalRules, hash, err := ParseAndValidateRules(in.RulesJSON)
	if err != nil {
		return domain.Contract{}, domain.ContractVersion{}, err
	}
	c, v, err := s.store.UpdateContract(ctx, storage.UpdateContractParams{
		ContractID:         in.ID,
		VersionID:          uuid.New(),
		Name:               name,
		Description:        desc,
		WorkflowExternalID: wfID,
		Rules:              canonicalRules,
		ContentHash:        hash,
		UpdatedBy:          actor.UserID,
		Audit: domain.AuditEvent{
			ActorUserID: actor.UserID,
			Action:      "contract.updated",
			Metadata:    mustAuditMeta(map[string]any{"name": name}),
			IP:          actor.IP,
			RequestID:   actor.RequestID,
		},
	})
	if err != nil {
		return domain.Contract{}, domain.ContractVersion{}, err
	}
	return c, v, nil
}

// Delete removes a contract and its versions/runs.
func (s *Service) Delete(ctx context.Context, actor Actor, id uuid.UUID) error {
	return s.store.DeleteContract(ctx, storage.DeleteContractParams{
		ID: id,
		Audit: domain.AuditEvent{
			ActorUserID: actor.UserID,
			Action:      "contract.deleted",
			IP:          actor.IP,
			RequestID:   actor.RequestID,
		},
	})
}

// List returns all contracts with their latest run summary.
func (s *Service) List(ctx context.Context) ([]ListItem, error) {
	contracts, err := s.store.ListContracts(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]ListItem, 0, len(contracts))
	for _, c := range contracts {
		item := ListItem{Contract: c}
		runs, err := s.store.ListContractRuns(ctx, c.ID, 1)
		if err != nil {
			return nil, err
		}
		if len(runs) > 0 {
			r := runs[0]
			item.LatestRun = &r
		}
		items = append(items, item)
	}
	return items, nil
}

// Get loads a contract, its latest version, version history, and recent runs.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (Detail, error) {
	c, err := s.store.GetContract(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	latest, err := s.store.GetLatestContractVersion(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	versions, err := s.store.ListContractVersions(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	runs, err := s.store.ListContractRuns(ctx, id, 25)
	if err != nil {
		return Detail{}, err
	}
	return Detail{
		Contract:      c,
		LatestVersion: latest,
		Versions:      versions,
		Runs:          runs,
	}, nil
}

// GetRun loads one contract run and verifies it belongs to contractID.
func (s *Service) GetRun(ctx context.Context, contractID, runID uuid.UUID) (domain.ContractRun, error) {
	run, err := s.store.GetContractRun(ctx, runID)
	if err != nil {
		return domain.ContractRun{}, err
	}
	if run.ContractID != contractID {
		return domain.ContractRun{}, storage.ErrNotFound
	}
	return run, nil
}

// Run evaluates the latest version of contractID against inputJSON (optional)
// and outputJSON (required), persists all per-rule results, and flags
// regressions against the most recent passing run.
func (s *Service) Run(ctx context.Context, actor Actor, contractID uuid.UUID, inputJSON, outputJSON string) (domain.ContractRun, error) {
	c, err := s.store.GetContract(ctx, contractID)
	if err != nil {
		return domain.ContractRun{}, err
	}
	version, err := s.store.GetLatestContractVersion(ctx, c.ID)
	if err != nil {
		return domain.ContractRun{}, err
	}

	outputVal, canonicalOutput, err := parseJSONSample(outputJSON, true)
	if err != nil {
		return domain.ContractRun{}, fmt.Errorf("%w: output: %w", ErrInvalidSample, err)
	}
	inputVal, canonicalInput, err := parseJSONSample(inputJSON, false)
	if err != nil {
		return domain.ContractRun{}, fmt.Errorf("%w: input: %w", ErrInvalidSample, err)
	}

	var rules []evaluator.Rule
	if err := json.Unmarshal(version.Rules, &rules); err != nil {
		return domain.ContractRun{}, fmt.Errorf("%w: decode stored rules: %w", ErrInvalidRules, err)
	}
	if len(rules) == 0 {
		return domain.ContractRun{}, fmt.Errorf("%w: stored contract version has no rules", ErrInvalidRules)
	}

	results := make([]domain.ContractRunResult, 0, len(rules))
	passedCount := 0
	for idx, rule := range rules {
		res, evalErr := s.registry.Evaluate(ctx, evaluator.Request{
			Rule:   rule,
			Input:  inputVal,
			Output: outputVal,
		})
		if evalErr != nil {
			// Fail closed: record evaluation error as a failed rule result.
			results = append(results, domain.ContractRunResult{
				ID:        uuid.New(),
				RuleID:    rule.ID,
				RuleKind:  string(rule.Kind),
				Evaluator: string(rule.Kind),
				Passed:    false,
				Message:   evalErr.Error(),
				Position:  idx,
			})
			continue
		}
		if res.Passed {
			passedCount++
		}
		var detailsJSON json.RawMessage
		if len(res.Details) > 0 {
			if b, mErr := json.Marshal(res.Details); mErr == nil {
				detailsJSON = b
			}
		}
		results = append(results, domain.ContractRunResult{
			ID:        uuid.New(),
			RuleID:    rule.ID,
			RuleKind:  string(rule.Kind),
			Evaluator: res.Evaluator,
			Passed:    res.Passed,
			Message:   res.Message,
			Details:   detailsJSON,
			Position:  idx,
		})
	}

	// Regression policy: a run is a regression when overall evaluation fails
	// and a previous overall-passing run exists for the exact same immutable
	// contract_version_id. Changing rules creates a new version, so failures
	// under new rules are never misreported as regressions against old rules.
	allPassed := len(rules) > 0 && passedCount == len(rules)
	var regression bool
	var regressedFrom *uuid.UUID
	if !allPassed {
		lastPass, lpErr := s.store.GetLastPassingContractRun(ctx, c.ID, version.ID)
		switch {
		case lpErr == nil:
			regression = true
			id := lastPass.ID
			regressedFrom = &id
		case errors.Is(lpErr, storage.ErrNotFound):
			// No prior passing run for this version; not a regression.
		default:
			return domain.ContractRun{}, lpErr
		}
	}

	summary := buildRunSummary(passedCount, len(rules), regression)
	run, err := s.store.CreateContractRun(ctx, storage.CreateContractRunParams{
		ID:                 uuid.New(),
		ContractID:         c.ID,
		ContractVersionID:  version.ID,
		Version:            version.Version,
		Passed:             allPassed,
		Regression:         regression,
		RegressedFromRunID: regressedFrom,
		InputSample:        canonicalInput,
		OutputSample:       canonicalOutput,
		Summary:            summary,
		TriggeredBy:        actor.UserID,
		Results:            results,
		Audit: domain.AuditEvent{
			ActorUserID: actor.UserID,
			Action:      "contract.run.completed",
			Metadata: mustAuditMeta(map[string]any{
				"contract_id": c.ID.String(),
				"version":     version.Version,
				"passed":      allPassed,
				"regression":  regression,
			}),
			IP:        actor.IP,
			RequestID: actor.RequestID,
		},
	})
	if err != nil {
		return domain.ContractRun{}, err
	}
	return run, nil
}

// ParseAndValidateRules parses a JSON array of evaluator.Rule values,
// validates every rule fail-closed, and returns the canonical JSON + SHA-256 hex.
func ParseAndValidateRules(raw string) ([]evaluator.Rule, json.RawMessage, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil, "", fmt.Errorf("%w: rules JSON is required", ErrInvalidRules)
	}
	if len(trimmed) > MaxRulesBytes {
		return nil, nil, "", fmt.Errorf("%w: rules JSON exceeds %d bytes", ErrInvalidRules, MaxRulesBytes)
	}
	var rules []evaluator.Rule
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rules); err != nil {
		return nil, nil, "", fmt.Errorf("%w: %w", ErrInvalidRules, err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, nil, "", fmt.Errorf("%w: unexpected trailing JSON data", ErrInvalidRules)
	}
	if len(rules) == 0 {
		return nil, nil, "", fmt.Errorf("%w: at least one rule is required", ErrInvalidRules)
	}
	seenIDs := make(map[string]struct{}, len(rules))
	for idx, r := range rules {
		if err := validateRule(idx, r, seenIDs); err != nil {
			return nil, nil, "", err
		}
		seenIDs[r.ID] = struct{}{}
	}
	canonical, err := json.Marshal(rules)
	if err != nil {
		return nil, nil, "", fmt.Errorf("%w: encode canonical rules: %w", ErrInvalidRules, err)
	}
	sum := sha256.Sum256(canonical)
	return rules, canonical, hex.EncodeToString(sum[:]), nil
}

func validateRule(idx int, r evaluator.Rule, seen map[string]struct{}) error {
	if strings.TrimSpace(r.ID) == "" {
		return fmt.Errorf("%w: rule[%d] requires a non-empty id", ErrInvalidRules, idx)
	}
	if _, dup := seen[r.ID]; dup {
		return fmt.Errorf("%w: duplicate rule id %q", ErrInvalidRules, r.ID)
	}
	switch r.Target {
	case "", evaluator.TargetOutput, evaluator.TargetInput:
	default:
		return fmt.Errorf("%w: rule %q has invalid target %q", ErrInvalidRules, r.ID, r.Target)
	}
	switch r.Kind {
	case evaluator.KindSchema:
		if len(bytes.TrimSpace(r.Schema)) == 0 {
			return fmt.Errorf("%w: schema rule %q requires a schema object", ErrInvalidRules, r.ID)
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(r.Schema))
		if err != nil {
			return fmt.Errorf("%w: schema rule %q: %w", ErrInvalidRules, r.ID, err)
		}
		c := jsonschema.NewCompiler()
		if err := c.AddResource("rule.json", doc); err != nil {
			return fmt.Errorf("%w: schema rule %q: %w", ErrInvalidRules, r.ID, err)
		}
		if _, err := c.Compile("rule.json"); err != nil {
			return fmt.Errorf("%w: schema rule %q: %w", ErrInvalidRules, r.ID, err)
		}
	case evaluator.KindExact:
		// Expected may be any JSON value (including false, 0, "", or null).
	case evaluator.KindRegex:
		if r.Pattern == "" {
			return fmt.Errorf("%w: regex rule %q requires a pattern", ErrInvalidRules, r.ID)
		}
		if _, err := regexp.Compile(r.Pattern); err != nil {
			return fmt.Errorf("%w: regex rule %q: %w", ErrInvalidRules, r.ID, err)
		}
	case evaluator.KindBusinessRule:
		if len(r.Conditions) == 0 {
			return fmt.Errorf("%w: business_rule %q requires at least one condition", ErrInvalidRules, r.ID)
		}
		for cIdx, cond := range r.Conditions {
			if strings.TrimSpace(cond.Path) == "" {
				return fmt.Errorf("%w: business_rule %q condition[%d] requires a path", ErrInvalidRules, r.ID, cIdx)
			}
			if !validBusinessOp(cond.Op) {
				return fmt.Errorf("%w: business_rule %q condition[%d] has unsupported op %q", ErrInvalidRules, r.ID, cIdx, cond.Op)
			}
		}
	case evaluator.KindLLMJudge:
		if strings.TrimSpace(r.Prompt) == "" {
			return fmt.Errorf("%w: llm_judge rule %q requires a prompt", ErrInvalidRules, r.ID)
		}
	default:
		return fmt.Errorf("%w: rule %q has unsupported kind %q", ErrInvalidRules, r.ID, r.Kind)
	}
	return nil
}

func validBusinessOp(op string) bool {
	switch op {
	case "exists", "not_exists", "eq", "ne", "gt", "gte", "lt", "lte", "contains", "in", "matches":
		return true
	}
	return false
}

func validateMeta(name, desc, wfID string) (string, string, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 120 {
		return "", "", "", ErrInvalidName
	}
	desc = strings.TrimSpace(desc)
	if len(desc) > 1000 {
		desc = desc[:1000]
	}
	wfID = strings.TrimSpace(wfID)
	if len(wfID) > 120 {
		wfID = wfID[:120]
	}
	return name, desc, wfID, nil
}

func parseJSONSample(raw string, required bool) (any, json.RawMessage, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		if required {
			return nil, nil, errors.New("JSON sample is required")
		}
		return nil, json.RawMessage("null"), nil
	}
	if len(trimmed) > MaxSampleBytes {
		return nil, nil, fmt.Errorf("JSON sample exceeds %d bytes", MaxSampleBytes)
	}
	var v any
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, nil, err
	}
	// Ensure no trailing non-whitespace tokens.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, nil, errors.New("unexpected trailing JSON data")
	}
	canonical, err := json.Marshal(v)
	if err != nil {
		return nil, nil, err
	}
	return v, canonical, nil
}

func buildRunSummary(passed, total int, regression bool) string {
	if passed == total {
		return fmt.Sprintf("%d/%d rules passed", passed, total)
	}
	failed := total - passed
	if regression {
		return fmt.Sprintf("%d/%d rules failed (regression detected)", failed, total)
	}
	return fmt.Sprintf("%d/%d rules failed", failed, total)
}

func mustAuditMeta(m map[string]any) json.RawMessage {
	b, err := json.Marshal(m)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}
