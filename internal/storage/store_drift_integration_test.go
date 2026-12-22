//go:build integration

package storage

import (
	"testing"

	"github.com/Aparnap2/flowguard/internal/domain"
)

func TestDriftFindingsDedupAndAutoResolve(t *testing.T) {
	store, ctx := integrationStore(t)

	// Scan 1: upsert 1 finding.
	f1, err := store.SyncDriftFindings(ctx, []domain.DriftFinding{{
		Fingerprint:    "stale_operation:test-1",
		Kind:           domain.DriftStaleOperation,
		Severity:       domain.SeverityWarning,
		ScopeType:      "operation",
		ScopeID:        "test-1",
		Summary:        "stuck 45m",
		ThresholdValue: "30m",
		ObservedValue:  "45m",
	}})
	if err != nil || len(f1) != 1 || f1[0].Status != "open" {
		t.Fatalf("scan 1 = %+v err=%v", f1, err)
	}

	// Scan 2: same fingerprint escalates severity without creating duplicate.
	f2, err := store.SyncDriftFindings(ctx, []domain.DriftFinding{{
		Fingerprint:    "stale_operation:test-1",
		Kind:           domain.DriftStaleOperation,
		Severity:       domain.SeverityError,
		ScopeType:      "operation",
		ScopeID:        "test-1",
		Summary:        "stuck 3h",
		ThresholdValue: "30m",
		ObservedValue:  "3h",
	}})
	if err != nil || len(f2) != 1 || f2[0].ID != f1[0].ID || f2[0].Severity != domain.SeverityError {
		t.Fatalf("scan 2 should upsert same row: %+v err=%v", f2, err)
	}

	open, err := store.ListOpenDriftFindings(ctx, 10)
	if err != nil || len(open) != 1 {
		t.Fatalf("expected 1 open finding, got %d err=%v", len(open), err)
	}

	// Scan 3: cleared finding auto-resolves.
	if _, err := store.SyncDriftFindings(ctx, nil); err != nil {
		t.Fatalf("scan 3: %v", err)
	}
	open, err = store.ListOpenDriftFindings(ctx, 10)
	if err != nil || len(open) != 0 {
		t.Fatalf("expected 0 open findings after clear, got %d err=%v", len(open), err)
	}
}
