// Package storage owns PostgreSQL access: the connection pool, embedded
// migrations and typed queries. No SQL lives outside this package.
package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/Aparnap2/flowguard/internal/config"
	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/observability"
	"github.com/Aparnap2/flowguard/internal/storage/sqlcgen"
	"github.com/Aparnap2/flowguard/migrations"
)

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("not found")

// PostgreSQL advisory lock keys. Values are arbitrary but must be stable.
const (
	migrationLockKey int64 = 6_170_861_729
	bootstrapLockKey int64 = 6_170_861_730
)

// Store is the PostgreSQL-backed repository.
type Store struct {
	pool *pgxpool.Pool
	q    *sqlcgen.Queries
}

// New opens a connection pool and verifies connectivity.
func New(ctx context.Context, cfg config.DB) (*Store, error) {
	poolCfg, err := pgxpool.ParseConfig(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	// Config validation caps pool sizes at 1000; the conversion is safe.
	poolCfg.MaxConns = int32(cfg.MaxConns) //nolint:gosec // bounded by config validation (1..1000)
	poolCfg.MinConns = int32(cfg.MinConns) //nolint:gosec // bounded by config validation (0..1000)
	poolCfg.MaxConnLifetime = cfg.MaxConnLifetime
	poolCfg.MaxConnIdleTime = cfg.MaxConnIdleTime

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("open database pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return &Store{pool: pool, q: sqlcgen.New(pool)}, nil
}

// Close releases all pooled connections.
// Pool exposes the underlying pool for health checks and maintenance.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// Close releases all pooled connections.
func (s *Store) Close() { s.pool.Close() }

// PoolStats returns a snapshot of connection pool utilisation.
func (s *Store) PoolStats() observability.PoolStats {
	stat := s.pool.Stat()
	return observability.PoolStats{
		Acquired: stat.AcquiredConns(),
		Idle:     stat.IdleConns(),
		Total:    stat.TotalConns(),
		Max:      stat.MaxConns(),
	}
}

// Ping verifies database connectivity.
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// Migrate applies all embedded migrations under an advisory lock and refuses to
// run against a schema newer than this binary.
func (s *Store) Migrate(ctx context.Context) error {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire migration lock connection: %w", err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLockKey); err != nil {
		return fmt.Errorf("acquire migration lock: %w", err)
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", migrationLockKey)
	}()

	db := stdlib.OpenDB(*s.pool.Config().ConnConfig)
	defer func() { _ = db.Close() }()

	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("set migration dialect: %w", err)
	}
	if err := checkSchemaVersion(ctx, db); err != nil {
		return err
	}
	if err := goose.UpContext(ctx, db, "."); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

// CheckSchemaVersion verifies that the database schema is not newer than the
// migrations embedded in this binary.
func (s *Store) CheckSchemaVersion(ctx context.Context) error {
	db := stdlib.OpenDB(*s.pool.Config().ConnConfig)
	defer func() { _ = db.Close() }()
	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("set migration dialect: %w", err)
	}
	return checkSchemaVersion(ctx, db)
}

func checkSchemaVersion(ctx context.Context, db *sql.DB) error {
	maxVersion, err := maxEmbeddedVersion()
	if err != nil {
		return err
	}
	current, err := goose.GetDBVersionContext(ctx, db)
	if err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if current > maxVersion {
		return fmt.Errorf("database schema version %d is newer than this binary's version %d; upgrade FlowGuard", current, maxVersion)
	}
	return nil
}

var migrationName = regexp.MustCompile(`^(\d+)_.*\.sql$`)

func maxEmbeddedVersion() (int64, error) {
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return 0, fmt.Errorf("read embedded migrations: %w", err)
	}
	var max int64
	for _, entry := range entries {
		m := migrationName.FindStringSubmatch(entry.Name())
		if m == nil {
			continue
		}
		v, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("parse migration version %q: %w", entry.Name(), err)
		}
		if v > max {
			max = v
		}
	}
	return max, nil
}

// --- users ---

// CreateUserParams describes a new account.
type CreateUserParams struct {
	Email        string
	PasswordHash string
	DisplayName  string
	Role         domain.Role
	Audit        domain.AuditEvent
}

// CreateUser inserts a user and its audit event in one transaction.
func (s *Store) CreateUser(ctx context.Context, p CreateUserParams) (domain.User, error) {
	var out domain.User
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		row, err := q.CreateUser(ctx, sqlcgen.CreateUserParams{
			Email:        p.Email,
			PasswordHash: p.PasswordHash,
			DisplayName:  p.DisplayName,
			Role:         string(p.Role),
		})
		if err != nil {
			return err
		}
		out = userFromRow(row)
		audit := p.Audit
		audit.TargetType = "user"
		audit.TargetID = out.ID.String()
		return insertAudit(ctx, q, audit)
	})
	return out, err
}

// EnsureOwner creates the initial owner only when no owner exists. The check
// and insert run under a transaction-scoped advisory lock so two instances
// starting simultaneously cannot both bootstrap.
func (s *Store) EnsureOwner(ctx context.Context, p CreateUserParams) (domain.User, bool, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.User{}, false, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", bootstrapLockKey); err != nil {
		return domain.User{}, false, fmt.Errorf("acquire bootstrap lock: %w", err)
	}
	q := sqlcgen.New(tx)
	owners, err := q.CountOwners(ctx)
	if err != nil {
		return domain.User{}, false, err
	}
	if owners > 0 {
		return domain.User{}, false, tx.Commit(ctx)
	}
	row, err := q.CreateUser(ctx, sqlcgen.CreateUserParams{
		Email:        p.Email,
		PasswordHash: p.PasswordHash,
		DisplayName:  p.DisplayName,
		Role:         string(p.Role),
	})
	if err != nil {
		return domain.User{}, false, err
	}
	out := userFromRow(row)
	audit := p.Audit
	audit.TargetType = "user"
	audit.TargetID = out.ID.String()
	if err := insertAudit(ctx, q, audit); err != nil {
		return domain.User{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.User{}, false, err
	}
	return out, true, nil
}

// FindUserByEmail looks up an account by lower-cased email.
func (s *Store) FindUserByEmail(ctx context.Context, email string) (domain.User, error) {
	row, err := s.q.GetUserByEmail(ctx, email)
	if err != nil {
		return domain.User{}, mapErr(err)
	}
	return userFromRow(row), nil
}

// FindUserByID looks up an account by identifier.
func (s *Store) FindUserByID(ctx context.Context, id uuid.UUID) (domain.User, error) {
	row, err := s.q.GetUserByID(ctx, id)
	if err != nil {
		return domain.User{}, mapErr(err)
	}
	return userFromRow(row), nil
}

// CountOwners returns the number of active owners.
func (s *Store) CountOwners(ctx context.Context) (int64, error) {
	return s.q.CountOwners(ctx)
}

// ListUsers returns all accounts ordered by creation time.
func (s *Store) ListUsers(ctx context.Context) ([]domain.User, error) {
	rows, err := s.q.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]domain.User, 0, len(rows))
	for _, row := range rows {
		out = append(out, userFromRow(row))
	}
	return out, nil
}

// SetUserActive enables or disables an account and records the audit event in
// the same transaction.
func (s *Store) SetUserActive(ctx context.Context, id uuid.UUID, active bool, audit domain.AuditEvent) error {
	return s.inTx(ctx, func(q *sqlcgen.Queries) error {
		affected, err := q.SetUserActive(ctx, sqlcgen.SetUserActiveParams{ID: id, IsActive: active})
		if err != nil {
			return err
		}
		if affected == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, q, audit)
	})
}

// --- sessions ---

// CreateSessionParams describes a new session.
type CreateSessionParams struct {
	UserID    uuid.UUID
	TokenHash []byte
	ExpiresAt time.Time
	UserAgent string
	IP        string
	Audit     domain.AuditEvent
}

// CreateSession persists a session, updates last_login_at and records the audit
// event in one transaction.
func (s *Store) CreateSession(ctx context.Context, p CreateSessionParams) (domain.Session, error) {
	var out domain.Session
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		row, err := q.CreateSession(ctx, sqlcgen.CreateSessionParams{
			UserID:    p.UserID,
			TokenHash: p.TokenHash,
			ExpiresAt: pgtype.Timestamptz{Time: p.ExpiresAt, Valid: true},
			UserAgent: truncate(p.UserAgent, 512),
			Column5:   p.IP,
		})
		if err != nil {
			return err
		}
		out = domain.Session{
			ID:         row.ID,
			UserID:     row.UserID,
			TokenHash:  row.TokenHash,
			CreatedAt:  row.CreatedAt.Time,
			ExpiresAt:  row.ExpiresAt.Time,
			LastSeenAt: row.LastSeenAt.Time,
			UserAgent:  row.UserAgent,
			IP:         row.Ip,
		}
		if err := q.TouchLastLogin(ctx, p.UserID); err != nil {
			return err
		}
		return insertAudit(ctx, q, p.Audit)
	})
	return out, err
}

// FindSessionByTokenHash resolves an unexpired session and its user.
func (s *Store) FindSessionByTokenHash(ctx context.Context, hash []byte) (domain.Session, error) {
	row, err := s.q.GetSessionByTokenHash(ctx, hash)
	if err != nil {
		return domain.Session{}, mapErr(err)
	}
	return domain.Session{
		ID:         row.ID,
		UserID:     row.UserID,
		TokenHash:  row.TokenHash,
		CreatedAt:  row.CreatedAt.Time,
		ExpiresAt:  row.ExpiresAt.Time,
		LastSeenAt: row.LastSeenAt.Time,
		UserAgent:  row.UserAgent,
		IP:         row.Ip,
		User: domain.User{
			ID:          row.UserID,
			Email:       row.Email,
			DisplayName: row.DisplayName,
			Role:        domain.Role(row.Role),
			IsActive:    row.IsActive,
		},
	}, nil
}

// TouchSession extends a session's expiry.
func (s *Store) TouchSession(ctx context.Context, id uuid.UUID, expiresAt time.Time) error {
	return s.q.TouchSession(ctx, sqlcgen.TouchSessionParams{
		ID:        id,
		ExpiresAt: pgtype.Timestamptz{Time: expiresAt, Valid: true},
	})
}

// DeleteSession revokes a session.
func (s *Store) DeleteSession(ctx context.Context, id uuid.UUID) error {
	return s.q.DeleteSession(ctx, id)
}

// DeleteExpiredSessions removes expired sessions and returns the count.
func (s *Store) DeleteExpiredSessions(ctx context.Context) (int64, error) {
	return s.q.DeleteExpiredSessions(ctx)
}

// --- audit ---

// RecordAudit appends an audit event.
func (s *Store) RecordAudit(ctx context.Context, e domain.AuditEvent) error {
	return insertAudit(ctx, s.q, e)
}

// RecentAudit returns the newest audit events.
func (s *Store) RecentAudit(ctx context.Context, limit int) ([]domain.AuditEvent, error) {
	if limit <= 0 {
		return []domain.AuditEvent{}, nil
	}
	if limit > 1<<31-1 {
		limit = 1<<31 - 1
	}
	rows, err := s.q.ListRecentAuditEvents(ctx, int32(limit))
	if err != nil {
		return nil, err
	}
	out := make([]domain.AuditEvent, 0, len(rows))
	for _, row := range rows {
		out = append(out, domain.AuditEvent{
			ID:          row.ID,
			OccurredAt:  row.OccurredAt.Time,
			ActorUserID: row.ActorUserID,
			Action:      row.Action,
			TargetType:  row.TargetType,
			TargetID:    row.TargetID,
			Metadata:    row.Metadata,
			IP:          row.Ip,
			RequestID:   row.RequestID,
		})
	}
	return out, nil
}

// --- helpers ---

func (s *Store) inTx(ctx context.Context, fn func(q *sqlcgen.Queries) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(sqlcgen.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func insertAudit(ctx context.Context, q *sqlcgen.Queries, e domain.AuditEvent) error {
	metadata := e.Metadata
	if len(metadata) == 0 {
		metadata = []byte("{}")
	}
	var actor *uuid.UUID
	if e.ActorUserID != nil {
		actor = e.ActorUserID
	}
	_, err := q.InsertAuditEvent(ctx, sqlcgen.InsertAuditEventParams{
		ActorUserID: actor,
		Action:      e.Action,
		TargetType:  e.TargetType,
		TargetID:    e.TargetID,
		Metadata:    metadata,
		Column6:     e.IP,
		RequestID:   e.RequestID,
	})
	return err
}

func userFromRow(row sqlcgen.User) domain.User {
	u := domain.User{
		ID:           row.ID,
		Email:        row.Email,
		PasswordHash: row.PasswordHash,
		DisplayName:  row.DisplayName,
		Role:         domain.Role(row.Role),
		IsActive:     row.IsActive,
		CreatedAt:    row.CreatedAt.Time,
		UpdatedAt:    row.UpdatedAt.Time,
	}
	if row.LastLoginAt.Valid {
		t := row.LastLoginAt.Time
		u.LastLoginAt = &t
	}
	return u
}

func mapErr(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func truncate(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut]
}

// MarshalMetadata encodes audit metadata, which must never contain secrets.
func MarshalMetadata(m map[string]any) json.RawMessage {
	if len(m) == 0 {
		return json.RawMessage("{}")
	}
	b, err := json.Marshal(m)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}
