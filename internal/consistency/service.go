// Package consistency implements M9 Cross-System Consistency & Reconciliation:
// a deterministic, strictly read-only engine that evaluates all M8 external
// effects for a BusinessOperation, verifies evidence freshness and provenance,
// produces fingerprinted discrepancies, and preserves immutable evaluation history.
package consistency

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage"
)

// Evaluator bounds and defaults.
const (
	EvaluatorVersion      = "consistency-v1"
	MaxEffectsPerRun      = 200
	DefaultMaxEvidenceAge = 15 * time.Minute
)

// ErrEffectLimitExceeded is returned when an operation exceeds MaxEffectsPerRun.
var ErrEffectLimitExceeded = errors.New("consistency: operation exceeds maximum effects per run")

// FreshnessPolicy declares authority and freshness bounds for a provider.
type FreshnessPolicy struct {
	MaxAge         time.Duration
	AllowStale     bool
	ComparisonRule string
}

// Config configures the consistency Service.
type Config struct {
	DefaultMaxEvidenceAge time.Duration
	ProviderPolicies      map[string]FreshnessPolicy
	Now                   func() time.Time
}

// Store is the persistence surface required by Service.
type Store interface {
	GetOperation(ctx context.Context, id uuid.UUID) (domain.BusinessOperation, error)
	ListExternalEffectsByOperation(ctx context.Context, operationID uuid.UUID) ([]domain.ExternalEffect, error)
	ListExternalVerificationsByEffect(ctx context.Context, effectID uuid.UUID, limit int) ([]domain.ExternalVerification, error)
	SaveConsistencyEvaluation(ctx context.Context, p storage.SaveConsistencyParams) (domain.ConsistencyDetail, error)
	GetConsistencyRun(ctx context.Context, id uuid.UUID) (domain.ConsistencyDetail, error)
	ListConsistencyRunsByOperation(ctx context.Context, opID uuid.UUID, limit int) ([]domain.ConsistencyRun, error)
	ListOpenDiscrepancies(ctx context.Context, limit int) ([]domain.Discrepancy, error)
	ListDiscrepanciesByOperation(ctx context.Context, opID uuid.UUID) ([]domain.Discrepancy, error)
	GetDiscrepancy(ctx context.Context, id uuid.UUID) (domain.Discrepancy, error)
}

// Service evaluates cross-system consistency and records evidence-backed runs.
type Service struct {
	store Store
	log   *slog.Logger
	cfg   Config
}

// NewService constructs a consistency Service.
func NewService(store Store, logger *slog.Logger, cfg Config) (*Service, error) {
	if store == nil {
		return nil, errors.New("consistency: store is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.DefaultMaxEvidenceAge <= 0 {
		cfg.DefaultMaxEvidenceAge = DefaultMaxEvidenceAge
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.ProviderPolicies == nil {
		cfg.ProviderPolicies = map[string]FreshnessPolicy{}
	}
	return &Service{store: store, log: logger, cfg: cfg}, nil
}

// EvaluateOperation runs a deterministic, read-only consistency evaluation for
// opID using the latest stored M8 verification evidence for each effect.
func (s *Service) EvaluateOperation(ctx context.Context, opID uuid.UUID) (domain.ConsistencyDetail, error) {
	op, err := s.store.GetOperation(ctx, opID)
	if err != nil {
		return domain.ConsistencyDetail{}, err
	}
	effects, err := s.store.ListExternalEffectsByOperation(ctx, op.ID)
	if err != nil {
		return domain.ConsistencyDetail{}, err
	}
	if len(effects) > MaxEffectsPerRun {
		return domain.ConsistencyDetail{}, fmt.Errorf("%w: %d > %d", ErrEffectLimitExceeded, len(effects), MaxEffectsPerRun)
	}

	now := s.cfg.Now().UTC()
	items := make([]domain.ConsistencyItem, 0, len(effects))
	discs := make([]domain.Discrepancy, 0)
	var confirmed, inconsistent, unknown, pending int

	for _, eff := range effects {
		if ctx.Err() != nil {
			return domain.ConsistencyDetail{}, ctx.Err()
		}
		verHist, vErr := s.store.ListExternalVerificationsByEffect(ctx, eff.ID, 1)
		if vErr != nil {
			return domain.ConsistencyDetail{}, vErr
		}
		policy := s.policyFor(eff.Provider)

		var latest *domain.ExternalVerification
		if len(verHist) > 0 {
			v := verHist[0]
			latest = &v
		}

		item, disc := evaluateEffect(now, eff, latest, policy)
		items = append(items, item)
		if disc != nil {
			discs = append(discs, *disc)
		}
		switch item.Status {
		case domain.ConsistencyConsistent:
			confirmed++
		case domain.ConsistencyInconsistent:
			inconsistent++
		case domain.ConsistencyUnknown:
			unknown++
		case domain.ConsistencyPending:
			pending++
		}
	}

	status, summary := aggregateStatus(len(effects), confirmed, inconsistent, unknown, pending, len(discs))
	run := domain.ConsistencyRun{
		ID:               uuid.New(),
		OperationID:      op.ID,
		Status:           status,
		EvaluatorVersion: EvaluatorVersion,
		TotalEffects:     len(effects),
		ConfirmedCount:   confirmed,
		DiscrepancyCount: len(discs),
		UnknownCount:     unknown,
		Summary:          summary,
	}
	return s.store.SaveConsistencyEvaluation(ctx, storage.SaveConsistencyParams{
		Run:           run,
		Items:         items,
		Discrepancies: discs,
	})
}

// GetRun loads a historical consistency run with items and operation discrepancies.
func (s *Service) GetRun(ctx context.Context, runID uuid.UUID) (domain.ConsistencyDetail, error) {
	return s.store.GetConsistencyRun(ctx, runID)
}

// ListRuns lists historical consistency runs for an operation.
func (s *Service) ListRuns(ctx context.Context, opID uuid.UUID, limit int) ([]domain.ConsistencyRun, error) {
	return s.store.ListConsistencyRunsByOperation(ctx, opID, limit)
}

// ListOpenDiscrepancies returns currently open discrepancies across operations.
func (s *Service) ListOpenDiscrepancies(ctx context.Context, limit int) ([]domain.Discrepancy, error) {
	return s.store.ListOpenDiscrepancies(ctx, limit)
}

// ListDiscrepanciesByOperation returns open and resolved discrepancies for an operation.
func (s *Service) ListDiscrepanciesByOperation(ctx context.Context, opID uuid.UUID) ([]domain.Discrepancy, error) {
	return s.store.ListDiscrepanciesByOperation(ctx, opID)
}

// GetDiscrepancy loads one discrepancy by ID.
func (s *Service) GetDiscrepancy(ctx context.Context, id uuid.UUID) (domain.Discrepancy, error) {
	return s.store.GetDiscrepancy(ctx, id)
}

func (s *Service) policyFor(provider string) FreshnessPolicy {
	if p, ok := s.cfg.ProviderPolicies[strings.ToLower(provider)]; ok {
		if p.MaxAge <= 0 {
			p.MaxAge = s.cfg.DefaultMaxEvidenceAge
		}
		if p.ComparisonRule == "" {
			p.ComparisonRule = "subset-match/v1"
		}
		return p
	}
	return FreshnessPolicy{
		MaxAge:         s.cfg.DefaultMaxEvidenceAge,
		AllowStale:     false,
		ComparisonRule: "subset-match/v1",
	}
}

func evaluateEffect(now time.Time, eff domain.ExternalEffect, latest *domain.ExternalVerification, policy FreshnessPolicy) (domain.ConsistencyItem, *domain.Discrepancy) {
	effID := eff.ID
	prov := domain.EvidenceProvenance{
		Provider:      eff.Provider,
		MaxAgeSeconds: int64(policy.MaxAge.Seconds()),
		Policy:        policy.ComparisonRule,
	}

	if latest == nil {
		provJSON, _ := json.Marshal(prov)
		refs, _ := json.Marshal([]string{"effect:" + eff.ID.String()})
		return domain.ConsistencyItem{
			ID:         uuid.New(),
			EffectID:   eff.ID,
			Provider:   eff.Provider,
			EffectType: eff.EffectType,
			Status:     domain.ConsistencyPending,
			Provenance: provJSON,
			Reason:     "no verification evidence recorded yet",
		}, &domain.Discrepancy{
			OperationID:     eff.OperationID,
			EffectID:        &effID,
			Fingerprint:     eff.ID.String() + ":" + string(domain.DiscrepancyMissingEvidence),
			Provider:        eff.Provider,
			Category:        domain.DiscrepancyMissingEvidence,
			Severity:        domain.SeverityWarning,
			ExpectedSummary: eff.EffectType + " (" + eff.IdempotencyKey + ")",
			ObservedSummary: "no verification recorded",
			EvidenceRefs:    refs,
		}
	}

	vID := latest.ID
	obsAt := latest.VerifiedAt.UTC()
	prov.VerificationID = latest.ID
	prov.ObservedRef = latest.ObservedRef
	prov.ObservedAt = &obsAt
	prov.Authoritative = latest.Status != domain.VerificationUnknown
	provJSON, _ := json.Marshal(prov)
	refs, _ := json.Marshal([]string{
		"effect:" + eff.ID.String(),
		fmt.Sprintf("verification:%d", latest.ID),
	})

	// Never silently compare stale evidence as current unless policy allows it.
	if !policy.AllowStale && now.Sub(obsAt) > policy.MaxAge {
		return domain.ConsistencyItem{
			ID:             uuid.New(),
			EffectID:       eff.ID,
			Provider:       eff.Provider,
			EffectType:     eff.EffectType,
			Status:         domain.ConsistencyUnknown,
			VerificationID: &vID,
			Provenance:     provJSON,
			Reason:         fmt.Sprintf("verification evidence is stale (age %s > max %s)", now.Sub(obsAt).Round(time.Second), policy.MaxAge),
		}, &domain.Discrepancy{
			OperationID:     eff.OperationID,
			EffectID:        &effID,
			Fingerprint:     eff.ID.String() + ":" + string(domain.DiscrepancyStaleVerification),
			Provider:        eff.Provider,
			Category:        domain.DiscrepancyStaleVerification,
			Severity:        domain.SeverityWarning,
			ExpectedSummary: eff.EffectType + " verified within " + policy.MaxAge.String(),
			ObservedSummary: "last verified " + obsAt.Format(time.RFC3339),
			EvidenceRefs:    refs,
		}
	}

	switch latest.Status {
	case domain.VerificationConfirmed:
		return domain.ConsistencyItem{
			ID:             uuid.New(),
			EffectID:       eff.ID,
			Provider:       eff.Provider,
			EffectType:     eff.EffectType,
			Status:         domain.ConsistencyConsistent,
			VerificationID: &vID,
			Provenance:     provJSON,
			Reason:         "external effect confirmed within freshness policy",
		}, nil

	case domain.VerificationAbsent:
		return domain.ConsistencyItem{
			ID:             uuid.New(),
			EffectID:       eff.ID,
			Provider:       eff.Provider,
			EffectType:     eff.EffectType,
			Status:         domain.ConsistencyInconsistent,
			VerificationID: &vID,
			Provenance:     provJSON,
			Reason:         "provider authoritatively reported effect absent",
		}, &domain.Discrepancy{
			OperationID:     eff.OperationID,
			EffectID:        &effID,
			Fingerprint:     eff.ID.String() + ":" + string(domain.DiscrepancyMissingExternalRecord),
			Provider:        eff.Provider,
			Category:        domain.DiscrepancyMissingExternalRecord,
			Severity:        domain.SeverityError,
			ExpectedSummary: eff.EffectType + " present",
			ObservedSummary: "absent (authoritative)",
			EvidenceRefs:    refs,
		}

	case domain.VerificationConflicting:
		obs := latest.Discrepancy
		if obs == "" {
			obs = "observed state conflicted with expected state"
		}
		return domain.ConsistencyItem{
			ID:             uuid.New(),
			EffectID:       eff.ID,
			Provider:       eff.Provider,
			EffectType:     eff.EffectType,
			Status:         domain.ConsistencyInconsistent,
			VerificationID: &vID,
			Provenance:     provJSON,
			Reason:         obs,
		}, &domain.Discrepancy{
			OperationID:     eff.OperationID,
			EffectID:        &effID,
			Fingerprint:     eff.ID.String() + ":" + string(domain.DiscrepancyFieldMismatch),
			Provider:        eff.Provider,
			Category:        domain.DiscrepancyFieldMismatch,
			Severity:        domain.SeverityError,
			ExpectedSummary: eff.EffectType + " matches expected state",
			ObservedSummary: obs,
			EvidenceRefs:    refs,
		}

	default:
		cat := domain.DiscrepancyUnconfirmedEffect
		reason := latest.Reason
		if latest.ErrorMessage != "" {
			cat = domain.DiscrepancyProviderUnavailable
			if reason == "" {
				reason = "provider unavailable during verification"
			}
		}
		if reason == "" {
			reason = "external outcome unconfirmed"
		}
		return domain.ConsistencyItem{
			ID:             uuid.New(),
			EffectID:       eff.ID,
			Provider:       eff.Provider,
			EffectType:     eff.EffectType,
			Status:         domain.ConsistencyUnknown,
			VerificationID: &vID,
			Provenance:     provJSON,
			Reason:         reason,
		}, &domain.Discrepancy{
			OperationID:     eff.OperationID,
			EffectID:        &effID,
			Fingerprint:     eff.ID.String() + ":" + string(cat),
			Provider:        eff.Provider,
			Category:        cat,
			Severity:        domain.SeverityWarning,
			ExpectedSummary: eff.EffectType + " confirmed",
			ObservedSummary: reason,
			EvidenceRefs:    refs,
		}
	}
}

func aggregateStatus(total, confirmed, inconsistent, unknown, pending, discs int) (domain.ConsistencyStatus, string) {
	if total == 0 {
		return domain.ConsistencyUnknown, "no external effects registered; consistency cannot be established"
	}
	if confirmed == total {
		return domain.ConsistencyConsistent, fmt.Sprintf("%d/%d external effects confirmed", confirmed, total)
	}
	if inconsistent > 0 && confirmed > 0 {
		return domain.ConsistencyPartiallyConsistent, fmt.Sprintf("%d/%d confirmed, %d inconsistent, %d unknown, %d pending (%d discrepancies)", confirmed, total, inconsistent, unknown, pending, discs)
	}
	if inconsistent > 0 {
		return domain.ConsistencyInconsistent, fmt.Sprintf("%d/%d inconsistent (%d discrepancies)", inconsistent, total, discs)
	}
	if confirmed > 0 && (unknown > 0 || pending > 0) {
		return domain.ConsistencyPartiallyConsistent, fmt.Sprintf("%d/%d confirmed, %d unknown, %d pending (%d discrepancies)", confirmed, total, unknown, pending, discs)
	}
	if unknown > 0 {
		return domain.ConsistencyUnknown, fmt.Sprintf("%d/%d unknown (%d discrepancies)", unknown, total, discs)
	}
	return domain.ConsistencyPending, fmt.Sprintf("%d/%d pending verification", pending, total)
}
