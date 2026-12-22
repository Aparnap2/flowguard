//go:build integration

package web

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/Aparnap2/flowguard/internal/auth"
	"github.com/Aparnap2/flowguard/internal/config"
	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/observability"
	"github.com/Aparnap2/flowguard/internal/operation"
	"github.com/Aparnap2/flowguard/internal/reconciliation"
	"github.com/Aparnap2/flowguard/internal/recovery"
	"github.com/Aparnap2/flowguard/internal/storage"
)

type recoveryIntegrationEnv struct {
	ts       *httptest.Server
	store    *storage.Store
	authSvc  *auth.Service
	ctx      context.Context
	ownerID  uuid.UUID
	userIDs  map[domain.Role]uuid.UUID
	recovery *recovery.Service
}

func newRecoveryIntegrationEnv(t *testing.T, recoveryOpts ...recovery.Option) *recoveryIntegrationEnv {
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
	if _, err := store.Pool().Exec(ctx, "TRUNCATE audit_events, sessions, users, business_operations RESTART IDENTITY CASCADE"); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	cfg := testConfig()
	cfg.DB.URL = url
	authSvc := auth.NewService(store, []byte("01234567890123456789012345678901"), auth.SessionConfig{
		SessionTTL: time.Hour, SessionIdleTimeout: 30 * time.Minute,
		LoginRateLimit: 100, LoginRateWindow: time.Minute,
	})
	if _, err := authSvc.EnsureBootstrap(ctx, "owner@example.com", "correct-horse-battery"); err != nil {
		t.Fatalf("bootstrap owner: %v", err)
	}
	owner, err := store.FindUserByEmail(ctx, "owner@example.com")
	if err != nil {
		t.Fatalf("load bootstrap owner: %v", err)
	}
	userIDs := map[domain.Role]uuid.UUID{domain.RoleOwner: owner.ID}
	hash, err := bcrypt.GenerateFromPassword([]byte("correct-horse-battery"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	for _, role := range []domain.Role{domain.RoleAdmin, domain.RoleMember, domain.RoleViewer} {
		u, err := store.CreateUser(ctx, storage.CreateUserParams{
			Email: string(role) + "@example.com", PasswordHash: string(hash),
			DisplayName: strings.ToUpper(string(role[:1])) + string(role[1:]), Role: role,
			Audit: domain.AuditEvent{ActorUserID: &owner.ID, Action: "test.user.created", TargetType: "user"},
		})
		if err != nil {
			t.Fatalf("create %s: %v", role, err)
		}
		userIDs[role] = u.ID
	}

	logger := slog.New(slog.DiscardHandler)
	opSvc, err := operation.NewService(store, logger)
	if err != nil {
		t.Fatalf("operation service: %v", err)
	}
	reconcileReg := reconciliation.NewRegistry()
	if err := reconcileReg.Register(reconciliation.NewEvidenceStrategy()); err != nil {
		t.Fatalf("reconcile strategy: %v", err)
	}
	reconcileCfg := reconciliation.DefaultConfig()
	reconcileCfg.Backoff = 0
	reconcileCfg.StaleAfter = 0
	reconcileSvc, err := reconciliation.NewService(store, reconcileReg, reconcileCfg, logger,
		reconciliation.WithTransitioner(opSvc),
	)
	if err != nil {
		t.Fatalf("reconciliation service: %v", err)
	}
	baseOpts := []recovery.Option{
		recovery.WithContractResolver(recovery.NewStoreContractResolver(store)),
		recovery.WithRegistry(recovery.NewRegistry()),
		recovery.WithReconciler(reconcileSvc),
	}
	baseOpts = append(baseOpts, recoveryOpts...)
	recSvc, err := recovery.NewService(store, recovery.DefaultPolicy(), logger, baseOpts...)
	if err != nil {
		t.Fatalf("recovery service: %v", err)
	}

	srv, err := NewServer(Deps{
		Config:         cfg,
		Logger:         observability.NewLogger(io.Discard, "error", "json"),
		Auth:           authSvc,
		Store:          store,
		Metrics:        observability.NewRegistry("it", "test"),
		Operations:     opSvc,
		Recovery:       recSvc,
		Reconciliation: reconcileSvc,
		RecoveryQueue:  store,
		Version:        "it",
		Commit:         "test",
	})
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &recoveryIntegrationEnv{
		ts: ts, store: store, authSvc: authSvc, ctx: ctx,
		ownerID: owner.ID, userIDs: userIDs, recovery: recSvc,
	}
}

func recoveryIntegrationToken(t *testing.T, b *browser) string {
	t.Helper()
	return b.csrfFrom("/recovery")
}

func recoveryIntegrationProcessingOp(t *testing.T, store *storage.Store, ctx context.Context, key string) domain.BusinessOperation {
	t.Helper()
	op, _, err := store.OpenOperation(ctx, storage.OpenOperationParams{
		OperationType: "n8n.test", BusinessKey: key, CorrelationID: "corr-" + key, Actor: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, next := range []domain.OperationState{domain.OperationStateValidating, domain.OperationStateProcessing} {
		op, err = store.TransitionOperation(ctx, storage.TransitionOperationParams{
			ID: op.ID, ExpectedState: op.State, ExpectedVersion: op.Version,
			ToState: next, Reason: "test", Actor: "test",
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return op
}

func recoveryIntegrationUnknownOp(t *testing.T, store *storage.Store, ctx context.Context, key string) domain.BusinessOperation {
	t.Helper()
	op := recoveryIntegrationProcessingOp(t, store, ctx, key)
	next, err := store.TransitionOperation(ctx, storage.TransitionOperationParams{
		ID: op.ID, ExpectedState: op.State, ExpectedVersion: op.Version,
		ToState: domain.OperationStateUnknown, Reason: "ambiguous outcome", Actor: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func recoveryIntegrationCheckpoint(t *testing.T, store *storage.Store, ctx context.Context, opID uuid.UUID, name string, status domain.CheckpointStatus, safety domain.ReplaySafety, evidence string) {
	t.Helper()
	if _, err := store.UpsertCheckpoint(ctx, storage.UpsertCheckpointParams{
		OperationID: opID, Name: name, Status: status, ReplaySafety: safety,
		Evidence: json.RawMessage(evidence),
	}); err != nil {
		t.Fatal(err)
	}
}

func recoveryAuditActions(audits []domain.AuditEvent) []string {
	out := make([]string, 0, len(audits))
	for _, a := range audits {
		out = append(out, a.Action)
	}
	return out
}

func findRecoveryAudit(audits []domain.AuditEvent, action string) (domain.AuditEvent, bool) {
	for _, a := range audits {
		if a.Action == action {
			return a, true
		}
	}
	return domain.AuditEvent{}, false
}

type recoveryIntegrationExecutor struct{}

func (*recoveryIntegrationExecutor) Action() domain.RecoveryAction {
	return domain.RecoveryActionRetryIdempotentStep
}

func (*recoveryIntegrationExecutor) Execute(_ context.Context, _ recovery.ExecuteRequest) (recovery.ExecuteResult, error) {
	return recovery.ExecuteResult{Detail: "test replay executed", EvidenceRefs: []string{"executor:ok"}}, nil
}

type recoveryIntegrationVerifier struct{}

func (*recoveryIntegrationVerifier) Verify(context.Context, domain.BusinessOperation, domain.RecoveryPlan) (bool, string, error) {
	return true, "verified by integration test", nil
}

func TestIntegrationRecoveryCenterPlanApproveReconcileAndFailClosedExecute(t *testing.T) {
	env := newRecoveryIntegrationEnv(t)
	op := recoveryIntegrationProcessingOp(t, env.store, env.ctx, "order-plan")
	recoveryIntegrationCheckpoint(t, env.store, env.ctx, op.ID, "step-1", domain.CheckpointFailed, domain.ReplaySafetySafe, `{"event_type":"execution.failed"}`)

	owner := newBrowser(t, env.ts)
	owner.login("owner@example.com", "correct-horse-battery")

	// Queue and detail show the operation and its classification.
	resp, body := owner.get("/recovery", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "order-plan") || !strings.Contains(body, "Recovery Center") {
		t.Fatalf("queue = %d body=%s", resp.StatusCode, body)
	}
	detailPath := "/recovery/" + op.ID.String()
	resp, body = owner.get(detailPath, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("detail = %d", resp.StatusCode)
	}
	for _, want := range []string{"Current classification", "retry_idempotent_step", "step-1", "State transitions", "No recovery plans"} {
		if !strings.Contains(body, want) {
			t.Errorf("detail missing %q", want)
		}
	}

	// Dry-run persists nothing.
	token := recoveryIntegrationToken(t, owner)
	resp, body = owner.post(detailPath+"/dry-run", url.Values{"csrf_token": {token}}, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Dry-run preview") {
		t.Fatalf("dry-run = %d body=%s", resp.StatusCode, body)
	}
	if plans, err := env.store.ListRecoveryPlans(env.ctx, op.ID); err != nil || len(plans) != 0 {
		t.Fatalf("dry-run persisted plans: %v %v", plans, err)
	}

	// Create plan via web.
	token = recoveryIntegrationToken(t, owner)
	resp, _ = owner.post(detailPath+"/plans", url.Values{"csrf_token": {token}}, map[string]string{"X-Request-Id": "req-plan-ui-1"})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != detailPath+"?flash=recovery-plan-created" {
		t.Fatalf("create plan = %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	plans, err := env.store.ListRecoveryPlans(env.ctx, op.ID)
	if err != nil || len(plans) != 1 {
		t.Fatalf("plans after create = %v err=%v", plans, err)
	}
	plan := plans[0]
	if plan.Status != domain.RecoveryPlanProposed || plan.Version != 1 || plan.Action != domain.RecoveryActionRetryIdempotentStep || plan.Safety != domain.RecoverySafetySafe {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	audits, err := env.store.RecentAudit(env.ctx, 50)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	created, ok := findRecoveryAudit(audits, "recovery.plan.created")
	if !ok {
		t.Fatalf("missing plan created audit: %v", recoveryAuditActions(audits))
	}
	if created.ActorUserID == nil || *created.ActorUserID != env.ownerID || created.IP == "" || created.RequestID != "req-plan-ui-1" || created.TargetID != plan.ID.String() {
		t.Fatalf("plan audit attribution = %+v", created)
	}

	// One active plan rule: second create is a safe 409 with no new plan.
	token = recoveryIntegrationToken(t, owner)
	resp, body = owner.post(detailPath+"/plans", url.Values{"csrf_token": {token}}, nil)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "An active recovery plan already exists") {
		t.Fatalf("duplicate plan = %d body=%s", resp.StatusCode, body)
	}
	if plans, _ := env.store.ListRecoveryPlans(env.ctx, op.ID); len(plans) != 1 {
		t.Fatalf("duplicate plan persisted: %d", len(plans))
	}

	// Stale approval version does not mutate the plan.
	approvePath := detailPath + "/plans/" + plan.ID.String() + "/approve"
	token = recoveryIntegrationToken(t, owner)
	resp, body = owner.post(approvePath, url.Values{"csrf_token": {token}, "expected_version": {"99"}}, nil)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "stale") {
		t.Fatalf("stale approve = %d body=%s", resp.StatusCode, body)
	}
	unchanged, err := env.store.GetRecoveryPlan(env.ctx, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.Status != domain.RecoveryPlanProposed || unchanged.Version != 1 || unchanged.ApprovedAt != nil {
		t.Fatalf("stale approve mutated plan: %+v", unchanged)
	}

	// Valid approval records attribution and version bump.
	token = recoveryIntegrationToken(t, owner)
	resp, _ = owner.post(approvePath, url.Values{"csrf_token": {token}, "expected_version": {"1"}}, map[string]string{"X-Request-Id": "req-approve-ui-1"})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != detailPath+"?flash=recovery-plan-approved" {
		t.Fatalf("approve = %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	approved, err := env.store.GetRecoveryPlan(env.ctx, plan.ID)
	if err != nil || approved.Status != domain.RecoveryPlanApproved || approved.Version != 2 || approved.ApprovedBy != "owner@example.com" {
		t.Fatalf("approved plan = %+v err=%v", approved, err)
	}
	audits, _ = env.store.RecentAudit(env.ctx, 50)
	approvedAudit, ok := findRecoveryAudit(audits, "recovery.plan.approved")
	if !ok || approvedAudit.ActorUserID == nil || *approvedAudit.ActorUserID != env.ownerID || approvedAudit.IP == "" || approvedAudit.RequestID != "req-approve-ui-1" {
		t.Fatalf("approve audit = %+v ok=%v", approvedAudit, ok)
	}

	// Read-only reconciliation records history and does not verify an operation
	// whose failed checkpoint makes the result inconclusive.
	token = recoveryIntegrationToken(t, owner)
	resp, _ = owner.post(detailPath+"/reconcile", url.Values{"csrf_token": {token}}, map[string]string{"X-Request-Id": "req-reconcile-ui-1"})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != detailPath+"?flash=reconcile-inconclusive" {
		t.Fatalf("reconcile = %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	recs, err := env.store.ListReconciliationAttempts(env.ctx, op.ID)
	if err != nil || len(recs) != 1 || recs[0].Outcome != domain.ReconciliationInconclusive || recs[0].Status != domain.ReconciliationAttemptCompleted {
		t.Fatalf("reconciliations = %+v err=%v", recs, err)
	}
	currentOp, err := env.store.GetOperation(env.ctx, op.ID)
	if err != nil || currentOp.State != domain.OperationStateProcessing {
		t.Fatalf("operation state after inconclusive reconcile = %+v err=%v", currentOp, err)
	}
	audits, _ = env.store.RecentAudit(env.ctx, 50)
	reconcileAudit, ok := findRecoveryAudit(audits, "reconciliation.attempt.completed")
	if !ok || reconcileAudit.ActorUserID == nil || *reconcileAudit.ActorUserID != env.ownerID || reconcileAudit.IP == "" || reconcileAudit.RequestID != "req-reconcile-ui-1" {
		t.Fatalf("reconcile audit = %+v ok=%v", reconcileAudit, ok)
	}
	reconcileStart, ok := findRecoveryAudit(audits, "reconciliation.attempt.started")
	if !ok || reconcileStart.ActorUserID == nil || *reconcileStart.ActorUserID != env.ownerID {
		t.Fatalf("reconcile start audit = %+v ok=%v", reconcileStart, ok)
	}

	// Replay execution fails closed when no executor is registered: safe 422,
	// no success text, no attempt row, plan stays approved, no success audit.
	token = recoveryIntegrationToken(t, owner)
	executePath := detailPath + "/plans/" + plan.ID.String() + "/execute"
	resp, body = owner.post(executePath, url.Values{"csrf_token": {token}, "request_key": {"idem-ui-fail"}}, map[string]string{"X-Request-Id": "req-exec-fail-ui-1"})
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("unregistered replay = %d body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, "not registered") || !strings.Contains(body, "remains disabled") {
		t.Fatalf("fail-closed message missing: %s", body)
	}
	if strings.Contains(body, "Recovery action succeeded") {
		t.Fatal("unregistered replay reported as success")
	}
	if attempts, err := env.store.ListRecoveryAttempts(env.ctx, op.ID); err != nil || len(attempts) != 0 {
		t.Fatalf("unregistered replay persisted attempts: %+v err=%v", attempts, err)
	}
	afterFail, _ := env.store.GetRecoveryPlan(env.ctx, plan.ID)
	if afterFail.Status != domain.RecoveryPlanApproved || afterFail.Version != 2 {
		t.Fatalf("plan mutated after fail-closed execute: %+v", afterFail)
	}
	audits, _ = env.store.RecentAudit(env.ctx, 50)
	if _, ok := findRecoveryAudit(audits, "recovery.attempt.succeeded"); ok {
		t.Fatal("success audit recorded for fail-closed replay")
	}
	if _, ok := findRecoveryAudit(audits, "recovery.attempt.started"); ok {
		t.Fatal("attempt started for unregistered replay")
	}

	// Detail page reflects durable history after the actions.
	resp, body = owner.get(detailPath, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "approved") || !strings.Contains(body, "checkpoint-evidence/v1") || !strings.Contains(body, "inconclusive") {
		t.Fatalf("detail history missing: %d body=%s", resp.StatusCode, body)
	}
}

func TestIntegrationRecoveryCenterGuardedExecutionSuccess(t *testing.T) {
	reg := recovery.NewRegistry()
	if err := reg.Register(&recoveryIntegrationExecutor{}); err != nil {
		t.Fatalf("register executor: %v", err)
	}
	env := newRecoveryIntegrationEnv(t,
		recovery.WithRegistry(reg),
		recovery.WithPostconditionVerifier(&recoveryIntegrationVerifier{}),
	)
	op := recoveryIntegrationProcessingOp(t, env.store, env.ctx, "order-exec")
	recoveryIntegrationCheckpoint(t, env.store, env.ctx, op.ID, "step-1", domain.CheckpointFailed, domain.ReplaySafetySafe, `{"event_type":"execution.failed"}`)

	owner := newBrowser(t, env.ts)
	owner.login("owner@example.com", "correct-horse-battery")
	detailPath := "/recovery/" + op.ID.String()

	token := recoveryIntegrationToken(t, owner)
	if resp, _ := owner.post(detailPath+"/plans", url.Values{"csrf_token": {token}}, nil); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("plan create = %d", resp.StatusCode)
	}
	plans, err := env.store.ListRecoveryPlans(env.ctx, op.ID)
	if err != nil || len(plans) != 1 {
		t.Fatalf("plans = %v err=%v", plans, err)
	}
	plan := plans[0]
	token = recoveryIntegrationToken(t, owner)
	approvePath := detailPath + "/plans/" + plan.ID.String() + "/approve"
	if resp, body := owner.post(approvePath, url.Values{"csrf_token": {token}, "expected_version": {"1"}}, nil); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("approve = %d body=%s", resp.StatusCode, body)
	}

	token = recoveryIntegrationToken(t, owner)
	executePath := detailPath + "/plans/" + plan.ID.String() + "/execute"
	resp, body := owner.post(executePath, url.Values{"csrf_token": {token}, "request_key": {"idem-ui-success"}}, map[string]string{"X-Request-Id": "req-exec-success-ui-1"})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != detailPath+"?flash=recovery-attempt-succeeded" {
		t.Fatalf("execute = %d → %q body=%s", resp.StatusCode, resp.Header.Get("Location"), body)
	}

	attempts, err := env.store.ListRecoveryAttempts(env.ctx, op.ID)
	if err != nil || len(attempts) != 1 {
		t.Fatalf("attempts = %+v err=%v", attempts, err)
	}
	attempt := attempts[0]
	if attempt.Status != domain.RecoveryAttemptSucceeded || attempt.RequestKey != "idem-ui-success" || attempt.Initiator != "owner@example.com" || attempt.CorrelationID != "req-exec-success-ui-1" {
		t.Fatalf("unexpected attempt: %+v", attempt)
	}
	completedPlan, err := env.store.GetRecoveryPlan(env.ctx, plan.ID)
	if err != nil || completedPlan.Status != domain.RecoveryPlanCompleted {
		t.Fatalf("plan after execution = %+v err=%v", completedPlan, err)
	}

	audits, err := env.store.RecentAudit(env.ctx, 50)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	for _, action := range []string{"recovery.plan.created", "recovery.plan.approved", "recovery.attempt.started", "recovery.attempt.succeeded", "recovery.plan.completed"} {
		evt, ok := findRecoveryAudit(audits, action)
		if !ok {
			t.Fatalf("missing audit %s in %v", action, recoveryAuditActions(audits))
		}
		if evt.ActorUserID == nil || *evt.ActorUserID != env.ownerID || evt.IP == "" || evt.RequestID == "" {
			t.Fatalf("audit %s attribution incomplete: %+v", action, evt)
		}
	}
	execAudit, _ := findRecoveryAudit(audits, "recovery.attempt.succeeded")
	if execAudit.RequestID != "req-exec-success-ui-1" {
		t.Fatalf("attempt success request id = %q", execAudit.RequestID)
	}
	if !strings.Contains(string(execAudit.Metadata), "executor:ok") {
		t.Fatalf("attempt success audit metadata missing executor evidence: %s", execAudit.Metadata)
	}

	// Detail page shows the successful append-only history.
	resp, body = owner.get(detailPath, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "succeeded") || !strings.Contains(body, "idem-ui-success") || !strings.Contains(body, "Evidence refs: checkpoint:") {
		t.Fatalf("detail after success = %d body=%s", resp.StatusCode, body)
	}
}

func TestIntegrationRecoveryCenterRoleDenialAndStaleOperationNoMutation(t *testing.T) {
	env := newRecoveryIntegrationEnv(t)
	op := recoveryIntegrationProcessingOp(t, env.store, env.ctx, "order-role")
	recoveryIntegrationCheckpoint(t, env.store, env.ctx, op.ID, "step-1", domain.CheckpointFailed, domain.ReplaySafetySafe, `{"event_type":"execution.failed"}`)
	owner := newBrowser(t, env.ts)
	owner.login("owner@example.com", "correct-horse-battery")
	detailPath := "/recovery/" + op.ID.String()
	token := recoveryIntegrationToken(t, owner)
	if resp, body := owner.post(detailPath+"/plans", url.Values{"csrf_token": {token}}, nil); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("owner plan create = %d body=%s", resp.StatusCode, body)
	}
	plans, err := env.store.ListRecoveryPlans(env.ctx, op.ID)
	if err != nil || len(plans) != 1 {
		t.Fatalf("plans = %v err=%v", plans, err)
	}
	plan := plans[0]
	beforeRecoveryAudits := recoveryMutationAudits(t, env)

	// Viewer and member are denied every mutation with valid CSRF; no state or
	// recovery/reconciliation audit rows change.
	approvePath := detailPath + "/plans/" + plan.ID.String() + "/approve"
	executePath := detailPath + "/plans/" + plan.ID.String() + "/execute"
	for _, role := range []domain.Role{domain.RoleViewer, domain.RoleMember} {
		b := newBrowser(t, env.ts)
		b.login(string(role)+"@example.com", "correct-horse-battery")
		// Read access is allowed.
		if resp, _ := b.get(detailPath, nil); resp.StatusCode != http.StatusOK {
			t.Fatalf("%s detail read = %d", role, resp.StatusCode)
		}
		for _, tc := range []struct {
			path string
			form url.Values
		}{
			{detailPath + "/plans", url.Values{}},
			{approvePath, url.Values{"expected_version": {"1"}}},
			{executePath, url.Values{"request_key": {"idem-denied"}}},
			{detailPath + "/reconcile", url.Values{}},
		} {
			tok := recoveryIntegrationToken(t, b)
			tc.form.Set("csrf_token", tok)
			resp, _ := b.post(tc.path, tc.form, nil)
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("%s POST %s = %d, want 403", role, tc.path, resp.StatusCode)
			}
		}
	}
	afterDenied := recoveryMutationAudits(t, env)
	if strings.Join(beforeRecoveryAudits, ",") != strings.Join(afterDenied, ",") {
		t.Fatalf("denied mutation changed recovery audits: before=%v after=%v", beforeRecoveryAudits, afterDenied)
	}
	stillProposed, err := env.store.GetRecoveryPlan(env.ctx, plan.ID)
	if err != nil || stillProposed.Status != domain.RecoveryPlanProposed || stillProposed.Version != 1 || stillProposed.ApprovedAt != nil {
		t.Fatalf("denied mutation changed plan: %+v err=%v", stillProposed, err)
	}
	if attempts, err := env.store.ListRecoveryAttempts(env.ctx, op.ID); err != nil || len(attempts) != 0 {
		t.Fatalf("denied mutation created attempts: %+v err=%v", attempts, err)
	}
	if recs, err := env.store.ListReconciliationAttempts(env.ctx, op.ID); err != nil || len(recs) != 0 {
		t.Fatalf("denied mutation created reconciliations: %+v err=%v", recs, err)
	}

	// Changing the operation makes the plan stale; approval is rejected with no
	// plan or audit mutation.
	current, err := env.store.GetOperation(env.ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.TransitionOperation(env.ctx, storage.TransitionOperationParams{
		ID: op.ID, ExpectedState: current.State, ExpectedVersion: current.Version,
		ToState: domain.OperationStateUnknown, Reason: "external change", Actor: "test",
	}); err != nil {
		t.Fatalf("transition operation: %v", err)
	}
	beforeStale := recoveryMutationAudits(t, env)
	token = recoveryIntegrationToken(t, owner)
	resp, body := owner.post(approvePath, url.Values{"csrf_token": {token}, "expected_version": {"1"}}, nil)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "stale") {
		t.Fatalf("stale operation approve = %d body=%s", resp.StatusCode, body)
	}
	afterStale := recoveryMutationAudits(t, env)
	if strings.Join(beforeStale, ",") != strings.Join(afterStale, ",") {
		t.Fatalf("stale approval changed recovery audits: before=%v after=%v", beforeStale, afterStale)
	}
	stalePlan, err := env.store.GetRecoveryPlan(env.ctx, plan.ID)
	if err != nil || stalePlan.Status != domain.RecoveryPlanProposed || stalePlan.Version != 1 || stalePlan.ApprovedAt != nil {
		t.Fatalf("stale approval mutated plan: %+v err=%v", stalePlan, err)
	}
}

func TestIntegrationRecoveryCenterReconcileVerifiedAndQueueFilter(t *testing.T) {
	env := newRecoveryIntegrationEnv(t)
	op := recoveryIntegrationUnknownOp(t, env.store, env.ctx, "order-verify")
	recoveryIntegrationCheckpoint(t, env.store, env.ctx, op.ID, "step-1", domain.CheckpointCompleted, domain.ReplaySafetySafe, `{"event_type":"execution.succeeded"}`)

	owner := newBrowser(t, env.ts)
	owner.login("owner@example.com", "correct-horse-battery")
	detailPath := "/recovery/" + op.ID.String()
	token := recoveryIntegrationToken(t, owner)
	resp, body := owner.post(detailPath+"/reconcile", url.Values{"csrf_token": {token}}, map[string]string{"X-Request-Id": "req-reconcile-verified-ui"})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != detailPath+"?flash=reconcile-verified" {
		t.Fatalf("reconcile verified = %d → %q body=%s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	recs, err := env.store.ListReconciliationAttempts(env.ctx, op.ID)
	if err != nil || len(recs) != 1 || recs[0].Outcome != domain.ReconciliationVerified || recs[0].Strategy != "checkpoint-evidence/v1" {
		t.Fatalf("reconciliations = %+v err=%v", recs, err)
	}
	current, err := env.store.GetOperation(env.ctx, op.ID)
	if err != nil || current.State != domain.OperationStateVerified {
		t.Fatalf("operation after verified reconcile = %+v err=%v", current, err)
	}
	audits, _ := env.store.RecentAudit(env.ctx, 50)
	completed, ok := findRecoveryAudit(audits, "reconciliation.attempt.completed")
	if !ok || completed.ActorUserID == nil || *completed.ActorUserID != env.ownerID || completed.IP == "" || completed.RequestID != "req-reconcile-verified-ui" {
		t.Fatalf("reconcile audit = %+v ok=%v", completed, ok)
	}

	// Default queue hides verified operations; explicit verified filter shows it.
	resp, body = owner.get("/recovery", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "No operations need attention.") || strings.Contains(body, "order-verify") {
		t.Fatalf("default queue after verify = %d body=%s", resp.StatusCode, body)
	}
	resp, body = owner.get("/recovery?state=verified", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "order-verify") || !strings.Contains(body, "verified") {
		t.Fatalf("verified queue = %d body=%s", resp.StatusCode, body)
	}
}

func recoveryMutationAudits(t *testing.T, env *recoveryIntegrationEnv) []string {
	t.Helper()
	audits, err := env.store.RecentAudit(env.ctx, 200)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	out := make([]string, 0, len(audits))
	for _, event := range audits {
		if strings.HasPrefix(event.Action, "recovery.") || strings.HasPrefix(event.Action, "reconciliation.") {
			out = append(out, event.Action+"|"+event.TargetID+"|"+event.RequestID)
		}
	}
	return out
}
