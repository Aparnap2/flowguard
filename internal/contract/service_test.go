package contract

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/evaluator"
	"github.com/Aparnap2/flowguard/internal/storage"
)

type fakeStore struct {
	mu        sync.Mutex
	contracts map[uuid.UUID]domain.Contract
	versions  map[uuid.UUID][]domain.ContractVersion
	runs      map[uuid.UUID]domain.ContractRun
	runsOrder []uuid.UUID
	audits    []domain.AuditEvent
	now       time.Time
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		contracts: map[uuid.UUID]domain.Contract{},
		versions:  map[uuid.UUID][]domain.ContractVersion{},
		runs:      map[uuid.UUID]domain.ContractRun{},
		now:       time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC),
	}
}

func (f *fakeStore) CreateContract(_ context.Context, p storage.CreateContractParams) (domain.Contract, domain.ContractVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(time.Second)
	c := domain.Contract{
		ID:                 p.ID,
		Name:               p.Name,
		Description:        p.Description,
		WorkflowExternalID: p.WorkflowExternalID,
		LatestVersion:      1,
		CreatedBy:          p.CreatedBy,
		CreatedAt:          f.now,
		UpdatedAt:          f.now,
	}
	v := domain.ContractVersion{
		ID:          p.VersionID,
		ContractID:  c.ID,
		Version:     1,
		Rules:       slices.Clone(p.Rules),
		ContentHash: p.ContentHash,
		CreatedBy:   p.CreatedBy,
		CreatedAt:   f.now,
	}
	f.contracts[c.ID] = c
	f.versions[c.ID] = []domain.ContractVersion{v}
	f.audits = append(f.audits, p.Audit)
	return c, v, nil
}

func (f *fakeStore) UpdateContract(_ context.Context, p storage.UpdateContractParams) (domain.Contract, domain.ContractVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.contracts[p.ContractID]
	if !ok {
		return domain.Contract{}, domain.ContractVersion{}, storage.ErrNotFound
	}
	f.now = f.now.Add(time.Second)
	c.Name = p.Name
	c.Description = p.Description
	c.WorkflowExternalID = p.WorkflowExternalID
	c.LatestVersion++
	c.UpdatedAt = f.now
	v := domain.ContractVersion{
		ID:          p.VersionID,
		ContractID:  c.ID,
		Version:     c.LatestVersion,
		Rules:       slices.Clone(p.Rules),
		ContentHash: p.ContentHash,
		CreatedBy:   p.UpdatedBy,
		CreatedAt:   f.now,
	}
	f.contracts[c.ID] = c
	f.versions[c.ID] = append([]domain.ContractVersion{v}, f.versions[c.ID]...)
	f.audits = append(f.audits, p.Audit)
	return c, v, nil
}

func (f *fakeStore) DeleteContract(_ context.Context, p storage.DeleteContractParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.contracts[p.ID]; !ok {
		return storage.ErrNotFound
	}
	delete(f.contracts, p.ID)
	delete(f.versions, p.ID)
	f.audits = append(f.audits, p.Audit)
	return nil
}

func (f *fakeStore) GetContract(_ context.Context, id uuid.UUID) (domain.Contract, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.contracts[id]
	if !ok {
		return domain.Contract{}, storage.ErrNotFound
	}
	return c, nil
}

func (f *fakeStore) ListContracts(_ context.Context) ([]domain.Contract, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.Contract, 0, len(f.contracts))
	for _, c := range f.contracts {
		out = append(out, c)
	}
	return out, nil
}

func (f *fakeStore) GetLatestContractVersion(_ context.Context, contractID uuid.UUID) (domain.ContractVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	vs := f.versions[contractID]
	if len(vs) == 0 {
		return domain.ContractVersion{}, storage.ErrNotFound
	}
	return vs[0], nil
}

func (f *fakeStore) ListContractVersions(_ context.Context, contractID uuid.UUID) ([]domain.ContractVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.versions[contractID]), nil
}

func (f *fakeStore) CreateContractRun(_ context.Context, p storage.CreateContractRunParams) (domain.ContractRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(time.Second)
	run := domain.ContractRun{
		ID:                 p.ID,
		ContractID:         p.ContractID,
		ContractVersionID:  p.ContractVersionID,
		Version:            p.Version,
		Passed:             p.Passed,
		Regression:         p.Regression,
		RegressedFromRunID: p.RegressedFromRunID,
		InputSample:        slices.Clone(p.InputSample),
		OutputSample:       slices.Clone(p.OutputSample),
		Summary:            p.Summary,
		TriggeredBy:        p.TriggeredBy,
		CreatedAt:          f.now,
		Results:            slices.Clone(p.Results),
	}
	f.runs[run.ID] = run
	f.runsOrder = append([]uuid.UUID{run.ID}, f.runsOrder...)
	f.audits = append(f.audits, p.Audit)
	return run, nil
}

func (f *fakeStore) GetContractRun(_ context.Context, id uuid.UUID) (domain.ContractRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.runs[id]
	if !ok {
		return domain.ContractRun{}, storage.ErrNotFound
	}
	return r, nil
}

func (f *fakeStore) ListContractRuns(_ context.Context, contractID uuid.UUID, limit int) ([]domain.ContractRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.ContractRun
	for _, id := range f.runsOrder {
		r := f.runs[id]
		if r.ContractID == contractID {
			out = append(out, r)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (f *fakeStore) GetLastPassingContractRun(_ context.Context, contractID, versionID uuid.UUID) (domain.ContractRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range f.runsOrder {
		r := f.runs[id]
		if r.ContractID == contractID && r.ContractVersionID == versionID && r.Passed {
			return r, nil
		}
	}
	return domain.ContractRun{}, storage.ErrNotFound
}

type fakeJudge struct {
	verdict evaluator.JudgeVerdict
	err     error
}

func (j fakeJudge) Judge(_ context.Context, _ evaluator.JudgeRequest) (evaluator.JudgeVerdict, error) {
	return j.verdict, j.err
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestParseAndValidateRules(t *testing.T) {
	valid := `[
		{"id":"shape","kind":"schema","schema":{"type":"object","required":["id"]}},
		{"id":"code","kind":"exact","target":"input","expected":"go"},
		{"id":"fmt","kind":"regex","pattern":"^INV-[0-9]+$"},
		{"id":"biz","kind":"business_rule","conditions":[{"path":"total","op":"gt","value":0}]},
		{"id":"judge","kind":"llm_judge","prompt":"Check tone"}
	]`
	rules, canonical, hash, err := ParseAndValidateRules(valid)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(rules) != 5 || len(canonical) == 0 || len(hash) != 64 {
		t.Fatalf("unexpected parsed result: len=%d hash=%q", len(rules), hash)
	}

	invalidCases := []struct {
		name string
		raw  string
	}{
		{"empty", "   "},
		{"empty array", "[]"},
		{"duplicate id", `[{"id":"a","kind":"exact","expected":1},{"id":"a","kind":"exact","expected":2}]`},
		{"bad kind", `[{"id":"a","kind":"unknown"}]`},
		{"bad target", `[{"id":"a","kind":"exact","target":"headers","expected":1}]`},
		{"invalid schema", `[{"id":"a","kind":"schema","schema":{"type":123}}]`},
		{"invalid regex", `[{"id":"a","kind":"regex","pattern":"["}]`},
		{"bad business op", `[{"id":"a","kind":"business_rule","conditions":[{"path":"x","op":"magic"}]}]`},
		{"empty llm prompt", `[{"id":"a","kind":"llm_judge"}]`},
		{"trailing garbage", `[{"id":"a","kind":"exact","expected":1}] extra`},
		{"oversized rules", `[{"id":"a","kind":"exact","expected":"` + strings.Repeat("x", MaxRulesBytes) + `"}]`},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, err := ParseAndValidateRules(tc.raw); !errors.Is(err, ErrInvalidRules) {
				t.Fatalf("expected ErrInvalidRules, got %v", err)
			}
		})
	}
}

func TestServiceRunAndRegressionDetection(t *testing.T) {
	store := newFakeStore()
	svc, err := NewService(store, testLogger())
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	uid := uuid.New()
	actor := Actor{UserID: &uid, IP: "127.0.0.1", RequestID: "req-1"}
	rules := `[
		{"id":"shape","kind":"schema","schema":{"type":"object","required":["invoice_id","total"],"properties":{"invoice_id":{"type":"string"},"total":{"type":"number"}}}},
		{"id":"inv-fmt","kind":"business_rule","conditions":[{"path":"invoice_id","op":"matches","value":"^INV-[0-9]+$"},{"path":"total","op":"gt","value":0}]},
		{"id":"src-eq","kind":"exact","target":"input","expected":{"source":"stripe"}}
	]`

	c, v, err := svc.Create(context.Background(), actor, CreateInput{
		Name:      "Invoice contract",
		RulesJSON: rules,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if c.LatestVersion != 1 || v.Version != 1 {
		t.Fatalf("unexpected version: %+v %+v", c, v)
	}

	// 1. Initial failure before any passing run -> NOT a regression.
	run1, err := svc.Run(context.Background(), actor, c.ID, `{"source":"stripe"}`, `{"invoice_id":"BAD","total":10}`)
	if err != nil {
		t.Fatalf("run1: %v", err)
	}
	if run1.Passed || run1.Regression || run1.RegressedFromRunID != nil {
		t.Fatalf("run1 should fail without regression: %+v", run1)
	}
	if len(run1.Results) != 3 || !run1.Results[0].Passed || run1.Results[1].Passed || !run1.Results[2].Passed {
		t.Fatalf("unexpected run1 results: %+v", run1.Results)
	}

	// 2. Passing run.
	run2, err := svc.Run(context.Background(), actor, c.ID, `{"source":"stripe"}`, `{"invoice_id":"INV-42","total":100}`)
	if err != nil {
		t.Fatalf("run2: %v", err)
	}
	if !run2.Passed || run2.Regression {
		t.Fatalf("run2 should pass: %+v", run2)
	}

	// 3. Subsequent failure -> regression pointing to run2.
	run3, err := svc.Run(context.Background(), actor, c.ID, `{"source":"stripe"}`, `{"invoice_id":"INV-42","total":0}`)
	if err != nil {
		t.Fatalf("run3: %v", err)
	}
	if run3.Passed || !run3.Regression || run3.RegressedFromRunID == nil || *run3.RegressedFromRunID != run2.ID {
		t.Fatalf("run3 should detect regression from %s: %+v", run2.ID, run3)
	}
}

func TestServiceLLMJudgeOptIn(t *testing.T) {
	rules := `[{"id":"tone","kind":"llm_judge","prompt":"Is this polite?"}]`
	uid := uuid.New()
	actor := Actor{UserID: &uid}

	// Without Judge injected, llm_judge fails closed.
	store1 := newFakeStore()
	svcNoJudge, err := NewService(store1, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	c1, _, err := svcNoJudge.Create(context.Background(), actor, CreateInput{Name: "j1", RulesJSON: rules})
	if err != nil {
		t.Fatal(err)
	}
	run1, err := svcNoJudge.Run(context.Background(), actor, c1.ID, "", `{"reply":"thanks"}`)
	if err != nil {
		t.Fatalf("run without judge: %v", err)
	}
	if run1.Passed || len(run1.Results) != 1 || run1.Results[0].Passed {
		t.Fatalf("expected fail-closed result, got %+v", run1)
	}
	if !strings.Contains(run1.Results[0].Message, "unsupported") {
		t.Fatalf("unexpected message: %q", run1.Results[0].Message)
	}

	// With Judge injected, llm_judge evaluates via the Judge.
	store2 := newFakeStore()
	svcWithJudge, err := NewService(store2, testLogger(), evaluator.WithJudge(fakeJudge{
		verdict: evaluator.JudgeVerdict{Passed: true, Reason: "polite"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	c2, _, err := svcWithJudge.Create(context.Background(), actor, CreateInput{Name: "j2", RulesJSON: rules})
	if err != nil {
		t.Fatal(err)
	}
	run2, err := svcWithJudge.Run(context.Background(), actor, c2.ID, "", `{"reply":"thanks"}`)
	if err != nil {
		t.Fatalf("run with judge: %v", err)
	}
	if !run2.Passed || len(run2.Results) != 1 || !run2.Results[0].Passed {
		t.Fatalf("expected judge pass, got %+v", run2)
	}
}

func TestServiceUpdateAndSampleErrors(t *testing.T) {
	store := newFakeStore()
	svc, err := NewService(store, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	c, _, err := svc.Create(context.Background(), Actor{}, CreateInput{
		Name:      "v1",
		RulesJSON: `[{"id":"r1","kind":"exact","expected":{"ok":true}}]`,
	})
	if err != nil {
		t.Fatal(err)
	}
	c2, v2, err := svc.Update(context.Background(), Actor{}, UpdateInput{
		ID:        c.ID,
		Name:      "v2",
		RulesJSON: `[{"id":"r1","kind":"exact","expected":{"ok":false}}]`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if c2.LatestVersion != 2 || v2.Version != 2 || c2.Name != "v2" {
		t.Fatalf("unexpected update result: %+v %+v", c2, v2)
	}

	if _, err := svc.Run(context.Background(), Actor{}, c.ID, "", ""); !errors.Is(err, ErrInvalidSample) {
		t.Fatalf("expected ErrInvalidSample for empty output, got %v", err)
	}
	if _, err := svc.Run(context.Background(), Actor{}, c.ID, "{bad", `{"ok":false}`); !errors.Is(err, ErrInvalidSample) {
		t.Fatalf("expected ErrInvalidSample for bad input, got %v", err)
	}
	if _, err := svc.Run(context.Background(), Actor{}, c.ID, "", `{"ok":false} trailing`); !errors.Is(err, ErrInvalidSample) {
		t.Fatalf("expected ErrInvalidSample for trailing output, got %v", err)
	}

	// Ensure canonical JSON is stored cleanly.
	run, err := svc.Run(context.Background(), Actor{}, c.ID, "", `{"ok":false}`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !json.Valid(run.OutputSample) || !run.Passed {
		t.Fatalf("unexpected run: %+v", run)
	}

	// Oversized sample is rejected before evaluation.
	huge := `{"data":"` + strings.Repeat("a", MaxSampleBytes) + `"}`
	if _, err := svc.Run(context.Background(), Actor{}, c.ID, "", huge); !errors.Is(err, ErrInvalidSample) {
		t.Fatalf("expected ErrInvalidSample for oversized output, got %v", err)
	}
}

func TestVersionChangeDoesNotTriggerMisleadingRegression(t *testing.T) {
	store := newFakeStore()
	svc, err := NewService(store, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	actor := Actor{}
	c, _, err := svc.Create(context.Background(), actor, CreateInput{
		Name:      "Versioned contract",
		RulesJSON: `[{"id":"r1","kind":"exact","expected":{"ok":true}}]`,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Passing run on v1.
	v1Pass, err := svc.Run(context.Background(), actor, c.ID, "", `{"ok":true}`)
	if err != nil || !v1Pass.Passed {
		t.Fatalf("v1 pass failed: %+v err=%v", v1Pass, err)
	}

	// Update to v2 with stricter rule.
	if _, _, err := svc.Update(context.Background(), actor, UpdateInput{
		ID:        c.ID,
		Name:      "Versioned contract",
		RulesJSON: `[{"id":"r1","kind":"business_rule","conditions":[{"path":"status","op":"eq","value":"verified"}]}]`,
	}); err != nil {
		t.Fatal(err)
	}

	// First run on v2 fails -> must NOT be flagged as regression against v1!
	v2Fail1, err := svc.Run(context.Background(), actor, c.ID, "", `{"status":"pending"}`)
	if err != nil {
		t.Fatal(err)
	}
	if v2Fail1.Passed || v2Fail1.Regression || v2Fail1.RegressedFromRunID != nil {
		t.Fatalf("v2 first failure should not regress from v1: %+v", v2Fail1)
	}

	// Passing run on v2, then failing run on v2 -> DOES regress from v2Pass.
	v2Pass, err := svc.Run(context.Background(), actor, c.ID, "", `{"status":"verified"}`)
	if err != nil || !v2Pass.Passed {
		t.Fatalf("v2 pass failed: %+v err=%v", v2Pass, err)
	}
	v2Fail2, err := svc.Run(context.Background(), actor, c.ID, "", `{"status":"failed"}`)
	if err != nil {
		t.Fatal(err)
	}
	if v2Fail2.Passed || !v2Fail2.Regression || v2Fail2.RegressedFromRunID == nil || *v2Fail2.RegressedFromRunID != v2Pass.ID {
		t.Fatalf("v2 second failure should regress from %s: %+v", v2Pass.ID, v2Fail2)
	}
}
