package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage"
)

type fakeStore struct {
	users          map[string]domain.User
	usersByID      map[uuid.UUID]domain.User
	sessionsByHash map[string]domain.Session
	sessionsByID   map[uuid.UUID]domain.Session
	audit          []domain.AuditEvent

	now             time.Time
	touches         int
	lastTouchExpiry time.Time
	ensureCreated   bool
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		users:          map[string]domain.User{},
		usersByID:      map[uuid.UUID]domain.User{},
		sessionsByHash: map[string]domain.Session{},
		sessionsByID:   map[uuid.UUID]domain.Session{},
		now:            time.Unix(1_800_000_000, 0),
	}
}

func (f *fakeStore) addUser(t *testing.T, email, password string, role domain.Role, active bool) domain.User {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	u := domain.User{
		ID:           uuid.New(),
		Email:        strings.ToLower(email),
		PasswordHash: string(hash),
		DisplayName:  "Test User",
		Role:         role,
		IsActive:     active,
		CreatedAt:    f.now,
		UpdatedAt:    f.now,
	}
	f.users[u.Email] = u
	f.usersByID[u.ID] = u
	return u
}

func (f *fakeStore) FindUserByEmail(_ context.Context, email string) (domain.User, error) {
	u, ok := f.users[strings.ToLower(email)]
	if !ok {
		return domain.User{}, storage.ErrNotFound
	}
	return u, nil
}

func (f *fakeStore) FindUserByID(_ context.Context, id uuid.UUID) (domain.User, error) {
	u, ok := f.usersByID[id]
	if !ok {
		return domain.User{}, storage.ErrNotFound
	}
	return u, nil
}

func (f *fakeStore) CountOwners(_ context.Context) (int64, error) {
	var n int64
	for _, u := range f.users {
		if u.Role == domain.RoleOwner && u.IsActive {
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) ListUsers(_ context.Context) ([]domain.User, error) {
	out := make([]domain.User, 0, len(f.users))
	for _, u := range f.users {
		out = append(out, u)
	}
	return out, nil
}

func (f *fakeStore) CreateUser(_ context.Context, p storage.CreateUserParams) (domain.User, error) {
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
	a := p.Audit
	a.TargetID = u.ID.String()
	f.audit = append(f.audit, a)
	f.ensureCreated = true
	return u, true, nil
}

func (f *fakeStore) SetUserActive(_ context.Context, id uuid.UUID, active bool, audit domain.AuditEvent) error {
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
	s := domain.Session{
		ID: uuid.New(), UserID: p.UserID, TokenHash: p.TokenHash,
		CreatedAt: f.now, ExpiresAt: p.ExpiresAt, LastSeenAt: f.now,
		UserAgent: p.UserAgent, IP: p.IP,
	}
	f.sessionsByHash[string(p.TokenHash)] = s
	f.sessionsByID[s.ID] = s
	f.audit = append(f.audit, p.Audit)
	if u, ok := f.usersByID[p.UserID]; ok {
		now := f.now
		u.LastLoginAt = &now
		f.usersByID[p.UserID] = u
		f.users[u.Email] = u
	}
	return s, nil
}

func (f *fakeStore) FindSessionByTokenHash(_ context.Context, hash []byte) (domain.Session, error) {
	s, ok := f.sessionsByHash[string(hash)]
	if !ok || !s.ExpiresAt.After(f.now) {
		return domain.Session{}, storage.ErrNotFound
	}
	s.User = f.usersByID[s.UserID]
	return s, nil
}

func (f *fakeStore) TouchSession(_ context.Context, id uuid.UUID, expiresAt time.Time) error {
	s, ok := f.sessionsByID[id]
	if !ok {
		return storage.ErrNotFound
	}
	f.touches++
	f.lastTouchExpiry = expiresAt
	s.ExpiresAt = expiresAt
	s.LastSeenAt = f.now
	f.sessionsByID[id] = s
	f.sessionsByHash[string(s.TokenHash)] = s
	return nil
}

func (f *fakeStore) DeleteSession(_ context.Context, id uuid.UUID) error {
	if s, ok := f.sessionsByID[id]; ok {
		delete(f.sessionsByHash, string(s.TokenHash))
		delete(f.sessionsByID, id)
	}
	return nil
}

func (f *fakeStore) RecordAudit(_ context.Context, e domain.AuditEvent) error {
	f.audit = append(f.audit, e)
	return nil
}

func (f *fakeStore) RecentAudit(_ context.Context, limit int) ([]domain.AuditEvent, error) {
	out := make([]domain.AuditEvent, 0, limit)
	for i := len(f.audit) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, f.audit[i])
	}
	return out, nil
}

func newTestService(store Store, mutate ...func(*SessionConfig)) *Service {
	cfg := SessionConfig{
		SessionTTL:         time.Hour,
		SessionIdleTimeout: 30 * time.Minute,
		LoginRateLimit:     5,
		LoginRateWindow:    time.Minute,
	}
	for _, fn := range mutate {
		fn(&cfg)
	}
	svc := NewService(store, []byte("01234567890123456789012345678901"), cfg)
	svc.now = func() time.Time { return store.(*fakeStore).now }
	svc.random = func(b []byte) error {
		for i := range b {
			b[i] = 0x5a
		}
		return nil
	}
	return svc
}

func TestLoginSuccessStoresOnlyTokenHash(t *testing.T) {
	store := newFakeStore()
	user := store.addUser(t, "Owner@Example.com", "correct-horse-battery", domain.RoleOwner, true)
	svc := newTestService(store)

	res, err := svc.Login(context.Background(), " OWNER@example.com ", "correct-horse-battery", RequestMeta{IP: "203.0.113.9", UserAgent: "test", RequestID: "req-1"})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if res.Token == "" || res.Token == "correct-horse-battery" {
		t.Fatalf("unexpected token %q", res.Token)
	}
	wantHash := sha256.Sum256([]byte(res.Token))
	stored, ok := store.sessionsByHash[string(wantHash[:])]
	if !ok {
		t.Fatal("session not stored under SHA-256 of the token")
	}
	if string(stored.TokenHash) == res.Token {
		t.Fatal("raw token persisted")
	}
	if stored.UserID != user.ID {
		t.Fatalf("session user = %s, want %s", stored.UserID, user.ID)
	}
	last := store.audit[len(store.audit)-1]
	if last.Action != "auth.login.succeeded" || last.ActorUserID == nil || *last.ActorUserID != user.ID {
		t.Fatalf("unexpected audit event: %+v", last)
	}
}

func TestLoginDoesNotEnumerateAccounts(t *testing.T) {
	store := newFakeStore()
	store.addUser(t, "user@example.com", "correct-horse-battery", domain.RoleMember, true)
	svc := newTestService(store)

	_, errWrong := svc.Login(context.Background(), "user@example.com", "wrong-password-123", RequestMeta{IP: "203.0.113.9"})
	_, errUnknown := svc.Login(context.Background(), "nobody@example.com", "wrong-password-123", RequestMeta{IP: "203.0.113.9"})
	if !errors.Is(errWrong, ErrInvalidCredentials) || !errors.Is(errUnknown, ErrInvalidCredentials) {
		t.Fatalf("errors must be indistinguishable: wrong=%v unknown=%v", errWrong, errUnknown)
	}
	if len(store.sessionsByHash) != 0 {
		t.Fatal("session created on failed login")
	}
	reasons := map[string]bool{}
	for _, a := range store.audit {
		if a.Action == "auth.login.failed" {
			reasons[string(a.Metadata)] = true
		}
	}
	if !strings.Contains(string(store.audit[len(store.audit)-2].Metadata), "bad_password") {
		t.Fatalf("expected bad_password audit, got %s", store.audit[len(store.audit)-2].Metadata)
	}
	if !strings.Contains(string(store.audit[len(store.audit)-1].Metadata), "unknown_user") {
		t.Fatalf("expected unknown_user audit, got %s", store.audit[len(store.audit)-1].Metadata)
	}
	_ = reasons
}

func TestLoginRejectsInactiveUser(t *testing.T) {
	store := newFakeStore()
	store.addUser(t, "gone@example.com", "correct-horse-battery", domain.RoleMember, false)
	svc := newTestService(store)

	_, err := svc.Login(context.Background(), "gone@example.com", "correct-horse-battery", RequestMeta{IP: "203.0.113.9"})
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("err = %v", err)
	}
	if len(store.sessionsByHash) != 0 {
		t.Fatal("session created for inactive user")
	}
}

func TestLoginRateLimited(t *testing.T) {
	store := newFakeStore()
	store.addUser(t, "user@example.com", "correct-horse-battery", domain.RoleMember, true)
	svc := newTestService(store, func(c *SessionConfig) { c.LoginRateLimit = 2 })

	meta := RequestMeta{IP: "203.0.113.9"}
	for i := 0; i < 2; i++ {
		if _, err := svc.Login(context.Background(), "user@example.com", "wrong-password-123", meta); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d err = %v", i, err)
		}
	}
	if _, err := svc.Login(context.Background(), "user@example.com", "correct-horse-battery", meta); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("third attempt err = %v, want ErrRateLimited", err)
	}
}

func TestAuthenticateSlidesExpiryWithinAbsoluteCap(t *testing.T) {
	store := newFakeStore()
	store.addUser(t, "user@example.com", "correct-horse-battery", domain.RoleMember, true)
	svc := newTestService(store)
	res, err := svc.Login(context.Background(), "user@example.com", "correct-horse-battery", RequestMeta{IP: "203.0.113.9"})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if _, err := svc.Authenticate(context.Background(), res.Token); err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	if store.touches != 0 {
		t.Fatal("fresh session should not be touched immediately")
	}
	store.now = store.now.Add(2 * time.Minute)
	session, err := svc.Authenticate(context.Background(), res.Token)
	if err != nil {
		t.Fatalf("authenticate after idle: %v", err)
	}
	if store.touches != 1 {
		t.Fatalf("touches = %d, want 1", store.touches)
	}
	wantExpiry := store.now.Add(30 * time.Minute)
	if !store.lastTouchExpiry.Equal(wantExpiry) {
		t.Fatalf("new expiry = %s, want %s", store.lastTouchExpiry, wantExpiry)
	}

	// Near absolute expiry the idle sliding must be capped at createdAt + TTL.
	fresh, err := svc.Login(context.Background(), "user@example.com", "correct-horse-battery", RequestMeta{IP: "203.0.113.10"})
	if err != nil {
		t.Fatalf("second login: %v", err)
	}
	store.now = fresh.Session.CreatedAt.Add(59 * time.Minute)
	session, err = svc.Authenticate(context.Background(), fresh.Token)
	if err != nil {
		t.Fatalf("authenticate near cap: %v", err)
	}
	absolute := fresh.Session.CreatedAt.Add(time.Hour)
	if !session.ExpiresAt.Equal(absolute) {
		t.Fatalf("expiry = %s, want absolute cap %s", session.ExpiresAt, absolute)
	}
}

func TestAuthenticateRejectsExpiredAndInactive(t *testing.T) {
	store := newFakeStore()
	user := store.addUser(t, "user@example.com", "correct-horse-battery", domain.RoleMember, true)
	svc := newTestService(store)
	res, err := svc.Login(context.Background(), "user@example.com", "correct-horse-battery", RequestMeta{IP: "203.0.113.9"})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if _, err := svc.Authenticate(context.Background(), "not-a-token"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("bogus token err = %v", err)
	}

	u := store.usersByID[user.ID]
	u.IsActive = false
	store.usersByID[user.ID] = u
	if _, err := svc.Authenticate(context.Background(), res.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("inactive user err = %v", err)
	}
	u.IsActive = true
	store.usersByID[user.ID] = u
	store.now = store.now.Add(2 * time.Hour)
	if _, err := svc.Authenticate(context.Background(), res.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expired session err = %v", err)
	}
}

func TestLogoutDeletesSession(t *testing.T) {
	store := newFakeStore()
	store.addUser(t, "user@example.com", "correct-horse-battery", domain.RoleMember, true)
	svc := newTestService(store)
	res, _ := svc.Login(context.Background(), "user@example.com", "correct-horse-battery", RequestMeta{IP: "203.0.113.9"})
	if err := svc.Logout(context.Background(), res.Session, RequestMeta{IP: "203.0.113.9", RequestID: "r"}); err != nil {
		t.Fatalf("logout: %v", err)
	}
	if _, err := svc.Authenticate(context.Background(), res.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("session survived logout: %v", err)
	}
}

func TestCreateUserAuthorization(t *testing.T) {
	store := newFakeStore()
	owner := store.addUser(t, "owner@example.com", "correct-horse-battery", domain.RoleOwner, true)
	admin := store.addUser(t, "admin@example.com", "correct-horse-battery", domain.RoleAdmin, true)
	viewer := store.addUser(t, "viewer@example.com", "correct-horse-battery", domain.RoleViewer, true)
	svc := newTestService(store)

	if _, err := svc.CreateUser(context.Background(), viewer, "new@example.com", "New", "correct-horse-battery", domain.RoleMember, RequestMeta{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer create err = %v", err)
	}
	if _, err := svc.CreateUser(context.Background(), admin, "new@example.com", "New", "correct-horse-battery", domain.RoleOwner, RequestMeta{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("admin creating owner err = %v", err)
	}
	if _, err := svc.CreateUser(context.Background(), owner, "not-an-email", "New", "correct-horse-battery", domain.RoleMember, RequestMeta{}); !errors.Is(err, ErrInvalidEmail) {
		t.Fatalf("bad email err = %v", err)
	}
	if _, err := svc.CreateUser(context.Background(), owner, "new@example.com", "New", "short", domain.RoleMember, RequestMeta{}); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("weak password err = %v", err)
	}
	created, err := svc.CreateUser(context.Background(), admin, "New@Example.com", "New Person", "correct-horse-battery", domain.RoleMember, RequestMeta{IP: "203.0.113.9"})
	if err != nil {
		t.Fatalf("admin create member: %v", err)
	}
	if created.Role != domain.RoleMember || created.Email != "new@example.com" {
		t.Fatalf("unexpected created user: %+v", created)
	}
	last := store.audit[len(store.audit)-1]
	if last.Action != "user.created" || last.TargetID != created.ID.String() || last.ActorUserID == nil || *last.ActorUserID != admin.ID {
		t.Fatalf("unexpected audit: %+v", last)
	}
}

func TestSetUserActiveGuards(t *testing.T) {
	store := newFakeStore()
	owner := store.addUser(t, "owner@example.com", "correct-horse-battery", domain.RoleOwner, true)
	admin := store.addUser(t, "admin@example.com", "correct-horse-battery", domain.RoleAdmin, true)
	member := store.addUser(t, "member@example.com", "correct-horse-battery", domain.RoleMember, true)
	viewer := store.addUser(t, "viewer@example.com", "correct-horse-battery", domain.RoleViewer, true)
	svc := newTestService(store)

	if err := svc.SetUserActive(context.Background(), viewer, member.ID, false, RequestMeta{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer err = %v", err)
	}
	if err := svc.SetUserActive(context.Background(), owner, owner.ID, false, RequestMeta{}); !errors.Is(err, ErrSelfModification) {
		t.Fatalf("self disable err = %v", err)
	}
	if err := svc.SetUserActive(context.Background(), admin, owner.ID, false, RequestMeta{}); !errors.Is(err, ErrLastOwner) {
		t.Fatalf("last owner err = %v", err)
	}
	if err := svc.SetUserActive(context.Background(), admin, member.ID, false, RequestMeta{IP: "203.0.113.9"}); err != nil {
		t.Fatalf("disable member: %v", err)
	}
	if store.usersByID[member.ID].IsActive {
		t.Fatal("member still active")
	}
	last := store.audit[len(store.audit)-1]
	if last.Action != "user.deactivated" {
		t.Fatalf("audit action = %q", last.Action)
	}
}

func TestEnsureBootstrapCreatesOnlyOnce(t *testing.T) {
	store := newFakeStore()
	svc := newTestService(store)

	created, err := svc.EnsureBootstrap(context.Background(), "owner@example.com", "correct-horse-battery")
	if err != nil || !created {
		t.Fatalf("first bootstrap: created=%v err=%v", created, err)
	}
	created, err = svc.EnsureBootstrap(context.Background(), "other@example.com", "correct-horse-battery")
	if err != nil || created {
		t.Fatalf("second bootstrap: created=%v err=%v", created, err)
	}
	if len(store.users) != 1 {
		t.Fatalf("users = %d, want 1", len(store.users))
	}
	if _, err := svc.EnsureBootstrap(context.Background(), "", ""); err != nil {
		t.Fatalf("empty bootstrap should be a no-op: %v", err)
	}
	if _, err := NewService(newFakeStore(), []byte("01234567890123456789012345678901"), SessionConfig{SessionTTL: time.Hour, SessionIdleTimeout: time.Minute}).EnsureBootstrap(context.Background(), "a@b.co", "short"); err == nil {
		t.Fatal("weak bootstrap password accepted")
	}
}
