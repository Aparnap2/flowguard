package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/auth"
	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/observability"
	"github.com/Aparnap2/flowguard/internal/reconciliation"
	"github.com/Aparnap2/flowguard/internal/recovery"
	"github.com/Aparnap2/flowguard/internal/storage"
)

type fakeOperationService struct {
	detail domain.OperationDetail
	err    error
	calls  int
	lastID uuid.UUID
}

func (f *fakeOperationService) Get(_ context.Context, id uuid.UUID) (domain.OperationDetail, error) {
	f.calls++
	f.lastID = id
	if f.err != nil {
		return domain.OperationDetail{}, f.err
	}
	return f.detail, nil
}

func (f *fakeOperationService) List(context.Context, domain.OperationState, int) ([]domain.BusinessOperation, error) {
	return nil, nil
}

type fakeRecoveryService struct {
	detail   domain.RecoveryDetail
	plans    map[uuid.UUID]domain.RecoveryPlan
	decision recovery.PlanDecision
	plan     domain.RecoveryPlan
	attempt  domain.RecoveryAttempt

	dryRunErr    error
	planErr      error
	approveErr   error
	executeErr   error
	getPlanErr   error
	getDetailErr error

	dryRunCalls  int
	planCalls    int
	approveCalls int
	executeCalls int
	getPlanCalls int

	planActor      recovery.Actor
	approveActor   recovery.Actor
	approvePlanID  uuid.UUID
	approveVersion int
	executeInput   recovery.ExecuteInput
	executePlanID  uuid.UUID
}

func (f *fakeRecoveryService) DryRun(context.Context, uuid.UUID) (recovery.PlanDecision, error) {
	f.dryRunCalls++
	if f.dryRunErr != nil {
		return recovery.PlanDecision{}, f.dryRunErr
	}
	return f.decision, nil
}

func (f *fakeRecoveryService) Plan(_ context.Context, _ uuid.UUID, actor recovery.Actor) (domain.RecoveryPlan, error) {
	f.planCalls++
	f.planActor = actor
	if f.planErr != nil {
		return domain.RecoveryPlan{}, f.planErr
	}
	return f.plan, nil
}

func (f *fakeRecoveryService) Approve(_ context.Context, planID uuid.UUID, expectedVersion int, actor recovery.Actor) (domain.RecoveryPlan, error) {
	f.approveCalls++
	f.approvePlanID = planID
	f.approveVersion = expectedVersion
	f.approveActor = actor
	if f.approveErr != nil {
		return domain.RecoveryPlan{}, f.approveErr
	}
	return f.plan, nil
}

func (f *fakeRecoveryService) Execute(_ context.Context, planID uuid.UUID, in recovery.ExecuteInput) (domain.RecoveryAttempt, error) {
	f.executeCalls++
	f.executePlanID = planID
	f.executeInput = in
	if f.executeErr != nil {
		return domain.RecoveryAttempt{}, f.executeErr
	}
	return f.attempt, nil
}

func (f *fakeRecoveryService) GetPlan(_ context.Context, planID uuid.UUID) (domain.RecoveryPlan, error) {
	f.getPlanCalls++
	if f.getPlanErr != nil {
		return domain.RecoveryPlan{}, f.getPlanErr
	}
	plan, ok := f.plans[planID]
	if !ok {
		return domain.RecoveryPlan{}, storage.ErrNotFound
	}
	return plan, nil
}

func (f *fakeRecoveryService) GetDetail(context.Context, uuid.UUID) (domain.RecoveryDetail, error) {
	if f.getDetailErr != nil {
		return domain.RecoveryDetail{}, f.getDetailErr
	}
	return f.detail, nil
}

func (f *fakeRecoveryService) ListPlans(context.Context, uuid.UUID) ([]domain.RecoveryPlan, error) {
	return f.detail.Plans, nil
}

func (f *fakeRecoveryService) ListAttempts(context.Context, uuid.UUID) ([]domain.RecoveryAttempt, error) {
	return f.detail.Attempts, nil
}

type fakeReconciliationService struct {
	attempt domain.ReconciliationAttempt
	err     error
	calls   int
	lastID  uuid.UUID
	actor   recovery.Actor
}

func (f *fakeReconciliationService) Reconcile(_ context.Context, operationID uuid.UUID, actor recovery.Actor) (domain.ReconciliationAttempt, error) {
	f.calls++
	f.lastID = operationID
	f.actor = actor
	if f.err != nil {
		return domain.ReconciliationAttempt{}, f.err
	}
	return f.attempt, nil
}

type fakeRecoveryQueue struct {
	items     []domain.RecoveryQueueItem
	err       error
	calls     int
	lastState domain.OperationState
	lastLimit int
}

func (f *fakeRecoveryQueue) ListRecoveryQueue(_ context.Context, state domain.OperationState, limit int) ([]domain.RecoveryQueueItem, error) {
	f.calls++
	f.lastState = state
	f.lastLimit = limit
	if f.err != nil {
		return nil, f.err
	}
	return f.items, nil
}

type recoveryFixture struct {
	t      *testing.T
	store  *fakeStore
	ops    *fakeOperationService
	rec    *fakeRecoveryService
	recon  *fakeReconciliationService
	queue  *fakeRecoveryQueue
	ts     *httptest.Server
	opID   uuid.UUID
	planID uuid.UUID
	users  map[domain.Role]domain.User
	now    time.Time
}

func newRecoveryFixture(t *testing.T) *recoveryFixture {
	t.Helper()
	store := newFakeStore()
	users := map[domain.Role]domain.User{
		domain.RoleOwner:  store.seedUser(t, "owner@example.com", "correct-horse-battery", domain.RoleOwner),
		domain.RoleAdmin:  store.seedUser(t, "admin@example.com", "correct-horse-battery", domain.RoleAdmin),
		domain.RoleMember: store.seedUser(t, "member@example.com", "correct-horse-battery", domain.RoleMember),
		domain.RoleViewer: store.seedUser(t, "viewer@example.com", "correct-horse-battery", domain.RoleViewer),
	}
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	opID := uuid.New()
	planID := uuid.New()
	op := domain.BusinessOperation{
		ID: opID, OperationType: "n8n.test", BusinessKey: "order-123",
		State: domain.OperationStateProcessing, OutcomeSummary: "waiting",
		Version: 2, CorrelationID: "corr-123", OpenedAt: now, CreatedAt: now, UpdatedAt: now,
	}
	plan := domain.RecoveryPlan{
		ID: planID, OperationID: opID, OperationVersion: 2,
		Safety: domain.RecoverySafetySafe, Action: domain.RecoveryActionRetryIdempotentStep,
		Status: domain.RecoveryPlanProposed, Version: 1,
		DecisionReason:         "one failed safe checkpoint can be replayed",
		EvidenceRefs:           []string{"checkpoint:step-1"},
		PolicyVersion:          "recovery-policy/v1",
		LastVerifiedCheckpoint: "step-1",
		PendingCheckpoints:     []string{"step-2"},
		ContentHash:            "hash-abc",
		CreatedAt:              now, ExpiresAt: now.Add(15 * time.Minute), UpdatedAt: now,
	}
	cp := domain.OperationCheckpoint{
		ID: uuid.New(), OperationID: opID, Name: "step-1",
		Status: domain.CheckpointFailed, ReplaySafety: domain.ReplaySafetySafe,
		Evidence: []byte(`{"event_type":"execution.failed"}`), CreatedAt: now, UpdatedAt: now,
	}
	tr := domain.OperationTransition{
		ID: 1, OperationID: opID, FromState: "validating", ToState: domain.OperationStateProcessing,
		Reason: "process", Actor: "system", OccurredAt: now,
	}
	rec := domain.ReconciliationAttempt{
		ID: uuid.New(), OperationID: opID, Strategy: "checkpoint-evidence/v1",
		Status: domain.ReconciliationAttemptCompleted, Outcome: domain.ReconciliationVerified,
		Detail: "all checkpoints completed with evidence", Attempt: 1,
		Expected: []byte(`{"operation_type":"n8n.test"}`), Observed: []byte(`{"checkpoints":[]}`),
		StartedAt: now, CompletedAt: &now,
	}
	ops := &fakeOperationService{detail: domain.OperationDetail{
		Operation: op, Checkpoints: []domain.OperationCheckpoint{cp}, Transitions: []domain.OperationTransition{tr},
	}}
	recSvc := &fakeRecoveryService{
		detail: domain.RecoveryDetail{
			Operation: op, Plans: []domain.RecoveryPlan{plan},
			Reconciliations: []domain.ReconciliationAttempt{rec},
		},
		plans: map[uuid.UUID]domain.RecoveryPlan{planID: plan},
		decision: recovery.PlanDecision{
			Safety: domain.RecoverySafetySafe, Action: domain.RecoveryActionRetryIdempotentStep,
			Reason:                 "one failed safe checkpoint can be replayed",
			EvidenceRefs:           []string{"checkpoint:step-1"},
			LastVerifiedCheckpoint: "step-1", PendingCheckpoints: []string{"step-2"},
		},
		plan: plan,
		attempt: domain.RecoveryAttempt{
			ID: uuid.New(), OperationID: opID, PlanID: &planID, RequestKey: "key-1",
			SourceOperationVersion: 2, PolicyVersion: "recovery-policy/v1",
			Safety: domain.RecoverySafetySafe, Action: domain.RecoveryActionRetryIdempotentStep,
			Status: domain.RecoveryAttemptSucceeded, DecisionReason: "safe replay",
			Initiator: "owner@example.com", StartedAt: now, CompletedAt: &now,
		},
	}
	recon := &fakeReconciliationService{attempt: rec}
	queue := &fakeRecoveryQueue{items: []domain.RecoveryQueueItem{{
		Operation: op, CheckpointTotal: 2, CheckpointCompleted: 1, CheckpointFailed: 1,
		LatestPlanID: &planID, LatestPlanStatus: domain.RecoveryPlanProposed,
		LatestPlanAction: domain.RecoveryActionRetryIdempotentStep,
	}}}
	return &recoveryFixture{
		t: t, store: store, ops: ops, rec: recSvc, recon: recon, queue: queue,
		ts:   newRecoveryTestServer(t, store, ops, recSvc, recon, queue),
		opID: opID, planID: planID, users: users, now: now,
	}
}

func newRecoveryTestServer(t *testing.T, store *fakeStore, ops OperationService, rec RecoveryService, recon ReconciliationService, queue RecoveryQueue) *httptest.Server {
	t.Helper()
	svc := auth.NewService(store, []byte("01234567890123456789012345678901"), auth.SessionConfig{
		SessionTTL: time.Hour, SessionIdleTimeout: 30 * time.Minute,
		LoginRateLimit: 50, LoginRateWindow: time.Minute,
	})
	logger := observability.NewLogger(discardWriter{}, "error", "json")
	srv, err := NewServer(Deps{
		Config: testConfig(), Logger: logger, Auth: svc, Store: store,
		Metrics: observability.NewRegistry("test", "abc"),
		N8N:     nil, Contracts: nil,
		Operations: ops, Recovery: rec, Reconciliation: recon, RecoveryQueue: queue,
		Version: "test", Commit: "abc",
	})
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }

func (f *recoveryFixture) login(role domain.Role) *browser {
	f.t.Helper()
	b := newBrowser(f.t, f.ts)
	b.login(string(role)+"@example.com", "correct-horse-battery")
	return b
}

func (f *recoveryFixture) csrf(b *browser) string {
	f.t.Helper()
	return b.csrfFrom("/recovery/" + f.opID.String())
}

func TestRecoveryCenterAuthorizationAndCSRF(t *testing.T) {
	f := newRecoveryFixture(t)

	// Anonymous access redirects for normal navigation and returns 401 for HTMX.
	anon := newBrowser(t, f.ts)
	if resp, _ := anon.get("/recovery", nil); resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/login") {
		t.Fatalf("anonymous /recovery = %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp, _ := anon.get("/recovery/"+f.opID.String(), map[string]string{"HX-Request": "true"}); resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("HX-Redirect") != "/login" {
		t.Fatalf("anonymous HTMX detail = %d HX-Redirect=%q", resp.StatusCode, resp.Header.Get("HX-Redirect"))
	}

	// Every authenticated role can read the queue and detail page.
	for _, role := range []domain.Role{domain.RoleOwner, domain.RoleAdmin, domain.RoleMember, domain.RoleViewer} {
		b := f.login(role)
		resp, body := b.get("/recovery", nil)
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Recovery Center") || !strings.Contains(body, "order-123") {
			t.Fatalf("%s GET /recovery = %d body=%s", role, resp.StatusCode, body)
		}
		resp, body = b.get("/recovery/"+f.opID.String(), nil)
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Current classification") {
			t.Fatalf("%s GET detail = %d body=%s", role, resp.StatusCode, body)
		}
		canManage := role == domain.RoleOwner || role == domain.RoleAdmin
		if got := strings.Contains(body, "Create recovery plan"); got != canManage {
			t.Fatalf("%s create-plan control present = %v, want %v", role, got, canManage)
		}
		if got := strings.Contains(body, "Approve plan"); got != canManage {
			t.Fatalf("%s approve control present = %v, want %v", role, got, canManage)
		}
		if got := strings.Contains(body, "Run read-only reconciliation"); got != canManage {
			t.Fatalf("%s reconcile control present = %v, want %v", role, got, canManage)
		}
		if got := strings.Contains(body, "Preview classification"); !got {
			t.Fatalf("%s preview control missing", role)
		}
	}

	// Member and viewer cannot mutate recovery state even with valid CSRF and
	// crafted requests; the engine is never called.
	for _, role := range []domain.Role{domain.RoleMember, domain.RoleViewer} {
		b := f.login(role)
		token := f.csrf(b)
		paths := []struct {
			path string
			form url.Values
		}{
			{"/recovery/" + f.opID.String() + "/plans", url.Values{"csrf_token": {token}}},
			{"/recovery/" + f.opID.String() + "/plans/" + f.planID.String() + "/approve", url.Values{"csrf_token": {token}, "expected_version": {"1"}}},
			{"/recovery/" + f.opID.String() + "/plans/" + f.planID.String() + "/execute", url.Values{"csrf_token": {token}, "request_key": {"k"}}},
			{"/recovery/" + f.opID.String() + "/reconcile", url.Values{"csrf_token": {token}}},
		}
		for _, tc := range paths {
			resp, _ := b.post(tc.path, tc.form, nil)
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("%s POST %s = %d, want 403", role, tc.path, resp.StatusCode)
			}
		}
	}
	if f.rec.planCalls != 0 || f.rec.approveCalls != 0 || f.rec.executeCalls != 0 || f.recon.calls != 0 {
		t.Fatalf("mutation called while denied: plan=%d approve=%d execute=%d reconcile=%d",
			f.rec.planCalls, f.rec.approveCalls, f.rec.executeCalls, f.recon.calls)
	}

	// CSRF is required for every mutation route, including owner requests.
	owner := f.login(domain.RoleOwner)
	for _, tc := range []struct {
		path string
		form url.Values
	}{
		{"/recovery/" + f.opID.String() + "/dry-run", url.Values{}},
		{"/recovery/" + f.opID.String() + "/plans", url.Values{}},
		{"/recovery/" + f.opID.String() + "/plans/" + f.planID.String() + "/approve", url.Values{"expected_version": {"1"}}},
		{"/recovery/" + f.opID.String() + "/plans/" + f.planID.String() + "/execute", url.Values{"request_key": {"k"}}},
		{"/recovery/" + f.opID.String() + "/reconcile", url.Values{}},
	} {
		resp, _ := owner.post(tc.path, tc.form, nil)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("owner POST %s without CSRF = %d, want 403", tc.path, resp.StatusCode)
		}
	}
	if f.rec.planCalls != 0 || f.rec.approveCalls != 0 || f.rec.executeCalls != 0 || f.recon.calls != 0 {
		t.Fatal("mutation executed without CSRF")
	}

	// A foreign session's CSRF token is rejected for the owner session.
	member := f.login(domain.RoleMember)
	memberToken := f.csrf(member)
	resp, _ := owner.post("/recovery/"+f.opID.String()+"/plans", url.Values{"csrf_token": {memberToken}}, nil)
	if resp.StatusCode != http.StatusForbidden || f.rec.planCalls != 0 {
		t.Fatalf("foreign CSRF plan POST = %d calls=%d", resp.StatusCode, f.rec.planCalls)
	}
}

func TestRecoveryDryRunIsReadOnlyForAnyAuthenticatedRole(t *testing.T) {
	f := newRecoveryFixture(t)
	for _, role := range []domain.Role{domain.RoleOwner, domain.RoleMember, domain.RoleViewer} {
		b := f.login(role)
		token := f.csrf(b)
		f.rec.dryRunCalls = 0
		resp, body := b.post("/recovery/"+f.opID.String()+"/dry-run", url.Values{"csrf_token": {token}}, nil)
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Dry-run preview") {
			t.Fatalf("%s dry-run = %d body=%s", role, resp.StatusCode, body)
		}
		if !strings.Contains(body, "one failed safe checkpoint can be replayed") {
			t.Fatalf("%s dry-run missing decision reason", role)
		}
		if f.rec.dryRunCalls == 0 {
			t.Fatalf("%s dry-run did not call read-only classifier", role)
		}
	}
	if f.rec.planCalls != 0 || f.rec.approveCalls != 0 || f.rec.executeCalls != 0 || f.recon.calls != 0 {
		t.Fatal("dry-run persisted or mutated recovery state")
	}
	for _, event := range f.store.audit {
		if strings.HasPrefix(event.Action, "recovery.") || strings.HasPrefix(event.Action, "reconciliation.") {
			t.Fatalf("dry-run wrote recovery audit event: %+v", event)
		}
	}
}

func TestRecoveryDryRunClassificationUnavailableFailsClosed(t *testing.T) {
	f := newRecoveryFixture(t)
	f.rec.dryRunErr = errors.New("classifier unavailable: secret detail")
	b := f.login(domain.RoleViewer)
	resp, body := b.get("/recovery/"+f.opID.String(), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("detail = %d", resp.StatusCode)
	}
	if !strings.Contains(body, "Classification is unavailable") {
		t.Fatalf("expected fail-closed classification notice, body=%s", body)
	}
	if strings.Contains(body, "secret detail") {
		t.Fatal("internal dry-run error leaked")
	}
}

func TestRecoveryPlanCreationAndConflict(t *testing.T) {
	f := newRecoveryFixture(t)
	owner := f.login(domain.RoleOwner)
	token := f.csrf(owner)

	resp, _ := owner.post("/recovery/"+f.opID.String()+"/plans", url.Values{"csrf_token": {token}}, nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/recovery/"+f.opID.String()+"?flash=recovery-plan-created" {
		t.Fatalf("create plan = %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if f.rec.planCalls != 1 {
		t.Fatalf("plan calls = %d, want 1", f.rec.planCalls)
	}
	ownerUser := f.users[domain.RoleOwner]
	if f.rec.planActor.UserID == nil || *f.rec.planActor.UserID != ownerUser.ID {
		t.Fatalf("plan actor user ID = %v, want %s", f.rec.planActor.UserID, ownerUser.ID)
	}
	if f.rec.planActor.Name != ownerUser.Email || f.rec.planActor.IP == "" || f.rec.planActor.RequestID == "" {
		t.Fatalf("incomplete plan actor metadata: %+v", f.rec.planActor)
	}

	// Active plan conflict yields a safe conflict page and no redirect.
	f.rec.planErr = storage.ErrRecoveryPlanActive
	resp, body := owner.post("/recovery/"+f.opID.String()+"/plans", url.Values{"csrf_token": {token}}, nil)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "An active recovery plan already exists") {
		t.Fatalf("active conflict = %d body=%s", resp.StatusCode, body)
	}

	// Internal failures are logged but never shown to the user.
	f.rec.planErr = errors.New("pq: connection refused secret-token-xyz")
	token = f.csrf(owner)
	resp, body = owner.post("/recovery/"+f.opID.String()+"/plans", url.Values{"csrf_token": {token}}, nil)
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("internal plan error = %d, want 500", resp.StatusCode)
	}
	if strings.Contains(body, "secret-token-xyz") || strings.Contains(body, "connection refused") {
		t.Fatalf("internal error leaked: %s", body)
	}
	if !strings.Contains(body, "Could not create the recovery plan.") {
		t.Fatalf("generic error missing: %s", body)
	}
}

func TestRecoveryApproveValidatesVersionOwnershipAndErrors(t *testing.T) {
	f := newRecoveryFixture(t)
	owner := f.login(domain.RoleAdmin)
	approvePath := "/recovery/" + f.opID.String() + "/plans/" + f.planID.String() + "/approve"

	// Missing or invalid expected version is rejected before calling the engine.
	var token string
	for _, value := range []string{"", "0", "abc"} {
		token = f.csrf(owner)
		resp, body := owner.post(approvePath, url.Values{"csrf_token": {token}, "expected_version": {value}}, nil)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Expected plan version is required") {
			t.Fatalf("expected_version=%q = %d body=%s", value, resp.StatusCode, body)
		}
	}
	if f.rec.approveCalls != 0 {
		t.Fatalf("approve called with invalid version: %d", f.rec.approveCalls)
	}

	// Wrong-operation plan is rejected as not found without calling Approve.
	plan := f.rec.plans[f.planID]
	plan.OperationID = uuid.New()
	f.rec.plans[f.planID] = plan
	token = f.csrf(owner)
	resp, _ := owner.post(approvePath, url.Values{"csrf_token": {token}, "expected_version": {"1"}}, nil)
	if resp.StatusCode != http.StatusNotFound || f.rec.approveCalls != 0 {
		t.Fatalf("wrong-operation plan = %d calls=%d", resp.StatusCode, f.rec.approveCalls)
	}
	plan.OperationID = f.opID
	f.rec.plans[f.planID] = plan

	// Unknown plan and malformed IDs are 404.
	unknownPath := "/recovery/" + f.opID.String() + "/plans/" + uuid.NewString() + "/approve"
	token = f.csrf(owner)
	if resp, _ := owner.post(unknownPath, url.Values{"csrf_token": {token}, "expected_version": {"1"}}, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown plan = %d", resp.StatusCode)
	}
	token = f.csrf(owner)
	if resp, _ := owner.post("/recovery/not-a-uuid/plans/"+f.planID.String()+"/approve", url.Values{"csrf_token": {token}, "expected_version": {"1"}}, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("bad operation ID = %d", resp.StatusCode)
	}
	token = f.csrf(owner)
	if resp, _ := owner.post("/recovery/"+f.opID.String()+"/plans/not-a-uuid/approve", url.Values{"csrf_token": {token}, "expected_version": {"1"}}, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("bad plan ID = %d", resp.StatusCode)
	}
	token = f.csrf(owner)

	// Successful approval propagates expected version and actor metadata.
	resp, _ = owner.post(approvePath, url.Values{"csrf_token": {token}, "expected_version": {"7"}}, nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/recovery/"+f.opID.String()+"?flash=recovery-plan-approved" {
		t.Fatalf("approve = %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if f.rec.approvePlanID != f.planID || f.rec.approveVersion != 7 {
		t.Fatalf("approve call = plan %s version %d", f.rec.approvePlanID, f.rec.approveVersion)
	}
	admin := f.users[domain.RoleAdmin]
	if f.rec.approveActor.UserID == nil || *f.rec.approveActor.UserID != admin.ID || f.rec.approveActor.IP == "" || f.rec.approveActor.RequestID == "" {
		t.Fatalf("approve actor metadata incomplete: %+v", f.rec.approveActor)
	}

	// Engine errors map to safe messages and non-success statuses.
	cases := []struct {
		err     error
		status  int
		message string
	}{
		{recovery.ErrPlanExpired, http.StatusConflict, "expired"},
		{recovery.ErrPlanPolicyMismatch, http.StatusConflict, "policy changed"},
		{recovery.ErrPlanStale, http.StatusConflict, "stale"},
		{storage.ErrRecoveryPlanConflict, http.StatusConflict, "stale"},
		{recovery.ErrInvalidPlanState, http.StatusConflict, "not in a state"},
		{recovery.ErrPlanNotApproved, http.StatusConflict, "not in a state"},
		{errors.New("internal stack trace secret"), http.StatusInternalServerError, "Could not approve the recovery plan."},
	}
	for _, tc := range cases {
		f.rec.approveErr = tc.err
		token = f.csrf(owner)
		resp, body := owner.post(approvePath, url.Values{"csrf_token": {token}, "expected_version": {"1"}}, nil)
		if resp.StatusCode != tc.status || !strings.Contains(body, tc.message) {
			t.Fatalf("approve err %v = %d want %d, body=%s", tc.err, resp.StatusCode, tc.status, body)
		}
		if strings.Contains(body, "stack trace") {
			t.Fatal("internal approve error leaked")
		}
	}
}

func TestRecoveryExecuteGuardsAndErrorMapping(t *testing.T) {
	f := newRecoveryFixture(t)
	owner := f.login(domain.RoleOwner)
	token := f.csrf(owner)
	executePath := "/recovery/" + f.opID.String() + "/plans/" + f.planID.String() + "/execute"

	// Conditional plan requires an explicit idempotency key before the engine
	// is invoked, so no attempt can be persisted.
	conditional := f.rec.plans[f.planID]
	conditional.Safety = domain.RecoverySafetyConditional
	f.rec.plans[f.planID] = conditional
	resp, body := owner.post(executePath, url.Values{"csrf_token": {token}}, nil)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "idempotency key is required") {
		t.Fatalf("conditional without key = %d body=%s", resp.StatusCode, body)
	}
	if f.rec.executeCalls != 0 {
		t.Fatal("execute called without conditional key")
	}
	// Oversized key rejected before engine.
	token = f.csrf(owner)
	resp, _ = owner.post(executePath, url.Values{"csrf_token": {token}, "request_key": {strings.Repeat("x", 201)}}, nil)
	if resp.StatusCode != http.StatusBadRequest || f.rec.executeCalls != 0 {
		t.Fatalf("oversized key = %d calls=%d", resp.StatusCode, f.rec.executeCalls)
	}

	// Valid key reaches the engine with actor metadata and redirects by status.
	token = f.csrf(owner)
	resp, _ = owner.post(executePath, url.Values{"csrf_token": {token}, "request_key": {"idem-1"}}, nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/recovery/"+f.opID.String()+"?flash=recovery-attempt-succeeded" {
		t.Fatalf("execute conditional = %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if f.rec.executePlanID != f.planID || f.rec.executeInput.RequestKey != "idem-1" {
		t.Fatalf("execute input = plan %s key %q", f.rec.executePlanID, f.rec.executeInput.RequestKey)
	}
	ownerUser := f.users[domain.RoleOwner]
	if f.rec.executeInput.Actor.UserID == nil || *f.rec.executeInput.Actor.UserID != ownerUser.ID || f.rec.executeInput.Actor.IP == "" || f.rec.executeInput.Actor.RequestID == "" {
		t.Fatalf("execute actor metadata incomplete: %+v", f.rec.executeInput.Actor)
	}

	// Failed attempt still redirects to a non-success flash.
	f.rec.attempt.Status = domain.RecoveryAttemptFailed
	f.rec.executeErr = nil
	resp, _ = owner.post(executePath, url.Values{"csrf_token": {token}, "request_key": {"idem-2"}}, nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/recovery/"+f.opID.String()+"?flash=recovery-attempt-failed" {
		t.Fatalf("failed attempt redirect = %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Engine error mapping.
	errorCases := []struct {
		err     error
		status  int
		message string
	}{
		{recovery.ErrIdempotencyKeyRequired, http.StatusBadRequest, "idempotency key is required"},
		{recovery.ErrPlanNotApproved, http.StatusConflict, "must be approved"},
		{recovery.ErrPlanExpired, http.StatusConflict, "expired"},
		{recovery.ErrPlanPolicyMismatch, http.StatusConflict, "policy changed"},
		{recovery.ErrPlanStale, http.StatusConflict, "stale"},
		{storage.ErrRecoveryInProgress, http.StatusConflict, "already in progress"},
		{storage.ErrRecoveryRequestConflict, http.StatusConflict, "already used"},
		{recovery.ErrRetryBudgetExhausted, http.StatusConflict, "budget is exhausted"},
		{storage.ErrRecoveryBudgetExhausted, http.StatusConflict, "budget is exhausted"},
		{storage.ErrRecoveryLeaseLost, http.StatusConflict, "lease was lost"},
		{recovery.ErrActionNotRegistered, http.StatusUnprocessableEntity, "not registered"},
		{recovery.ErrPostconditionFailed, http.StatusUnprocessableEntity, "postcondition"},
		{recovery.ErrActionNotExecutable, http.StatusUnprocessableEntity, "cannot be executed"},
		{errors.Join(recovery.ErrActionNotRegistered, errors.New("unregistered secret stack")), http.StatusUnprocessableEntity, "remains disabled"},
		{errors.New("panic: internal secret"), http.StatusInternalServerError, "Could not execute the recovery plan."},
	}
	for _, tc := range errorCases {
		f.rec.executeErr = tc.err
		token = f.csrf(owner)
		resp, body := owner.post(executePath, url.Values{"csrf_token": {token}, "request_key": {"idem-err"}}, nil)
		if resp.StatusCode != tc.status || !strings.Contains(body, tc.message) {
			t.Fatalf("execute err %v = %d want %d, body=%s", tc.err, resp.StatusCode, tc.status, body)
		}
		if strings.Contains(body, "internal secret") || strings.Contains(body, "unregistered secret stack") {
			t.Fatalf("internal execute error leaked: %s", body)
		}
		if errors.Is(tc.err, recovery.ErrActionNotRegistered) && strings.Contains(body, "Recovery action succeeded") {
			t.Fatal("unregistered replay reported as success")
		}
	}
}

func TestRecoveryReconcileAndErrorMapping(t *testing.T) {
	f := newRecoveryFixture(t)
	owner := f.login(domain.RoleAdmin)
	token := f.csrf(owner)
	reconcilePath := "/recovery/" + f.opID.String() + "/reconcile"

	for _, tc := range []struct {
		outcome domain.ReconciliationOutcome
		flash   string
	}{
		{domain.ReconciliationVerified, "reconcile-verified"},
		{domain.ReconciliationMismatch, "reconcile-mismatch"},
		{domain.ReconciliationInconclusive, "reconcile-inconclusive"},
		{domain.ReconciliationUnavailable, "reconcile-unavailable"},
	} {
		f.recon.attempt.Outcome = tc.outcome
		resp, _ := owner.post(reconcilePath, url.Values{"csrf_token": {token}}, nil)
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/recovery/"+f.opID.String()+"?flash="+tc.flash {
			t.Fatalf("reconcile %s = %d → %q", tc.outcome, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	if f.recon.lastID != f.opID {
		t.Fatalf("reconcile operation = %s", f.recon.lastID)
	}
	admin := f.users[domain.RoleAdmin]
	if f.recon.actor.UserID == nil || *f.recon.actor.UserID != admin.ID || f.recon.actor.IP == "" || f.recon.actor.RequestID == "" {
		t.Fatalf("reconcile actor metadata incomplete: %+v", f.recon.actor)
	}

	errorCases := []struct {
		err     error
		status  int
		message string
	}{
		{reconciliation.ErrNotReconcilable, http.StatusConflict, "not eligible"},
		{reconciliation.ErrReconciliationBackoff, http.StatusConflict, "backoff"},
		{reconciliation.ErrMaxAttemptsExceeded, http.StatusConflict, "attempt limit"},
		{storage.ErrReconciliationLimit, http.StatusConflict, "attempt limit"},
		{reconciliation.ErrReconciliationDeadlineExceeded, http.StatusConflict, "deadline"},
		{storage.ErrReconciliationInProgress, http.StatusConflict, "already in progress"},
		{storage.ErrReconciliationLeaseLost, http.StatusConflict, "lease was lost"},
		{storage.ErrNotFound, http.StatusNotFound, "Operation not found"},
		{errors.New("sql: internal reconciliation secret"), http.StatusInternalServerError, "Could not run reconciliation."},
	}
	for _, tc := range errorCases {
		f.recon.err = tc.err
		token = f.csrf(owner)
		resp, body := owner.post(reconcilePath, url.Values{"csrf_token": {token}}, nil)
		if resp.StatusCode != tc.status || !strings.Contains(body, tc.message) {
			t.Fatalf("reconcile err %v = %d want %d body=%s", tc.err, resp.StatusCode, tc.status, body)
		}
		if strings.Contains(body, "internal reconciliation secret") {
			t.Fatal("internal reconcile error leaked")
		}
	}
}

func TestRecoveryQueueFilterErrorsAndEmptyState(t *testing.T) {
	f := newRecoveryFixture(t)
	owner := f.login(domain.RoleOwner)

	resp, body := owner.get("/recovery?state=unknown", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("filtered queue = %d", resp.StatusCode)
	}
	if f.queue.calls != 1 || f.queue.lastState != domain.OperationStateUnknown || f.queue.lastLimit != recoveryQueueLimit {
		t.Fatalf("queue call = calls %d state %q limit %d", f.queue.calls, f.queue.lastState, f.queue.lastLimit)
	}
	if !strings.Contains(body, "order-123") {
		t.Fatalf("queue missing row: %s", body)
	}

	// Invalid state is rejected before the query runs.
	f.queue.calls = 0
	resp, body = owner.get("/recovery?state=bogus", nil)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Invalid operation state filter") {
		t.Fatalf("invalid state = %d body=%s", resp.StatusCode, body)
	}
	if f.queue.calls != 0 {
		t.Fatal("invalid state reached queue query")
	}

	// Internal queue errors render a bounded generic error, never raw SQL.
	f.queue.err = errors.New("select failed: internal sql secret")
	resp, body = owner.get("/recovery", nil)
	if resp.StatusCode != http.StatusInternalServerError || !strings.Contains(body, "Could not load the recovery queue.") {
		t.Fatalf("queue error = %d body=%s", resp.StatusCode, body)
	}
	if strings.Contains(body, "internal sql secret") {
		t.Fatal("internal queue error leaked")
	}

	// Empty queue renders explicit empty state.
	f.queue.err = nil
	f.queue.items = nil
	resp, body = owner.get("/recovery", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "No operations need attention.") {
		t.Fatalf("empty queue = %d body=%s", resp.StatusCode, body)
	}
}

func TestRecoveryDetailNotFoundAndInternalErrors(t *testing.T) {
	f := newRecoveryFixture(t)
	owner := f.login(domain.RoleOwner)

	if resp, _ := owner.get("/recovery/not-a-uuid", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("malformed operation ID = %d", resp.StatusCode)
	}
	f.ops.err = storage.ErrNotFound
	if resp, _ := owner.get("/recovery/"+uuid.NewString(), nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown operation = %d", resp.StatusCode)
	}
	f.ops.err = errors.New("ops internal secret")
	resp, body := owner.get("/recovery/"+f.opID.String(), nil)
	if resp.StatusCode != http.StatusInternalServerError || strings.Contains(body, "ops internal secret") || !strings.Contains(body, "Could not load the operation.") {
		t.Fatalf("ops internal = %d body=%s", resp.StatusCode, body)
	}

	f.ops.err = nil
	f.rec.getDetailErr = storage.ErrNotFound
	if resp, _ := owner.get("/recovery/"+uuid.NewString(), nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("recovery detail not found = %d", resp.StatusCode)
	}
	f.rec.getDetailErr = errors.New("detail internal secret")
	resp, body = owner.get("/recovery/"+f.opID.String(), nil)
	if resp.StatusCode != http.StatusInternalServerError || strings.Contains(body, "detail internal secret") || !strings.Contains(body, "Could not load recovery history.") {
		t.Fatalf("detail internal = %d body=%s", resp.StatusCode, body)
	}

	// Execute rejects a plan that belongs to another operation.
	f.rec.getDetailErr = nil
	other := f.rec.plans[f.planID]
	other.OperationID = uuid.New()
	f.rec.plans[f.planID] = other
	token := f.csrf(owner)
	executePath := "/recovery/" + f.opID.String() + "/plans/" + f.planID.String() + "/execute"
	if resp, _ := owner.post(executePath, url.Values{"csrf_token": {token}, "request_key": {"k"}}, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("wrong-operation execute = %d", resp.StatusCode)
	}
	if f.rec.executeCalls != 0 {
		t.Fatal("execute called for wrong-operation plan")
	}
}

func TestRecoveryDetailRendersBoundedEscapedHistory(t *testing.T) {
	f := newRecoveryFixture(t)
	huge := strings.Repeat("A", 5000)
	evidenceSecret := `{"event_type":"execution.failed","api_token":"super-secret-value","nested":{"password":"hunter2"},"payload":"` + huge + `","note":"<script>alert(1)</script>"}`
	cp := domain.OperationCheckpoint{
		ID: uuid.New(), OperationID: f.opID, Name: "step-1",
		Status: domain.CheckpointFailed, ReplaySafety: domain.ReplaySafetySafe,
		Evidence: []byte(evidenceSecret), ExternalRef: "<img src=x onerror=alert(1)>",
		UpdatedAt: f.now,
	}
	f.ops.detail.Checkpoints = []domain.OperationCheckpoint{cp}
	f.ops.detail.Transitions = []domain.OperationTransition{{ID: 1, OperationID: f.opID, FromState: "validating", ToState: domain.OperationStateProcessing, Reason: "<b>reason</b>", Actor: "system", OccurredAt: f.now}}
	op := f.ops.detail.Operation
	op.BusinessKey = `<script>alert("key")</script>`
	f.ops.detail.Operation = op
	f.rec.detail.Operation = op
	f.rec.detail.Plans[0].DecisionReason = strings.Repeat("R", 2000)
	f.rec.detail.Plans[0].EvidenceRefs = []string{"ref-1", strings.Repeat("E", 1000)}
	f.rec.detail.Attempts = []domain.RecoveryAttempt{{
		ID: uuid.New(), OperationID: f.opID, PlanID: &f.planID,
		RequestKey: "key-1", SourceOperationVersion: 2, PolicyVersion: "recovery-policy/v1",
		Safety: domain.RecoverySafetySafe, Action: domain.RecoveryActionRetryIdempotentStep,
		Status: domain.RecoveryAttemptFailed, ErrorClass: "action_not_registered",
		DecisionReason: "failed safely", Initiator: "owner@example.com",
		StartedAt: f.now, CompletedAt: &f.now,
	}}
	rec := f.rec.detail.Reconciliations[0]
	rec.Expected = []byte(`{"secret":"expected-secret","payload":"` + huge + `"}`)
	rec.Observed = []byte(`{"authorization":"Bearer token-123","payload":"` + huge + `"}`)
	f.rec.detail.Reconciliations[0] = rec
	f.rec.decision.EvidenceRefs = []string{"ref-a", "ref-b", strings.Repeat("R", 5000)}
	f.rec.decision.PendingCheckpoints = make([]string, 0, 20)
	for i := 0; i < 20; i++ {
		f.rec.decision.PendingCheckpoints = append(f.rec.decision.PendingCheckpoints, "pending-"+strings.Repeat("p", 200))
	}

	owner := f.login(domain.RoleOwner)
	resp, body := owner.get("/recovery/"+f.opID.String(), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("detail = %d", resp.StatusCode)
	}
	for _, want := range []string{"Checkpoints", "Recovery plans", "Recovery attempts", "Reconciliation history", "State transitions", "action_not_registered", "&lt;b&gt;reason&lt;/b&gt;", "truncated", "[redacted]"} {
		if !strings.Contains(body, want) {
			t.Errorf("detail missing %q", want)
		}
	}
	for _, forbidden := range []string{"super-secret-value", "hunter2", "expected-secret", "token-123", "<script>alert", "<img src=x", "<script>alert(\"key\")", "<b>reason</b>"} {
		if strings.Contains(body, forbidden) {
			t.Errorf("detail leaked or failed to escape %q", forbidden)
		}
	}
	if strings.Contains(body, huge) {
		t.Fatal("unbounded evidence payload rendered")
	}
	if len(body) > 200_000 {
		t.Fatalf("detail page unexpectedly large: %d bytes", len(body))
	}
}

func TestBoundedEvidenceAndText(t *testing.T) {
	long := strings.Repeat("x", 5000)
	out := boundedText(long, 50)
	if len([]rune(out)) > 50+len([]rune("… (truncated)")) {
		t.Fatalf("boundedText too long: %d", len([]rune(out)))
	}
	if !strings.HasSuffix(out, "(truncated)") {
		t.Fatalf("boundedText missing marker: %q", out)
	}
	redacted := boundedEvidence([]byte(`{"api_token":"secret","nested":{"password":"hunter2"},"ok":true}`))
	if strings.Contains(redacted, "secret") || strings.Contains(redacted, "hunter2") || !strings.Contains(redacted, "[redacted]") {
		t.Fatalf("secret not redacted: %s", redacted)
	}
	evidence := boundedEvidence([]byte(`{"password":"secret","ok":"` + long + `"}`))
	if !strings.Contains(evidence, "truncated") {
		t.Fatalf("evidence not bounded: %s", evidence)
	}
	if len([]rune(evidence)) > maxDisplayedEvidenceRunes+len([]rune("… (truncated)")) {
		t.Fatalf("evidence too long: %d", len([]rune(evidence)))
	}
	if got := boundedEvidence(nil); got != "—" {
		t.Fatalf("empty evidence = %q", got)
	}
	// Malformed evidence is still bounded text.
	if got := boundedEvidence([]byte(long)); !strings.Contains(got, "truncated") {
		t.Fatalf("raw malformed evidence not bounded: %q", got)
	}
	list := boundedList([]string{"a", "b", "c"}, 2)
	if len(list) != 3 || list[2] != "… more refs omitted" {
		t.Fatalf("boundedList = %#v", list)
	}
}

func TestRecoveryCenterNotConfigured(t *testing.T) {
	store := newFakeStore()
	store.seedUser(t, "owner@example.com", "correct-horse-battery", domain.RoleOwner)
	ts := newTestServer(t, store)
	b := newBrowser(t, ts)
	b.login("owner@example.com", "correct-horse-battery")
	resp, body := b.get("/recovery", nil)
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, "Recovery Center is not configured.") {
		t.Fatalf("unconfigured recovery = %d body=%s", resp.StatusCode, body)
	}
}

func TestRecoveryOperatorGuidanceIsScopeAware(t *testing.T) {
	cases := []struct {
		action domain.RecoveryAction
		want   string
	}{
		{domain.RecoveryActionResumeFromCheckpoint, "registered executor"},
		{domain.RecoveryActionRetryIdempotentStep, "not independently queried the external provider"},
		{domain.RecoveryActionWaitForDependency, "Wait for the dependency"},
		{domain.RecoveryActionRequireHumanApproval, "explicit approval"},
		{domain.RecoveryActionReconcileExternalState, "verify the external provider directly"},
		{domain.RecoveryActionManualIntervention, "Do not replay automatically"},
		{domain.RecoveryActionRejectRecovery, "No recovery action is available"},
		{domain.RecoveryAction("unexpected"), "External provider state is not verified"},
	}
	for _, tc := range cases {
		if got := recoveryOperatorGuidance(tc.action); !strings.Contains(got, tc.want) {
			t.Errorf("guidance(%q) = %q, want substring %q", tc.action, got, tc.want)
		}
	}
	f := newRecoveryFixture(t)
	owner := f.login(domain.RoleOwner)
	resp, body := owner.get("/recovery/"+f.opID.String(), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("detail = %d", resp.StatusCode)
	}
	for _, want := range []string{
		"Next step and scope",
		"Verification scope and limits",
		"external state not queried",
		"checkpoint-evidence/v1",
		"does not query external providers",
		"Not implemented yet",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("detail page missing scope/guidance text %q", want)
		}
	}
}
