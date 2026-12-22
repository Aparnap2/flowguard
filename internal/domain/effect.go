package domain

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// VerificationStatus represents the outcome of an independent, read-only
// external-provider state check for an ExternalEffect.
type VerificationStatus string

// Supported external verification statuses.
const (
	VerificationConfirmed   VerificationStatus = "confirmed"
	VerificationAbsent      VerificationStatus = "absent"
	VerificationConflicting VerificationStatus = "conflicting"
	VerificationUnknown     VerificationStatus = "unknown"
)

// Valid reports whether s is a supported verification status.
func (s VerificationStatus) Valid() bool {
	switch s {
	case VerificationConfirmed, VerificationAbsent, VerificationConflicting, VerificationUnknown:
		return true
	}
	return false
}

// ExternalEffect is a typed contract representing an intended side effect in an
// external system (CRM, billing, ledger, etc.). It is uniquely identified by
// (Provider, IdempotencyKey).
type ExternalEffect struct {
	ID                 uuid.UUID
	OperationID        uuid.UUID
	CheckpointName     string
	Provider           string
	EffectType         string
	IdempotencyKey     string
	ExternalRef        string
	ExpectedState      json.RawMessage
	VerificationStatus VerificationStatus
	LastVerifiedAt     *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// ExternalVerification is an append-only record of one read-only verification
// attempt against an external provider.
type ExternalVerification struct {
	ID            int64
	EffectID      uuid.UUID
	OperationID   uuid.UUID
	Provider      string
	Status        VerificationStatus
	ObservedRef   string
	ObservedState json.RawMessage
	Discrepancy   string
	Reason        string
	ErrorMessage  string
	VerifiedAt    time.Time
}
