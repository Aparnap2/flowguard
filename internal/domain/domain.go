// Package domain holds FlowGuard's core types and invariants. It is pure Go and
// must not import transport or storage implementations.
package domain

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Role is an operator role, ordered from most to least privileged.
type Role string

// Supported roles.
const (
	RoleOwner  Role = "owner"
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
	RoleViewer Role = "viewer"
)

// Valid reports whether the role is one of the supported roles.
func (r Role) Valid() bool {
	switch r {
	case RoleOwner, RoleAdmin, RoleMember, RoleViewer:
		return true
	}
	return false
}

// CanManageUsers reports whether the role may administer accounts.
func (r Role) CanManageUsers() bool { return r == RoleOwner || r == RoleAdmin }

// CanManageInstances reports whether the role may register or pause n8n
// instances (Milestone 2 capability, enforced from the foundation).
func (r Role) CanManageInstances() bool { return r == RoleOwner || r == RoleAdmin }

// CanApproveRecovery reports whether the role may approve irreversible recovery
// actions (Milestone 4 capability).
func (r Role) CanApproveRecovery() bool { return r == RoleOwner || r == RoleAdmin }

// CanWriteContracts reports whether the role may author contracts and tests.
func (r Role) CanWriteContracts() bool { return r != RoleViewer }

// User is an operator account.
type User struct {
	ID           uuid.UUID
	Email        string
	PasswordHash string
	DisplayName  string
	Role         Role
	IsActive     bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
	LastLoginAt  *time.Time
}

// Session is an authenticated browser session. TokenHash is the SHA-256 digest
// of the opaque cookie value; the raw token is never persisted.
type Session struct {
	ID         uuid.UUID
	UserID     uuid.UUID
	TokenHash  []byte
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastSeenAt time.Time
	UserAgent  string
	IP         string
	User       User
}

// AuditEvent is an append-only record of a security-relevant action.
type AuditEvent struct {
	ID          int64
	OccurredAt  time.Time
	ActorUserID *uuid.UUID
	Action      string
	TargetType  string
	TargetID    string
	Metadata    json.RawMessage
	IP          string
	RequestID   string
}
