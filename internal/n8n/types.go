package n8n

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

// ID is an n8n resource identifier. n8n has returned both numeric and string
// identifiers across versions, so decoding accepts either but always exposes a
// string.
type ID string

// UnmarshalJSON accepts a JSON string or number.
func (id *ID) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		*id = ""
		return nil
	}
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return fmt.Errorf("n8n id string: %w", err)
		}
		*id = ID(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(trimmed, &n); err != nil {
		return fmt.Errorf("n8n id must be string or number: %w", err)
	}
	*id = ID(n.String())
	return nil
}

// MarshalJSON always emits a string identifier.
func (id ID) MarshalJSON() ([]byte, error) {
	return json.Marshal(string(id))
}

// WorkflowSettings captures non-sensitive reliability settings exposed by the
// n8n public API. Credentials and node parameters are never captured.
type WorkflowSettings struct {
	ErrorWorkflow string `json:"errorWorkflow,omitempty"`
}

// Workflow holds the workflow metadata FlowGuard persists for discovery.
// Raw node definitions, credentials and pinned data are intentionally ignored:
// they may contain sensitive customer configuration.
type Workflow struct {
	ID              ID                `json:"id"`
	Name            string            `json:"name"`
	Active          bool              `json:"active"`
	ActiveVersionID *ID               `json:"activeVersionId,omitempty"`
	VersionID       *ID               `json:"versionId,omitempty"`
	TriggerCount    int               `json:"triggerCount"`
	IsArchived      bool              `json:"isArchived"`
	Settings        *WorkflowSettings `json:"settings,omitempty"`
	CreatedAt       *time.Time        `json:"createdAt,omitempty"`
	UpdatedAt       *time.Time        `json:"updatedAt,omitempty"`
}

// ExecutionStatus is the lifecycle status reported by n8n for an execution.
type ExecutionStatus string

// Execution statuses from the n8n public API.
const (
	ExecutionStatusNew      ExecutionStatus = "new"
	ExecutionStatusRunning  ExecutionStatus = "running"
	ExecutionStatusWaiting  ExecutionStatus = "waiting"
	ExecutionStatusSuccess  ExecutionStatus = "success"
	ExecutionStatusError    ExecutionStatus = "error"
	ExecutionStatusCrashed  ExecutionStatus = "crashed"
	ExecutionStatusCanceled ExecutionStatus = "canceled"
	ExecutionStatusUnknown  ExecutionStatus = "unknown"
)

// Valid reports whether the status is part of the documented n8n enum.
func (s ExecutionStatus) Valid() bool {
	switch s {
	case ExecutionStatusNew, ExecutionStatusRunning, ExecutionStatusWaiting,
		ExecutionStatusSuccess, ExecutionStatusError, ExecutionStatusCrashed,
		ExecutionStatusCanceled, ExecutionStatusUnknown:
		return true
	}
	return false
}

// Execution holds execution metadata only. FlowGuard polls with
// includeData=false; payloads are never fetched by the M2 discovery loop.
type Execution struct {
	ID                ID              `json:"id"`
	WorkflowID        ID              `json:"workflowId"`
	Status            ExecutionStatus `json:"status"`
	Mode              string          `json:"mode"`
	StartedAt         *time.Time      `json:"startedAt,omitempty"`
	StoppedAt         *time.Time      `json:"stoppedAt,omitempty"`
	Finished          bool            `json:"finished"`
	RetryOf           *ID             `json:"retryOf,omitempty"`
	RetrySuccessID    *ID             `json:"retrySuccessId,omitempty"`
	WorkflowVersionID *ID             `json:"workflowVersionId,omitempty"`
}

// Page is the envelope n8n returns for list endpoints.
type Page[T any] struct {
	Data       []T    `json:"data"`
	NextCursor string `json:"nextCursor"`
}

// IntString renders an ID as an int64 when it is numeric. It is used to order
// execution IDs without relying on lexicographic string comparison.
func (id ID) IntString() (int64, error) {
	n, err := strconv.ParseInt(string(id), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("execution id %q is not numeric: %w", string(id), err)
	}
	return n, nil
}
