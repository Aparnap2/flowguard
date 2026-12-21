package domain

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// CompensationStatus tracks the lifecycle of an explicit opt-in compensation plan.
type CompensationStatus string

// Supported compensation statuses.
const (
	CompensationProposed     CompensationStatus = "proposed"
	CompensationApproved     CompensationStatus = "approved"
	CompensationExecuting    CompensationStatus = "executing"
	CompensationCompensated  CompensationStatus = "compensated"
	CompensationFailed       CompensationStatus = "failed"
	CompensationUnknown      CompensationStatus = "unknown"
	CompensationManualReview CompensationStatus = "manual_review"
	CompensationExpired      CompensationStatus = "expired"
	CompensationRefused      CompensationStatus = "refused"
)

// Valid reports whether s is a supported compensation status.
func (s CompensationStatus) Valid() bool {
	switch s {
	case CompensationProposed, CompensationApproved, CompensationExecuting,
		CompensationCompensated, CompensationFailed, CompensationUnknown,
		CompensationManualReview, CompensationExpired, CompensationRefused:
		return true
	}
	return false
}

// CompensationContract defines whether and how an external effect may be
// compensated as a new, opt-in business action (never a generic rollback).
type CompensationContract struct {
	ID                 uuid.UUID
	Provider           string
	EffectType         string
	Version            int
	ActionName         string
	Reversible         bool
	RequiresApproval   bool
	PreconditionState  json.RawMessage
	PostconditionState json.RawMessage
	CreatedAt          time.Time
}

// CompensationPlan is an immutable compensation proposal bound to a specific
// operation, effect, contract version, parameters hash, and expiry timestamp.
type CompensationPlan struct {
	ID              uuid.UUID
	OperationID     uuid.UUID
	EffectID        uuid.UUID
	ContractID      uuid.UUID
	ContractVersion int
	IdempotencyKey  string
	Parameters      json.RawMessage
	ParametersHash  string
	Status          CompensationStatus
	Version         int
	ProposedBy      *uuid.UUID
	ApprovedBy      *uuid.UUID
	ApprovedAt      *time.Time
	ExpiresAt       time.Time
	Reason          string
	ErrorMessage    string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// CompensationAttempt is an append-only execution and verification record for a
// CompensationPlan.
type CompensationAttempt struct {
	ID                 int64
	PlanID             uuid.UUID
	OperationID        uuid.UUID
	EffectID           uuid.UUID
	IdempotencyKey     string
	Status             string
	ExternalRef        string
	VerificationStatus VerificationStatus
	ErrorMessage       string
	ExecutedBy         *uuid.UUID
	ExecutedAt         time.Time
}
