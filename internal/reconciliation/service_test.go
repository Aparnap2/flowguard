package reconciliation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/operation"
	"github.com/Aparnap2/flowguard/internal/recovery"
	"github.com/Aparnap2/flowguard/internal/storage"
)

type strategyStub struct {
	name     string
	supports func(string) bool
	inspect  func(InspectRequest) (InspectResult, error)
}

func (s strategyStub) Name() string { return s.name }
func (s strategyStub) Supports(t string) bool {
	if s.supports != nil {
		return s.supports(t)
	}
	return true
}
func (s strategyStub) Inspect(_ context.Context, req InspectRequest) (InspectResult, error) {
	return s.inspect(req)
}

type transitionStub struct {
	mu    sync.Mutex
	log   []domain.OperationState
	store *fakeReconcileStore
	fail  error
}

func (t *transitionStub) Transition(_ context.Context, in operation.TransitionInput) (domain.BusinessOperation, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.fail != nil {
		return domain.BusinessOperation{}, t.fail
	}
	op, err := t.store.GetOperation(context.Background(), in.ID)
	if err != nil {
		return domain.BusinessOperation{}, err
	}
	if op.Version != in.ExpectedVersion || op.State != in.ExpectedState || !domain.CanTransition(in.ExpectedState, in.ToState) {
		return domain.BusinessOperation{}, storage.ErrOperationConflict
	}
	op.State = in.ToState
	op.Version++
	t.store.putOperation(op)
	t.log = append(t.log, in.ToState)
	return op, nil
}

type fakeReconcileStore struct {
	mu          sync.Mutex
	now         func() time.Time
	ops         map[uuid.UUID]domain.BusinessOperation
	checkpoints map[uuid.UUID][]domain.OperationCheckpoint
	attempts    map[uuid.UUID]domain.ReconciliationAttempt
	seq         int64
	audits      []domain.AuditEvent
}

func newFakeReconcileStore(now func() time.Time) *fakeReconcileStore {
	return &fakeReconcileStore{
		now:         now,
		ops:         make(map[uuid.UUID]domain.BusinessOperation),
		checkpoints: make(map[uuid.UUID][]domain.OperationCheckpoint),
		attempts:    make(map[uuid.UUID]domain.ReconciliationAttempt),
	}
}

func (f *fakeReconcileStore) putOperation(op domain.BusinessOperation) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops[op.ID] = op
}

func (f *fakeReconcileStore) putCheckpoints(opID uuid.UUID, cps ...domain.OperationCheckpoint) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checkpoints[opID] = cps
}

func (f *fakeReconcileStore) GetOperation(_ context.Context, id uuid.UUID) (domain.BusinessOperation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	op, ok := f.ops[id]
	if !ok {
		return domain.BusinessOperation{}, storage.ErrNotFound
	}
	return op, nil
}

func (f *fakeReconcileStore) ListOperationCheckpoints(_ context.Context, opID uuid.UUID) ([]domain.OperationCheckpoint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]domain.OperationCheckpoint(nil), f.checkpoints[opID]...), nil
}

func (f *fakeReconcileStore) StartReconciliationAttempt(_ context.Context, p storage.StartReconciliationAttemptParams) (domain.ReconciliationAttempt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.attempts {
		if a.OperationID == p.OperationID && a.Status == domain.ReconciliationAttemptStarted {
			return domain.ReconciliationAttempt{}, storage.ErrReconciliationInProgress
		}
	}
	var count int64
	for _, a := range f.attempts {
		if a.OperationID == p.OperationID && a.Strategy == p.Strategy {
			count++
		}
	}
	if p.MaxAttempts > 0 && count >= int64(p.MaxAttempts) {
		return domain.ReconciliationAttempt{}, storage.ErrReconciliationLimit
	}
	f.seq++
	lease := p.LeaseExpiresAt
	attempt := domain.ReconciliationAttempt{
		ID:             p.ID,
		OperationID:    p.OperationID,
		Strategy:       p.Strategy,
		Status:         domain.ReconciliationAttemptStarted,
		Expected:       json.RawMessage("{}"),
		Observed:       json.RawMessage("{}"),
		Attempt:        int(count) + 1,
		LeaseOwner:     p.LeaseOwner,
		LeaseExpiresAt: &lease,
		StartedAt:      p.StartedAt,
	}
	f.attempts[attempt.ID] = attempt
	f.audits = append(f.audits, p.Audit)
	return attempt, nil
}

func (f *fakeReconcileStore) CompleteReconciliationAttempt(_ context.Context, attemptID uuid.UUID, leaseOwner string, outcome domain.ReconciliationOutcome, expected, observed json.RawMessage, detail string, audit domain.AuditEvent) (domain.ReconciliationAttempt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.attempts[attemptID]
	if !ok || a.Status != domain.ReconciliationAttemptStarted || a.LeaseOwner != leaseOwner {
		return domain.ReconciliationAttempt{}, storage.ErrReconciliationLeaseLost
	}
	now := f.now().UTC()
	a.Status = domain.ReconciliationAttemptCompleted
	a.Outcome = outcome
	a.Expected = append(json.RawMessage(nil), expected...)
	a.Observed = append(json.RawMessage(nil), observed...)
	a.Detail = detail
	a.CompletedAt = &now
	f.attempts[attemptID] = a
	f.audits = append(f.audits, audit)
	return a, nil
}

func (f *fakeReconcileStore) FailReconciliationAttempt(_ context.Context, attemptID uuid.UUID, leaseOwner, detail string, audit domain.AuditEvent) (domain.ReconciliationAttempt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.attempts[attemptID]
	if !ok || a.Status != domain.ReconciliationAttemptStarted || a.LeaseOwner != leaseOwner {
		return domain.ReconciliationAttempt{}, storage.ErrReconciliationLeaseLost
	}
	now := f.now().UTC()
	a.Status = domain.ReconciliationAttemptFailed
	a.Detail = detail
	a.CompletedAt = &now
	f.attempts[attemptID] = a
	f.audits = append(f.audits, audit)
	return a, nil
}

func (f *fakeReconcileStore) AbandonExpiredReconciliationAttempts(context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now().UTC()
	var n int64
	for id, a := range f.attempts {
		if a.Status == domain.ReconciliationAttemptStarted && a.LeaseExpiresAt != nil && !now.Before(*a.LeaseExpiresAt) {
			t := now
			a.Status = domain.ReconciliationAttemptFailed
			a.Detail = "lease_expired"
			a.CompletedAt = &t
			f.attempts[id] = a
			n++
		}
	}
	return n, nil
}

func (f *fakeReconcileStore) CountReconciliationAttempts(_ context.Context, opID uuid.UUID, strategy string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int64
	for _, a := range f.attempts {
		if a.OperationID == opID && a.Strategy == strategy {
			n++
		}
	}
	return n, nil
}

func (f *fakeReconcileStore) ListReconciliationAttempts(_ context.Context, opID uuid.UUID) ([]domain.ReconciliationAttempt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.ReconciliationAttempt
	for _, a := range f.attempts {
		if a.OperationID == opID {
			out = append(out, a)
		}
	}
	// Newest first, matching the PostgreSQL query.
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].StartedAt.After(out[i].StartedAt) || (out[j].StartedAt.Equal(out[i].StartedAt) && out[j].Attempt > out[i].Attempt) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out, nil
}

func (f *fakeReconcileStore) ListOperationsForReconciliation(_ context.Context, staleBefore time.Time, maxAttempts, limit int) ([]domain.BusinessOperation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.BusinessOperation
	for _, op := range f.ops {
		if op.State != domain.OperationStateUnknown && op.State != domain.OperationStatePartiallyCompleted {
			if op.State != domain.OperationStateProcessing && op.State != domain.OperationStateVerifying {
				continue
			}
			if op.UpdatedAt.After(staleBefore) {
				continue
			}
		}
		var count int
		active := false
		for _, a := range f.attempts {
			if a.OperationID == op.ID {
				count++
				if a.Status == domain.ReconciliationAttemptStarted {
					active = true
				}
			}
		}
		if active || count >= maxAttempts {
			continue
		}
		out = append(out, op)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.Before(out[j].UpdatedAt)
		}
		return out[i].ID.String() < out[j].ID.String()
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func cp(name string, status domain.CheckpointStatus, safety domain.ReplaySafety, evidence string) domain.OperationCheckpoint {
	var raw json.RawMessage
	if evidence != "" {
		raw = json.RawMessage(evidence)
	}
	return domain.OperationCheckpoint{ID: uuid.New(), Name: name, Status: status, ReplaySafety: safety, Evidence: raw}
}

func newTestReconciler(t *testing.T, store Store, registry *Registry, cfg Config, opts ...Option) *Service {
	t.Helper()
	if fs, ok := store.(*fakeReconcileStore); ok {
		opts = append([]Option{WithClock(fs.now)}, opts...)
	}
	svc, err := NewService(store, registry, cfg, slog.New(slog.DiscardHandler), opts...)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	return svc
}

func testConfig() Config {
	cfg := DefaultConfig()
	cfg.Backoff = 0
	cfg.StaleAfter = 0
	return cfg
}

func TestUnregisteredStrategyPersistsUnavailable(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeReconcileStore(func() time.Time { return now })
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "custom.job", BusinessKey: "k", State: domain.OperationStateUnknown, Version: 1}
	store.putOperation(op)
	svc := newTestReconciler(t, store, NewRegistry(), testConfig())

	attempt, err := svc.Reconcile(context.Background(), op.ID, recovery.Actor{Name: "op"})
	if err != nil {
		t.Fatal(err)
	}
	if attempt.Outcome != domain.ReconciliationUnavailable || attempt.Strategy != "unregistered" {
		t.Fatalf("unexpected attempt: %+v", attempt)
	}
	if current, _ := store.GetOperation(context.Background(), op.ID); current.State != domain.OperationStateUnknown {
		t.Fatalf("state changed to %s; unavailable must not verify", current.State)
	}
}

func TestEvidenceStrategyOutcomesAndTransitions(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeReconcileStore(func() time.Time { return now })
	trans := &transitionStub{store: store}
	reg := NewRegistry()
	if err := reg.Register(NewEvidenceStrategy()); err != nil {
		t.Fatal(err)
	}
	svc := newTestReconciler(t, store, reg, testConfig(), WithTransitioner(trans))

	// Verified: all checkpoints completed with evidence -> state becomes verified.
	verified := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.workflow.a", BusinessKey: "v", State: domain.OperationStateUnknown, Version: 1}
	store.putOperation(verified)
	store.putCheckpoints(verified.ID, cp("a", domain.CheckpointCompleted, domain.ReplaySafetySafe, `{"ok":true}`), cp("b", domain.CheckpointCompleted, domain.ReplaySafetySafe, `{"ok":true}`))
	attempt, err := svc.Reconcile(context.Background(), verified.ID, recovery.Actor{Name: "op"})
	if err != nil {
		t.Fatal(err)
	}
	if attempt.Outcome != domain.ReconciliationVerified {
		t.Fatalf("outcome = %s, want verified", attempt.Outcome)
	}
	if current, _ := store.GetOperation(context.Background(), verified.ID); current.State != domain.OperationStateVerified {
		t.Fatalf("state = %s, want verified", current.State)
	}
	if len(trans.log) != 1 || trans.log[0] != domain.OperationStateVerified {
		t.Fatalf("transitions = %v", trans.log)
	}

	// Inconclusive cases must not transition.
	cases := []struct {
		name string
		cps  []domain.OperationCheckpoint
		want domain.ReconciliationOutcome
	}{
		{"unknown checkpoint", []domain.OperationCheckpoint{cp("a", domain.CheckpointUnknown, domain.ReplaySafetySafe, `{"ok":true}`)}, domain.ReconciliationInconclusive},
		{"missing evidence", []domain.OperationCheckpoint{cp("a", domain.CheckpointCompleted, domain.ReplaySafetySafe, "{}")}, domain.ReconciliationInconclusive},
		{"failed checkpoint", []domain.OperationCheckpoint{cp("a", domain.CheckpointFailed, domain.ReplaySafetySafe, `{"ok":false}`)}, domain.ReconciliationInconclusive},
		{"no checkpoints", nil, domain.ReconciliationUnavailable},
		{"pending checkpoint", []domain.OperationCheckpoint{cp("a", domain.CheckpointPending, domain.ReplaySafetySafe, "")}, domain.ReconciliationInconclusive},
	}
	for i, tc := range cases {
		op := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.workflow.b", BusinessKey: "case-" + string(rune('a'+i)), State: domain.OperationStateUnknown, Version: 1}
		store.putOperation(op)
		if tc.cps != nil {
			store.putCheckpoints(op.ID, tc.cps...)
		}
		att, err := svc.Reconcile(context.Background(), op.ID, recovery.Actor{Name: "op"})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if att.Outcome != tc.want {
			t.Fatalf("%s: outcome = %s, want %s", tc.name, att.Outcome, tc.want)
		}
		if current, _ := store.GetOperation(context.Background(), op.ID); current.State != domain.OperationStateUnknown {
			t.Fatalf("%s: state changed to %s", tc.name, current.State)
		}
	}

	// Processing transitions through verifying to verified when permitted.
	processing := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.workflow.c", BusinessKey: "p", State: domain.OperationStateProcessing, Version: 1, UpdatedAt: now.Add(-time.Hour)}
	store.putOperation(processing)
	store.putCheckpoints(processing.ID, cp("a", domain.CheckpointCompleted, domain.ReplaySafetySafe, `{"ok":true}`))
	trans.log = nil
	if _, err := svc.Reconcile(context.Background(), processing.ID, recovery.Actor{Name: "op"}); err != nil {
		t.Fatal(err)
	}
	if len(trans.log) != 2 || trans.log[0] != domain.OperationStateVerifying || trans.log[1] != domain.OperationStateVerified {
		t.Fatalf("processing transitions = %v", trans.log)
	}
}

func TestMismatchDoesNotVerify(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeReconcileStore(func() time.Time { return now })
	trans := &transitionStub{store: store}
	reg := NewRegistry()
	if err := reg.Register(strategyStub{name: "mismatch/v1", supports: func(string) bool { return true }, inspect: func(InspectRequest) (InspectResult, error) {
		return InspectResult{Outcome: domain.ReconciliationMismatch, Detail: "amount differs", Expected: json.RawMessage(`{"amount":100}`), Observed: json.RawMessage(`{"amount":90}`)}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "custom.invoice", BusinessKey: "k", State: domain.OperationStateUnknown, Version: 1}
	store.putOperation(op)
	svc := newTestReconciler(t, store, reg, testConfig(), WithTransitioner(trans))
	attempt, err := svc.Reconcile(context.Background(), op.ID, recovery.Actor{Name: "op"})
	if err != nil {
		t.Fatal(err)
	}
	if attempt.Outcome != domain.ReconciliationMismatch {
		t.Fatalf("outcome = %s, want mismatch", attempt.Outcome)
	}
	if len(trans.log) != 0 {
		t.Fatalf("mismatch must not transition: %v", trans.log)
	}
}

func TestStrategyErrorBecomesUnavailable(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeReconcileStore(func() time.Time { return now })
	reg := NewRegistry()
	if err := reg.Register(strategyStub{name: "broken/v1", supports: func(string) bool { return true }, inspect: func(InspectRequest) (InspectResult, error) {
		return InspectResult{}, errors.New("upstream down")
	}}); err != nil {
		t.Fatal(err)
	}
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "custom.x", BusinessKey: "k", State: domain.OperationStateUnknown, Version: 1}
	store.putOperation(op)
	svc := newTestReconciler(t, store, reg, testConfig())
	attempt, err := svc.Reconcile(context.Background(), op.ID, recovery.Actor{Name: "op"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if attempt.Outcome != domain.ReconciliationUnavailable || !strings.Contains(attempt.Detail, "inspection error") {
		t.Fatalf("unexpected attempt: %+v", attempt)
	}
}

func TestInvalidOutcomeNormalizesToInconclusive(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeReconcileStore(func() time.Time { return now })
	reg := NewRegistry()
	if err := reg.Register(strategyStub{name: "empty/v1", supports: func(string) bool { return true }, inspect: func(InspectRequest) (InspectResult, error) {
		return InspectResult{Outcome: ""}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "custom.x", BusinessKey: "k", State: domain.OperationStateUnknown, Version: 1}
	store.putOperation(op)
	svc := newTestReconciler(t, store, reg, testConfig())
	attempt, err := svc.Reconcile(context.Background(), op.ID, recovery.Actor{Name: "op"})
	if err != nil {
		t.Fatal(err)
	}
	if attempt.Outcome != domain.ReconciliationInconclusive {
		t.Fatalf("outcome = %s, want inconclusive", attempt.Outcome)
	}
}

func TestEvidenceClampedAndBounded(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeReconcileStore(func() time.Time { return now })
	huge, _ := json.Marshal(map[string]string{"blob": strings.Repeat("x", MaxEvidenceBytes+100)})
	reg := NewRegistry()
	if err := reg.Register(strategyStub{name: "huge/v1", supports: func(string) bool { return true }, inspect: func(InspectRequest) (InspectResult, error) {
		return InspectResult{Outcome: domain.ReconciliationInconclusive, Expected: huge, Observed: json.RawMessage(`not-json`)}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "custom.x", BusinessKey: "k", State: domain.OperationStateUnknown, Version: 1}
	store.putOperation(op)
	svc := newTestReconciler(t, store, reg, testConfig())
	attempt, err := svc.Reconcile(context.Background(), op.ID, recovery.Actor{Name: "op"})
	if err != nil {
		t.Fatal(err)
	}
	if len(attempt.Expected) > MaxEvidenceBytes || !strings.Contains(string(attempt.Expected), "truncated") {
		t.Fatalf("expected evidence was not clamped: %s", string(attempt.Expected))
	}
	if string(attempt.Observed) != "{}" {
		t.Fatalf("invalid JSON observed = %s, want {}", string(attempt.Observed))
	}
}

func TestReconcileBackoffAttemptsAndDeadline(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	clock := now
	store := newFakeReconcileStore(func() time.Time { return clock })
	reg := NewRegistry()
	if err := reg.Register(strategyStub{name: "inconclusive/v1", supports: func(string) bool { return true }, inspect: func(InspectRequest) (InspectResult, error) {
		return InspectResult{Outcome: domain.ReconciliationInconclusive, Detail: "not yet"}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "custom.x", BusinessKey: "k", State: domain.OperationStateUnknown, Version: 1}
	store.putOperation(op)
	cfg := testConfig()

	// Backoff.
	cfg.Backoff = time.Minute
	cfg.MaxAttempts = 5
	cfg.MaxDuration = 24 * time.Hour
	svc := newTestReconciler(t, store, reg, cfg)
	if _, err := svc.Reconcile(context.Background(), op.ID, recovery.Actor{}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Reconcile(context.Background(), op.ID, recovery.Actor{}); !errors.Is(err, ErrReconciliationBackoff) {
		t.Fatalf("immediate requery error = %v, want ErrReconciliationBackoff", err)
	}
	clock = now.Add(2 * time.Minute)
	if _, err := svc.Reconcile(context.Background(), op.ID, recovery.Actor{}); err != nil {
		t.Fatalf("reconcile after backoff: %v", err)
	}

	// Max attempts.
	op2 := domain.BusinessOperation{ID: uuid.New(), OperationType: "custom.x", BusinessKey: "k2", State: domain.OperationStateUnknown, Version: 1}
	store.putOperation(op2)
	cfg2 := testConfig()
	cfg2.MaxAttempts = 1
	svc2 := newTestReconciler(t, store, reg, cfg2)
	if _, err := svc2.Reconcile(context.Background(), op2.ID, recovery.Actor{}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc2.Reconcile(context.Background(), op2.ID, recovery.Actor{}); !errors.Is(err, ErrMaxAttemptsExceeded) {
		t.Fatalf("second attempt error = %v, want ErrMaxAttemptsExceeded", err)
	}

	// Max duration.
	op3 := domain.BusinessOperation{ID: uuid.New(), OperationType: "custom.x", BusinessKey: "k3", State: domain.OperationStateUnknown, Version: 1}
	store.putOperation(op3)
	cfg3 := testConfig()
	cfg3.Backoff = 0
	cfg3.MaxAttempts = 10
	cfg3.MaxDuration = 30 * time.Minute
	clock = now
	svc3 := newTestReconciler(t, store, reg, cfg3)
	if _, err := svc3.Reconcile(context.Background(), op3.ID, recovery.Actor{}); err != nil {
		t.Fatal(err)
	}
	clock = now.Add(31 * time.Minute)
	if _, err := svc3.Reconcile(context.Background(), op3.ID, recovery.Actor{}); !errors.Is(err, ErrReconciliationDeadlineExceeded) {
		t.Fatalf("deadline error = %v, want ErrReconciliationDeadlineExceeded", err)
	}
}

func TestNotReconcilableStatesAndStaleness(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeReconcileStore(func() time.Time { return now })
	reg := NewRegistry()
	if err := reg.Register(NewEvidenceStrategy()); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig()
	cfg.StaleAfter = 5 * time.Minute
	svc := newTestReconciler(t, store, reg, cfg)

	terminal := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.x", BusinessKey: "t", State: domain.OperationStateVerified, Version: 1}
	store.putOperation(terminal)
	if _, err := svc.Reconcile(context.Background(), terminal.ID, recovery.Actor{}); !errors.Is(err, ErrNotReconcilable) {
		t.Fatalf("terminal error = %v, want ErrNotReconcilable", err)
	}
	fresh := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.x", BusinessKey: "f", State: domain.OperationStateProcessing, Version: 1, UpdatedAt: now}
	store.putOperation(fresh)
	store.putCheckpoints(fresh.ID, cp("a", domain.CheckpointCompleted, domain.ReplaySafetySafe, `{"ok":true}`))
	if _, err := svc.Reconcile(context.Background(), fresh.ID, recovery.Actor{}); !errors.Is(err, ErrNotReconcilable) {
		t.Fatalf("fresh processing error = %v, want ErrNotReconcilable", err)
	}
	stale := fresh
	stale.ID = uuid.New()
	stale.BusinessKey = "s"
	stale.UpdatedAt = now.Add(-10 * time.Minute)
	store.putOperation(stale)
	store.putCheckpoints(stale.ID, cp("a", domain.CheckpointCompleted, domain.ReplaySafetySafe, `{"ok":true}`))
	if _, err := svc.Reconcile(context.Background(), stale.ID, recovery.Actor{}); err != nil {
		t.Fatalf("stale processing should reconcile: %v", err)
	}
}

func TestConcurrentReconcileLeaseRejected(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeReconcileStore(func() time.Time { return now })
	started := make(chan struct{})
	release := make(chan struct{})
	reg := NewRegistry()
	if err := reg.Register(strategyStub{name: "block/v1", supports: func(string) bool { return true }, inspect: func(InspectRequest) (InspectResult, error) {
		close(started)
		<-release
		return InspectResult{Outcome: domain.ReconciliationInconclusive}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "custom.x", BusinessKey: "k", State: domain.OperationStateUnknown, Version: 1}
	store.putOperation(op)
	svc := newTestReconciler(t, store, reg, testConfig())

	done := make(chan error, 1)
	go func() {
		_, err := svc.Reconcile(context.Background(), op.ID, recovery.Actor{Name: "first"})
		done <- err
	}()
	<-started
	if _, err := svc.Reconcile(context.Background(), op.ID, recovery.Actor{Name: "second"}); !errors.Is(err, storage.ErrReconciliationInProgress) {
		t.Fatalf("concurrent reconcile error = %v, want ErrReconciliationInProgress", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first reconcile failed: %v", err)
	}
}

func TestScanIsBoundedAndCountsOutcomes(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeReconcileStore(func() time.Time { return now })
	reg := NewRegistry()
	if err := reg.Register(NewEvidenceStrategy()); err != nil {
		t.Fatal(err)
	}
	// Two classes of n8n operation: one verifiable (oldest), others inconclusive.
	for i := range 3 {
		op := domain.BusinessOperation{
			ID: uuid.New(), OperationType: "n8n.x", BusinessKey: "u" + string(rune('a'+i)),
			State: domain.OperationStateUnknown, Version: 1,
			UpdatedAt: now.Add(-time.Duration(3-i) * time.Hour),
		}
		store.putOperation(op)
		if i == 0 {
			store.putCheckpoints(op.ID, cp("a", domain.CheckpointCompleted, domain.ReplaySafetySafe, `{"ok":true}`))
		} else {
			store.putCheckpoints(op.ID, cp("a", domain.CheckpointUnknown, domain.ReplaySafetySafe, `{"ok":true}`))
		}
	}
	cfg := testConfig()
	cfg.MaxBatch = 2
	svc := newTestReconciler(t, store, reg, cfg)
	res, err := svc.Scan(context.Background(), 10)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if res.Scanned != 2 {
		t.Fatalf("scanned = %d, want bounded to 2", res.Scanned)
	}
	if res.Verified+res.Mismatch+res.Inconclusive+res.Unavailable != 2 {
		t.Fatalf("outcome counts do not sum to scanned: %+v", res)
	}
	if res.Verified != 1 || res.Inconclusive != 1 {
		t.Fatalf("unexpected counts: %+v", res)
	}
}

func TestConfigValidation(t *testing.T) {
	if err := DefaultConfig().Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	bad := []Config{
		{LeaseTTL: 0, MaxAttempts: 1, MaxDuration: time.Second, MaxBatch: 1},
		{LeaseTTL: time.Second, MaxAttempts: 0, MaxDuration: time.Second, MaxBatch: 1},
		{LeaseTTL: time.Second, MaxAttempts: 1, MaxDuration: 0, MaxBatch: 1},
		{LeaseTTL: time.Second, MaxAttempts: 1, MaxDuration: time.Second, MaxBatch: 0},
		{LeaseTTL: time.Second, MaxAttempts: 1, MaxDuration: time.Second, MaxBatch: 500},
	}
	for i, c := range bad {
		if err := c.Validate(); err == nil {
			t.Fatalf("case %d: expected validation error", i)
		}
	}
}
