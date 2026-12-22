package drift

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
)

type fakeDriftStore struct {
	ops   []domain.BusinessOperation
	discs []domain.Discrepancy
	open  []domain.DriftFinding
}

func (f *fakeDriftStore) ListOperations(_ context.Context, state domain.OperationState, _ int) ([]domain.BusinessOperation, error) {
	out := make([]domain.BusinessOperation, 0)
	for _, o := range f.ops {
		if o.State == state {
			out = append(out, o)
		}
	}
	return out, nil
}

func (f *fakeDriftStore) ListOpenDiscrepancies(context.Context, int) ([]domain.Discrepancy, error) {
	return f.discs, nil
}

func (f *fakeDriftStore) SyncDriftFindings(_ context.Context, findings []domain.DriftFinding) ([]domain.DriftFinding, error) {
	f.open = findings
	return findings, nil
}

func (f *fakeDriftStore) ListOpenDriftFindings(context.Context, int) ([]domain.DriftFinding, error) {
	return f.open, nil
}

func TestDriftScanDetectsStaleAndOpenDiscrepancy(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	opID := uuid.New()
	store := &fakeDriftStore{
		ops: []domain.BusinessOperation{
			{ID: opID, BusinessKey: "ORD-1", State: domain.OperationStateUnknown, UpdatedAt: now.Add(-3 * time.Hour)},
			{ID: uuid.New(), BusinessKey: "ORD-2", State: domain.OperationStateUnknown, UpdatedAt: now.Add(-5 * time.Minute)},
		},
		discs: []domain.Discrepancy{
			{ID: uuid.New(), OperationID: opID, Provider: "courier", Category: domain.DiscrepancyMissingExternalRecord, Severity: domain.SeverityError, ObservedSummary: "absent"},
		},
	}
	svc, err := NewService(store, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{
		StaleOperationAfter: 30 * time.Minute,
		MaxScanLimit:        50,
		Now:                 func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	summary, findings, err := svc.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if summary.ActiveFindings != 2 {
		t.Fatalf("expected 2 findings (1 stale op + 1 open discrepancy), got %+v", summary)
	}
	if findings[0].Kind != domain.DriftStaleOperation || findings[0].Severity != domain.SeverityError {
		t.Fatalf("expected error-severity stale_operation, got %+v", findings[0])
	}
	if findings[1].Kind != domain.DriftOpenDiscrepancy || findings[1].ScopeID != "courier" {
		t.Fatalf("expected open_discrepancy for courier, got %+v", findings[1])
	}
}
