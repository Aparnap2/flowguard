//go:build integration

package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/config"
	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage"
)

func integrationRecoveryStore(t *testing.T) (*storage.Store, context.Context) {
	t.Helper()
	url := os.Getenv("FLOWGUARD_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("FLOWGUARD_TEST_DATABASE_URL not set; run make test-integration")
	}
	ctx := context.Background()
	store, err := storage.New(ctx, config.DB{
		URL:             url,
		MaxConns:        8,
		MinConns:        1,
		MaxConnLifetime: time.Hour,
		MaxConnIdleTime: time.Minute,
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := store.Pool().Exec(ctx, "TRUNCATE audit_events, sessions, users RESTART IDENTITY CASCADE"); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return store, ctx
}

func integrationProcessingOp(t *testing.T, store *storage.Store, ctx context.Context, key string) domain.BusinessOperation {
	t.Helper()
	op, _, err := store.OpenOperation(ctx, storage.OpenOperationParams{
		OperationType: "n8n.test", BusinessKey: key, CorrelationID: "corr-" + key, Actor: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	op, err = store.TransitionOperation(ctx, storage.TransitionOperationParams{
		ID: op.ID, ExpectedState: domain.OperationStateReceived, ExpectedVersion: op.Version,
		ToState: domain.OperationStateValidating, Reason: "validate", Actor: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	op, err = store.TransitionOperation(ctx, storage.TransitionOperationParams{
		ID: op.ID, ExpectedState: domain.OperationStateValidating, ExpectedVersion: op.Version,
		ToState: domain.OperationStateProcessing, Reason: "process", Actor: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	return op
}

func integrationCheckpoint(t *testing.T, store *storage.Store, ctx context.Context, opID uuid.UUID, name string, status domain.CheckpointStatus, safety domain.ReplaySafety, evidence string) {
	t.Helper()
	if _, err := store.UpsertCheckpoint(ctx, storage.UpsertCheckpointParams{
		OperationID: opID, Name: name, Status: status, ReplaySafety: safety,
		Evidence: json.RawMessage(evidence),
	}); err != nil {
		t.Fatal(err)
	}
}

func integrationRecoveryService(t *testing.T, store *storage.Store, opts ...Option) *Service {
	t.Helper()
	base := []Option{
		WithContractResolver(NewStoreContractResolver(store)),
		WithClock(func() time.Time { return time.Now().UTC() }),
	}
	svc, err := NewService(store, DefaultPolicy(), slog.New(slog.DiscardHandler), append(base, opts...)...)
	if err != nil {
		t.Fatalf("new recovery service: %v", err)
	}
	return svc
}

type integrationExecutor struct {
	action domain.RecoveryAction
	calls  int64
	block  chan struct{}
	start  chan struct{}
	err    error
	fn     func(req ExecuteRequest) error
}

func (e *integrationExecutor) Action() domain.RecoveryAction {
	if e.action != "" {
		return e.action
	}
	return domain.RecoveryActionRetryIdempotentStep
}

func (e *integrationExecutor) Execute(ctx context.Context, req ExecuteRequest) (ExecuteResult, error) {
	atomic.AddInt64(&e.calls, 1)
	if e.start != nil {
		select {
		case e.start <- struct{}{}:
		default:
		}
	}
	if e.block != nil {
		select {
		case <-e.block:
		case <-ctx.Done():
			return ExecuteResult{}, ctx.Err()
		}
	}
	if e.fn != nil {
		if err := e.fn(req); err != nil {
			return ExecuteResult{}, err
		}
	}
	if e.err != nil {
		return ExecuteResult{}, e.err
	}
	return ExecuteResult{Detail: "executed", EvidenceRefs: []string{"attempt:" + req.Attempt.ID.String()}}, nil
}

type integrationVerifier struct {
	verified bool
	detail   string
	calls    int64
}

func (v *integrationVerifier) Verify(context.Context, domain.BusinessOperation, domain.RecoveryPlan) (bool, string, error) {
	atomic.AddInt64(&v.calls, 1)
	return v.verified, v.detail, nil
}

func TestRecoveryServiceIntegrationGuardedExecution(t *testing.T) {
	store, ctx := integrationRecoveryStore(t)
	op := integrationProcessingOp(t, store, ctx, "recovery-exec")
	integrationCheckpoint(t, store, ctx, op.ID, "step-1", domain.CheckpointFailed, domain.ReplaySafetySafe, `{"event_type":"execution.failed"}`)

	// Default service fails closed: no executor is registered, so no attempt is
	// persisted and the plan never reaches execution.
	svc := integrationRecoveryService(t, store)
	plan, err := svc.Plan(ctx, op.ID, Actor{Name: "operator", RequestID: "req-plan"})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if plan.Action != domain.RecoveryActionRetryIdempotentStep || plan.Safety != domain.RecoverySafetySafe {
		t.Fatalf("unexpected plan: %s/%s", plan.Safety, plan.Action)
	}
	approved, err := svc.Approve(ctx, plan.ID, plan.Version, Actor{Name: "approver", RequestID: "req-approve"})
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if _, err := svc.Execute(ctx, approved.ID, ExecuteInput{RequestKey: "req-exec-missing", Actor: Actor{Name: "operator"}}); !errors.Is(err, ErrActionNotRegistered) {
		t.Fatalf("execute without executor error = %v, want ErrActionNotRegistered", err)
	}
	attempts, err := store.ListRecoveryAttempts(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 0 {
		t.Fatalf("unregistered action persisted %d attempts", len(attempts))
	}

	// Register the executor and verify success requires a postcondition.
	registry := NewRegistry()
	exec := &integrationExecutor{}
	if err := registry.Register(exec); err != nil {
		t.Fatal(err)
	}
	verifierFail := &integrationVerifier{verified: false, detail: "still processing"}
	svcFail := integrationRecoveryService(t, store, WithRegistry(registry), WithPostconditionVerifier(verifierFail))
	failed, err := svcFail.Execute(ctx, approved.ID, ExecuteInput{RequestKey: "req-exec-fail", Actor: Actor{Name: "operator"}})
	if !errors.Is(err, ErrPostconditionFailed) {
		t.Fatalf("postcondition error = %v, want ErrPostconditionFailed", err)
	}
	if failed.Status != domain.RecoveryAttemptFailed || failed.ErrorClass != "postcondition_failed" {
		t.Fatalf("unexpected failed attempt: %+v", failed)
	}
	failedPlan, err := svcFail.GetPlan(ctx, approved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if failedPlan.Status != domain.RecoveryPlanFailed {
		t.Fatalf("plan status = %s, want failed", failedPlan.Status)
	}
	// Failure is durable and never transitions the operation to verified.
	storedOp, err := store.GetOperation(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if storedOp.State == domain.OperationStateVerified {
		t.Fatal("failed postcondition must not mark operation verified")
	}

	// A replacement plan can be created and executed; duplicate request key is
	// an idempotent replay that never invokes the executor again.
	verifierOK := &integrationVerifier{verified: true, detail: "verified"}
	svcOK := integrationRecoveryService(t, store, WithRegistry(registry), WithPostconditionVerifier(verifierOK))
	plan2, err := svcOK.Plan(ctx, op.ID, Actor{Name: "operator"})
	if err != nil {
		t.Fatalf("replacement plan: %v", err)
	}
	approved2, err := svcOK.Approve(ctx, plan2.ID, plan2.Version, Actor{Name: "approver"})
	if err != nil {
		t.Fatalf("approve replacement: %v", err)
	}
	callsBefore := atomic.LoadInt64(&exec.calls)
	succeeded, err := svcOK.Execute(ctx, approved2.ID, ExecuteInput{RequestKey: "req-exec-ok", Actor: Actor{Name: "operator"}})
	if err != nil {
		t.Fatalf("execute success: %v", err)
	}
	if succeeded.Status != domain.RecoveryAttemptSucceeded {
		t.Fatalf("attempt status = %s, want succeeded", succeeded.Status)
	}
	if got := atomic.LoadInt64(&exec.calls) - callsBefore; got != 1 {
		t.Fatalf("executor calls = %d, want 1", got)
	}
	// Replay after completion returns the durable attempt unchanged.
	replayed, err := svcOK.Execute(ctx, approved2.ID, ExecuteInput{RequestKey: "req-exec-ok", Actor: Actor{Name: "operator"}})
	if err != nil {
		t.Fatalf("idempotent replay: %v", err)
	}
	if replayed.ID != succeeded.ID || atomic.LoadInt64(&exec.calls)-callsBefore != 1 {
		t.Fatalf("replay re-executed: sameID=%v calls=%d", replayed.ID == succeeded.ID, atomic.LoadInt64(&exec.calls)-callsBefore)
	}
	completedPlan, err := svcOK.GetPlan(ctx, approved2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if completedPlan.Status != domain.RecoveryPlanCompleted {
		t.Fatalf("plan status = %s, want completed", completedPlan.Status)
	}
	// Audit history captured plan, approval, attempts, and completion actions.
	rows, err := store.Pool().Query(ctx, "SELECT action FROM audit_events WHERE action LIKE 'recovery.%'")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	actions := map[string]int{}
	for rows.Next() {
		var action string
		if err := rows.Scan(&action); err != nil {
			t.Fatal(err)
		}
		actions[action]++
	}
	if actions["recovery.plan.created"] < 2 || actions["recovery.plan.approved"] < 2 || actions["recovery.attempt.failed"] < 1 || actions["recovery.attempt.succeeded"] < 1 {
		t.Fatalf("missing audit events: %v", actions)
	}
}

func TestRecoveryServiceIntegrationCrashLeaseAndConcurrency(t *testing.T) {
	store, ctx := integrationRecoveryStore(t)
	op := integrationProcessingOp(t, store, ctx, "recovery-crash")
	integrationCheckpoint(t, store, ctx, op.ID, "step-1", domain.CheckpointFailed, domain.ReplaySafetySafe, `{"event_type":"execution.failed"}`)
	svc := integrationRecoveryService(t, store)
	plan, err := svc.Plan(ctx, op.ID, Actor{Name: "operator"})
	if err != nil {
		t.Fatal(err)
	}
	approved, err := svc.Approve(ctx, plan.ID, plan.Version, Actor{Name: "approver"})
	if err != nil {
		t.Fatal(err)
	}

	// Simulate a worker that acquired an attempt lease, performed the external
	// side effect, and crashed before recording completion. Its expired lease
	// must be abandoned before a replacement attempt can start, and the
	// abandoned attempt must remain visible in history.
	now := time.Now().UTC()
	crashed, created, err := store.StartRecoveryAttempt(ctx, storage.StartRecoveryAttemptParams{
		ID: uuid.New(), OperationID: op.ID, PlanID: &plan.ID, RequestKey: "crashed-request",
		SourceOperationVersion: op.Version, PolicyVersion: DefaultPolicy().Version,
		Safety: domain.RecoverySafetySafe, Action: domain.RecoveryActionRetryIdempotentStep,
		DecisionReason: plan.DecisionReason, LeaseOwner: "crashed-worker",
		LeaseExpiresAt: now.Add(-time.Second), StartedAt: now.Add(-2 * time.Minute), MaxAttempts: 5,
		Audit: domain.AuditEvent{Action: "recovery.attempt.started"},
	})
	if err != nil || !created {
		t.Fatalf("crashed attempt setup: created=%v err=%v", created, err)
	}
	registry := NewRegistry()
	exec := &integrationExecutor{}
	if err := registry.Register(exec); err != nil {
		t.Fatal(err)
	}
	svc = integrationRecoveryService(t, store, WithRegistry(registry), WithPostconditionVerifier(&integrationVerifier{verified: true}))
	result, err := svc.Execute(ctx, approved.ID, ExecuteInput{RequestKey: "replacement-request", Actor: Actor{Name: "operator"}})
	if err != nil {
		t.Fatalf("replacement execute: %v", err)
	}
	if result.Status != domain.RecoveryAttemptSucceeded {
		t.Fatalf("replacement status = %s, want succeeded", result.Status)
	}
	attempts, err := store.ListRecoveryAttempts(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 2 {
		t.Fatalf("attempts = %d, want 2 (abandoned + replacement)", len(attempts))
	}
	var sawAbandoned bool
	var crashedStored domain.RecoveryAttempt
	for _, a := range attempts {
		if a.ID == crashed.ID {
			crashedStored = a
			if a.Status == domain.RecoveryAttemptAbandoned && a.ErrorClass == "lease_expired" {
				sawAbandoned = true
			}
		}
	}
	if !sawAbandoned {
		t.Fatalf("crashed attempt not abandoned: %+v", crashedStored)
	}
	// Completed attempts are terminal and cannot be deleted.
	if _, err := store.Pool().Exec(ctx, "DELETE FROM recovery_attempts WHERE id = $1", result.ID); err == nil {
		t.Fatal("deleting a terminal attempt must be rejected")
	}

	// Concurrent execution of one approved plan: only one caller may execute;
	// the second is rejected while the first is still running.
	op2 := integrationProcessingOp(t, store, ctx, "recovery-concurrent")
	integrationCheckpoint(t, store, ctx, op2.ID, "step-1", domain.CheckpointFailed, domain.ReplaySafetySafe, `{"event_type":"execution.failed"}`)
	plan2, err := svc.Plan(ctx, op2.ID, Actor{Name: "operator"})
	if err != nil {
		t.Fatal(err)
	}
	approved2, err := svc.Approve(ctx, plan2.ID, plan2.Version, Actor{Name: "approver"})
	if err != nil {
		t.Fatal(err)
	}
	blockExecutor := &integrationExecutor{block: make(chan struct{}), start: make(chan struct{}, 1)}
	reg2 := NewRegistry()
	if err := reg2.Register(blockExecutor); err != nil {
		t.Fatal(err)
	}
	svc2 := integrationRecoveryService(t, store, WithRegistry(reg2), WithPostconditionVerifier(&integrationVerifier{verified: true}))
	var wg sync.WaitGroup
	var firstErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, firstErr = svc2.Execute(ctx, approved2.ID, ExecuteInput{RequestKey: "concurrent-1", Actor: Actor{Name: "operator"}})
	}()
	<-blockExecutor.start
	if _, err := svc2.Execute(ctx, approved2.ID, ExecuteInput{RequestKey: "concurrent-2", Actor: Actor{Name: "operator"}}); !errors.Is(err, storage.ErrRecoveryInProgress) {
		t.Fatalf("concurrent execute error = %v, want ErrRecoveryInProgress", err)
	}
	close(blockExecutor.block)
	wg.Wait()
	if firstErr != nil {
		t.Fatalf("first concurrent execute: %v", firstErr)
	}
	if calls := atomic.LoadInt64(&blockExecutor.calls); calls != 1 {
		t.Fatalf("concurrent executor calls = %d, want 1", calls)
	}
}

func TestRecoveryServiceIntegrationExpiredPlanAndConditionalGuard(t *testing.T) {
	store, ctx := integrationRecoveryStore(t)
	op := integrationProcessingOp(t, store, ctx, "recovery-expired")
	integrationCheckpoint(t, store, ctx, op.ID, "step-1", domain.CheckpointFailed, domain.ReplaySafetySafe, `{"event_type":"execution.failed"}`)
	svc := integrationRecoveryService(t, store)
	decision, err := svc.DryRun(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	expiredPlan, err := store.CreateRecoveryPlan(ctx, storage.CreateRecoveryPlanParams{
		ID: uuid.New(), OperationID: op.ID, OperationVersion: op.Version,
		Safety: decision.Safety, Action: decision.Action, DecisionReason: decision.Reason,
		EvidenceRefs: decision.EvidenceRefs, PolicyVersion: DefaultPolicy().Version,
		LastVerifiedCheckpoint: decision.LastVerifiedCheckpoint, PendingCheckpoints: decision.PendingCheckpoints,
		ContentHash: PlanContentHash(op, "", DefaultPolicy().Version, decision),
		CreatedAt:   now.Add(-20 * time.Minute), ExpiresAt: now.Add(-time.Minute),
		Audit: domain.AuditEvent{Action: "recovery.plan.created"},
	})
	if err != nil {
		t.Fatalf("create expired plan: %v", err)
	}
	approved, err := svc.Approve(ctx, expiredPlan.ID, expiredPlan.Version, Actor{Name: "approver"})
	if errors.Is(err, ErrPlanExpired) {
		// Approval rejects real expired plans; use the stored row for execution
		// rejection as well.
		stored, gErr := store.GetRecoveryPlan(ctx, expiredPlan.ID)
		if gErr != nil {
			t.Fatal(gErr)
		}
		if stored.Status != domain.RecoveryPlanExpired {
			t.Fatalf("expired plan status = %s, want expired", stored.Status)
		}
	} else if err != nil {
		t.Fatalf("approve expired plan: unexpected error %v", err)
	} else {
		_, err = svc.Execute(ctx, approved.ID, ExecuteInput{RequestKey: "expired-exec", Actor: Actor{Name: "operator"}})
		if !errors.Is(err, ErrPlanExpired) {
			t.Fatalf("execute expired plan error = %v, want ErrPlanExpired", err)
		}
	}

	// Conditional safety requires an explicit idempotency key and derives a
	// registered replay action only after approval.
	condOp := integrationProcessingOp(t, store, ctx, "recovery-conditional")
	integrationCheckpoint(t, store, ctx, condOp.ID, "charge", domain.CheckpointCompleted, domain.ReplaySafetyConditional, `{"idempotency_key":"idem-1"}`)
	reg := NewRegistry()
	exec := &integrationExecutor{action: domain.RecoveryActionResumeFromCheckpoint}
	if err := reg.Register(exec); err != nil {
		t.Fatal(err)
	}
	svcC := integrationRecoveryService(t, store, WithRegistry(reg), WithPostconditionVerifier(&integrationVerifier{verified: true}))
	condPlan, err := svcC.Plan(ctx, condOp.ID, Actor{Name: "operator"})
	if err != nil {
		t.Fatal(err)
	}
	if condPlan.Safety != domain.RecoverySafetyConditional || condPlan.Action != domain.RecoveryActionRequireHumanApproval {
		t.Fatalf("unexpected conditional plan: %s/%s", condPlan.Safety, condPlan.Action)
	}
	condApproved, err := svcC.Approve(ctx, condPlan.ID, condPlan.Version, Actor{Name: "approver"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svcC.Execute(ctx, condApproved.ID, ExecuteInput{Actor: Actor{Name: "operator"}}); !errors.Is(err, ErrIdempotencyKeyRequired) {
		t.Fatalf("conditional execute without key error = %v, want ErrIdempotencyKeyRequired", err)
	}
	attempts, err := store.ListRecoveryAttempts(ctx, condOp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 0 {
		t.Fatalf("conditional without key persisted %d attempts", len(attempts))
	}
	if _, err := svcC.Execute(ctx, condApproved.ID, ExecuteInput{RequestKey: "idem-exec-1", Actor: Actor{Name: "operator"}}); err != nil {
		t.Fatalf("conditional execute with key: %v", err)
	}
}
