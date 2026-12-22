package domain

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// ConsistencyStatus classifies the cross-system consistency state of an
// operation or individual external effect.
type ConsistencyStatus string

// Supported consistency statuses.
const (
	ConsistencyConsistent          ConsistencyStatus = "consistent"
	ConsistencyInconsistent        ConsistencyStatus = "inconsistent"
	ConsistencyPartiallyConsistent ConsistencyStatus = "partially_consistent"
	ConsistencyPending             ConsistencyStatus = "pending"
	ConsistencyUnknown             ConsistencyStatus = "unknown"
)

// Valid reports whether s is a supported consistency status.
func (s ConsistencyStatus) Valid() bool {
	switch s {
	case ConsistencyConsistent, ConsistencyInconsistent, ConsistencyPartiallyConsistent,
		ConsistencyPending, ConsistencyUnknown:
		return true
	}
	return false
}

// DiscrepancyCategory classifies a detected cross-system discrepancy.
type DiscrepancyCategory string

// Supported discrepancy categories.
const (
	DiscrepancyMissingEffect           DiscrepancyCategory = "missing_effect"
	DiscrepancyUnconfirmedEffect       DiscrepancyCategory = "unconfirmed_effect"
	DiscrepancyMissingExternalRecord   DiscrepancyCategory = "missing_external_record"
	DiscrepancyUnexpectedExternalState DiscrepancyCategory = "unexpected_external_state"
	DiscrepancyFieldMismatch           DiscrepancyCategory = "field_mismatch"
	DiscrepancyConflictingVerification DiscrepancyCategory = "conflicting_verification"
	DiscrepancyStaleVerification       DiscrepancyCategory = "stale_verification"
	DiscrepancyMissingEvidence         DiscrepancyCategory = "missing_evidence"
	DiscrepancyDuplicateEffect         DiscrepancyCategory = "duplicate_effect"
	DiscrepancyProviderUnavailable     DiscrepancyCategory = "provider_unavailable"
)

// DiscrepancySeverity classifies operator urgency for a discrepancy.
type DiscrepancySeverity string

// Supported discrepancy severities.
const (
	SeverityInfo     DiscrepancySeverity = "info"
	SeverityWarning  DiscrepancySeverity = "warning"
	SeverityError    DiscrepancySeverity = "error"
	SeverityCritical DiscrepancySeverity = "critical"
)

// EvidenceProvenance records who/what produced a verification observation and
// under what freshness/authority policy it was evaluated.
type EvidenceProvenance struct {
	Provider       string     `json:"provider"`
	VerificationID int64      `json:"verification_id,omitempty"`
	ObservedRef    string     `json:"observed_ref,omitempty"`
	ObservedAt     *time.Time `json:"observed_at,omitempty"`
	Authoritative  bool       `json:"authoritative"`
	MaxAgeSeconds  int64      `json:"max_age_seconds"`
	Policy         string     `json:"policy"`
}

// ConsistencyRun is an immutable historical record of one cross-system
// consistency evaluation for a BusinessOperation.
type ConsistencyRun struct {
	ID               uuid.UUID
	OperationID      uuid.UUID
	Status           ConsistencyStatus
	EvaluatorVersion string
	TotalEffects     int
	ConfirmedCount   int
	DiscrepancyCount int
	UnknownCount     int
	Summary          string
	EvaluatedAt      time.Time
}

// ConsistencyItem captures the per-effect evaluation and evidence provenance
// for one ConsistencyRun.
type ConsistencyItem struct {
	ID             uuid.UUID
	RunID          uuid.UUID
	EffectID       uuid.UUID
	Provider       string
	EffectType     string
	Status         ConsistencyStatus
	VerificationID *int64
	Provenance     json.RawMessage
	Reason         string
	EvaluatedAt    time.Time
}

// Discrepancy is a deduplicated, fingerprinted cross-system finding associated
// with an operation. Raw provider payloads are deliberately excluded.
type Discrepancy struct {
	ID               uuid.UUID
	OperationID      uuid.UUID
	EffectID         *uuid.UUID
	Fingerprint      string
	Provider         string
	Category         DiscrepancyCategory
	Severity         DiscrepancySeverity
	ExpectedSummary  string
	ObservedSummary  string
	EvidenceRefs     json.RawMessage
	ResolutionStatus string
	FirstDetectedAt  time.Time
	LastDetectedAt   time.Time
	ResolvedAt       *time.Time
}

// ConsistencyDetail aggregates a ConsistencyRun with its items and discrepancies.
type ConsistencyDetail struct {
	Run           ConsistencyRun
	Items         []ConsistencyItem
	Discrepancies []Discrepancy
}
