//go:build integration

package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Aparnap2/flowguard/internal/auth"
	"github.com/Aparnap2/flowguard/internal/config"
	"github.com/Aparnap2/flowguard/internal/observability"
	"github.com/Aparnap2/flowguard/internal/storage"
)

func integrationServer(t *testing.T, loginLimit int) (*httptest.Server, *storage.Store, *auth.Service) {
	t.Helper()
	url := os.Getenv("FLOWGUARD_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("FLOWGUARD_TEST_DATABASE_URL not set; run make test-integration")
	}
	ctx := context.Background()
	store, err := storage.New(ctx, config.DB{
		URL:             url,
		MaxConns:        5,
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

	cfg := testConfig()
	cfg.DB.URL = url
	svc := auth.NewService(store, []byte("01234567890123456789012345678901"), auth.SessionConfig{
		SessionTTL: time.Hour, SessionIdleTimeout: 30 * time.Minute,
		LoginRateLimit: loginLimit, LoginRateWindow: time.Minute,
	})
	if _, err := svc.EnsureBootstrap(ctx, "owner@example.com", "correct-horse-battery"); err != nil {
		t.Fatalf("bootstrap owner: %v", err)
	}

	srv, err := NewServer(Deps{
		Config:  cfg,
		Logger:  observability.NewLogger(io.Discard, "error", "json"),
		Auth:    svc,
		Store:   store,
		Metrics: observability.NewRegistry("it", "test"),
		Version: "it",
		Commit:  "test",
	})
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, store, svc
}

func TestIntegrationLoginAuditAndUserLifecycle(t *testing.T) {
	ts, store, _ := integrationServer(t, 20)
	ctx := context.Background()
	b := newBrowser(t, ts)

	if resp, _ := b.get("/readyz", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("readyz = %d", resp.StatusCode)
	}

	b.login("owner@example.com", "correct-horse-battery")

	// Session row and login audit event are durably persisted.
	sessions, err := store.Pool().Query(ctx, "SELECT token_hash FROM sessions")
	if err != nil {
		t.Fatalf("query sessions: %v", err)
	}
	sessionCount := 0
	for sessions.Next() {
		sessionCount++
		var hash []byte
		if err := sessions.Scan(&hash); err != nil {
			t.Fatalf("scan hash: %v", err)
		}
		if len(hash) != 32 {
			t.Fatalf("session hash length = %d, want sha-256 (32)", len(hash))
		}
	}
	sessions.Close()
	if sessionCount != 1 {
		t.Fatalf("sessions = %d, want 1", sessionCount)
	}

	audits, err := store.RecentAudit(ctx, 5)
	if err != nil {
		t.Fatalf("recent audit: %v", err)
	}
	if len(audits) == 0 || audits[0].Action != "auth.login.succeeded" {
		t.Fatalf("latest audit = %+v", audits)
	}

	// Create a user through the HTTP UI.
	token := b.csrfFrom("/users")
	resp, _ := b.post("/users", url.Values{
		"csrf_token": {token}, "email": {"Member@Example.com"},
		"display_name": {"Member"}, "role": {"member"}, "password": {"correct-horse-battery"},
	}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create user = %d", resp.StatusCode)
	}
	member, err := store.FindUserByEmail(ctx, "member@example.com")
	if err != nil {
		t.Fatalf("created user not persisted: %v", err)
	}
	if member.Role != "member" {
		t.Fatalf("role = %q", member.Role)
	}

	// Member signs in but cannot access user administration.
	mb := newBrowser(t, ts)
	mb.login("member@example.com", "correct-horse-battery")
	if resp, _ := mb.get("/users", nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("member /users = %d, want 403", resp.StatusCode)
	}

	// Metrics include request counters after real traffic.
	_, body := b.get("/metrics", nil)
	if !strings.Contains(body, `flowguard_http_requests_total{method="POST",route="/users",status="303"} 1`) {
		t.Fatalf("metrics missing POST /users counter:\n%s", body)
	}

	// Logout revokes the session row.
	resp, _ = b.post("/logout", url.Values{"csrf_token": {b.csrfFrom("/users")}}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("logout = %d", resp.StatusCode)
	}
	var remaining int
	if err := store.Pool().QueryRow(ctx, "SELECT count(*) FROM sessions WHERE user_id = (SELECT id FROM users WHERE email = 'owner@example.com')").Scan(&remaining); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("owner sessions after logout = %d, want 0", remaining)
	}
}

func TestIntegrationRateLimitReturns429(t *testing.T) {
	ts, _, _ := integrationServer(t, 2)
	b := newBrowser(t, ts)
	for i := 0; i < 2; i++ {
		// Each rendered login page rotates the double-submit CSRF cookie.
		token := b.csrfFrom("/login")
		resp, _ := b.post("/login", url.Values{
			"csrf_token": {token}, "email": {"owner@example.com"}, "password": {"wrong-password-123"},
		}, nil)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d, want 401", i+1, resp.StatusCode)
		}
	}
	token := b.csrfFrom("/login")
	resp, body := b.post("/login", url.Values{
		"csrf_token": {token}, "email": {"owner@example.com"}, "password": {"correct-horse-battery"},
	}, nil)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("rate limited attempt = %d, want 429", resp.StatusCode)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("429 response missing Retry-After")
	}
	if !strings.Contains(body, "Too many sign-in attempts") {
		t.Fatal("429 body missing guidance")
	}
}
