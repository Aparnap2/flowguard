//go:build integration

package storage

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
)

func TestRecoveryPlanLifecycleAndImmutability(t *testing.T) {
	store, ctx := integrationStore(t)
	op, _, err := store.OpenOperation(ctx, OpenOperationParams{
		OperationType: "n8n.test", BusinessKey: "recovery-plan-op", CorrelationID: "c1", Actor: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	createPlan := func(hash string, expires time.Time) (domain.RecoveryPlan, error) {
		return store.CreateRecoveryPlan(ctx, CreateRecoveryPlanParams{
			ID: uuid.New(), OperationID: op.ID, OperationVersion: op.Version,
			Safety: domain.RecoverySafetySafe, Action: domain.RecoveryActionResumeFromCheckpoint,
			DecisionReason: "test", EvidenceRefs: []string{"checkpoint:a"}, PolicyVersion: "policy/v1",
			LastVerifiedCheckpoint: "a", PendingCheckpoints: []string{"b"}, ContentHash: hash,
			CreatedAt: now, ExpiresAt: expires,
			Audit: domain.AuditEvent{Action: "recovery.plan.created", RequestID: "req-plan"},
		})
	}
	plan, err := createPlan("hash-1", now.Add(15*time.Minute))
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	if plan.Status != domain.RecoveryPlanProposed || plan.Version != 1 {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	if len(plan.EvidenceRefs) != 1 || plan.EvidenceRefs[0] != "checkpoint:a" {
		t.Fatalf("evidence refs not persisted: %+v", plan.EvidenceRefs)
	}
	// Only one active plan per operation.
	if _, err := createPlan("hash-2", now.Add(15*time.Minute)); !errors.Is(err, ErrRecoveryPlanActive) {
		t.Fatalf("second active plan error = %v, want ErrRecoveryPlanActive", err)
	}
	// Plan creation wrote an audit event in the same transaction.
	var auditCount int
	if err := store.Pool().QueryRow(ctx,
		"SELECT count(*) FROM audit_events WHERE action = 'recovery.plan.created' AND target_id = $1",
		plan.ID.String()).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 1 {
		t.Fatalf("expected 1 plan audit row, got %d", auditCount)
	}
	// Optimistic locking on approval.
	if _, err := store.ApproveRecoveryPlan(ctx, plan.ID, 99, "approver", domain.AuditEvent{Action: "recovery.plan.approved"}); !errors.Is(err, ErrRecoveryPlanConflict) {
		t.Fatalf("wrong-version approve error = %v, want ErrRecoveryPlanConflict", err)
	}
	approved, err := store.ApproveRecoveryPlan(ctx, plan.ID, plan.Version, "approver", domain.AuditEvent{Action: "recovery.plan.approved"})
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if approved.Status != domain.RecoveryPlanApproved || approved.Version != 2 || approved.ApprovedBy != "approver" {
		t.Fatalf("unexpected approved plan: %+v", approved)
	}
	executing, err := store.SetRecoveryPlanStatus(ctx, approved.ID, approved.Version, domain.RecoveryPlanApproved, domain.RecoveryPlanExecuting, domain.AuditEvent{Action: "recovery.plan.executing"})
	if err != nil {
		t.Fatalf("executing: %v", err)
	}
	if _, err := store.SetRecoveryPlanStatus(ctx, approved.ID, executing.Version, domain.RecoveryPlanApproved, domain.RecoveryPlanCompleted, domain.AuditEvent{Action: "recovery.plan.completed"}); !errors.Is(err, ErrRecoveryPlanConflict) {
		t.Fatalf("wrong from-state error = %v, want ErrRecoveryPlanConflict", err)
	}
	completed, err := store.SetRecoveryPlanStatus(ctx, executing.ID, executing.Version, domain.RecoveryPlanExecuting, domain.RecoveryPlanCompleted, domain.AuditEvent{Action: "recovery.plan.completed"})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if completed.Status != domain.RecoveryPlanCompleted || completed.Version != 4 {
		t.Fatalf("unexpected completed plan: %+v", completed)
	}
	// Immutable content must be rejected by the database guard.
	if _, err := store.Pool().Exec(ctx, "UPDATE recovery_plans SET action = 'manual_intervention' WHERE id = $1", plan.ID); err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("immutable plan update error = %v, want immutability failure", err)
	}
	if _, err := store.Pool().Exec(ctx, "UPDATE recovery_plans SET content_hash = 'rewritten' WHERE id = $1", plan.ID); err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("content hash update error = %v, want immutability failure", err)
	}
	if _, err := store.Pool().Exec(ctx, "DELETE FROM recovery_plans WHERE id = $1", plan.ID); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("delete plan error = %v, want append-only failure", err)
	}

	// A completed plan no longer blocks a fresh plan. An expired but unswept
	// plan still holds the active slot until it is explicitly expired.
	expired, err := createPlan("hash-3", now.Add(-time.Minute))
	if err != nil {
		t.Fatalf("create replacement plan: %v", err)
	}
	if _, err := createPlan("hash-4", now.Add(15*time.Minute)); !errors.Is(err, ErrRecoveryPlanActive) {
		t.Fatalf("unswept expired plan should block active slot, got %v", err)
	}
	n, err := store.ExpireOperationRecoveryPlans(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("expired rows = %d, want 1", n)
	}
	storedExpired, err := store.GetRecoveryPlan(ctx, expired.ID)
	if err != nil {
		t.Fatal(err)
	}
	if storedExpired.Status != domain.RecoveryPlanExpired {
		t.Fatalf("expired plan status = %s, want expired", storedExpired.Status)
	}
	if _, err := store.GetActiveRecoveryPlan(ctx, op.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("active plan after expiry = %v, want ErrNotFound", err)
	}
	if _, err := createPlan("hash-5", now.Add(15*time.Minute)); err != nil {
		t.Fatalf("create plan after expiry: %v", err)
	}
}

func TestRecoveryAttemptIdempotencyLeaseAndGuards(t *testing.T) {
	store, ctx := integrationStore(t)
	op, _, err := store.OpenOperation(ctx, OpenOperationParams{
		OperationType: "n8n.test", BusinessKey: "recovery-attempt-op", CorrelationID: "c1", Actor: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	plan, err := store.CreateRecoveryPlan(ctx, CreateRecoveryPlanParams{
		ID: uuid.New(), OperationID: op.ID, OperationVersion: op.Version,
		Safety: domain.RecoverySafetySafe, Action: domain.RecoveryActionRetryIdempotentStep,
		DecisionReason: "test", PolicyVersion: "policy/v1", ContentHash: "hash",
		CreatedAt: now, ExpiresAt: now.Add(15 * time.Minute),
		Audit: domain.AuditEvent{Action: "recovery.plan.created"},
	})
	if err != nil {
		t.Fatal(err)
	}
	start := func(key, owner string, lease time.Time, max int) (domain.RecoveryAttempt, bool, error) {
		return store.StartRecoveryAttempt(ctx, StartRecoveryAttemptParams{
			ID: uuid.New(), OperationID: op.ID, PlanID: &plan.ID, RequestKey: key,
			SourceOperationVersion: op.Version, PolicyVersion: "policy/v1",
			Safety: domain.RecoverySafetySafe, Action: domain.RecoveryActionRetryIdempotentStep,
			DecisionReason: "test", LeaseOwner: owner, LeaseExpiresAt: lease,
			StartedAt: now, MaxAttempts: max,
			Audit: domain.AuditEvent{Action: "recovery.attempt.started"},
		})
	}
	attempt, created, err := start("req-1", "worker-1", now.Add(time.Minute), 5)
	if err != nil || !created {
		t.Fatalf("first start: created=%v err=%v", created, err)
	}
	// Idempotent replay by request key returns the durable attempt.
	again, created, err := start("req-1", "worker-2", now.Add(time.Minute), 5)
	if err != nil || created || again.ID != attempt.ID {
		t.Fatalf("idempotent replay: created=%v idMatch=%v err=%v", created, again.ID == attempt.ID, err)
	}
	// Another request key while the attempt is active is an ownership conflict.
	if _, _, err := start("req-2", "worker-2", now.Add(time.Minute), 5); !errors.Is(err, ErrRecoveryInProgress) {
		t.Fatalf("active-attempt conflict err = %v, want ErrRecoveryInProgress", err)
	}
	// Same request key for a different operation is rejected.
	otherOp, _, err := store.OpenOperation(ctx, OpenOperationParams{
		OperationType: "n8n.test", BusinessKey: "recovery-attempt-other", CorrelationID: "c2", Actor: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.StartRecoveryAttempt(ctx, StartRecoveryAttemptParams{
		ID: uuid.New(), OperationID: otherOp.ID, RequestKey: "req-1",
		SourceOperationVersion: otherOp.Version, PolicyVersion: "policy/v1",
		Safety: domain.RecoverySafetySafe, Action: domain.RecoveryActionRetryIdempotentStep,
		LeaseOwner: "worker-2", LeaseExpiresAt: now.Add(time.Minute), StartedAt: now, MaxAttempts: 5,
		Audit: domain.AuditEvent{Action: "recovery.attempt.started"},
	}); !errors.Is(err, ErrRecoveryRequestConflict) {
		t.Fatalf("cross-operation request key err = %v, want ErrRecoveryRequestConflict", err)
	}
	// Complete requires lease ownership.
	if _, err := store.CompleteRecoveryAttempt(ctx, attempt.ID, "wrong-owner", domain.RecoveryAttemptSucceeded, "", domain.AuditEvent{Action: "recovery.attempt.succeeded"}); !errors.Is(err, ErrRecoveryLeaseLost) {
		t.Fatalf("wrong lease owner err = %v, want ErrRecoveryLeaseLost", err)
	}
	done, err := store.CompleteRecoveryAttempt(ctx, attempt.ID, "worker-1", domain.RecoveryAttemptSucceeded, "", domain.AuditEvent{Action: "recovery.attempt.succeeded"})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if done.Status != domain.RecoveryAttemptSucceeded || done.CompletedAt == nil {
		t.Fatalf("unexpected completed attempt: %+v", done)
	}
	// Terminal rows and attempt history are immutable.
	if _, err := store.Pool().Exec(ctx, "UPDATE recovery_attempts SET status = 'failed' WHERE id = $1", attempt.ID); err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("terminal update error = %v, want immutable failure", err)
	}
	if _, err := store.Pool().Exec(ctx, "DELETE FROM recovery_attempts WHERE id = $1", attempt.ID); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("delete attempt error = %v, want append-only failure", err)
	}

	// Stale leases are abandoned and count toward the budget.
	staleOp, _, err := store.OpenOperation(ctx, OpenOperationParams{
		OperationType: "n8n.test", BusinessKey: "recovery-stale-op", CorrelationID: "c3", Actor: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	stalePlan, err := store.CreateRecoveryPlan(ctx, CreateRecoveryPlanParams{
		ID: uuid.New(), OperationID: staleOp.ID, OperationVersion: staleOp.Version,
		Safety: domain.RecoverySafetySafe, Action: domain.RecoveryActionRetryIdempotentStep,
		DecisionReason: "test", PolicyVersion: "policy/v1", ContentHash: "hash",
		CreatedAt: now, ExpiresAt: now.Add(15 * time.Minute),
		Audit: domain.AuditEvent{Action: "recovery.plan.created"},
	})
	if err != nil {
		t.Fatal(err)
	}
	staleStart := func(key string, lease time.Time, max int) (domain.RecoveryAttempt, bool, error) {
		return store.StartRecoveryAttempt(ctx, StartRecoveryAttemptParams{
			ID: uuid.New(), OperationID: staleOp.ID, PlanID: &stalePlan.ID, RequestKey: key,
			SourceOperationVersion: staleOp.Version, PolicyVersion: "policy/v1",
			Safety: domain.RecoverySafetySafe, Action: domain.RecoveryActionRetryIdempotentStep,
			LeaseOwner: "crashed-worker", LeaseExpiresAt: lease, StartedAt: now, MaxAttempts: max,
			Audit: domain.AuditEvent{Action: "recovery.attempt.started"},
		})
	}
	if _, created, err := staleStart("stale-req", now.Add(-time.Second), 2); err != nil || !created {
		t.Fatalf("stale start: created=%v err=%v", created, err)
	}
	if _, _, err := staleStart("stale-req-2", now.Add(time.Minute), 2); !errors.Is(err, ErrRecoveryInProgress) {
		t.Fatalf("before abandon err = %v, want ErrRecoveryInProgress", err)
	}
	abandoned, err := store.AbandonExpiredRecoveryAttempts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if abandoned < 1 {
		t.Fatalf("abandoned = %d, want >= 1", abandoned)
	}
	count, err := store.CountRecoveryAttempts(ctx, staleOp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("abandoned attempt must still count toward budget, count = %d", count)
	}
	// A replacement attempt can now start; the abandoned row still consumes budget.
	if _, created, err := staleStart("stale-req-2", now.Add(time.Minute), 2); err != nil || !created {
		t.Fatalf("after abandon start: created=%v err=%v", created, err)
	}
	// Complete it so only the active-attempt index is free, then verify budget=2 blocks.
	attempts, err := store.ListRecoveryAttempts(ctx, staleOp.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range attempts {
		if a.Status == domain.RecoveryAttemptStarted {
			if _, err := store.CompleteRecoveryAttempt(ctx, a.ID, "crashed-worker", domain.RecoveryAttemptFailed, "test", domain.AuditEvent{Action: "recovery.attempt.failed"}); err != nil {
				t.Fatalf("complete replacement: %v", err)
			}
		}
	}
	if _, _, err := staleStart("stale-req-3", now.Add(time.Minute), 2); !errors.Is(err, ErrRecoveryBudgetExhausted) {
		t.Fatalf("budget error = %v, want ErrRecoveryBudgetExhausted", err)
	}
}

func TestRecoveryAttemptBudgetIsEnforcedUnderConcurrency(t *testing.T) {
	store, ctx := integrationStore(t)
	op, _, err := store.OpenOperation(ctx, OpenOperationParams{
		OperationType: "n8n.test", BusinessKey: "recovery-budget-concurrent", CorrelationID: "c1", Actor: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	plan, err := store.CreateRecoveryPlan(ctx, CreateRecoveryPlanParams{
		ID: uuid.New(), OperationID: op.ID, OperationVersion: op.Version,
		Safety: domain.RecoverySafetySafe, Action: domain.RecoveryActionRetryIdempotentStep,
		DecisionReason: "test", PolicyVersion: "policy/v1", ContentHash: "hash",
		CreatedAt: now, ExpiresAt: now.Add(15 * time.Minute),
		Audit: domain.AuditEvent{Action: "recovery.plan.created"},
	})
	if err != nil {
		t.Fatal(err)
	}
	const maxAttempts = 3
	const workers = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	createdIDs := map[uuid.UUID]struct{}{}
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for try := 0; try < 20; try++ {
				key := "budget-" + uuid.NewString()
				attempt, created, err := store.StartRecoveryAttempt(ctx, StartRecoveryAttemptParams{
					ID: uuid.New(), OperationID: op.ID, PlanID: &plan.ID, RequestKey: key,
					SourceOperationVersion: op.Version, PolicyVersion: "policy/v1",
					Safety: domain.RecoverySafetySafe, Action: domain.RecoveryActionRetryIdempotentStep,
					LeaseOwner: "w", LeaseExpiresAt: time.Now().UTC().Add(time.Minute), StartedAt: now,
					MaxAttempts: maxAttempts, Audit: domain.AuditEvent{Action: "recovery.attempt.started"},
				})
				switch {
				case err == nil && created:
					mu.Lock()
					createdIDs[attempt.ID] = struct{}{}
					mu.Unlock()
					if _, cErr := store.CompleteRecoveryAttempt(ctx, attempt.ID, "w", domain.RecoveryAttemptFailed, "test", domain.AuditEvent{Action: "recovery.attempt.failed"}); cErr != nil {
						t.Errorf("complete: %v", cErr)
					}
					return
				case errors.Is(err, ErrRecoveryBudgetExhausted):
					return
				case errors.Is(err, ErrRecoveryInProgress):
					time.Sleep(5 * time.Millisecond)
				default:
					t.Errorf("unexpected start error: %v", err)
					return
				}
			}
		}(i)
	}
	wg.Wait()
	if len(createdIDs) > maxAttempts {
		t.Fatalf("created %d attempts, budget is %d", len(createdIDs), maxAttempts)
	}
	count, err := store.CountRecoveryAttempts(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if count > maxAttempts {
		t.Fatalf("persisted %d attempts, budget is %d", count, maxAttempts)
	}
}

func TestReconciliationAttemptGuardsAndGuardedListing(t *testing.T) {
	store, ctx := integrationStore(t)
	now := time.Now().UTC()
	op, _, err := store.OpenOperation(ctx, OpenOperationParams{
		OperationType: "n8n.test", BusinessKey: "reconcile-op", CorrelationID: "c1", Actor: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	start := func(key string) (domain.ReconciliationAttempt, error) {
		return store.StartReconciliationAttempt(ctx, StartReconciliationAttemptParams{
			ID: uuid.New(), OperationID: op.ID, Strategy: "test/v1", MaxAttempts: 2,
			LeaseOwner: "reconciler-1", LeaseExpiresAt: time.Now().UTC().Add(time.Minute), StartedAt: now,
			Audit: domain.AuditEvent{Action: "reconciliation.attempt.started"},
		})
	}
	attempt, err := start("")
	if err != nil {
		t.Fatalf("start reconciliation: %v", err)
	}
	if attempt.Attempt != 1 || attempt.Status != domain.ReconciliationAttemptStarted {
		t.Fatalf("unexpected attempt: %+v", attempt)
	}
	if _, err := start(""); !errors.Is(err, ErrReconciliationInProgress) {
		t.Fatalf("concurrent start err = %v, want ErrReconciliationInProgress", err)
	}
	// Lease ownership is required to complete.
	if _, err := store.CompleteReconciliationAttempt(ctx, attempt.ID, "wrong", domain.ReconciliationInconclusive, []byte(`{}`), []byte(`{}`), "", domain.AuditEvent{Action: "reconciliation.attempt.completed"}); !errors.Is(err, ErrReconciliationLeaseLost) {
		t.Fatalf("wrong lease err = %v, want ErrReconciliationLeaseLost", err)
	}
	done, err := store.CompleteReconciliationAttempt(ctx, attempt.ID, "reconciler-1", domain.ReconciliationInconclusive, []byte(`{"a":1}`), []byte(`{"b":2}`), "unclear", domain.AuditEvent{Action: "reconciliation.attempt.completed"})
	if err != nil {
		t.Fatalf("complete reconciliation: %v", err)
	}
	if done.Outcome != domain.ReconciliationInconclusive || done.Status != domain.ReconciliationAttemptCompleted {
		t.Fatalf("unexpected completed attempt: %+v", done)
	}
	// Terminal rows are immutable and history cannot be deleted.
	if _, err := store.Pool().Exec(ctx, "UPDATE reconciliation_attempts SET outcome = 'verified' WHERE id = $1", attempt.ID); err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("terminal update error = %v, want immutable failure", err)
	}
	if _, err := store.Pool().Exec(ctx, "DELETE FROM reconciliation_attempts WHERE id = $1", attempt.ID); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("delete reconciliation error = %v, want append-only failure", err)
	}
	// Attempt 2 succeeds; attempt 3 exceeds the transactional limit.
	if _, err := start(""); err != nil {
		t.Fatalf("second attempt: %v", err)
	}
	attempts, err := store.ListReconciliationAttempts(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range attempts {
		if a.Status == domain.ReconciliationAttemptStarted {
			if _, err := store.CompleteReconciliationAttempt(ctx, a.ID, "reconciler-1", domain.ReconciliationInconclusive, []byte(`{}`), []byte(`{}`), "", domain.AuditEvent{Action: "reconciliation.attempt.completed"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := start(""); !errors.Is(err, ErrReconciliationLimit) {
		t.Fatalf("limit err = %v, want ErrReconciliationLimit", err)
	}

	// Guarded listing: only stale incomplete operations, excluding active or
	// exhausted attempts, verified/fresh operations.
	unknownOp, _, err := store.OpenOperation(ctx, OpenOperationParams{OperationType: "n8n.test", BusinessKey: "list-unknown", CorrelationID: "c2", Actor: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool().Exec(ctx, "UPDATE business_operations SET state = 'unknown', updated_at = now() - interval '2 hours' WHERE id = $1", unknownOp.ID); err != nil {
		t.Fatal(err)
	}
	verifiedOp, _, err := store.OpenOperation(ctx, OpenOperationParams{OperationType: "n8n.test", BusinessKey: "list-verified", CorrelationID: "c3", Actor: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool().Exec(ctx, "UPDATE business_operations SET state = 'verified', updated_at = now() - interval '2 hours' WHERE id = $1", verifiedOp.ID); err != nil {
		t.Fatal(err)
	}
	processingFresh, _, err := store.OpenOperation(ctx, OpenOperationParams{OperationType: "n8n.test", BusinessKey: "list-fresh", CorrelationID: "c4", Actor: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool().Exec(ctx, "UPDATE business_operations SET state = 'processing', updated_at = now() WHERE id = $1", processingFresh.ID); err != nil {
		t.Fatal(err)
	}
	processingStale, _, err := store.OpenOperation(ctx, OpenOperationParams{OperationType: "n8n.test", BusinessKey: "list-stale", CorrelationID: "c5", Actor: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool().Exec(ctx, "UPDATE business_operations SET state = 'processing', updated_at = now() - interval '1 hour' WHERE id = $1", processingStale.ID); err != nil {
		t.Fatal(err)
	}
	staleBefore := now.Add(-5 * time.Minute)
	ops, err := store.ListOperationsForReconciliation(ctx, staleBefore, 3, 50)
	if err != nil {
		t.Fatal(err)
	}
	found := map[uuid.UUID]bool{}
	for _, o := range ops {
		found[o.ID] = true
	}
	if !found[unknownOp.ID] {
		t.Fatalf("unknown operation missing from reconciliation candidates")
	}
	if !found[processingStale.ID] {
		t.Fatalf("stale processing operation missing from reconciliation candidates")
	}
	if found[processingFresh.ID] || found[verifiedOp.ID] || found[op.ID] {
		t.Fatalf("ineligible operation returned by candidate query")
	}
	// Exhausted attempt limit excludes the operation.
	exhaust, err := store.StartReconciliationAttempt(ctx, StartReconciliationAttemptParams{
		ID: uuid.New(), OperationID: unknownOp.ID, Strategy: "test/v1", MaxAttempts: 3,
		LeaseOwner: "r", LeaseExpiresAt: time.Now().UTC().Add(time.Minute), StartedAt: now,
		Audit: domain.AuditEvent{Action: "reconciliation.attempt.started"},
	})
	if err != nil {
		t.Fatalf("start attempt for exhausted op: %v", err)
	}
	if _, err := store.CompleteReconciliationAttempt(ctx, exhaust.ID, "r", domain.ReconciliationInconclusive, []byte(`{}`), []byte(`{}`), "", domain.AuditEvent{Action: "reconciliation.attempt.completed"}); err != nil {
		t.Fatalf("complete attempt for exhausted op: %v", err)
	}
	ops, err = store.ListOperationsForReconciliation(ctx, staleBefore, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range ops {
		if o.ID == unknownOp.ID {
			t.Fatalf("operation with exhausted attempts must be excluded")
		}
	}
	// Active attempt excludes the operation until its lease expires.
	if _, err := store.StartReconciliationAttempt(ctx, StartReconciliationAttemptParams{
		ID: uuid.New(), OperationID: processingStale.ID, Strategy: "test/v1", MaxAttempts: 3,
		LeaseOwner: "r", LeaseExpiresAt: time.Now().UTC().Add(time.Minute), StartedAt: now,
		Audit: domain.AuditEvent{Action: "reconciliation.attempt.started"},
	}); err != nil {
		t.Fatal(err)
	}
	ops, err = store.ListOperationsForReconciliation(ctx, staleBefore, 3, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range ops {
		if o.ID == processingStale.ID {
			t.Fatalf("operation with active reconciliation attempt must be excluded")
		}
	}
	// Limit is honored.
	one, err := store.ListOperationsForReconciliation(ctx, staleBefore, 3, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(one) > 1 {
		t.Fatalf("limit not honored: got %d", len(one))
	}
}
