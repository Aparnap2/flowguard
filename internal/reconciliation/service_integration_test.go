//go:build integration

package reconciliation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/config"
	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/operation"
	"github.com/Aparnap2/flowguard/internal/recovery"
	"github.com/Aparnap2/flowguard/internal/storage"
)

func integrationReconciliationStore(t *testing.T) (*storage.Store, context.Context) {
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

func integrationUnknownOp(t *testing.T, store *storage.Store, ctx context.Context, key string) domain.BusinessOperation {
	t.Helper()
	op, _, err := store.OpenOperation(ctx, storage.OpenOperationParams{
		OperationType: "n8n.test", BusinessKey: key, CorrelationID: "corr-" + key, Actor: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		from, to domain.OperationState
	}{
		{domain.OperationStateReceived, domain.OperationStateValidating},
		{domain.OperationStateValidating, domain.OperationStateProcessing},
		{domain.OperationStateProcessing, domain.OperationStateUnknown},
	} {
		op, err = store.TransitionOperation(ctx, storage.TransitionOperationParams{
			ID: op.ID, ExpectedState: step.from, ExpectedVersion: op.Version,
			ToState: step.to, Reason: "test", Actor: "test",
		})
		if err != nil {
			t.Fatalf("transition %s->%s: %v", step.from, step.to, err)
		}
	}
	return op
}

func integrationReconcileCheckpoint(t *testing.T, store *storage.Store, ctx context.Context, opID uuid.UUID, name string, status domain.CheckpointStatus, safety domain.ReplaySafety, evidence string) {
	t.Helper()
	if _, err := store.UpsertCheckpoint(ctx, storage.UpsertCheckpointParams{
		OperationID: opID, Name: name, Status: status, ReplaySafety: safety,
		Evidence: json.RawMessage(evidence),
	}); err != nil {
		t.Fatal(err)
	}
}

func integrationReconciliationService(t *testing.T, store *storage.Store, reg *Registry, cfg Config, opts ...Option) *Service {
	t.Helper()
	opSvc, err := operation.NewService(store, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	base := []Option{
		WithClock(func() time.Time { return time.Now().UTC() }),
		WithTransitioner(opSvc),
	}
	svc, err := NewService(store, reg, cfg, slog.New(slog.DiscardHandler), append(base, opts...)...)
	if err != nil {
		t.Fatalf("new reconciliation service: %v", err)
	}
	return svc
}

func integrationConfig() Config {
	cfg := DefaultConfig()
	cfg.Backoff = 0
	cfg.StaleAfter = 0
	return cfg
}

type blockingIntegrationStrategy struct {
	calls   int64
	started chan struct{}
	release chan struct{}
}

func (s *blockingIntegrationStrategy) Name() string         { return "blocking/v1" }
func (s *blockingIntegrationStrategy) Supports(string) bool { return true }
func (s *blockingIntegrationStrategy) Inspect(_ context.Context, _ InspectRequest) (InspectResult, error) {
	atomic.AddInt64(&s.calls, 1)
	if s.started != nil {
		select {
		case s.started <- struct{}{}:
		default:
		}
	}
	if s.release != nil {
		<-s.release
	}
	return InspectResult{Outcome: domain.ReconciliationInconclusive, Detail: "blocking"}, nil
}

func TestReconciliationServiceIntegrationVerifiedTransition(t *testing.T) {
	store, ctx := integrationReconciliationStore(t)
	op := integrationUnknownOp(t, store, ctx, "reconcile-verified")
	integrationReconcileCheckpoint(t, store, ctx, op.ID, "step-1", domain.CheckpointCompleted, domain.ReplaySafetySafe, `{"event_type":"execution.succeeded","source":"n8n"}`)

	reg := NewRegistry()
	if err := reg.Register(NewEvidenceStrategy()); err != nil {
		t.Fatal(err)
	}
	svc := integrationReconciliationService(t, store, reg, integrationConfig())
	attempt, err := svc.Reconcile(ctx, op.ID, recovery.Actor{Name: "operator", RequestID: "req-1"})
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if attempt.Outcome != domain.ReconciliationVerified || attempt.Status != domain.ReconciliationAttemptCompleted {
		t.Fatalf("unexpected attempt: %+v", attempt)
	}
	if attempt.Strategy != "checkpoint-evidence/v1" || attempt.Attempt != 1 {
		t.Fatalf("unexpected attempt metadata: %+v", attempt)
	}
	storedOp, err := store.GetOperation(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if storedOp.State != domain.OperationStateVerified {
		t.Fatalf("operation state = %s, want verified", storedOp.State)
	}
	// Reconciliation created a durable history row and audit event.
	attempts, err := store.ListReconciliationAttempts(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 1 || attempts[0].ID != attempt.ID {
		t.Fatalf("unexpected persisted attempts: %+v", attempts)
	}
	var audits int
	if err := store.Pool().QueryRow(ctx,
		"SELECT count(*) FROM audit_events WHERE action = 'reconciliation.attempt.completed' AND target_id = $1",
		attempt.ID.String()).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 1 {
		t.Fatalf("completed attempt audit rows = %d, want 1", audits)
	}
	// A verified operation is no longer eligible for reconciliation.
	if _, err := svc.Reconcile(ctx, op.ID, recovery.Actor{Name: "operator"}); !errors.Is(err, ErrNotReconcilable) {
		t.Fatalf("reconcile verified error = %v, want ErrNotReconcilable", err)
	}
	// Inconclusive evidence must never verify and must preserve the unknown state.
	op2 := integrationUnknownOp(t, store, ctx, "reconcile-inconclusive")
	integrationReconcileCheckpoint(t, store, ctx, op2.ID, "step-1", domain.CheckpointUnknown, domain.ReplaySafetySafe, `{"event_type":"execution.failed","ambiguous":true}`)
	attempt2, err := svc.Reconcile(ctx, op2.ID, recovery.Actor{Name: "operator"})
	if err != nil {
		t.Fatal(err)
	}
	if attempt2.Outcome != domain.ReconciliationInconclusive {
		t.Fatalf("outcome = %s, want inconclusive", attempt2.Outcome)
	}
	storedOp2, err := store.GetOperation(ctx, op2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if storedOp2.State != domain.OperationStateUnknown {
		t.Fatalf("inconclusive changed operation state to %s", storedOp2.State)
	}
}

func TestReconciliationServiceIntegrationDedupeConcurrencyAndLeaseRecovery(t *testing.T) {
	store, ctx := integrationReconciliationStore(t)
	op := integrationUnknownOp(t, store, ctx, "reconcile-concurrent")
	strategy := &blockingIntegrationStrategy{started: make(chan struct{}, 1), release: make(chan struct{})}
	reg := NewRegistry()
	if err := reg.Register(strategy); err != nil {
		t.Fatal(err)
	}
	svc := integrationReconciliationService(t, store, reg, integrationConfig())

	var wg sync.WaitGroup
	var firstAttempt domain.ReconciliationAttempt
	var firstErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		firstAttempt, firstErr = svc.Reconcile(ctx, op.ID, recovery.Actor{Name: "first"})
	}()
	<-strategy.started
	if _, err := svc.Reconcile(ctx, op.ID, recovery.Actor{Name: "second"}); !errors.Is(err, storage.ErrReconciliationInProgress) {
		t.Fatalf("concurrent reconcile error = %v, want ErrReconciliationInProgress", err)
	}
	close(strategy.release)
	wg.Wait()
	if firstErr != nil {
		t.Fatalf("first reconcile: %v", firstErr)
	}
	if firstAttempt.Outcome != domain.ReconciliationInconclusive {
		t.Fatalf("first outcome = %s", firstAttempt.Outcome)
	}
	if calls := atomic.LoadInt64(&strategy.calls); calls != 1 {
		t.Fatalf("strategy calls = %d, want 1", calls)
	}
	attempts, err := store.ListReconciliationAttempts(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 1 {
		t.Fatalf("attempts after concurrent dedupe = %d, want 1", len(attempts))
	}

	// Stale lease from a crashed reconciler is abandoned before replacement.
	op2 := integrationUnknownOp(t, store, ctx, "reconcile-stale-lease")
	stale, err := store.StartReconciliationAttempt(ctx, storage.StartReconciliationAttemptParams{
		ID: uuid.New(), OperationID: op2.ID, Strategy: "blocking/v1", MaxAttempts: 3,
		LeaseOwner: "crashed", LeaseExpiresAt: time.Now().UTC().Add(-time.Second),
		StartedAt: time.Now().UTC().Add(-2 * time.Minute),
		Audit:     domain.AuditEvent{Action: "reconciliation.attempt.started"},
	})
	if err != nil {
		t.Fatalf("stale attempt setup: %v", err)
	}
	quickReg := NewRegistry()
	if err := quickReg.Register(strategyStub{name: "blocking/v1", supports: func(string) bool { return true }, inspect: func(InspectRequest) (InspectResult, error) {
		return InspectResult{Outcome: domain.ReconciliationInconclusive, Detail: "rechecked"}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	svc2 := integrationReconciliationService(t, store, quickReg, integrationConfig())
	replacement, err := svc2.Reconcile(ctx, op2.ID, recovery.Actor{Name: "replacement"})
	if err != nil {
		t.Fatalf("replacement reconcile: %v", err)
	}
	if replacement.ID == stale.ID {
		t.Fatal("replacement must create a new attempt row")
	}
	history, err := store.ListReconciliationAttempts(ctx, op2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 {
		t.Fatalf("attempt history = %d, want 2", len(history))
	}
	var sawStaleFailed bool
	for _, a := range history {
		if a.ID == stale.ID {
			if a.Status != domain.ReconciliationAttemptFailed || a.Detail != "lease_expired" {
				t.Fatalf("stale attempt = %+v, want failed lease_expired", a)
			}
			sawStaleFailed = true
		}
	}
	if !sawStaleFailed {
		t.Fatal("stale attempt missing from history")
	}
	// Exceeding the attempt limit is rejected and persisted history is unchanged.
	cfgOne := integrationConfig()
	cfgOne.MaxAttempts = 1
	svcOne := integrationReconciliationService(t, store, quickReg, cfgOne)
	op3 := integrationUnknownOp(t, store, ctx, "reconcile-limit")
	if _, err := svcOne.Reconcile(ctx, op3.ID, recovery.Actor{Name: "first"}); err != nil {
		t.Fatalf("first allowed attempt: %v", err)
	}
	if _, err := svcOne.Reconcile(ctx, op3.ID, recovery.Actor{Name: "second"}); !errors.Is(err, ErrMaxAttemptsExceeded) {
		t.Fatalf("limit error = %v, want ErrMaxAttemptsExceeded", err)
	}
	limited, err := store.ListReconciliationAttempts(ctx, op3.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(limited) != 1 {
		t.Fatalf("attempts after limit = %d, want 1", len(limited))
	}
}

func TestReconciliationServiceIntegrationScanAndBoundedEvidence(t *testing.T) {
	store, ctx := integrationReconciliationStore(t)
	reg := NewRegistry()
	if err := reg.Register(NewEvidenceStrategy()); err != nil {
		t.Fatal(err)
	}
	verifiedOp := integrationUnknownOp(t, store, ctx, "scan-verified")
	integrationReconcileCheckpoint(t, store, ctx, verifiedOp.ID, "step-1", domain.CheckpointCompleted, domain.ReplaySafetySafe, `{"event_type":"execution.succeeded"}`)
	inconclusiveOp := integrationUnknownOp(t, store, ctx, "scan-inconclusive")
	integrationReconcileCheckpoint(t, store, ctx, inconclusiveOp.ID, "step-1", domain.CheckpointUnknown, domain.ReplaySafetySafe, `{"event_type":"execution.failed","ambiguous":true}`)
	unavailableOp := integrationUnknownOp(t, store, ctx, "scan-unavailable")

	cfg := integrationConfig()
	cfg.Backoff = time.Minute
	svc := integrationReconciliationService(t, store, reg, cfg)
	res, err := svc.Scan(ctx, 10)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if res.Scanned != 3 || res.Verified != 1 || res.Inconclusive != 1 || res.Unavailable != 1 || res.Failed != 0 {
		t.Fatalf("unexpected first scan result: %+v", res)
	}
	storedVerified, err := store.GetOperation(ctx, verifiedOp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if storedVerified.State != domain.OperationStateVerified {
		t.Fatalf("scanned verified op state = %s", storedVerified.State)
	}
	for _, id := range []uuid.UUID{inconclusiveOp.ID, unavailableOp.ID} {
		stored, err := store.GetOperation(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if stored.State != domain.OperationStateUnknown {
			t.Fatalf("unresolved op %s changed state to %s", id, stored.State)
		}
	}
	// Immediate rescan must skip operations still in backoff and must not create
	// duplicate attempts.
	res2, err := svc.Scan(ctx, 10)
	if err != nil {
		t.Fatalf("second scan: %v", err)
	}
	if res2.Scanned != 2 || res2.Skipped != 2 || res2.Verified != 0 {
		t.Fatalf("unexpected second scan result: %+v", res2)
	}
	count1, err := store.CountReconciliationAttempts(ctx, inconclusiveOp.ID, "checkpoint-evidence/v1")
	if err != nil {
		t.Fatal(err)
	}
	if count1 != 1 {
		t.Fatalf("backoff scan created duplicate attempts: %d", count1)
	}

	// Exhausted operations are excluded from future candidate queries so they
	// cannot starve newer operations.
	cfgOne := integrationConfig()
	cfgOne.MaxAttempts = 1
	cfgOne.Backoff = 0
	svcOne := integrationReconciliationService(t, store, reg, cfgOne)
	exhaustedOp := integrationUnknownOp(t, store, ctx, "scan-exhausted")
	res3, err := svcOne.Scan(ctx, 10)
	if err != nil {
		t.Fatalf("exhausted scan: %v", err)
	}
	if res3.Scanned != 1 || res3.Unavailable != 1 {
		t.Fatalf("unexpected exhausted scan result: %+v", res3)
	}
	res4, err := svcOne.Scan(ctx, 10)
	if err != nil {
		t.Fatalf("post-exhaustion scan: %v", err)
	}
	if res4.Scanned != 0 {
		t.Fatalf("exhausted operations were rescanned: %+v", res4)
	}
	storedExhausted, err := store.GetOperation(ctx, exhaustedOp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if storedExhausted.State != domain.OperationStateUnknown {
		t.Fatalf("unavailable scan changed state to %s", storedExhausted.State)
	}

	// Oversized evidence is clamped to valid bounded JSON when persisted.
	huge, _ := json.Marshal(map[string]string{"blob": strings.Repeat("x", MaxEvidenceBytes+100)})
	hugeReg := NewRegistry()
	if err := hugeReg.Register(strategyStub{name: "huge/v1", supports: func(string) bool { return true }, inspect: func(InspectRequest) (InspectResult, error) {
		return InspectResult{Outcome: domain.ReconciliationInconclusive, Expected: huge, Observed: json.RawMessage(`not-json`), Detail: "huge evidence"}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	hugeOp := integrationUnknownOp(t, store, ctx, "scan-huge")
	svcHuge := integrationReconciliationService(t, store, hugeReg, integrationConfig())
	attempt, err := svcHuge.Reconcile(ctx, hugeOp.ID, recovery.Actor{Name: "operator"})
	if err != nil {
		t.Fatalf("huge evidence reconcile: %v", err)
	}
	if len(attempt.Expected) > MaxEvidenceBytes || !strings.Contains(string(attempt.Expected), "truncated") {
		t.Fatalf("expected evidence not clamped: %s", string(attempt.Expected))
	}
	if !json.Valid(attempt.Observed) || string(attempt.Observed) != "{}" {
		t.Fatalf("observed invalid JSON was not normalized: %s", string(attempt.Observed))
	}
}
