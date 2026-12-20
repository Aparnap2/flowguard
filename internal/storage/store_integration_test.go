//go:build integration

package storage

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/config"
	"github.com/Aparnap2/flowguard/internal/domain"
)

func integrationStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	url := os.Getenv("FLOWGUARD_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("FLOWGUARD_TEST_DATABASE_URL not set; run make test-integration")
	}
	ctx := context.Background()
	store, err := New(ctx, config.DB{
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
	return store, ctx
}

func TestMigrationsAreIdempotentAndSchemaIsEnforced(t *testing.T) {
	store, ctx := integrationStore(t)

	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("second migrate should be a no-op: %v", err)
	}
	if err := store.CheckSchemaVersion(ctx); err != nil {
		t.Fatalf("schema version check: %v", err)
	}

	for _, table := range []string{"users", "sessions", "audit_events", "goose_db_version"} {
		var exists bool
		if err := store.Pool().QueryRow(ctx,
			"SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = $1)",
			table).Scan(&exists); err != nil {
			t.Fatalf("check table %s: %v", table, err)
		}
		if !exists {
			t.Errorf("table %s missing", table)
		}
	}

	// Unique email and check constraints reject invalid rows at the database.
	now := time.Now()
	_, err := store.CreateUser(ctx, CreateUserParams{
		Email: "dup@example.com", PasswordHash: "x", DisplayName: "A", Role: domain.RoleMember,
		Audit: domain.AuditEvent{Action: "test", Metadata: MarshalMetadata(nil)},
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	_, err = store.CreateUser(ctx, CreateUserParams{
		Email: "dup@example.com", PasswordHash: "x", Role: domain.RoleMember,
		Audit: domain.AuditEvent{Action: "test"},
	})
	if err == nil {
		t.Fatal("duplicate email accepted")
	}
	if _, err := store.Pool().Exec(ctx,
		"INSERT INTO users (email, password_hash, role) VALUES ('BAD@example.com', 'x', 'member')"); err == nil {
		t.Fatal("uppercase email accepted")
	}
	if _, err := store.Pool().Exec(ctx,
		"INSERT INTO users (email, password_hash, role) VALUES ('role@example.com', 'x', 'superuser')"); err == nil {
		t.Fatal("invalid role accepted")
	}
	_ = now
}

func TestAuditIsAppendOnly(t *testing.T) {
	store, ctx := integrationStore(t)

	if err := store.RecordAudit(ctx, domain.AuditEvent{Action: "test.event", TargetType: "x", TargetID: "1", Metadata: MarshalMetadata(map[string]any{"k": "v"})}); err != nil {
		t.Fatalf("record audit: %v", err)
	}
	if _, err := store.Pool().Exec(ctx, "UPDATE audit_events SET action = 'tampered'"); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("UPDATE audit_events err = %v, want append-only rejection", err)
	}
	if _, err := store.Pool().Exec(ctx, "DELETE FROM audit_events"); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("DELETE audit_events err = %v, want append-only rejection", err)
	}

	// A maintenance session that explicitly opts in may purge (retention jobs).
	tx, err := store.Pool().Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL flowguard.allow_audit_purge = 'on'"); err != nil {
		t.Fatalf("set purge flag: %v", err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM audit_events"); err != nil {
		t.Fatalf("opt-in purge rejected: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit purge: %v", err)
	}
}

func TestSchemaNewerThanBinaryIsRejected(t *testing.T) {
	store, ctx := integrationStore(t)

	if _, err := store.Pool().Exec(ctx,
		"INSERT INTO goose_db_version (version_id, is_applied) VALUES (999999, true)"); err != nil {
		t.Fatalf("insert future version: %v", err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), "DELETE FROM goose_db_version WHERE version_id = 999999")
	})

	err := store.CheckSchemaVersion(ctx)
	if err == nil || !strings.Contains(err.Error(), "newer than this binary") {
		t.Fatalf("err = %v, want newer-schema rejection", err)
	}
	if err := store.Migrate(ctx); err == nil {
		t.Fatal("Migrate accepted a newer schema")
	}
}

func TestUserSessionAndAuditLifecycle(t *testing.T) {
	store, ctx := integrationStore(t)

	audit := domain.AuditEvent{
		Action: "user.created", TargetType: "user",
		Metadata: MarshalMetadata(map[string]any{"role": "member"}),
	}
	user, err := store.CreateUser(ctx, CreateUserParams{
		Email: "alice@example.com", PasswordHash: "hash1", DisplayName: "Alice",
		Role: domain.RoleMember, Audit: audit,
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if user.ID == uuid.Nil || user.Role != domain.RoleMember || !user.IsActive {
		t.Fatalf("unexpected user: %+v", user)
	}

	found, err := store.FindUserByEmail(ctx, "alice@example.com")
	if err != nil || found.ID != user.ID {
		t.Fatalf("find by email: %+v err=%v", found, err)
	}
	if _, err := store.FindUserByEmail(ctx, "missing@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing user err = %v, want ErrNotFound", err)
	}

	audits, err := store.RecentAudit(ctx, 10)
	if err != nil || len(audits) != 1 {
		t.Fatalf("audit rows = %d err=%v", len(audits), err)
	}
	if audits[0].TargetID != user.ID.String() || audits[0].Action != "user.created" {
		t.Fatalf("audit target not populated: %+v", audits[0])
	}

	// Bootstrap is idempotent and serialised.
	_, created, err := store.EnsureOwner(ctx, CreateUserParams{
		Email: "owner@example.com", PasswordHash: "hash2", Role: domain.RoleOwner,
		Audit: domain.AuditEvent{Action: "user.bootstrap"},
	})
	if err != nil || !created {
		t.Fatalf("ensure owner: created=%v err=%v", created, err)
	}
	if _, created, err = store.EnsureOwner(ctx, CreateUserParams{
		Email: "owner2@example.com", PasswordHash: "hash3", Role: domain.RoleOwner,
		Audit: domain.AuditEvent{Action: "user.bootstrap"},
	}); err != nil || created {
		t.Fatalf("second ensure owner: created=%v err=%v", created, err)
	}
	if owners, _ := store.CountOwners(ctx); owners != 1 {
		t.Fatalf("owners = %d, want 1", owners)
	}

	// Sessions: create with audit, resolve, slide, revoke.
	hash := []byte("0123456789abcdef0123456789abcdef")
	expiry := time.Now().Add(time.Hour)
	session, err := store.CreateSession(ctx, CreateSessionParams{
		UserID: user.ID, TokenHash: hash, ExpiresAt: expiry,
		UserAgent: "agent", IP: "203.0.113.9",
		Audit: domain.AuditEvent{ActorUserID: &user.ID, Action: "auth.login.succeeded", TargetType: "user", TargetID: user.ID.String()},
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if session.IP != "203.0.113.9" {
		t.Fatalf("session ip = %q", session.IP)
	}

	// Duplicate token hash rejected by unique constraint.
	if _, err := store.CreateSession(ctx, CreateSessionParams{
		UserID: user.ID, TokenHash: hash, ExpiresAt: expiry,
		Audit: domain.AuditEvent{Action: "dup"},
	}); err == nil {
		t.Fatal("duplicate token hash accepted")
	}

	resolved, err := store.FindSessionByTokenHash(ctx, hash)
	if err != nil {
		t.Fatalf("find session: %v", err)
	}
	if resolved.User.ID != user.ID || resolved.User.Email != "alice@example.com" {
		t.Fatalf("resolved session user = %+v", resolved.User)
	}

	newExpiry := time.Now().Add(2 * time.Hour)
	if err := store.TouchSession(ctx, session.ID, newExpiry); err != nil {
		t.Fatalf("touch session: %v", err)
	}
	resolved, _ = store.FindSessionByTokenHash(ctx, hash)
	if diff := resolved.ExpiresAt.Sub(newExpiry); diff < -time.Second || diff > time.Second {
		t.Fatalf("expiry not extended: %v vs %v", resolved.ExpiresAt, newExpiry)
	}

	if err := store.DeleteSession(ctx, session.ID); err != nil {
		t.Fatalf("delete session: %v", err)
	}
	if _, err := store.FindSessionByTokenHash(ctx, hash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted session still resolved: %v", err)
	}

	// Expired sessions are not returned and are removed by cleanup.
	expiredHash := []byte("fedcba9876543210fedcba9876543210")
	if _, err := store.CreateSession(ctx, CreateSessionParams{
		UserID: user.ID, TokenHash: expiredHash, ExpiresAt: time.Now().Add(time.Hour),
		Audit: domain.AuditEvent{Action: "auth.login.succeeded"},
	}); err != nil {
		t.Fatalf("create expiring session: %v", err)
	}
	// Aging a session moves both timestamps so the expiry check constraint holds.
	if _, err := store.Pool().Exec(ctx, "UPDATE sessions SET created_at = now() - interval '2 hours', expires_at = now() - interval '1 minute', last_seen_at = now() - interval '2 hours' WHERE token_hash = $1", expiredHash); err != nil {
		t.Fatalf("age session: %v", err)
	}
	if _, err := store.FindSessionByTokenHash(ctx, expiredHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired session resolved: %v", err)
	}
	if n, err := store.DeleteExpiredSessions(ctx); err != nil || n != 1 {
		t.Fatalf("cleanup removed %d err=%v, want 1", n, err)
	}

	// Deactivation writes the audit row in the same transaction.
	if err := store.SetUserActive(ctx, user.ID, false, domain.AuditEvent{
		Action: "user.deactivated", TargetType: "user", TargetID: user.ID.String(),
	}); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	updated, _ := store.FindUserByID(ctx, user.ID)
	if updated.IsActive {
		t.Fatal("user still active")
	}
	audits, _ = store.RecentAudit(ctx, 1)
	if audits[0].Action != "user.deactivated" {
		t.Fatalf("latest audit = %q", audits[0].Action)
	}

	// A failed write rolls back the paired audit event.
	_, err = store.CreateUser(ctx, CreateUserParams{
		Email: "owner@example.com", PasswordHash: "x", Role: domain.RoleMember,
		Audit: domain.AuditEvent{Action: "should.not.persist"},
	})
	if err == nil {
		t.Fatal("duplicate email accepted")
	}
	for _, a := range mustRecent(t, store, ctx, 50) {
		if a.Action == "should.not.persist" {
			t.Fatal("audit event persisted despite rolled-back user insert")
		}
	}
}

func mustRecent(t *testing.T, store *Store, ctx context.Context, limit int) []domain.AuditEvent {
	t.Helper()
	rows, err := store.RecentAudit(ctx, limit)
	if err != nil {
		t.Fatalf("recent audit: %v", err)
	}
	return rows
}
