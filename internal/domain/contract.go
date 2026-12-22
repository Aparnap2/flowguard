package domain

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Contract declares the expected business invariants and assertions for a
// workflow. Rules are stored in immutable ContractVersion records.
type Contract struct {
	ID                 uuid.UUID
	Name               string
	Description        string
	WorkflowExternalID string
	LatestVersion      int
	CreatedBy          *uuid.UUID
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// ContractVersion is an immutable snapshot of a Contract's evaluation rules.
type ContractVersion struct {
	ID          uuid.UUID
	ContractID  uuid.UUID
	Version     int
	Rules       json.RawMessage
	ContentHash string
	CreatedBy   *uuid.UUID
	CreatedAt   time.Time
}

// ContractRun records one evaluation of a ContractVersion against an
// input/output sample, along with regression status against the last passing run.
type ContractRun struct {
	ID                 uuid.UUID
	ContractID         uuid.UUID
	ContractVersionID  uuid.UUID
	Version            int
	Passed             bool
	Regression         bool
	RegressedFromRunID *uuid.UUID
	InputSample        json.RawMessage
	OutputSample       json.RawMessage
	Summary            string
	TriggeredBy        *uuid.UUID
	CreatedAt          time.Time
	Results            []ContractRunResult
}

// ContractRunResult records the outcome of a single rule within a ContractRun.
type ContractRunResult struct {
	ID        uuid.UUID
	RunID     uuid.UUID
	RuleID    string
	RuleKind  string
	Evaluator string
	Passed    bool
	Message   string
	Details   json.RawMessage
	Position  int
}
