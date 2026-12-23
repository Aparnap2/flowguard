package storage

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Aparnap2/flowguard/internal/storage/sqlcgen"
)

// RetentionPolicy configures bounded cleanup of historical operational rows.
// Append-only audit_events and non-processed inbox rows (received, processing,
// retry_wait, dead_letter) are never deleted by retention cleanup.
type RetentionPolicy struct {
	ProcessedEventsBefore time.Time
	ReconciliationsBefore time.Time
	BatchLimit            int
}

// RetentionSummary reports rows deleted during one bounded cleanup pass.
type RetentionSummary struct {
	PrunedProcessedEvents int64
	PrunedReconciliations int64
}

// RunRetentionCleanup deletes up to BatchLimit expired rows per category.
func (s *Store) RunRetentionCleanup(ctx context.Context, p RetentionPolicy) (RetentionSummary, error) {
	limit := p.BatchLimit
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	var out RetentionSummary
	if !p.ProcessedEventsBefore.IsZero() {
		n, err := s.q.PruneProcessedEvents(ctx, sqlcgen.PruneProcessedEventsParams{
			ProcessedAt: pgtype.Timestamptz{Time: p.ProcessedEventsBefore, Valid: true},
			Limit:       int32(limit),
		})
		if err != nil {
			return out, err
		}
		out.PrunedProcessedEvents = n
	}
	if !p.ReconciliationsBefore.IsZero() {
		n, err := s.q.PruneReconciliationAttempts(ctx, sqlcgen.PruneReconciliationAttemptsParams{
			CompletedAt: pgtype.Timestamptz{Time: p.ReconciliationsBefore, Valid: true},
			Limit:       int32(limit),
		})
		if err != nil {
			return out, err
		}
		out.PrunedReconciliations = n
	}
	return out, nil
}
