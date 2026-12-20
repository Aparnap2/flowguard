package n8n

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/secret"
	"github.com/Aparnap2/flowguard/internal/storage"
)

type fakeStore struct {
	instances map[uuid.UUID]domain.N8NInstance
	byURL     map[string]uuid.UUID
	workflows []domain.N8NWorkflow
	execs     []domain.N8NExecution
	audits    []domain.AuditEvent
	syncCalls int
	createErr error
}

func newFakeStore() *fakeStore {
	return &fakeStore{instances: map[uuid.UUID]domain.N8NInstance{}, byURL: map[string]uuid.UUID{}}
}

func (f *fakeStore) CreateInstance(_ context.Context, p storage.CreateInstanceParams) (domain.N8NInstance, error) {
	if f.createErr != nil {
		return domain.N8NInstance{}, f.createErr
	}
	inst := domain.N8NInstance{
		ID: p.ID, Name: p.Name, BaseURL: p.BaseURL, APIKeyCiphertext: p.APIKeyCiphertext,
		Status: p.Status, CreatedBy: p.CreatedBy, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	f.instances[p.ID] = inst
	f.byURL[p.BaseURL] = p.ID
	f.audits = append(f.audits, p.Audit)
	return inst, nil
}

func (f *fakeStore) ListInstances(context.Context) ([]domain.N8NInstance, error) {
	out := make([]domain.N8NInstance, 0, len(f.instances))
	for _, inst := range f.instances {
		out = append(out, inst)
	}
	return out, nil
}

func (f *fakeStore) GetInstance(_ context.Context, id uuid.UUID) (domain.N8NInstance, error) {
	inst, ok := f.instances[id]
	if !ok {
		return domain.N8NInstance{}, storage.ErrNotFound
	}
	return inst, nil
}

func (f *fakeStore) FindInstanceByBaseURL(_ context.Context, baseURL string) (domain.N8NInstance, error) {
	id, ok := f.byURL[baseURL]
	if !ok {
		return domain.N8NInstance{}, storage.ErrNotFound
	}
	return f.instances[id], nil
}

func (f *fakeStore) UpdateInstanceStatus(_ context.Context, id uuid.UUID, status domain.InstanceStatus, lastError string) error {
	inst, ok := f.instances[id]
	if !ok {
		return storage.ErrNotFound
	}
	inst.Status = status
	inst.LastError = lastError
	now := time.Now()
	inst.LastCheckedAt = &now
	f.instances[id] = inst
	return nil
}

func (f *fakeStore) SyncInstance(_ context.Context, p storage.SyncInstanceParams) error {
	f.syncCalls++
	f.workflows = p.Workflows
	f.execs = p.Executions
	inst := f.instances[p.InstanceID]
	now := time.Now()
	inst.LastSyncedAt = &now
	f.instances[p.InstanceID] = inst
	return nil
}

func (f *fakeStore) DeleteInstance(_ context.Context, p storage.DeleteInstanceParams) error {
	delete(f.instances, p.ID)
	f.audits = append(f.audits, p.Audit)
	return nil
}

func (f *fakeStore) ListWorkflowsByInstance(context.Context, uuid.UUID) ([]domain.N8NWorkflow, error) {
	return f.workflows, nil
}

func (f *fakeStore) ListExecutionsByInstance(context.Context, uuid.UUID) ([]domain.N8NExecution, error) {
	return f.execs, nil
}

type fakeClient struct {
	pingErr       error
	workflowPages []Page[Workflow]
	execPages     []Page[Execution]
	workflowCalls int
	execCalls     int
	lastExec      ListExecutionsParams
	lastWorkflow  ListWorkflowsParams
}

func (c *fakeClient) Ping(context.Context) error { return c.pingErr }

func (c *fakeClient) ListWorkflows(_ context.Context, p ListWorkflowsParams) (Page[Workflow], error) {
	c.lastWorkflow = p
	if c.workflowCalls >= len(c.workflowPages) {
		return Page[Workflow]{}, nil
	}
	page := c.workflowPages[c.workflowCalls]
	c.workflowCalls++
	return page, nil
}

func (c *fakeClient) ListExecutions(_ context.Context, p ListExecutionsParams) (Page[Execution], error) {
	c.lastExec = p
	if c.execCalls >= len(c.execPages) {
		return Page[Execution]{}, nil
	}
	page := c.execPages[c.execCalls]
	c.execCalls++
	return page, nil
}

func testBox(t *testing.T) *secret.Box {
	t.Helper()
	box, err := secret.New([]byte(strings.Repeat("k", secret.KeySize)))
	if err != nil {
		t.Fatalf("secret box: %v", err)
	}
	return box
}

func newTestService(t *testing.T, store Store, client APIClient, opts ...ServiceOption) *Service {
	t.Helper()
	opts = append([]ServiceOption{WithClientFactory(func(_, _ string) (APIClient, error) { return client, nil })}, opts...)
	svc, err := NewService(store, testBox(t), nil, opts...)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	return svc
}

func TestRegisterNormalizesAndSealsKey(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	svc := newTestService(t, store, &fakeClient{})
	actorID := uuid.New()

	inst, err := svc.Register(context.Background(), Actor{UserID: &actorID, IP: "203.0.113.5", RequestID: "req-1"},
		" Local n8n ", "HTTP://127.0.0.1:5678/", "super-secret-key")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if inst.BaseURL != "http://127.0.0.1:5678" {
		t.Fatalf("base URL = %q", inst.BaseURL)
	}
	if string(inst.APIKeyCiphertext) == "super-secret-key" || strings.Contains(string(inst.APIKeyCiphertext), "super-secret-key") {
		t.Fatal("API key stored in plaintext")
	}
	if len(store.audits) != 1 || store.audits[0].Action != "n8n.instance.created" {
		t.Fatalf("audit = %+v", store.audits)
	}
	plaintext, err := svc.box.Open(inst.APIKeyCiphertext, instanceAAD(inst.ID))
	if err != nil || string(plaintext) != "super-secret-key" {
		t.Fatalf("sealed key did not round-trip: %v", err)
	}
	// AAD binds the ciphertext to this instance ID.
	if _, err := svc.box.Open(inst.APIKeyCiphertext, instanceAAD(uuid.New())); !errors.Is(err, secret.ErrAuthentication) {
		t.Fatalf("ciphertext opened with wrong AAD: %v", err)
	}
}

func TestRegisterValidation(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	svc := newTestService(t, store, &fakeClient{})
	ctx := context.Background()

	if _, err := svc.Register(ctx, Actor{}, "", "http://x", "k"); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("empty name = %v", err)
	}
	if _, err := svc.Register(ctx, Actor{}, "n", "ftp://x", "k"); !errors.Is(err, ErrInvalidInstanceURL) {
		t.Fatalf("bad scheme = %v", err)
	}
	if _, err := svc.Register(ctx, Actor{}, "n", "http://x", "  "); !errors.Is(err, ErrInvalidAPIKey) {
		t.Fatalf("empty key = %v", err)
	}
	if _, err := svc.Register(ctx, Actor{}, "n", "http://x", "line\nbreak"); !errors.Is(err, ErrInvalidAPIKey) {
		t.Fatalf("multiline key = %v", err)
	}

	if _, err := svc.Register(ctx, Actor{}, "n", "http://x", "k"); err != nil {
		t.Fatalf("first register: %v", err)
	}
	if _, err := svc.Register(ctx, Actor{}, "n", "http://x/", "k"); !errors.Is(err, ErrInstanceExists) {
		t.Fatalf("duplicate = %v", err)
	}
}

func TestRegisterMapsUniqueViolationRace(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	store.createErr = &pgconn.PgError{Code: "23505"}
	svc := newTestService(t, store, &fakeClient{})
	_, err := svc.Register(context.Background(), Actor{}, "n", "http://race", "k")
	if !errors.Is(err, ErrInstanceExists) {
		t.Fatalf("race error = %v", err)
	}
}

func TestRegisterWithoutEncryption(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	svc, err := NewService(store, nil, nil)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, err := svc.Register(context.Background(), Actor{}, "n", "http://x", "k"); !errors.Is(err, ErrEncryptionUnavailable) {
		t.Fatalf("error = %v", err)
	}
}

func TestTestConnectionStatuses(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		err    error
		status domain.InstanceStatus
	}{
		{"success", nil, domain.InstanceStatusConnected},
		{"unauthorized", &APIError{StatusCode: 401, Message: "Unauthorized"}, domain.InstanceStatusAuthFailed},
		{"forbidden", &APIError{StatusCode: 403, Message: "Forbidden"}, domain.InstanceStatusAuthFailed},
		{"not found", &APIError{StatusCode: 404, Message: "Not Found"}, domain.InstanceStatusIncompatible},
		{"server", &APIError{StatusCode: 502, Message: "Bad Gateway"}, domain.InstanceStatusUnreachable},
		{"network", errors.New("dial tcp: connection refused"), domain.InstanceStatusUnreachable},
		{"ssrf", ErrBlockedAddress, domain.InstanceStatusUnreachable},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := newFakeStore()
			client := &fakeClient{pingErr: tc.err}
			svc := newTestService(t, store, client)
			inst, err := svc.Register(context.Background(), Actor{}, "n", "http://x", "k")
			if err != nil {
				t.Fatalf("register: %v", err)
			}
			got, err := svc.TestConnection(context.Background(), inst.ID)
			if err != nil {
				t.Fatalf("test connection: %v", err)
			}
			if got.Status != tc.status {
				t.Fatalf("status = %q, want %q", got.Status, tc.status)
			}
			if tc.err != nil && got.LastError == "" {
				t.Fatal("failure not recorded")
			}
			if tc.err == nil && got.LastError != "" {
				t.Fatalf("unexpected error recorded: %q", got.LastError)
			}
			if got.LastCheckedAt == nil {
				t.Fatal("last_checked_at not recorded")
			}
		})
	}
}

func TestSyncPaginatesAndUsesOverlapWindow(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	lastSync := now.Add(-time.Hour)
	client := &fakeClient{
		workflowPages: []Page[Workflow]{
			{Data: []Workflow{{ID: "wf-1", Name: "Healthy", Active: true, ActiveVersionID: ptrID("av")}}, NextCursor: "next-w"},
			{Data: []Workflow{{ID: "wf-2", Name: "Broken"}}, NextCursor: ""},
		},
		execPages: []Page[Execution]{
			{Data: []Execution{{ID: "177", WorkflowID: "wf-1", Status: ExecutionStatusSuccess, Mode: "webhook", Finished: true, StartedAt: &now}}, NextCursor: "next-e"},
			{Data: []Execution{{ID: "176", WorkflowID: "wf-1", Status: ExecutionStatusCrashed}}, NextCursor: ""},
		},
	}
	svc := newTestService(t, store, client, WithClock(func() time.Time { return now }), WithSyncLimits(50, 10, 24*time.Hour, 10*time.Minute))

	inst, err := svc.Register(context.Background(), Actor{}, "n", "http://x", "k")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	stored := store.instances[inst.ID]
	stored.LastSyncedAt = &lastSync
	store.instances[inst.ID] = stored

	res, err := svc.Sync(context.Background(), inst.ID)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if res.Workflows != 2 || res.Executions != 2 {
		t.Fatalf("result = %+v", res)
	}
	wantFrom := lastSync.Add(-10 * time.Minute)
	if !res.WindowFrom.Equal(wantFrom) {
		t.Fatalf("window from = %v, want %v", res.WindowFrom, wantFrom)
	}
	if client.lastExec.StartedAfter == nil || !client.lastExec.StartedAfter.Equal(wantFrom) {
		t.Fatalf("executions startedAfter = %v", client.lastExec.StartedAfter)
	}
	if client.workflowCalls != 2 || client.execCalls != 2 {
		t.Fatalf("calls = %d/%d", client.workflowCalls, client.execCalls)
	}
	if len(store.workflows) != 2 || store.workflows[0].ExternalID != "wf-1" || store.workflows[0].ActiveVersionID != "av" {
		t.Fatalf("stored workflows = %+v", store.workflows)
	}
	if len(store.execs) != 2 || store.execs[0].Status != "success" || !store.execs[0].Finished {
		t.Fatalf("stored executions = %+v", store.execs)
	}
	if store.instances[inst.ID].Status != domain.InstanceStatusConnected {
		t.Fatalf("status = %q", store.instances[inst.ID].Status)
	}
}

func TestSyncUsesInitialWindowWithoutHistory(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	client := &fakeClient{}
	svc := newTestService(t, store, client, WithClock(func() time.Time { return now }))
	inst, _ := svc.Register(context.Background(), Actor{}, "n", "http://x", "k")
	if _, err := svc.Sync(context.Background(), inst.ID); err != nil {
		t.Fatalf("sync: %v", err)
	}
	want := now.Add(-24 * time.Hour)
	if client.lastExec.StartedAfter == nil || !client.lastExec.StartedAfter.Equal(want) {
		t.Fatalf("startedAfter = %v, want %v", client.lastExec.StartedAfter, want)
	}
	if client.lastExec.Limit != 100 {
		t.Fatalf("limit = %d", client.lastExec.Limit)
	}
}

func TestSyncRecordsFailureStatus(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	client := &fakeClient{workflowPages: []Page[Workflow]{{}}}
	client.pingErr = nil
	svc := newTestService(t, store, client)
	inst, _ := svc.Register(context.Background(), Actor{}, "n", "http://x", "super-secret-key")

	// A failing execution page surfaces the error and records the status.
	failing := &failingClient{workflowPage: Page[Workflow]{}, execErr: &APIError{StatusCode: 401, Message: "Unauthorized"}}
	svc.newClient = func(_, _ string) (APIClient, error) { return failing, nil }
	if _, err := svc.Sync(context.Background(), inst.ID); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("sync error = %v", err)
	}
	if store.instances[inst.ID].Status != domain.InstanceStatusAuthFailed {
		t.Fatalf("status = %q", store.instances[inst.ID].Status)
	}
	if last := store.instances[inst.ID].LastError; last == "" || strings.Contains(last, "super-secret-key") {
		t.Fatalf("stored error = %q", last)
	}
}

func TestSyncRejectsTooManyPages(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	client := &fakeClient{workflowPages: []Page[Workflow]{{NextCursor: "a"}, {NextCursor: "b"}}}
	svc := newTestService(t, store, client, WithSyncLimits(10, 2, time.Hour, 0))
	inst, _ := svc.Register(context.Background(), Actor{}, "n", "http://x", "k")
	if _, err := svc.Sync(context.Background(), inst.ID); !errors.Is(err, ErrSyncIncomplete) {
		t.Fatalf("error = %v, want ErrSyncIncomplete", err)
	}
}

func TestViewAndDelete(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	svc := newTestService(t, store, &fakeClient{})
	inst, _ := svc.Register(context.Background(), Actor{}, "n", "http://x", "k")
	view, err := svc.View(context.Background(), inst.ID)
	if err != nil || view.Instance.ID != inst.ID {
		t.Fatalf("view: %+v err=%v", view, err)
	}
	if err := svc.Delete(context.Background(), Actor{}, inst.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := svc.Get(context.Background(), inst.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("get after delete = %v", err)
	}
	if store.audits[len(store.audits)-1].Action != "n8n.instance.deleted" {
		t.Fatalf("audit = %+v", store.audits)
	}
}

func TestSanitizeError(t *testing.T) {
	t.Parallel()
	if got := SanitizeError(nil); got != "" {
		t.Fatalf("nil = %q", got)
	}
	long := errors.New(strings.Repeat("x", 700) + "\nsecond line")
	got := SanitizeError(long)
	if len(got) != 500 || strings.Contains(got, "\n") {
		t.Fatalf("sanitized len=%d %q", len(got), got[:20])
	}
}

func TestNormalizeBaseURL(t *testing.T) {
	t.Parallel()
	ok := map[string]string{
		"http://127.0.0.1:5678":        "http://127.0.0.1:5678",
		"HTTP://LocalHost:5678/":       "http://localhost:5678",
		"https://n8n.example.com/sub/": "https://n8n.example.com/sub",
	}
	for in, want := range ok {
		got, err := NormalizeBaseURL(in)
		if err != nil || got != want {
			t.Errorf("NormalizeBaseURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "n8n", "ftp://x", "http://", "http://user:pass@x", "http://x/?a=1", "http://x/#f"} {
		if _, err := NormalizeBaseURL(in); !errors.Is(err, ErrInvalidInstanceURL) {
			t.Errorf("NormalizeBaseURL(%q) error = %v", in, err)
		}
	}
}

type failingClient struct {
	workflowPage Page[Workflow]
	execErr      error
}

func (c *failingClient) Ping(context.Context) error { return nil }
func (c *failingClient) ListWorkflows(context.Context, ListWorkflowsParams) (Page[Workflow], error) {
	return c.workflowPage, nil
}
func (c *failingClient) ListExecutions(context.Context, ListExecutionsParams) (Page[Execution], error) {
	return Page[Execution]{}, c.execErr
}

func ptrID(id ID) *ID { return &id }
