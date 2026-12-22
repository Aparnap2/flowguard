package domain

import (
	"time"

	"github.com/google/uuid"
)

// InstanceStatus describes the connection state of an n8n instance.
type InstanceStatus string

// Supported instance statuses.
const (
	InstanceStatusPending      InstanceStatus = "pending"
	InstanceStatusConnected    InstanceStatus = "connected"
	InstanceStatusAuthFailed   InstanceStatus = "auth_failed"
	InstanceStatusUnreachable  InstanceStatus = "unreachable"
	InstanceStatusIncompatible InstanceStatus = "incompatible"
	InstanceStatusPaused       InstanceStatus = "paused"
)

// Valid reports whether the status is supported.
func (s InstanceStatus) Valid() bool {
	switch s {
	case InstanceStatusPending, InstanceStatusConnected, InstanceStatusAuthFailed,
		InstanceStatusUnreachable, InstanceStatusIncompatible, InstanceStatusPaused:
		return true
	}
	return false
}

// N8NInstance is a stored n8n instance. APIKeyCiphertext is included in the
// domain value for storage access but must never be rendered or logged.
type N8NInstance struct {
	ID               uuid.UUID
	Name             string
	BaseURL          string
	APIKeyCiphertext []byte
	Status           InstanceStatus
	LastCheckedAt    *time.Time
	LastError        string
	LastSyncedAt     *time.Time
	CreatedBy        *uuid.UUID
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// N8NWorkflow is the stored projection of an n8n workflow from the public API.
// Raw node definitions and credentials are deliberately not projected.
type N8NWorkflow struct {
	ID                uuid.UUID
	InstanceID        uuid.UUID
	ExternalID        string
	Name              string
	Active            bool
	ActiveVersionID   string
	VersionID         string
	TriggerCount      int
	IsArchived        bool
	IsPresent         bool
	ExternalCreatedAt time.Time
	ExternalUpdatedAt time.Time
	FirstSeenAt       time.Time
	LastSeenAt        time.Time
}

// N8NExecution is the stored projection of an n8n execution from the public
// API. Status is one of the documented n8n execution statuses.
type N8NExecution struct {
	ID                 uuid.UUID
	InstanceID         uuid.UUID
	ExternalID         string
	WorkflowExternalID string
	Status             string
	Mode               string
	StartedAt          time.Time
	StoppedAt          time.Time
	Finished           bool
	RetryOf            string
	RetrySuccessID     string
	WorkflowVersionID  string
	FirstSeenAt        time.Time
	LastSeenAt         time.Time
}
