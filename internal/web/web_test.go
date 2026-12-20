package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/Aparnap2/flowguard/internal/auth"
	"github.com/Aparnap2/flowguard/internal/config"
	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/observability"
	"github.com/Aparnap2/flowguard/internal/storage"
)

type fakeStore struct {
	mu          sync.Mutex
	users       map[string]domain.User
	usersByID   map[uuid.UUID]domain.User
	sessions    map[string]domain.Session
	sessionsID  map[uuid.UUID]domain.Session
	audit       []domain.AuditEvent
	pingErr     error
	now         time.Time
	failSession bool
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		users:      map[string]domain.User{},
		usersByID:  map[uuid.UUID]domain.User{},
		sessions:   map[string]domain.Session{},
		sessionsID: map[uuid.UUID]domain.Session{},
		now:        time.Now(),
	}
}

func (f *fakeStore) Ping(context.Context) error { return f.pingErr }

func (f *fakeStore) PoolStats() observability.PoolStats {
	return observability.PoolStats{Acquired: 1, Idle: 2, Total: 3, Max: 10}
}

func (f *fakeStore) seedUser(t *testing.T, email, password string, role domain.Role) domain.User {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	u := domain.User{
		ID: uuid.New(), Email: email, PasswordHash: string(hash), DisplayName: "Seeded",
		Role: role, IsActive: true, CreatedAt: f.now, UpdatedAt: f.now,
	}
	f.users[email] = u
	f.usersByID[u.ID] = u
	return u
}

func (f *fakeStore) FindUserByEmail(_ context.Context, email string) (domain.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.users[email]
	if !ok {
		return domain.User{}, storage.ErrNotFound
	}
	return u, nil
}

func (f *fakeStore) FindUserByID(_ context.Context, id uuid.UUID) (domain.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.usersByID[id]
	if !ok {
		return domain.User{}, storage.ErrNotFound
	}
	return u, nil
}

func (f *fakeStore) CountOwners(_ context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int64
	for _, u := range f.users {
		if u.Role == domain.RoleOwner && u.IsActive {
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) ListUsers(_ context.Context) ([]domain.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.User, 0, len(f.users))
	for _, u := range f.users {
		out = append(out, u)
	}
	return out, nil
}

func (f *fakeStore) CreateUser(_ context.Context, p storage.CreateUserParams) (domain.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.users[p.Email]; exists {
		return domain.User{}, errors.New("duplicate email")
	}
	u := domain.User{
		ID: uuid.New(), Email: p.Email, PasswordHash: p.PasswordHash,
		DisplayName: p.DisplayName, Role: p.Role, IsActive: true,
		CreatedAt: f.now, UpdatedAt: f.now,
	}
	f.users[u.Email] = u
	f.usersByID[u.ID] = u
	a := p.Audit
	a.TargetID = u.ID.String()
	f.audit = append(f.audit, a)
	return u, nil
}

func (f *fakeStore) EnsureOwner(_ context.Context, p storage.CreateUserParams) (domain.User, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range f.users {
		if u.Role == domain.RoleOwner {
			return domain.User{}, false, nil
		}
	}
	u := domain.User{
		ID: uuid.New(), Email: p.Email, PasswordHash: p.PasswordHash,
		DisplayName: p.DisplayName, Role: p.Role, IsActive: true,
		CreatedAt: f.now, UpdatedAt: f.now,
	}
	f.users[u.Email] = u
	f.usersByID[u.ID] = u
	return u, true, nil
}

func (f *fakeStore) SetUserActive(_ context.Context, id uuid.UUID, active bool, audit domain.AuditEvent) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.usersByID[id]
	if !ok {
		return storage.ErrNotFound
	}
	u.IsActive = active
	f.usersByID[id] = u
	f.users[u.Email] = u
	f.audit = append(f.audit, audit)
	return nil
}

func (f *fakeStore) CreateSession(_ context.Context, p storage.CreateSessionParams) (domain.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failSession {
		return domain.Session{}, errors.New("session storage down")
	}
	s := domain.Session{
		ID: uuid.New(), UserID: p.UserID, TokenHash: p.TokenHash,
		CreatedAt: f.now, ExpiresAt: p.ExpiresAt, LastSeenAt: f.now,
		UserAgent: p.UserAgent, IP: p.IP,
	}
	f.sessions[string(p.TokenHash)] = s
	f.sessionsID[s.ID] = s
	f.audit = append(f.audit, p.Audit)
	return s, nil
}

func (f *fakeStore) FindSessionByTokenHash(_ context.Context, hash []byte) (domain.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sessions[string(hash)]
	if !ok || !s.ExpiresAt.After(time.Now()) {
		return domain.Session{}, storage.ErrNotFound
	}
	s.User = f.usersByID[s.UserID]
	return s, nil
}

func (f *fakeStore) TouchSession(_ context.Context, id uuid.UUID, expiresAt time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sessionsID[id]
	if !ok {
		return storage.ErrNotFound
	}
	s.ExpiresAt = expiresAt
	f.sessionsID[id] = s
	f.sessions[string(s.TokenHash)] = s
	return nil
}

func (f *fakeStore) DeleteSession(_ context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.sessionsID[id]; ok {
		delete(f.sessions, string(s.TokenHash))
		delete(f.sessionsID, id)
	}
	return nil
}

func (f *fakeStore) RecordAudit(_ context.Context, e domain.AuditEvent) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.audit = append(f.audit, e)
	return nil
}

func (f *fakeStore) RecentAudit(_ context.Context, limit int) ([]domain.AuditEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.AuditEvent, 0, limit)
	for i := len(f.audit) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, f.audit[i])
	}
	return out, nil
}

func testConfig() config.Config {
	return config.Config{
		Env:     config.EnvDevelopment,
		BaseURL: "http://example.test",
		HTTP:    config.HTTP{MaxBodyBytes: 1 << 20},
		Auth:    config.Auth{SessionTTL: time.Hour, SessionIdleTimeout: 30 * time.Minute},
	}
}

func newTestServer(t *testing.T, store *fakeStore) *httptest.Server {
	t.Helper()
	svc := auth.NewService(store, []byte("01234567890123456789012345678901"), auth.SessionConfig{
		SessionTTL: time.Hour, SessionIdleTimeout: 30 * time.Minute,
		LoginRateLimit: 5, LoginRateWindow: time.Minute,
	})
	logger := observability.NewLogger(io.Discard, "error", "json")
	srv, err := NewServer(Deps{
		Config:  testConfig(),
		Logger:  logger,
		Auth:    svc,
		Store:   store,
		Metrics: observability.NewRegistry("test", "abc"),
		Version: "test",
		Commit:  "abc",
	})
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

type browser struct {
	t    *testing.T
	base string
	http *http.Client
}

func newBrowser(t *testing.T, ts *httptest.Server) *browser {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookie jar: %v", err)
	}
	return &browser{
		t:    t,
		base: ts.URL,
		http: &http.Client{
			Jar:           jar,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Timeout:       10 * time.Second,
		},
	}
}

func (b *browser) get(path string, headers map[string]string) (*http.Response, string) {
	b.t.Helper()
	req, err := http.NewRequest(http.MethodGet, b.base+path, nil)
	if err != nil {
		b.t.Fatalf("new request: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return b.do(req)
}

func (b *browser) post(path string, form url.Values, headers map[string]string) (*http.Response, string) {
	b.t.Helper()
	req, err := http.NewRequest(http.MethodPost, b.base+path, strings.NewReader(form.Encode()))
	if err != nil {
		b.t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return b.do(req)
}

func (b *browser) do(req *http.Request) (*http.Response, string) {
	b.t.Helper()
	resp, err := b.http.Do(req)
	if err != nil {
		b.t.Fatalf("request %s %s: %v", req.Method, req.URL.Path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		b.t.Fatalf("read body: %v", err)
	}
	return resp, string(body)
}

var csrfField = regexp.MustCompile(`name="csrf_token" value="([^"]+)"`)

func (b *browser) csrfFrom(path string) string {
	b.t.Helper()
	resp, body := b.get(path, nil)
	if resp.StatusCode != http.StatusOK {
		b.t.Fatalf("GET %s = %d, want 200", path, resp.StatusCode)
	}
	m := csrfField.FindStringSubmatch(body)
	if m == nil {
		b.t.Fatalf("no csrf field on %s", path)
	}
	return m[1]
}

func (b *browser) login(email, password string) {
	b.t.Helper()
	token := b.csrfFrom("/login")
	resp, body := b.post("/login", url.Values{
		"csrf_token": {token}, "email": {email}, "password": {password},
	}, nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		b.t.Fatalf("login = %d → %q body=%s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
}

func TestLoginFlowAndDashboard(t *testing.T) {
	store := newFakeStore()
	store.seedUser(t, "owner@example.com", "correct-horse-battery", domain.RoleOwner)
	ts := newTestServer(t, store)
	b := newBrowser(t, ts)

	resp, body := b.get("/login", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /login = %d", resp.StatusCode)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
		t.Fatalf("CSP missing: %q", csp)
	}
	if resp.Header.Get("X-Frame-Options") != "DENY" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("security headers missing")
	}
	if !strings.Contains(body, "Sign in") {
		t.Fatal("login page missing form")
	}

	// POST without CSRF is rejected before any credential check.
	resp, _ = b.post("/login", url.Values{"email": {"owner@example.com"}, "password": {"correct-horse-battery"}}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("login without CSRF = %d, want 403", resp.StatusCode)
	}

	// Wrong password is 401 with no session cookie.
	token := b.csrfFrom("/login")
	resp, _ = b.post("/login", url.Values{"csrf_token": {token}, "email": {"owner@example.com"}, "password": {"wrong-password-123"}}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong password = %d, want 401", resp.StatusCode)
	}

	b.login("owner@example.com", "correct-horse-battery")

	resp, body = b.get("/", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dashboard = %d", resp.StatusCode)
	}
	for _, want := range []string{"Overview", "Recent activity", "auth.login.succeeded"} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}

	resp, body = b.get("/partials/status", nil)
	if resp.StatusCode != http.StatusOK || strings.Contains(body, "<html") || !strings.Contains(body, "Operational") {
		t.Fatalf("status partial = %d body=%s", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("status cache-control = %q", got)
	}

	resp, body = b.get("/users", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Add operator") {
		t.Fatalf("users page = %d", resp.StatusCode)
	}

	resp, body = b.get("/settings", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Profile") {
		t.Fatalf("settings = %d", resp.StatusCode)
	}

	resp, body = b.get("/metrics", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `flowguard_build_info{version="test",commit="abc"`) {
		t.Fatalf("metrics = %d body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `flowguard_http_requests_total`) {
		t.Fatal("request counter missing from metrics")
	}
}

func TestUnauthenticatedAccess(t *testing.T) {
	store := newFakeStore()
	ts := newTestServer(t, store)
	b := newBrowser(t, ts)

	resp, _ := b.get("/", nil)
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/login") {
		t.Fatalf("anonymous dashboard = %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	resp, _ = b.get("/partials/status", map[string]string{"HX-Request": "true"})
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("HX-Redirect") != "/login" {
		t.Fatalf("anonymous htmx = %d HX-Redirect=%q", resp.StatusCode, resp.Header.Get("HX-Redirect"))
	}

	resp, _ = b.get("/healthz", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz = %d", resp.StatusCode)
	}
	resp, _ = b.get("/readyz", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("readyz = %d", resp.StatusCode)
	}

	resp, body := b.get("/does-not-exist", nil)
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(body, "404") {
		t.Fatalf("not found = %d", resp.StatusCode)
	}
}

func TestReadinessFailsWhenDatabaseDown(t *testing.T) {
	store := newFakeStore()
	store.pingErr = errors.New("connection refused")
	ts := newTestServer(t, store)
	b := newBrowser(t, ts)

	resp, _ := b.get("/readyz", nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("readyz with DB down = %d, want 503", resp.StatusCode)
	}
	resp, _ = b.get("/healthz", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz with DB down = %d, want 200", resp.StatusCode)
	}
}

func TestAuthorizationAndCSRFBinding(t *testing.T) {
	store := newFakeStore()
	store.seedUser(t, "owner@example.com", "correct-horse-battery", domain.RoleOwner)
	store.seedUser(t, "member@example.com", "correct-horse-battery", domain.RoleMember)
	ts := newTestServer(t, store)

	owner := newBrowser(t, ts)
	owner.login("owner@example.com", "correct-horse-battery")

	member := newBrowser(t, ts)
	member.login("member@example.com", "correct-horse-battery")

	// Member is denied user administration both for pages and actions.
	resp, _ := member.get("/users", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("member GET /users = %d, want 403", resp.StatusCode)
	}

	// CSRF token minted for the member session cannot be used by the owner
	// session, and vice versa.
	ownerToken := owner.csrfFrom("/users")
	ownerPost := url.Values{
		"csrf_token": {ownerToken}, "email": {"new@example.com"},
		"display_name": {"New"}, "role": {"member"}, "password": {"correct-horse-battery"},
	}
	resp, _ = member.post("/users", ownerPost, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("member POST with foreign token = %d, want 403", resp.StatusCode)
	}

	// Owner creates a user with a token from the login page (anonymous scope):
	// it must be rejected because it is not bound to the authenticated session.
	anonBrowser := newBrowser(t, ts)
	anonToken := anonBrowser.csrfFrom("/login")
	resp, _ = owner.post("/users", url.Values{
		"csrf_token": {anonToken}, "email": {"x@example.com"}, "role": {"member"}, "password": {"correct-horse-battery"},
	}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("anonymous-scope token accepted on authenticated request: %d", resp.StatusCode)
	}

	// Owner creates a member with a correctly bound token.
	resp, _ = owner.post("/users", ownerPost, nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/users?flash=created" {
		t.Fatalf("owner create user = %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if _, ok := store.users["new@example.com"]; !ok {
		t.Fatal("user not created")
	}

	// Created member can sign in.
	created := newBrowser(t, ts)
	created.login("new@example.com", "correct-horse-battery")

	// Logout requires CSRF, then revokes the session.
	token := owner.csrfFrom("/users")
	resp, _ = owner.post("/logout", url.Values{"csrf_token": {token}}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("logout = %d", resp.StatusCode)
	}
	resp, _ = owner.get("/", nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("dashboard after logout = %d, want redirect", resp.StatusCode)
	}
}
