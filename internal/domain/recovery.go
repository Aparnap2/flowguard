package domain

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// RecoverySafety classifies whether replaying unfinished work for an operation
// is safe. The zero value is invalid; callers must fail closed to Unknown.
type RecoverySafety string

// Supported recovery-safety classifications.
const (
	RecoverySafetySafe        RecoverySafety = "safe"
	RecoverySafetyConditional RecoverySafety = "conditional"
	RecoverySafetyUnsafe      RecoverySafety = "unsafe"
	RecoverySafetyUnknown     RecoverySafety = "unknown"
)

// Valid reports whether s is a supported recovery-safety value.
func (s RecoverySafety) Valid() bool {
	switch s {
	case RecoverySafetySafe, RecoverySafetyConditional, RecoverySafetyUnsafe, RecoverySafetyUnknown:
		return true
	}
	return false
}

// RecoveryAction is the deterministic action proposed by a recovery plan.
type RecoveryAction string

// Supported recovery actions.
const (
	RecoveryActionResumeFromCheckpoint   RecoveryAction = "resume_from_checkpoint"
	RecoveryActionRetryIdempotentStep    RecoveryAction = "retry_idempotent_step"
	RecoveryActionReconcileExternalState RecoveryAction = "reconcile_external_state"
	RecoveryActionWaitForDependency      RecoveryAction = "wait_for_dependency"
	RecoveryActionRequireHumanApproval   RecoveryAction = "require_human_approval"
	RecoveryActionManualIntervention     RecoveryAction = "manual_intervention"
	RecoveryActionRejectRecovery         RecoveryAction = "reject_recovery"
)

// Valid reports whether a is a supported recovery action.
func (a RecoveryAction) Valid() bool {
	switch a {
	case RecoveryActionResumeFromCheckpoint, RecoveryActionRetryIdempotentStep,
		RecoveryActionReconcileExternalState, RecoveryActionWaitForDependency,
		RecoveryActionRequireHumanApproval, RecoveryActionManualIntervention,
		RecoveryActionRejectRecovery:
		return true
	}
	return false
}

// IsReadOnly reports whether a never performs an external side effect.
func (a RecoveryAction) IsReadOnly() bool {
	switch a {
	case RecoveryActionReconcileExternalState, RecoveryActionWaitForDependency,
		RecoveryActionRequireHumanApproval, RecoveryActionManualIntervention,
		RecoveryActionRejectRecovery:
		return true
	}
	return false
}

// RequiresReplay reports whether a would repeat external work.
func (a RecoveryAction) RequiresReplay() bool {
	return a == RecoveryActionResumeFromCheckpoint || a == RecoveryActionRetryIdempotentStep
}

// RecoveryPlanStatus tracks the lifecycle of an immutable recovery plan.
type RecoveryPlanStatus string

// Supported recovery plan statuses.
const (
	RecoveryPlanProposed  RecoveryPlanStatus = "proposed"
	RecoveryPlanApproved  RecoveryPlanStatus = "approved"
	RecoveryPlanExecuting RecoveryPlanStatus = "executing"
	RecoveryPlanCompleted RecoveryPlanStatus = "completed"
	RecoveryPlanFailed    RecoveryPlanStatus = "failed"
	RecoveryPlanExpired   RecoveryPlanStatus = "expired"
	RecoveryPlanRejected  RecoveryPlanStatus = "rejected"
)

// Valid reports whether s is a supported plan status.
func (s RecoveryPlanStatus) Valid() bool {
	switch s {
	case RecoveryPlanProposed, RecoveryPlanApproved, RecoveryPlanExecuting,
		RecoveryPlanCompleted, RecoveryPlanFailed, RecoveryPlanExpired, RecoveryPlanRejected:
		return true
	}
	return false
}

// IsActive reports whether a plan still blocks a replacement plan.
func (s RecoveryPlanStatus) IsActive() bool {
	return s == RecoveryPlanProposed || s == RecoveryPlanApproved || s == RecoveryPlanExecuting
}

// RecoveryAttemptStatus tracks one durable recovery execution attempt.
type RecoveryAttemptStatus string

// Supported recovery attempt statuses.
const (
	RecoveryAttemptStarted   RecoveryAttemptStatus = "started"
	RecoveryAttemptSucceeded RecoveryAttemptStatus = "succeeded"
	RecoveryAttemptFailed    RecoveryAttemptStatus = "failed"
	RecoveryAttemptAbandoned RecoveryAttemptStatus = "abandoned"
)

// Valid reports whether s is a supported attempt status.
func (s RecoveryAttemptStatus) Valid() bool {
	switch s {
	case RecoveryAttemptStarted, RecoveryAttemptSucceeded, RecoveryAttemptFailed, RecoveryAttemptAbandoned:
		return true
	}
	return false
}

// ReconciliationOutcome is the result of a read-only state inspection.
type ReconciliationOutcome string

// Supported reconciliation outcomes. Inconclusive and unavailable never count
// as success or failure.
const (
	ReconciliationVerified     ReconciliationOutcome = "verified"
	ReconciliationMismatch     ReconciliationOutcome = "mismatch"
	ReconciliationInconclusive ReconciliationOutcome = "inconclusive"
	ReconciliationUnavailable  ReconciliationOutcome = "unavailable"
)

// Valid reports whether o is a supported reconciliation outcome.
func (o ReconciliationOutcome) Valid() bool {
	switch o {
	case ReconciliationVerified, ReconciliationMismatch, ReconciliationInconclusive, ReconciliationUnavailable:
		return true
	}
	return false
}

// ReconciliationAttemptStatus tracks the lifecycle of one inspection attempt.
type ReconciliationAttemptStatus string

// Supported reconciliation attempt statuses.
const (
	ReconciliationAttemptStarted   ReconciliationAttemptStatus = "started"
	ReconciliationAttemptCompleted ReconciliationAttemptStatus = "completed"
	ReconciliationAttemptFailed    ReconciliationAttemptStatus = "failed"
)

// Valid reports whether s is a supported reconciliation attempt status.
func (s ReconciliationAttemptStatus) Valid() bool {
	switch s {
	case ReconciliationAttemptStarted, ReconciliationAttemptCompleted, ReconciliationAttemptFailed:
		return true
	}
	return false
}

// RecoveryPlan is a deterministic, immutable decision snapshot for one operation
// version. Only status/approval fields change over time; content is pinned by
// ContentHash.
type RecoveryPlan struct {
	ID                     uuid.UUID
	OperationID            uuid.UUID
	OperationVersion       int
	ContractVersionID      *uuid.UUID
	Safety                 RecoverySafety
	Action                 RecoveryAction
	Status                 RecoveryPlanStatus
	DecisionReason         string
	EvidenceRefs           []string
	PolicyVersion          string
	LastVerifiedCheckpoint string
	PendingCheckpoints     []string
	ContentHash            string
	Version                int
	CreatedAt              time.Time
	ExpiresAt              time.Time
	ApprovedBy             string
	ApprovedAt             *time.Time
	UpdatedAt              time.Time
}

// RecoveryAttempt is one append-only recovery execution record.
type RecoveryAttempt struct {
	ID                     uuid.UUID
	OperationID            uuid.UUID
	PlanID                 *uuid.UUID
	RequestKey             string
	SourceOperationVersion int
	PolicyVersion          string
	Safety                 RecoverySafety
	Action                 RecoveryAction
	Status                 RecoveryAttemptStatus
	DecisionReason         string
	EvidenceRefs           []string
	ErrorClass             string
	Initiator              string
	CorrelationID          string
	LeaseOwner             string
	LeaseExpiresAt         *time.Time
	StartedAt              time.Time
	CompletedAt            *time.Time
}

// ReconciliationAttempt is one durable, read-only inspection of an operation.
type ReconciliationAttempt struct {
	ID             uuid.UUID
	OperationID    uuid.UUID
	Strategy       string
	Status         ReconciliationAttemptStatus
	Outcome        ReconciliationOutcome
	Expected       json.RawMessage
	Observed       json.RawMessage
	Detail         string
	Attempt        int
	LeaseOwner     string
	LeaseExpiresAt *time.Time
	StartedAt      time.Time
	CompletedAt    *time.Time
}

// RecoveryDetail aggregates an operation with its plans, attempts, and
// reconciliation history for diagnosis and the Recovery Center.
type RecoveryDetail struct {
	Operation       BusinessOperation
	Plans           []RecoveryPlan
	Attempts        []RecoveryAttempt
	Reconciliations []ReconciliationAttempt
}

// RecoveryQueueItem is one bounded read-model row for the Recovery Center
// queue. Optional latest-* fields are zero/nil when no corresponding history
// exists.
type RecoveryQueueItem struct {
	Operation                   BusinessOperation
	CheckpointTotal             int
	CheckpointCompleted         int
	CheckpointFailed            int
	CheckpointPending           int
	CheckpointUnknown           int
	LatestPlanID                *uuid.UUID
	LatestPlanStatus            RecoveryPlanStatus
	LatestPlanAction            RecoveryAction
	LatestAttemptID             *uuid.UUID
	LatestAttemptStatus         RecoveryAttemptStatus
	LatestAttemptAction         RecoveryAction
	LatestAttemptErrorClass     string
	LatestReconciliationID      *uuid.UUID
	LatestReconciliationStatus  ReconciliationAttemptStatus
	LatestReconciliationOutcome ReconciliationOutcome
	LatestReconciliationDetail  string
}
