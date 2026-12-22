package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage"
)

type execStub struct {
	action domain.RecoveryAction
	calls  int
	fn     func(req ExecuteRequest) (ExecuteResult, error)
	err    error
}

func (e *execStub) Action() domain.RecoveryAction { return e.action }
func (e *execStub) Execute(_ context.Context, req ExecuteRequest) (ExecuteResult, error) {
	e.calls++
	if e.fn != nil {
		return e.fn(req)
	}
	return ExecuteResult{Detail: "done"}, e.err
}

type verifierStub struct {
	verified bool
	detail   string
	err      error
	calls    int
	onVerify func()
}

func (v *verifierStub) Verify(context.Context, domain.BusinessOperation, domain.RecoveryPlan) (bool, string, error) {
	v.calls++
	if v.onVerify != nil {
		v.onVerify()
	}
	return v.verified, v.detail, v.err
}

type reconcilerStub struct {
	attempt domain.ReconciliationAttempt
	err     error
	calls   int
}

func (r *reconcilerStub) Reconcile(context.Context, uuid.UUID, Actor) (domain.ReconciliationAttempt, error) {
	r.calls++
	return r.attempt, r.err
}

type contractResolverStub struct {
	valid bool
	id    *uuid.UUID
	err   error
}

func (c contractResolverStub) ContractVersionForOperation(context.Context, domain.BusinessOperation) (bool, *uuid.UUID, error) {
	return c.valid, c.id, c.err
}

// fakeStore is an in-memory implementation of the recovery Store interface.
// It mirrors the storage package's uniqueness, lease, optimistic-locking, and
// immutability rules so service unit tests exercise real decision logic.
type fakeStore struct {
	mu            sync.Mutex
	now           func() time.Time
	ops           map[uuid.UUID]domain.BusinessOperation
	checkpoints   map[uuid.UUID][]domain.OperationCheckpoint
	plans         map[uuid.UUID]domain.RecoveryPlan
	attempts      map[uuid.UUID]domain.RecoveryAttempt
	reconciles    map[uuid.UUID][]domain.ReconciliationAttempt
	audits        []domain.AuditEvent
	forceStartErr error
}

func newFakeStore(now func() time.Time) *fakeStore {
	return &fakeStore{
		now:         now,
		ops:         make(map[uuid.UUID]domain.BusinessOperation),
		checkpoints: make(map[uuid.UUID][]domain.OperationCheckpoint),
		plans:       make(map[uuid.UUID]domain.RecoveryPlan),
		attempts:    make(map[uuid.UUID]domain.RecoveryAttempt),
		reconciles:  make(map[uuid.UUID][]domain.ReconciliationAttempt),
	}
}

func (f *fakeStore) putOperation(op domain.BusinessOperation) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops[op.ID] = op
}

func (f *fakeStore) putCheckpoints(opID uuid.UUID, cps ...domain.OperationCheckpoint) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checkpoints[opID] = cps
}

func (f *fakeStore) planCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.plans)
}

func (f *fakeStore) attemptCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.attempts)
}

func (f *fakeStore) GetOperation(_ context.Context, id uuid.UUID) (domain.BusinessOperation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	op, ok := f.ops[id]
	if !ok {
		return domain.BusinessOperation{}, storage.ErrNotFound
	}
	return op, nil
}

func (f *fakeStore) ListOperationCheckpoints(_ context.Context, opID uuid.UUID) ([]domain.OperationCheckpoint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]domain.OperationCheckpoint(nil), f.checkpoints[opID]...), nil
}

func (f *fakeStore) CreateRecoveryPlan(_ context.Context, p storage.CreateRecoveryPlanParams) (domain.RecoveryPlan, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, existing := range f.plans {
		if existing.OperationID == p.OperationID && existing.Status.IsActive() {
			return domain.RecoveryPlan{}, storage.ErrRecoveryPlanActive
		}
	}
	plan := domain.RecoveryPlan{
		ID:                     p.ID,
		OperationID:            p.OperationID,
		OperationVersion:       p.OperationVersion,
		ContractVersionID:      p.ContractVersionID,
		Safety:                 p.Safety,
		Action:                 p.Action,
		Status:                 domain.RecoveryPlanProposed,
		DecisionReason:         p.DecisionReason,
		EvidenceRefs:           append([]string(nil), p.EvidenceRefs...),
		PolicyVersion:          p.PolicyVersion,
		LastVerifiedCheckpoint: p.LastVerifiedCheckpoint,
		PendingCheckpoints:     append([]string(nil), p.PendingCheckpoints...),
		ContentHash:            p.ContentHash,
		Version:                1,
		CreatedAt:              p.CreatedAt,
		ExpiresAt:              p.ExpiresAt,
		UpdatedAt:              p.CreatedAt,
	}
	f.plans[plan.ID] = plan
	f.audits = append(f.audits, p.Audit)
	return plan, nil
}

func (f *fakeStore) GetRecoveryPlan(_ context.Context, id uuid.UUID) (domain.RecoveryPlan, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	plan, ok := f.plans[id]
	if !ok {
		return domain.RecoveryPlan{}, storage.ErrNotFound
	}
	return plan, nil
}

func (f *fakeStore) GetRecoveryAttemptByRequestKey(_ context.Context, key string) (domain.RecoveryAttempt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.attempts {
		if a.RequestKey == key && key != "" {
			return a, nil
		}
	}
	return domain.RecoveryAttempt{}, storage.ErrNotFound
}

func (f *fakeStore) GetActiveRecoveryPlan(_ context.Context, opID uuid.UUID) (domain.RecoveryPlan, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, plan := range f.plans {
		if plan.OperationID == opID && plan.Status.IsActive() {
			return plan, nil
		}
	}
	return domain.RecoveryPlan{}, storage.ErrNotFound
}

func (f *fakeStore) ListRecoveryPlans(_ context.Context, opID uuid.UUID) ([]domain.RecoveryPlan, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.RecoveryPlan
	for _, plan := range f.plans {
		if plan.OperationID == opID {
			out = append(out, plan)
		}
	}
	return out, nil
}

func (f *fakeStore) ApproveRecoveryPlan(_ context.Context, planID uuid.UUID, expectedVersion int, approver string, audit domain.AuditEvent) (domain.RecoveryPlan, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	plan, ok := f.plans[planID]
	if !ok || plan.Status != domain.RecoveryPlanProposed || plan.Version != expectedVersion {
		return domain.RecoveryPlan{}, storage.ErrRecoveryPlanConflict
	}
	now := f.now().UTC()
	plan.Status = domain.RecoveryPlanApproved
	plan.ApprovedBy = approver
	plan.ApprovedAt = &now
	plan.Version++
	plan.UpdatedAt = now
	f.plans[planID] = plan
	f.audits = append(f.audits, audit)
	return plan, nil
}

func (f *fakeStore) SetRecoveryPlanStatus(_ context.Context, planID uuid.UUID, expectedVersion int, from, to domain.RecoveryPlanStatus, audit domain.AuditEvent) (domain.RecoveryPlan, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	plan, ok := f.plans[planID]
	if !ok || plan.Version != expectedVersion || plan.Status != from {
		return domain.RecoveryPlan{}, storage.ErrRecoveryPlanConflict
	}
	plan.Status = to
	plan.Version++
	plan.UpdatedAt = f.now().UTC()
	f.plans[planID] = plan
	f.audits = append(f.audits, audit)
	return plan, nil
}

func (f *fakeStore) ExpireOperationRecoveryPlans(_ context.Context, opID uuid.UUID) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now().UTC()
	var n int64
	for id, plan := range f.plans {
		if plan.OperationID == opID && (plan.Status == domain.RecoveryPlanProposed || plan.Status == domain.RecoveryPlanApproved) && !now.Before(plan.ExpiresAt) {
			plan.Status = domain.RecoveryPlanExpired
			plan.Version++
			f.plans[id] = plan
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) StartRecoveryAttempt(_ context.Context, p storage.StartRecoveryAttemptParams) (domain.RecoveryAttempt, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.forceStartErr != nil {
		return domain.RecoveryAttempt{}, false, f.forceStartErr
	}
	if p.RequestKey != "" {
		for _, a := range f.attempts {
			if a.RequestKey == p.RequestKey {
				if a.OperationID != p.OperationID || !samePlanRef(a.PlanID, p.PlanID) {
					return domain.RecoveryAttempt{}, false, storage.ErrRecoveryRequestConflict
				}
				return a, false, nil
			}
		}
	}
	var count int64
	for _, a := range f.attempts {
		if a.OperationID == p.OperationID {
			count++
		}
	}
	if p.MaxAttempts > 0 && count >= int64(p.MaxAttempts) {
		return domain.RecoveryAttempt{}, false, storage.ErrRecoveryBudgetExhausted
	}
	for _, a := range f.attempts {
		if a.OperationID == p.OperationID && a.Status == domain.RecoveryAttemptStarted {
			return domain.RecoveryAttempt{}, false, storage.ErrRecoveryInProgress
		}
	}
	lease := p.LeaseExpiresAt
	attempt := domain.RecoveryAttempt{
		ID:                     p.ID,
		OperationID:            p.OperationID,
		PlanID:                 p.PlanID,
		RequestKey:             p.RequestKey,
		SourceOperationVersion: p.SourceOperationVersion,
		PolicyVersion:          p.PolicyVersion,
		Safety:                 p.Safety,
		Action:                 p.Action,
		Status:                 domain.RecoveryAttemptStarted,
		DecisionReason:         p.DecisionReason,
		EvidenceRefs:           append([]string(nil), p.EvidenceRefs...),
		Initiator:              p.Initiator,
		CorrelationID:          p.CorrelationID,
		LeaseOwner:             p.LeaseOwner,
		LeaseExpiresAt:         &lease,
		StartedAt:              p.StartedAt,
	}
	f.attempts[attempt.ID] = attempt
	f.audits = append(f.audits, p.Audit)
	return attempt, true, nil
}

func (f *fakeStore) CompleteRecoveryAttempt(_ context.Context, attemptID uuid.UUID, leaseOwner string, status domain.RecoveryAttemptStatus, errorClass string, audit domain.AuditEvent) (domain.RecoveryAttempt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	attempt, ok := f.attempts[attemptID]
	if !ok || attempt.Status != domain.RecoveryAttemptStarted || attempt.LeaseOwner != leaseOwner {
		return domain.RecoveryAttempt{}, storage.ErrRecoveryLeaseLost
	}
	now := f.now().UTC()
	attempt.Status = status
	attempt.ErrorClass = errorClass
	attempt.CompletedAt = &now
	f.attempts[attemptID] = attempt
	f.audits = append(f.audits, audit)
	return attempt, nil
}

func (f *fakeStore) AbandonExpiredRecoveryAttempts(_ context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now().UTC()
	var n int64
	for id, a := range f.attempts {
		if a.Status == domain.RecoveryAttemptStarted && a.LeaseExpiresAt != nil && !now.Before(*a.LeaseExpiresAt) {
			t := now
			a.Status = domain.RecoveryAttemptAbandoned
			a.ErrorClass = "lease_expired"
			a.CompletedAt = &t
			f.attempts[id] = a
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) ListRecoveryAttempts(_ context.Context, opID uuid.UUID) ([]domain.RecoveryAttempt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.RecoveryAttempt
	for _, a := range f.attempts {
		if a.OperationID == opID {
			out = append(out, a)
		}
	}
	return out, nil
}

func (f *fakeStore) CountRecoveryAttempts(_ context.Context, opID uuid.UUID) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int64
	for _, a := range f.attempts {
		if a.OperationID == opID {
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) CountRecoveryAttemptsByAction(_ context.Context, opID uuid.UUID, action domain.RecoveryAction) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int64
	for _, a := range f.attempts {
		if a.OperationID == opID && a.Action == action {
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) ListReconciliationAttempts(_ context.Context, opID uuid.UUID) ([]domain.ReconciliationAttempt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]domain.ReconciliationAttempt(nil), f.reconciles[opID]...), nil
}

func newTestService(t *testing.T, store Store, policy Policy, opts ...Option) *Service {
	t.Helper()
	if fs, ok := store.(*fakeStore); ok && fs.now != nil {
		opts = append([]Option{WithClock(fs.now)}, opts...)
	}
	svc, err := NewService(store, policy, slog.New(slog.DiscardHandler), opts...)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	return svc
}

func fixedClock(t time.Time) func() time.Time {
	return func() time.Time { return t }
}

func mustPlan(t *testing.T, svc *Service, opID uuid.UUID) domain.RecoveryPlan {
	t.Helper()
	plan, err := svc.Plan(context.Background(), opID, Actor{Name: "operator"})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	return plan
}

func mustApprove(t *testing.T, svc *Service, plan domain.RecoveryPlan) domain.RecoveryPlan {
	t.Helper()
	approved, err := svc.Approve(context.Background(), plan.ID, plan.Version, Actor{Name: "approver"})
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	return approved
}

func TestDryRunDoesNotPersistAndPlanIsImmutable(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeStore(fixedClock(now))
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.test", BusinessKey: "k1", State: domain.OperationStateProcessing, Version: 2}
	store.putOperation(op)
	store.putCheckpoints(op.ID, cp("step-1", domain.CheckpointCompleted, domain.ReplaySafetySafe, `{"ok":true}`))
	svc := newTestService(t, store, DefaultPolicy())

	decision, err := svc.DryRun(context.Background(), op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Action != domain.RecoveryActionResumeFromCheckpoint || decision.Safety != domain.RecoverySafetySafe {
		t.Fatalf("unexpected decision %+v", decision)
	}
	if store.planCount() != 0 {
		t.Fatal("dry-run must not persist a plan")
	}

	plan, err := svc.Plan(context.Background(), op.ID, Actor{Name: "operator"})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Status != domain.RecoveryPlanProposed || plan.ContentHash == "" {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	if !plan.ExpiresAt.Equal(now.Add(DefaultPolicy().PlanTTL)) {
		t.Fatalf("expires_at = %s, want %s", plan.ExpiresAt, now.Add(DefaultPolicy().PlanTTL))
	}
	if _, err := svc.Plan(context.Background(), op.ID, Actor{Name: "operator"}); !errors.Is(err, storage.ErrRecoveryPlanActive) {
		t.Fatalf("second plan error = %v, want active-plan conflict", err)
	}
}

func TestPlanExpiryBlocksApprovalAndExecution(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	clock := now
	store := newFakeStore(func() time.Time { return clock })
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.test", BusinessKey: "k", State: domain.OperationStateProcessing, Version: 1}
	store.putOperation(op)
	store.putCheckpoints(op.ID, cp("step-1", domain.CheckpointCompleted, domain.ReplaySafetySafe, `{"ok":true}`))
	svc := newTestService(t, store, DefaultPolicy())

	plan := mustPlan(t, svc, op.ID)
	clock = now.Add(DefaultPolicy().PlanTTL + time.Second)
	if _, err := svc.Approve(context.Background(), plan.ID, plan.Version, Actor{}); !errors.Is(err, ErrPlanExpired) {
		t.Fatalf("approve expired plan error = %v, want ErrPlanExpired", err)
	}
	stored, _ := svc.GetPlan(context.Background(), plan.ID)
	if stored.Status != domain.RecoveryPlanExpired {
		t.Fatalf("plan status = %s, want expired", stored.Status)
	}

	// A fresh plan approved before expiry cannot execute after expiry.
	clock = now
	plan2 := mustPlan(t, svc, op.ID)
	approved := mustApprove(t, svc, plan2)
	clock = now.Add(DefaultPolicy().PlanTTL + time.Second)
	if _, err := svc.Execute(context.Background(), approved.ID, ExecuteInput{Actor: Actor{}}); !errors.Is(err, ErrPlanExpired) {
		t.Fatalf("execute expired plan error = %v, want ErrPlanExpired", err)
	}
	if store.attemptCount() != 0 {
		t.Fatal("expired plan must not create an attempt")
	}
}

func TestApproveRevalidatesOperationAndEvidence(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeStore(fixedClock(now))
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.test", BusinessKey: "k", State: domain.OperationStateProcessing, Version: 1}
	store.putOperation(op)
	store.putCheckpoints(op.ID, cp("step-1", domain.CheckpointCompleted, domain.ReplaySafetySafe, `{"ok":true}`))
	svc := newTestService(t, store, DefaultPolicy())

	plan := mustPlan(t, svc, op.ID)
	stale := op
	stale.Version = 2
	store.putOperation(stale)
	if _, err := svc.Approve(context.Background(), plan.ID, plan.Version, Actor{}); !errors.Is(err, ErrPlanStale) {
		t.Fatalf("approve stale op error = %v, want ErrPlanStale", err)
	}

	// Reset and mutate evidence instead: revalidation must still detect drift.
	store.putOperation(op)
	if _, err := svc.Plan(context.Background(), op.ID, Actor{}); !errors.Is(err, storage.ErrRecoveryPlanActive) {
		t.Fatalf("expected existing plan to remain active after failed approve, got %v", err)
	}
	store.putCheckpoints(op.ID, cp("step-1", domain.CheckpointFailed, domain.ReplaySafetySafe, `{"ok":false}`))
	if _, err := svc.Approve(context.Background(), plan.ID, plan.Version, Actor{}); !errors.Is(err, ErrPlanStale) {
		t.Fatalf("approve drifted evidence error = %v, want ErrPlanStale", err)
	}
}

func TestExecuteRequiresApprovalPolicyAndFreshVersion(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeStore(fixedClock(now))
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.test", BusinessKey: "k", State: domain.OperationStateProcessing, Version: 1}
	store.putOperation(op)
	store.putCheckpoints(op.ID, cp("step-1", domain.CheckpointCompleted, domain.ReplaySafetySafe, `{"ok":true}`))
	svc := newTestService(t, store, DefaultPolicy())
	plan := mustPlan(t, svc, op.ID)

	if _, err := svc.Execute(context.Background(), plan.ID, ExecuteInput{Actor: Actor{}}); !errors.Is(err, ErrPlanNotApproved) {
		t.Fatalf("proposed plan execute error = %v, want ErrPlanNotApproved", err)
	}
	approved := mustApprove(t, svc, plan)

	// Policy version change invalidates older plans.
	p2 := DefaultPolicy()
	p2.Version = "recovery-policy/v2"
	svcV2 := newTestService(t, store, p2)
	if _, err := svcV2.Execute(context.Background(), approved.ID, ExecuteInput{Actor: Actor{}}); !errors.Is(err, ErrPlanPolicyMismatch) {
		t.Fatalf("policy mismatch error = %v, want ErrPlanPolicyMismatch", err)
	}

	// Operation version drift invalidates the plan.
	drifted := op
	drifted.Version = 2
	store.putOperation(drifted)
	if _, err := svc.Execute(context.Background(), approved.ID, ExecuteInput{Actor: Actor{}}); !errors.Is(err, ErrPlanStale) {
		t.Fatalf("stale op error = %v, want ErrPlanStale", err)
	}
}

func TestReplayFailsClosedWithoutRegisteredExecutor(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeStore(fixedClock(now))
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.test", BusinessKey: "k", State: domain.OperationStateProcessing, Version: 1}
	store.putOperation(op)
	store.putCheckpoints(op.ID, cp("step-1", domain.CheckpointFailed, domain.ReplaySafetySafe, `{"ok":false}`))
	svc := newTestService(t, store, DefaultPolicy())
	plan := mustPlan(t, svc, op.ID)
	if plan.Action != domain.RecoveryActionRetryIdempotentStep {
		t.Fatalf("action = %s, want retry_idempotent_step", plan.Action)
	}
	approved := mustApprove(t, svc, plan)
	if _, err := svc.Execute(context.Background(), approved.ID, ExecuteInput{Actor: Actor{Name: "op"}}); !errors.Is(err, ErrActionNotRegistered) {
		t.Fatalf("execute without executor error = %v, want ErrActionNotRegistered", err)
	}
	if store.attemptCount() != 0 {
		t.Fatal("unregistered action must not create an attempt")
	}
}

func TestReplayWithExecutorRequiresPostconditionAndIsIdempotent(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeStore(fixedClock(now))
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.test", BusinessKey: "k", State: domain.OperationStateProcessing, Version: 1}
	store.putOperation(op)
	store.putCheckpoints(op.ID, cp("step-1", domain.CheckpointFailed, domain.ReplaySafetySafe, `{"ok":false}`))

	registry := NewRegistry()
	exec := &execStub{action: domain.RecoveryActionRetryIdempotentStep}
	if err := registry.Register(exec); err != nil {
		t.Fatal(err)
	}
	verifier := &verifierStub{verified: true, detail: "verified"}
	svc := newTestService(t, store, DefaultPolicy(), WithRegistry(registry), WithPostconditionVerifier(verifier))
	plan := mustApprove(t, svc, mustPlan(t, svc, op.ID))

	attempt, err := svc.Execute(context.Background(), plan.ID, ExecuteInput{RequestKey: "req-1", Actor: Actor{Name: "operator"}})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if attempt.Status != domain.RecoveryAttemptSucceeded || exec.calls != 1 || verifier.calls != 1 {
		t.Fatalf("unexpected attempt/exec/verifier: %s %d %d", attempt.Status, exec.calls, verifier.calls)
	}
	// Duplicate delivery with the same request key replays the durable attempt
	// without executing again.
	again, err := svc.Execute(context.Background(), plan.ID, ExecuteInput{RequestKey: "req-1", Actor: Actor{Name: "operator"}})
	if err != nil {
		t.Fatalf("duplicate execute: %v", err)
	}
	if again.ID != attempt.ID || exec.calls != 1 {
		t.Fatalf("duplicate request re-executed: same=%v calls=%d", again.ID == attempt.ID, exec.calls)
	}

	// Postcondition not met: the attempt must be recorded as failed.
	op2 := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.test", BusinessKey: "k2", State: domain.OperationStateProcessing, Version: 1}
	store.putOperation(op2)
	store.putCheckpoints(op2.ID, cp("step-1", domain.CheckpointFailed, domain.ReplaySafetySafe, `{"ok":false}`))
	verifier2 := &verifierStub{verified: false, detail: "still processing"}
	svc2 := newTestService(t, store, DefaultPolicy(), WithRegistry(registry), WithPostconditionVerifier(verifier2))
	plan2 := mustApprove(t, svc2, mustPlan(t, svc2, op2.ID))
	failed, err := svc2.Execute(context.Background(), plan2.ID, ExecuteInput{RequestKey: "req-2", Actor: Actor{}})
	if !errors.Is(err, ErrPostconditionFailed) {
		t.Fatalf("postcondition failure error = %v, want ErrPostconditionFailed", err)
	}
	if failed.Status != domain.RecoveryAttemptFailed || failed.ErrorClass != "postcondition_failed" {
		t.Fatalf("unexpected failed attempt: %+v", failed)
	}
}

func TestDefaultPostconditionVerifierRequiresVerifiedState(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeStore(fixedClock(now))
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.test", BusinessKey: "k", State: domain.OperationStateProcessing, Version: 1}
	store.putOperation(op)
	store.putCheckpoints(op.ID, cp("step-1", domain.CheckpointFailed, domain.ReplaySafetySafe, `{"ok":false}`))

	registry := NewRegistry()
	exec := &execStub{action: domain.RecoveryActionRetryIdempotentStep, fn: func(req ExecuteRequest) (ExecuteResult, error) {
		// Executor succeeds but does not verify the business outcome.
		return ExecuteResult{Detail: "re-ran"}, nil
	}}
	if err := registry.Register(exec); err != nil {
		t.Fatal(err)
	}
	svc := newTestService(t, store, DefaultPolicy(), WithRegistry(registry))
	plan := mustApprove(t, svc, mustPlan(t, svc, op.ID))
	attempt, err := svc.Execute(context.Background(), plan.ID, ExecuteInput{RequestKey: "r", Actor: Actor{}})
	if !errors.Is(err, ErrPostconditionFailed) {
		t.Fatalf("error = %v, want ErrPostconditionFailed", err)
	}
	if attempt.Status != domain.RecoveryAttemptFailed || attempt.ErrorClass != "postcondition_failed" {
		t.Fatalf("unexpected attempt: %+v", attempt)
	}
}

func TestExecutorErrorIsRecordedWithClassification(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeStore(fixedClock(now))
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.test", BusinessKey: "k", State: domain.OperationStateProcessing, Version: 1}
	store.putOperation(op)
	store.putCheckpoints(op.ID, cp("step-1", domain.CheckpointFailed, domain.ReplaySafetySafe, `{"ok":false}`))
	registry := NewRegistry()
	exec := &execStub{action: domain.RecoveryActionRetryIdempotentStep, err: context.DeadlineExceeded}
	if err := registry.Register(exec); err != nil {
		t.Fatal(err)
	}
	svc := newTestService(t, store, DefaultPolicy(), WithRegistry(registry), WithPostconditionVerifier(&verifierStub{verified: true}))
	plan := mustApprove(t, svc, mustPlan(t, svc, op.ID))
	attempt, err := svc.Execute(context.Background(), plan.ID, ExecuteInput{RequestKey: "r", Actor: Actor{}})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want deadline exceeded", err)
	}
	if attempt.Status != domain.RecoveryAttemptFailed || attempt.ErrorClass != "timeout" {
		t.Fatalf("unexpected attempt: %+v", attempt)
	}
}

func TestConditionalRequiresIdempotencyKeyAndHumanApproval(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeStore(fixedClock(now))
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.test", BusinessKey: "k", State: domain.OperationStateProcessing, Version: 1}
	store.putOperation(op)
	store.putCheckpoints(op.ID, cp("charge", domain.CheckpointCompleted, domain.ReplaySafetyConditional, `{"idempotency_key":"idem-1"}`))
	registry := NewRegistry()
	var seenKey string
	exec := &execStub{action: domain.RecoveryActionResumeFromCheckpoint, fn: func(req ExecuteRequest) (ExecuteResult, error) {
		seenKey = req.IdempotencyKey
		return ExecuteResult{Detail: "resumed"}, nil
	}}
	if err := registry.Register(exec); err != nil {
		t.Fatal(err)
	}
	svc := newTestService(t, store, DefaultPolicy(), WithRegistry(registry), WithPostconditionVerifier(&verifierStub{verified: true}))
	plan := mustPlan(t, svc, op.ID)
	if plan.Safety != domain.RecoverySafetyConditional || plan.Action != domain.RecoveryActionRequireHumanApproval {
		t.Fatalf("unexpected conditional plan: %s/%s", plan.Safety, plan.Action)
	}
	approved := mustApprove(t, svc, plan)
	if _, err := svc.Execute(context.Background(), approved.ID, ExecuteInput{Actor: Actor{}}); !errors.Is(err, ErrIdempotencyKeyRequired) {
		t.Fatalf("missing key error = %v, want ErrIdempotencyKeyRequired", err)
	}
	attempt, err := svc.Execute(context.Background(), approved.ID, ExecuteInput{RequestKey: "idem-1", Actor: Actor{}})
	if err != nil {
		t.Fatalf("execute with key: %v", err)
	}
	if attempt.Status != domain.RecoveryAttemptSucceeded || seenKey != "idem-1" {
		t.Fatalf("attempt=%s seenKey=%q", attempt.Status, seenKey)
	}
}

func TestRetryBudgetExhausted(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeStore(fixedClock(now))
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.test", BusinessKey: "k", State: domain.OperationStateProcessing, Version: 1}
	store.putOperation(op)
	store.putCheckpoints(op.ID, cp("step-1", domain.CheckpointFailed, domain.ReplaySafetySafe, `{"ok":false}`))
	registry := NewRegistry()
	exec := &execStub{action: domain.RecoveryActionRetryIdempotentStep, err: errors.New("downstream failed")}
	if err := registry.Register(exec); err != nil {
		t.Fatal(err)
	}
	policy := DefaultPolicy()
	policy.MaxAttempts = 1
	policy.MaxAttemptsPerAction = 1
	svc := newTestService(t, store, policy, WithRegistry(registry), WithPostconditionVerifier(&verifierStub{verified: true}))
	plan := mustApprove(t, svc, mustPlan(t, svc, op.ID))
	if _, err := svc.Execute(context.Background(), plan.ID, ExecuteInput{RequestKey: "r1", Actor: Actor{}}); err == nil {
		t.Fatal("first attempt should fail at executor")
	}
	finished, err := svc.GetPlan(context.Background(), plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if finished.Status != domain.RecoveryPlanFailed {
		t.Fatalf("plan status = %s, want failed", finished.Status)
	}
	// A failed plan is terminal; a replacement plan is required and the
	// operation-wide attempt budget still blocks it.
	replacement := mustApprove(t, svc, mustPlan(t, svc, op.ID))
	if _, err := svc.Execute(context.Background(), replacement.ID, ExecuteInput{RequestKey: "r2", Actor: Actor{}}); !errors.Is(err, ErrRetryBudgetExhausted) {
		t.Fatalf("second attempt error = %v, want ErrRetryBudgetExhausted", err)
	}
}

func TestConcurrentRecoveryAttemptConflict(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeStore(fixedClock(now))
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.test", BusinessKey: "k", State: domain.OperationStateProcessing, Version: 1}
	store.putOperation(op)
	store.putCheckpoints(op.ID, cp("step-1", domain.CheckpointFailed, domain.ReplaySafetySafe, `{"ok":false}`))

	started := make(chan struct{})
	release := make(chan struct{})
	registry := NewRegistry()
	exec := &execStub{action: domain.RecoveryActionRetryIdempotentStep, fn: func(ExecuteRequest) (ExecuteResult, error) {
		close(started)
		<-release
		return ExecuteResult{Detail: "done"}, nil
	}}
	if err := registry.Register(exec); err != nil {
		t.Fatal(err)
	}
	svc := newTestService(t, store, DefaultPolicy(), WithRegistry(registry), WithPostconditionVerifier(&verifierStub{verified: true}))
	plan := mustApprove(t, svc, mustPlan(t, svc, op.ID))

	done := make(chan error, 1)
	go func() {
		_, err := svc.Execute(context.Background(), plan.ID, ExecuteInput{RequestKey: "r1", Actor: Actor{}})
		done <- err
	}()
	<-started
	if _, err := svc.Execute(context.Background(), plan.ID, ExecuteInput{RequestKey: "r2", Actor: Actor{}}); !errors.Is(err, storage.ErrRecoveryInProgress) {
		t.Fatalf("concurrent execute error = %v, want ErrRecoveryInProgress", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first execute failed: %v", err)
	}
}

func TestContractResolverFailureFailsClosed(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeStore(fixedClock(now))
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.test", BusinessKey: "k", State: domain.OperationStateProcessing, Version: 1}
	store.putOperation(op)
	store.putCheckpoints(op.ID, cp("step-1", domain.CheckpointCompleted, domain.ReplaySafetySafe, `{"ok":true}`))

	// Resolver error must fail closed to unknown/reconcile.
	svcErr := newTestService(t, store, DefaultPolicy(), WithContractResolver(contractResolverStub{err: errors.New("contract store unavailable")}))
	decision, err := svcErr.DryRun(context.Background(), op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Safety != domain.RecoverySafetyUnknown || decision.Action != domain.RecoveryActionReconcileExternalState {
		t.Fatalf("resolver error decision = %s/%s, want unknown/reconcile_external_state", decision.Safety, decision.Action)
	}

	// Explicitly invalid contract follows the same fail-closed path.
	svcInvalid := newTestService(t, store, DefaultPolicy(), WithContractResolver(contractResolverStub{valid: false}))
	decision, err = svcInvalid.DryRun(context.Background(), op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Safety != domain.RecoverySafetyUnknown || decision.Action != domain.RecoveryActionReconcileExternalState {
		t.Fatalf("invalid contract decision = %s/%s, want unknown/reconcile_external_state", decision.Safety, decision.Action)
	}

	// Valid contract with a version ID is pinned into plan content hash.
	versionID := uuid.New()
	svcValid := newTestService(t, store, DefaultPolicy(), WithContractResolver(contractResolverStub{valid: true, id: &versionID}))
	plan, err := svcValid.Plan(context.Background(), op.ID, Actor{Name: "operator"})
	if err != nil {
		t.Fatal(err)
	}
	if plan.ContractVersionID == nil || *plan.ContractVersionID != versionID {
		t.Fatalf("plan contract version = %v, want %s", plan.ContractVersionID, versionID)
	}
	if plan.ContentHash == "" {
		t.Fatal("plan content hash is empty")
	}
}

func TestReconcileActionDelegatesAndRequiresVerifiedOutcome(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeStore(fixedClock(now))
	newUnknownOp := func(key string) domain.BusinessOperation {
		op := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.test", BusinessKey: key, State: domain.OperationStateUnknown, Version: 1}
		store.putOperation(op)
		store.putCheckpoints(op.ID, cp("charge", domain.CheckpointUnknown, domain.ReplaySafetySafe, `{"ok":true}`))
		return op
	}

	op1 := newUnknownOp("k1")
	rec := &reconcilerStub{attempt: domain.ReconciliationAttempt{ID: uuid.New(), Outcome: domain.ReconciliationVerified}}
	svc := newTestService(t, store, DefaultPolicy(), WithReconciler(rec))
	plan := mustPlan(t, svc, op1.ID)
	if plan.Action != domain.RecoveryActionReconcileExternalState {
		t.Fatalf("action = %s, want reconcile_external_state", plan.Action)
	}
	approved := mustApprove(t, svc, plan)
	attempt, err := svc.Execute(context.Background(), approved.ID, ExecuteInput{RequestKey: "rec-1", Actor: Actor{}})
	if err != nil {
		t.Fatalf("reconcile execute: %v", err)
	}
	if attempt.Status != domain.RecoveryAttemptSucceeded || rec.calls != 1 {
		t.Fatalf("attempt=%s calls=%d", attempt.Status, rec.calls)
	}

	// Non-verified reconciliation must never be reported as success.
	op2 := newUnknownOp("k2")
	rec2 := &reconcilerStub{attempt: domain.ReconciliationAttempt{ID: uuid.New(), Outcome: domain.ReconciliationInconclusive}}
	// Force a fresh active plan per operation by using the same service/store.
	svc2 := newTestService(t, store, DefaultPolicy(), WithReconciler(rec2))
	plan2 := mustApprove(t, svc2, mustPlan(t, svc2, op2.ID))
	failed, err := svc2.Execute(context.Background(), plan2.ID, ExecuteInput{RequestKey: "rec-2", Actor: Actor{}})
	if !errors.Is(err, ErrPostconditionFailed) {
		t.Fatalf("inconclusive reconcile error = %v, want ErrPostconditionFailed", err)
	}
	if failed.Status != domain.RecoveryAttemptFailed || failed.ErrorClass != "reconciliation_inconclusive" {
		t.Fatalf("unexpected failed attempt: %+v", failed)
	}

	// Missing reconciler fails closed.
	op3 := newUnknownOp("k3")
	svc3 := newTestService(t, store, DefaultPolicy())
	plan3 := mustApprove(t, svc3, mustPlan(t, svc3, op3.ID))
	if _, err := svc3.Execute(context.Background(), plan3.ID, ExecuteInput{Actor: Actor{}}); !errors.Is(err, ErrReconcilerUnavailable) {
		t.Fatalf("missing reconciler error = %v, want ErrReconcilerUnavailable", err)
	}
}

func TestPlanRecordsTerminalRejectAction(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	store := newFakeStore(fixedClock(now))
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.test", BusinessKey: "k", State: domain.OperationStateVerified, Version: 1}
	store.putOperation(op)
	svc := newTestService(t, store, DefaultPolicy())
	plan := mustPlan(t, svc, op.ID)
	if plan.Action != domain.RecoveryActionRejectRecovery {
		t.Fatalf("action = %s, want reject_recovery", plan.Action)
	}
	approved := mustApprove(t, svc, plan)
	if _, err := svc.Execute(context.Background(), approved.ID, ExecuteInput{Actor: Actor{}}); !errors.Is(err, ErrActionNotExecutable) {
		t.Fatalf("execute reject plan error = %v, want ErrActionNotExecutable", err)
	}
}

var _ = json.Marshal

func samePlanRef(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
