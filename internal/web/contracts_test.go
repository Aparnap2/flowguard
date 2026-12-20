package web

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/auth"
	"github.com/Aparnap2/flowguard/internal/contract"
	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/observability"
	"github.com/Aparnap2/flowguard/internal/storage"
)

type fakeContractStore struct {
	contracts map[string]domain.Contract
	versions  map[string][]domain.ContractVersion
	runs      map[string]domain.ContractRun
	runOrder  []string
}

func newFakeContractStore() *fakeContractStore {
	return &fakeContractStore{
		contracts: map[string]domain.Contract{},
		versions:  map[string][]domain.ContractVersion{},
		runs:      map[string]domain.ContractRun{},
	}
}

func (f *fakeContractStore) CreateContract(_ context.Context, p storage.CreateContractParams) (domain.Contract, domain.ContractVersion, error) {
	c := domain.Contract{
		ID: p.ID, Name: p.Name, Description: p.Description, WorkflowExternalID: p.WorkflowExternalID, LatestVersion: 1,
	}
	v := domain.ContractVersion{
		ID: p.VersionID, ContractID: p.ID, Version: 1, Rules: p.Rules, ContentHash: p.ContentHash,
	}
	f.contracts[c.ID.String()] = c
	f.versions[c.ID.String()] = []domain.ContractVersion{v}
	return c, v, nil
}

func (f *fakeContractStore) UpdateContract(_ context.Context, p storage.UpdateContractParams) (domain.Contract, domain.ContractVersion, error) {
	c, ok := f.contracts[p.ContractID.String()]
	if !ok {
		return domain.Contract{}, domain.ContractVersion{}, storage.ErrNotFound
	}
	c.Name = p.Name
	c.Description = p.Description
	c.WorkflowExternalID = p.WorkflowExternalID
	c.LatestVersion++
	v := domain.ContractVersion{
		ID: p.VersionID, ContractID: c.ID, Version: c.LatestVersion, Rules: p.Rules, ContentHash: p.ContentHash,
	}
	f.contracts[c.ID.String()] = c
	f.versions[c.ID.String()] = append([]domain.ContractVersion{v}, f.versions[c.ID.String()]...)
	return c, v, nil
}

func (f *fakeContractStore) DeleteContract(_ context.Context, p storage.DeleteContractParams) error {
	if _, ok := f.contracts[p.ID.String()]; !ok {
		return storage.ErrNotFound
	}
	delete(f.contracts, p.ID.String())
	delete(f.versions, p.ID.String())
	return nil
}

func (f *fakeContractStore) GetContract(_ context.Context, id domainUUID) (domain.Contract, error) {
	c, ok := f.contracts[id.String()]
	if !ok {
		return domain.Contract{}, storage.ErrNotFound
	}
	return c, nil
}

func (f *fakeContractStore) ListContracts(_ context.Context) ([]domain.Contract, error) {
	out := make([]domain.Contract, 0, len(f.contracts))
	for _, c := range f.contracts {
		out = append(out, c)
	}
	return out, nil
}

func (f *fakeContractStore) GetLatestContractVersion(_ context.Context, contractID domainUUID) (domain.ContractVersion, error) {
	vs := f.versions[contractID.String()]
	if len(vs) == 0 {
		return domain.ContractVersion{}, storage.ErrNotFound
	}
	return vs[0], nil
}

func (f *fakeContractStore) ListContractVersions(_ context.Context, contractID domainUUID) ([]domain.ContractVersion, error) {
	return f.versions[contractID.String()], nil
}

func (f *fakeContractStore) CreateContractRun(_ context.Context, p storage.CreateContractRunParams) (domain.ContractRun, error) {
	run := domain.ContractRun{
		ID: p.ID, ContractID: p.ContractID, ContractVersionID: p.ContractVersionID, Version: p.Version,
		Passed: p.Passed, Regression: p.Regression, RegressedFromRunID: p.RegressedFromRunID,
		InputSample: p.InputSample, OutputSample: p.OutputSample, Summary: p.Summary, Results: p.Results,
	}
	f.runs[run.ID.String()] = run
	f.runOrder = append([]string{run.ID.String()}, f.runOrder...)
	return run, nil
}

func (f *fakeContractStore) GetContractRun(_ context.Context, id domainUUID) (domain.ContractRun, error) {
	r, ok := f.runs[id.String()]
	if !ok {
		return domain.ContractRun{}, storage.ErrNotFound
	}
	return r, nil
}

func (f *fakeContractStore) ListContractRuns(_ context.Context, contractID domainUUID, _ int) ([]domain.ContractRun, error) {
	var out []domain.ContractRun
	for _, id := range f.runOrder {
		r := f.runs[id]
		if r.ContractID == contractID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeContractStore) GetLastPassingContractRun(_ context.Context, contractID, versionID domainUUID) (domain.ContractRun, error) {
	for _, id := range f.runOrder {
		r := f.runs[id]
		if r.ContractID == contractID && r.ContractVersionID == versionID && r.Passed {
			return r, nil
		}
	}
	return domain.ContractRun{}, storage.ErrNotFound
}

type domainUUID = uuid.UUID

func newTestServerWithContracts(t *testing.T) (*Server, *fakeStore) {
	t.Helper()
	store := newFakeStore()
	authSvc := auth.NewService(store, []byte("0123456789abcdef0123456789abcdef"), auth.SessionConfig{
		SessionTTL: time.Hour, SessionIdleTimeout: 30 * time.Minute,
		LoginRateLimit: 5, LoginRateWindow: time.Minute,
	})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	contractSvc, err := contract.NewService(newFakeContractStore(), logger)
	if err != nil {
		t.Fatalf("new contract service: %v", err)
	}
	srv, err := NewServer(Deps{
		Config:    testConfig(),
		Logger:    logger,
		Auth:      authSvc,
		Store:     store,
		Metrics:   observability.NewRegistry("test", "test"),
		Contracts: contractSvc,
		Version:   "test",
		Commit:    "test",
	})
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	return srv, store
}

func TestContractsWebFlowAndRoleGating(t *testing.T) {
	srv, store := newTestServerWithContracts(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	store.seedUser(t, "member@example.com", "secret-pass-123", domain.RoleMember)
	store.seedUser(t, "viewer@example.com", "secret-pass-123", domain.RoleViewer)

	// 1. Viewer can view /contracts (empty state) but cannot mutate.
	viewer := newBrowser(t, ts)
	viewer.login("viewer@example.com", "secret-pass-123")
	resp, body := viewer.get("/contracts", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "No workflow contracts yet.") {
		t.Fatalf("viewer /contracts status=%d body=%q", resp.StatusCode, body)
	}
	csrf := viewer.csrfFrom("/contracts")
	form := url.Values{
		"csrf_token": {csrf},
		"name":       {"Blocked"},
		"rules_json": {`[{"id":"r1","kind":"exact","expected":1}]`},
	}
	resp, _ = viewer.post("/contracts", form, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for viewer POST /contracts, got %d", resp.StatusCode)
	}

	// 2. Member can create, run (pass then fail -> regression), and inspect results.
	member := newBrowser(t, ts)
	member.login("member@example.com", "secret-pass-123")
	resp, _ = member.get("/contracts", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("member /contracts status=%d", resp.StatusCode)
	}
	csrf = member.csrfFrom("/contracts")

	// Missing CSRF is rejected.
	resp, _ = member.post("/contracts", url.Values{
		"name": {"No CSRF"}, "rules_json": {`[{"id":"r1","kind":"exact","expected":1}]`},
	}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF, got %d", resp.StatusCode)
	}

	// Invalid rules returns 400 with error banner.
	resp, body = member.post("/contracts", url.Values{
		"csrf_token": {csrf},
		"name":       {"Bad Rules"},
		"rules_json": {`[]`},
	}, nil)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "error-banner") {
		t.Fatalf("expected 400 with error banner, got %d", resp.StatusCode)
	}

	// Valid contract creation redirects to detail page.
	rules := `[{"id":"inv","kind":"business_rule","conditions":[{"path":"total","op":"gt","value":0}]}]`
	csrf = member.csrfFrom("/contracts")
	resp, _ = member.post("/contracts", url.Values{
		"csrf_token": {csrf},
		"name":       {"Order check"},
		"rules_json": {rules},
	}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected 303 on create, got %d", resp.StatusCode)
	}
	detailPath := strings.Split(resp.Header.Get("Location"), "?")[0]

	// Passing run.
	csrf = member.csrfFrom(detailPath)
	resp, _ = member.post(detailPath+"/run", url.Values{
		"csrf_token":  {csrf},
		"output_json": {`{"total":50}`},
	}, nil)
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "contract-run-passed") {
		t.Fatalf("expected passing run redirect, got %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Failing run -> regression banner rendered.
	csrf = member.csrfFrom(detailPath)
	resp, _ = member.post(detailPath+"/run", url.Values{
		"csrf_token":  {csrf},
		"output_json": {`{"total":0}`},
	}, nil)
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "contract-run-failed") {
		t.Fatalf("expected failing run redirect, got %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	runPath := strings.Split(resp.Header.Get("Location"), "?")[0]
	resp, body = member.get(runPath, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "regression-banner") || !strings.Contains(body, "fail") {
		t.Fatalf("expected regression banner on run page, status=%d", resp.StatusCode)
	}

	// Cross-contract run ID manipulation returns 404.
	csrf = member.csrfFrom("/contracts")
	resp, _ = member.post("/contracts", url.Values{
		"csrf_token": {csrf},
		"name":       {"Other contract"},
		"rules_json": {rules},
	}, nil)
	otherPath := strings.Split(resp.Header.Get("Location"), "?")[0]
	runID := runPath[strings.LastIndex(runPath, "/")+1:]
	resp, _ = member.get(otherPath+"/runs/"+runID, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on cross-contract run access, got %d", resp.StatusCode)
	}

	// Viewer cannot call update/run/delete either.
	viewerCSRF := viewer.csrfFrom(detailPath)
	for _, endpoint := range []string{detailPath + "/update", detailPath + "/run", detailPath + "/delete"} {
		resp, _ = viewer.post(endpoint, url.Values{"csrf_token": {viewerCSRF}}, nil)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for viewer POST %s, got %d", endpoint, resp.StatusCode)
		}
	}

	// Missing CSRF rejected on update/run/delete.
	for _, endpoint := range []string{detailPath + "/update", detailPath + "/run", detailPath + "/delete"} {
		resp, _ = member.post(endpoint, url.Values{"name": {"x"}, "rules_json": {rules}, "output_json": {`{}`}}, nil)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 without CSRF for POST %s, got %d", endpoint, resp.StatusCode)
		}
	}

	// Invalid UUID returns 404.
	resp, _ = member.get("/contracts/not-a-uuid", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for malformed contract UUID, got %d", resp.StatusCode)
	}
}
