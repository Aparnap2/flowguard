package domain

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// EventStatus tracks the durable processing lifecycle of an InboundEvent.
type EventStatus string

// Supported event inbox statuses.
const (
	EventStatusReceived   EventStatus = "received"
	EventStatusProcessing EventStatus = "processing"
	EventStatusRetryWait  EventStatus = "retry_wait"
	EventStatusProcessed  EventStatus = "processed"
	EventStatusDeadLetter EventStatus = "dead_letter"
)

// Valid reports whether the event status is supported.
func (s EventStatus) Valid() bool {
	switch s {
	case EventStatusReceived, EventStatusProcessing, EventStatusRetryWait,
		EventStatusProcessed, EventStatusDeadLetter:
		return true
	}
	return false
}

// InboundEvent is the canonical envelope and durable inbox record for an
// external automation event. Identity is scoped to (Source, SourceInstanceID,
// SourceEventID) — never payload hash alone.
type InboundEvent struct {
	ID                  uuid.UUID
	Source              string
	SourceInstanceID    string
	SourceEventID       string
	EventType           string
	WorkflowExternalID  string
	ExecutionExternalID string
	SchemaVersion       int
	OccurredAt          time.Time
	ReceivedAt          time.Time
	Payload             json.RawMessage
	Status              EventStatus
	Attempts            int
	MaxAttempts         int
	NextAttemptAt       time.Time
	LockedAt            *time.Time
	LockedBy            string
	LastError           string
	ProcessedAt         *time.Time
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// EventStats summarizes inbox depth and health across processing states.
type EventStats struct {
	Received      int64
	Processing    int64
	RetryWait     int64
	Processed     int64
	DeadLetter    int64
	OldestPending *time.Time
	LastProcessed *time.Time
}
