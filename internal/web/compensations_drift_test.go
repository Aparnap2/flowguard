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
	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/observability"
)

type fakeCompViewStore struct {
	contracts []domain.CompensationContract
	plans     []domain.CompensationPlan
}

func (f *fakeCompViewStore) ListCompensationContracts(context.Context, int) ([]domain.CompensationContract, error) {
	return f.contracts, nil
}
func (f *fakeCompViewStore) ListRecentCompensationPlans(context.Context, int) ([]domain.CompensationPlan, error) {
	return f.plans, nil
}

type fakeDriftViewService struct {
	findings []domain.DriftFinding
	scans    int
}

func (f *fakeDriftViewService) ListOpen(context.Context, int) ([]domain.DriftFinding, error) {
	return f.findings, nil
}
func (f *fakeDriftViewService) Scan(context.Context) (domain.DriftScanSummary, []domain.DriftFinding, error) {
	f.scans++
	return domain.DriftScanSummary{ActiveFindings: len(f.findings), ScannedAt: time.Now().UTC()}, f.findings, nil
}

func TestCompensationsAndDriftRoutesRBACAndCSRF(t *testing.T) {
	store := newFakeStore()
	authSvc := auth.NewService(store, []byte("0123456789abcdef0123456789abcdef"), auth.SessionConfig{
		SessionTTL: time.Hour, SessionIdleTimeout: 30 * time.Minute,
		LoginRateLimit: 10, LoginRateWindow: time.Minute,
	})
	now := time.Now().UTC()
	opID := uuid.New()
	compStore := &fakeCompViewStore{
		contracts: []domain.CompensationContract{{
			ID: uuid.New(), Provider: "stripe", EffectType: "charge.create",
			Version: 1, ActionName: "refund.create", Reversible: true, RequiresApproval: true,
		}},
		plans: []domain.CompensationPlan{{
			ID: uuid.New(), OperationID: opID, ContractVersion: 1,
			IdempotencyKey: "comp-key-1", Status: domain.CompensationProposed,
			ExpiresAt: now.Add(time.Hour), Reason: "duplicate charge review",
		}},
	}
	driftSvc := &fakeDriftViewService{
		findings: []domain.DriftFinding{{
			ID: uuid.New(), Kind: domain.DriftStaleOperation, Severity: domain.SeverityWarning,
			ScopeType: "operation", ScopeID: opID.String(),
			Summary: "operation stuck in unknown > 30m", ThresholdValue: "30m", ObservedValue: "45m",
			LastDetectedAt: now,
		}},
	}

	srv, err := NewServer(Deps{
		Config:        testConfig(),
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:          authSvc,
		Store:         store,
		Metrics:       observability.NewRegistry("test", "test"),
		Compensations: compStore,
		Drift:         driftSvc,
		Version:       "test",
		Commit:        "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	store.seedUser(t, "admin@example.com", "secret-pass-123", domain.RoleAdmin)
	store.seedUser(t, "member@example.com", "secret-pass-123", domain.RoleMember)

	admin := newBrowser(t, ts)
	admin.login("admin@example.com", "secret-pass-123")

	resp, body := admin.get("/compensations", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "refund.create") || !strings.Contains(body, "comp-key-1") {
		t.Fatalf("compensations page unexpected: status=%d", resp.StatusCode)
	}

	resp, body = admin.get("/drift", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "stale_operation") || !strings.Contains(body, "45m / 30m") {
		t.Fatalf("drift page unexpected: status=%d", resp.StatusCode)
	}

	// Member cannot trigger drift scan (403).
	member := newBrowser(t, ts)
	member.login("member@example.com", "secret-pass-123")
	csrf := member.csrfFrom("/drift")
	resp, _ = member.post("/drift/scan", url.Values{"csrf_token": {csrf}}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for member drift scan, got %d", resp.StatusCode)
	}

	// Missing CSRF rejected on admin scan (403).
	resp, _ = admin.post("/drift/scan", url.Values{}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for missing CSRF on drift scan, got %d", resp.StatusCode)
	}

	// Admin scan with valid CSRF redirects (303) and executes Scan().
	adminCSRF := admin.csrfFrom("/drift")
	resp, _ = admin.post("/drift/scan", url.Values{"csrf_token": {adminCSRF}}, nil)
	if resp.StatusCode != http.StatusSeeOther || driftSvc.scans != 1 {
		t.Fatalf("expected 303 and 1 scan, got status=%d scans=%d", resp.StatusCode, driftSvc.scans)
	}
}
