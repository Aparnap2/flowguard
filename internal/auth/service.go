// Package auth implements authentication, sessions, CSRF protection, login
// throttling and authorization. It depends on a narrow persistence interface so
// unit tests run without a database.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage"
)

// Cookie and header names.
const (
	SessionCookieName = "fg_session"
	CSRFCookieName    = "fg_csrf"
	CSRFHeaderName    = "X-CSRF-Token"
	CSRFFormField     = "csrf_token"
)

// Service errors.
var (
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrRateLimited        = errors.New("too many attempts")
	ErrUnauthenticated    = errors.New("not authenticated")
	ErrForbidden          = errors.New("forbidden")
	ErrLastOwner          = errors.New("cannot deactivate the last owner")
	ErrSelfModification   = errors.New("cannot modify your own account this way")
	ErrInvalidEmail       = errors.New("invalid email address")
	ErrInvalidRole        = errors.New("invalid role")
)

// Store is the persistence surface authentication needs.
type Store interface {
	FindUserByEmail(ctx context.Context, email string) (domain.User, error)
	FindUserByID(ctx context.Context, id uuid.UUID) (domain.User, error)
	CountOwners(ctx context.Context) (int64, error)
	ListUsers(ctx context.Context) ([]domain.User, error)
	CreateUser(ctx context.Context, p storage.CreateUserParams) (domain.User, error)
	EnsureOwner(ctx context.Context, p storage.CreateUserParams) (domain.User, bool, error)
	SetUserActive(ctx context.Context, id uuid.UUID, active bool, audit domain.AuditEvent) error
	CreateSession(ctx context.Context, p storage.CreateSessionParams) (domain.Session, error)
	FindSessionByTokenHash(ctx context.Context, hash []byte) (domain.Session, error)
	TouchSession(ctx context.Context, id uuid.UUID, expiresAt time.Time) error
	DeleteSession(ctx context.Context, id uuid.UUID) error
	RecordAudit(ctx context.Context, e domain.AuditEvent) error
	RecentAudit(ctx context.Context, limit int) ([]domain.AuditEvent, error)
}

// RequestMeta carries request-scoped context for auditing.
type RequestMeta struct {
	IP        string
	UserAgent string
	RequestID string
}

// LoginResult is a successful authentication.
type LoginResult struct {
	Token   string
	Session domain.Session
	User    domain.User
}

// Service coordinates authentication and account management.
type Service struct {
	store         Store
	csrf          *CSRF
	limiter       *RateLimiter
	sessionTTL    time.Duration
	idleTimeout   time.Duration
	secureCookies bool
	now           func() time.Time
	random        func([]byte) error
}

// NewService builds the authentication service.
func NewService(store Store, sessionSecret []byte, cfg SessionConfig) *Service {
	s := &Service{
		store:         store,
		csrf:          NewCSRF(sessionSecret, cfg.SessionTTL),
		limiter:       NewRateLimiter(cfg.LoginRateLimit, cfg.LoginRateWindow),
		sessionTTL:    cfg.SessionTTL,
		idleTimeout:   cfg.SessionIdleTimeout,
		secureCookies: cfg.SecureCookies,
		now:           time.Now,
		random:        func(b []byte) error { _, err := rand.Read(b); return err },
	}
	return s
}

// SessionConfig configures session lifetimes and login throttling.
type SessionConfig struct {
	SessionTTL         time.Duration
	SessionIdleTimeout time.Duration
	LoginRateLimit     int
	LoginRateWindow    time.Duration
	SecureCookies      bool
}

// Login verifies credentials, applies throttling and creates a session.
func (s *Service) Login(ctx context.Context, email, password string, meta RequestMeta) (LoginResult, error) {
	email = normalizeEmail(email)
	ipKey := "ip:" + meta.IP
	emailKey := "email:" + email

	if !s.limiter.Allow(ipKey) || !s.limiter.Allow(emailKey) {
		s.auditFailure(ctx, nil, meta, "rate_limited")
		return LoginResult{}, ErrRateLimited
	}
	if email == "" || password == "" {
		s.auditFailure(ctx, nil, meta, "missing_credentials")
		return LoginResult{}, ErrInvalidCredentials
	}

	user, err := s.store.FindUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			burnPasswordCheck(password)
			s.auditFailure(ctx, nil, meta, "unknown_user")
			return LoginResult{}, ErrInvalidCredentials
		}
		return LoginResult{}, fmt.Errorf("look up user: %w", err)
	}
	if !VerifyPassword(user.PasswordHash, password) {
		s.auditFailure(ctx, &user.ID, meta, "bad_password")
		return LoginResult{}, ErrInvalidCredentials
	}
	if !user.IsActive {
		s.auditFailure(ctx, &user.ID, meta, "inactive")
		return LoginResult{}, ErrInvalidCredentials
	}

	tokenBytes := make([]byte, 32)
	if err := s.random(tokenBytes); err != nil {
		return LoginResult{}, fmt.Errorf("generate session token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(tokenBytes)
	hash := sha256.Sum256([]byte(token))
	expiresAt := s.now().Add(s.sessionTTL)

	session, err := s.store.CreateSession(ctx, storage.CreateSessionParams{
		UserID:    user.ID,
		TokenHash: hash[:],
		ExpiresAt: expiresAt,
		UserAgent: meta.UserAgent,
		IP:        meta.IP,
		Audit: domain.AuditEvent{
			ActorUserID: &user.ID,
			Action:      "auth.login.succeeded",
			TargetType:  "user",
			TargetID:    user.ID.String(),
			IP:          meta.IP,
			RequestID:   meta.RequestID,
			Metadata:    storage.MarshalMetadata(map[string]any{"role": string(user.Role)}),
		},
	})
	if err != nil {
		return LoginResult{}, fmt.Errorf("create session: %w", err)
	}
	s.limiter.Reset(emailKey)
	session.User = user
	return LoginResult{Token: token, Session: session, User: user}, nil
}

// Authenticate resolves a cookie token to an active session, extending the
// sliding expiry at most once per minute.
func (s *Service) Authenticate(ctx context.Context, token string) (domain.Session, error) {
	if token == "" {
		return domain.Session{}, ErrUnauthenticated
	}
	hash := sha256.Sum256([]byte(token))
	session, err := s.store.FindSessionByTokenHash(ctx, hash[:])
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return domain.Session{}, ErrUnauthenticated
		}
		return domain.Session{}, fmt.Errorf("resolve session: %w", err)
	}
	if !session.User.IsActive {
		return domain.Session{}, ErrUnauthenticated
	}
	now := s.now()
	if now.Sub(session.LastSeenAt) >= time.Minute {
		newExpiry := now.Add(s.idleTimeout)
		if absolute := session.CreatedAt.Add(s.sessionTTL); newExpiry.After(absolute) {
			newExpiry = absolute
		}
		if newExpiry.After(now) {
			if err := s.store.TouchSession(ctx, session.ID, newExpiry); err != nil {
				return domain.Session{}, fmt.Errorf("touch session: %w", err)
			}
			session.ExpiresAt = newExpiry
		}
	}
	return session, nil
}

// Logout revokes a session and records the audit event.
func (s *Service) Logout(ctx context.Context, session domain.Session, meta RequestMeta) error {
	if err := s.store.DeleteSession(ctx, session.ID); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return s.store.RecordAudit(ctx, domain.AuditEvent{
		ActorUserID: &session.UserID,
		Action:      "auth.logout",
		TargetType:  "user",
		TargetID:    session.UserID.String(),
		IP:          meta.IP,
		RequestID:   meta.RequestID,
	})
}

// CreateUser creates an account on behalf of an authorized actor.
func (s *Service) CreateUser(ctx context.Context, actor domain.User, email, displayName, password string, role domain.Role, meta RequestMeta) (domain.User, error) {
	if !actor.Role.CanManageUsers() {
		return domain.User{}, ErrForbidden
	}
	if role == "" {
		role = domain.RoleMember
	}
	if !role.Valid() {
		return domain.User{}, ErrInvalidRole
	}
	if role == domain.RoleOwner && actor.Role != domain.RoleOwner {
		return domain.User{}, ErrForbidden
	}
	email = normalizeEmail(email)
	if !validEmail(email) {
		return domain.User{}, ErrInvalidEmail
	}
	hash, err := HashPassword(password)
	if err != nil {
		return domain.User{}, err
	}
	user, err := s.store.CreateUser(ctx, storage.CreateUserParams{
		Email:        email,
		PasswordHash: hash,
		DisplayName:  strings.TrimSpace(displayName),
		Role:         role,
		Audit: domain.AuditEvent{
			ActorUserID: &actor.ID,
			Action:      "user.created",
			TargetType:  "user",
			IP:          meta.IP,
			RequestID:   meta.RequestID,
			Metadata:    storage.MarshalMetadata(map[string]any{"role": string(role)}),
		},
	})
	if err != nil {
		return domain.User{}, err
	}
	return user, nil
}

// SetUserActive enables or disables an account, protecting the last owner and
// preventing self-lockout.
func (s *Service) SetUserActive(ctx context.Context, actor domain.User, targetID uuid.UUID, active bool, meta RequestMeta) error {
	if !actor.Role.CanManageUsers() {
		return ErrForbidden
	}
	target, err := s.store.FindUserByID(ctx, targetID)
	if err != nil {
		return err
	}
	if target.ID == actor.ID {
		return ErrSelfModification
	}
	if target.Role == domain.RoleOwner && !active {
		owners, err := s.store.CountOwners(ctx)
		if err != nil {
			return err
		}
		if owners <= 1 {
			return ErrLastOwner
		}
	}
	action := "user.deactivated"
	if active {
		action = "user.activated"
	}
	return s.store.SetUserActive(ctx, targetID, active, domain.AuditEvent{
		ActorUserID: &actor.ID,
		Action:      action,
		TargetType:  "user",
		TargetID:    targetID.String(),
		IP:          meta.IP,
		RequestID:   meta.RequestID,
	})
}

// EnsureBootstrap creates the initial owner when none exists.
func (s *Service) EnsureBootstrap(ctx context.Context, email, password string) (bool, error) {
	if strings.TrimSpace(email) == "" {
		return false, nil
	}
	if err := ValidatePassword(password); err != nil {
		return false, fmt.Errorf("bootstrap password: %w", err)
	}
	hash, err := HashPassword(password)
	if err != nil {
		return false, err
	}
	_, created, err := s.store.EnsureOwner(ctx, storage.CreateUserParams{
		Email:        normalizeEmail(email),
		PasswordHash: hash,
		DisplayName:  "Owner",
		Role:         domain.RoleOwner,
		Audit: domain.AuditEvent{
			Action:     "user.bootstrap",
			TargetType: "user",
			Metadata:   storage.MarshalMetadata(map[string]any{"role": string(domain.RoleOwner)}),
		},
	})
	if err != nil {
		return false, err
	}
	return created, nil
}

// ListUsers returns all accounts.
func (s *Service) ListUsers(ctx context.Context) ([]domain.User, error) {
	return s.store.ListUsers(ctx)
}

// RecentAudit returns recent audit events.
func (s *Service) RecentAudit(ctx context.Context, limit int) ([]domain.AuditEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return s.store.RecentAudit(ctx, limit)
}

// NewCSRFToken mints a token bound to the session.
func (s *Service) NewCSRFToken(sessionID string) (string, error) { return s.csrf.Token(sessionID) }

// ValidateCSRF checks the submitted token against the cookie and session.
func (s *Service) ValidateCSRF(sessionID, cookieToken, submitted string) bool {
	if cookieToken == "" || submitted == "" {
		return false
	}
	if !Equal(cookieToken, submitted) {
		return false
	}
	return s.csrf.Validate(sessionID, submitted)
}

// RetryAfter exposes the limiter window for rate-limited responses.
func (s *Service) RetryAfter(ip string) time.Duration { return s.limiter.RetryAfter("ip:" + ip) }

func (s *Service) auditFailure(ctx context.Context, actor *uuid.UUID, meta RequestMeta, reason string) {
	// Failure to write an audit row must not turn a failed login into a 500,
	// but it is surfaced through the request log by the caller's context.
	_ = s.store.RecordAudit(ctx, domain.AuditEvent{
		ActorUserID: actor,
		Action:      "auth.login.failed",
		TargetType:  "user",
		IP:          meta.IP,
		RequestID:   meta.RequestID,
		Metadata:    storage.MarshalMetadata(map[string]any{"reason": reason}),
	})
}

func normalizeEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

func validEmail(email string) bool {
	at := strings.LastIndex(email, "@")
	return at > 0 && at < len(email)-1 && !strings.ContainsAny(email, " \t\r\n")
}
