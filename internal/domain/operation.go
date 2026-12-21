package domain

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// OperationState represents the lifecycle state of a BusinessOperation.
// Unknown and PartiallyCompleted remain distinct from Failed and Verified so
// ambiguous external side effects are never misreported as success or failure.
type OperationState string

// Supported business operation states.
const (
	OperationStateReceived           OperationState = "received"
	OperationStateValidating         OperationState = "validating"
	OperationStateProcessing         OperationState = "processing"
	OperationStateVerifying          OperationState = "verifying"
	OperationStateVerified           OperationState = "verified"
	OperationStateFailed             OperationState = "failed"
	OperationStatePartiallyCompleted OperationState = "partially_completed"
	OperationStateUnknown            OperationState = "unknown"
	OperationStateRejected           OperationState = "rejected"
)

// Valid reports whether s is a supported operation state.
func (s OperationState) Valid() bool {
	switch s {
	case OperationStateReceived, OperationStateValidating, OperationStateProcessing,
		OperationStateVerifying, OperationStateVerified, OperationStateFailed,
		OperationStatePartiallyCompleted, OperationStateUnknown, OperationStateRejected:
		return true
	}
	return false
}

// IsTerminal reports whether s is a final state with no further transitions.
// PartiallyCompleted and Unknown are deliberately non-terminal so reconciliation
// can transition them once external state is confirmed.
func (s OperationState) IsTerminal() bool {
	switch s {
	case OperationStateVerified, OperationStateFailed, OperationStateRejected:
		return true
	}
	return false
}

// CanTransition reports whether moving from -> to is permitted by the lifecycle.
func CanTransition(from, to OperationState) bool {
	if !from.Valid() || !to.Valid() || from == to {
		return false
	}
	switch from {
	case OperationStateReceived:
		return to == OperationStateValidating || to == OperationStateRejected || to == OperationStateFailed
	case OperationStateValidating:
		return to == OperationStateProcessing || to == OperationStateRejected || to == OperationStateFailed
	case OperationStateProcessing:
		return to == OperationStateVerifying || to == OperationStatePartiallyCompleted ||
			to == OperationStateUnknown || to == OperationStateFailed
	case OperationStateVerifying:
		return to == OperationStateVerified || to == OperationStatePartiallyCompleted ||
			to == OperationStateUnknown || to == OperationStateFailed
	case OperationStatePartiallyCompleted:
		return to == OperationStateVerifying || to == OperationStateProcessing ||
			to == OperationStateVerified || to == OperationStateUnknown || to == OperationStateFailed
	case OperationStateUnknown:
		return to == OperationStateVerifying || to == OperationStateVerified ||
			to == OperationStatePartiallyCompleted || to == OperationStateFailed
	case OperationStateVerified, OperationStateFailed, OperationStateRejected:
		return false
	default:
		return false
	}
}

// CheckpointStatus tracks the verified outcome of one external step.
type CheckpointStatus string

// Supported checkpoint statuses.
const (
	CheckpointPending   CheckpointStatus = "pending"
	CheckpointCompleted CheckpointStatus = "completed"
	CheckpointFailed    CheckpointStatus = "failed"
	CheckpointUnknown   CheckpointStatus = "unknown"
)

// Valid reports whether s is a supported checkpoint status.
func (s CheckpointStatus) Valid() bool {
	switch s {
	case CheckpointPending, CheckpointCompleted, CheckpointFailed, CheckpointUnknown:
		return true
	}
	return false
}

// ReplaySafety classifies whether replaying a checkpoint step is safe.
type ReplaySafety string

// Supported replay-safety classifications.
const (
	ReplaySafetySafe        ReplaySafety = "safe"
	ReplaySafetyConditional ReplaySafety = "conditional"
	ReplaySafetyUnsafe      ReplaySafety = "unsafe"
	ReplaySafetyUnknown     ReplaySafety = "unknown"
)

// Valid reports whether s is a supported replay-safety value.
func (s ReplaySafety) Valid() bool {
	switch s {
	case ReplaySafetySafe, ReplaySafetyConditional, ReplaySafetyUnsafe, ReplaySafetyUnknown:
		return true
	}
	return false
}

// BusinessOperation tracks the business-level outcome of an automated process.
type BusinessOperation struct {
	ID             uuid.UUID
	ContractID     *uuid.UUID
	OperationType  string
	BusinessKey    string
	State          OperationState
	OutcomeSummary string
	Version        int
	CorrelationID  string
	OpenedAt       time.Time
	ClosedAt       *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// OperationEvent correlates an inbound event and/or n8n execution to an operation.
type OperationEvent struct {
	ID                  uuid.UUID
	OperationID         uuid.UUID
	EventInboxID        *uuid.UUID
	WorkflowExternalID  string
	ExecutionExternalID string
	LinkedAt            time.Time
}

// OperationCheckpoint records the verified state and evidence of one external step.
type OperationCheckpoint struct {
	ID           uuid.UUID
	OperationID  uuid.UUID
	Name         string
	Status       CheckpointStatus
	ExternalRef  string
	ReplaySafety ReplaySafety
	Evidence     json.RawMessage
	VerifiedAt   *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// OperationTransition is an append-only state history entry.
type OperationTransition struct {
	ID          int64
	OperationID uuid.UUID
	FromState   string
	ToState     OperationState
	Reason      string
	Actor       string
	OccurredAt  time.Time
}

// OperationDetail aggregates an operation with its correlated events,
// checkpoints, and append-only transition history.
type OperationDetail struct {
	Operation   BusinessOperation
	Events      []OperationEvent
	Checkpoints []OperationCheckpoint
	Transitions []OperationTransition
}
