package domain

import (
	"time"

	"github.com/google/uuid"
)

// DriftKind classifies a detected operational drift condition.
type DriftKind string

// Supported drift kinds.
const (
	DriftStaleOperation    DriftKind = "stale_operation"
	DriftRepeatedFailure   DriftKind = "repeated_failure"
	DriftOpenDiscrepancy   DriftKind = "open_discrepancy"
	DriftStaleVerification DriftKind = "stale_verification"
)

// DriftFinding is a deduplicated drift alert persisted by bounded M11 scans.
type DriftFinding struct {
	ID              uuid.UUID
	Fingerprint     string
	Kind            DriftKind
	Severity        DiscrepancySeverity
	ScopeType       string
	ScopeID         string
	Summary         string
	ThresholdValue  string
	ObservedValue   string
	Status          string
	FirstDetectedAt time.Time
	LastDetectedAt  time.Time
	ResolvedAt      *time.Time
}

// DriftScanSummary summarizes one bounded M11 drift detection scan.
type DriftScanSummary struct {
	ScannedOperations    int
	ScannedDiscrepancies int
	ActiveFindings       int
	ScannedAt            time.Time
}
