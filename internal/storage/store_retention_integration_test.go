//go:build integration

package storage

import (
	"testing"
	"time"
)

func TestRetentionCleanupOnlyPrunesExpiredProcessedEvents(t *testing.T) {
	store, ctx := integrationStore(t)
	now := time.Now().UTC()

	oldEvt, _, err := store.IngestEvent(ctx, IngestEventParams{
		Source: "n8n", SourceInstanceID: "ret-inst", SourceEventID: "old-proc",
		EventType: "execution.succeeded", OccurredAt: now.Add(-60 * 24 * time.Hour),
		Payload: []byte(`{}`), MaxAttempts: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx,
		`UPDATE event_inbox SET status = 'processed', processed_at = $2 WHERE id = $1`,
		oldEvt.ID, now.Add(-60*24*time.Hour),
	); err != nil {
		t.Fatal(err)
	}

	dlqEvt, _, err := store.IngestEvent(ctx, IngestEventParams{
		Source: "n8n", SourceInstanceID: "ret-inst", SourceEventID: "old-dlq",
		EventType: "execution.failed", OccurredAt: now.Add(-60 * 24 * time.Hour),
		Payload: []byte(`{}`), MaxAttempts: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx,
		`UPDATE event_inbox SET status = 'dead_letter', last_error = 'keep me' WHERE id = $1`,
		dlqEvt.ID,
	); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.pool.Exec(ctx, `DELETE FROM event_inbox WHERE id IN ($1, $2)`, oldEvt.ID, dlqEvt.ID)
	})

	sum, err := store.RunRetentionCleanup(ctx, RetentionPolicy{
		ProcessedEventsBefore: now.Add(-30 * 24 * time.Hour),
		BatchLimit:            50,
	})
	if err != nil {
		t.Fatalf("retention cleanup: %v", err)
	}
	if sum.PrunedProcessedEvents != 1 {
		t.Fatalf("expected 1 pruned processed event, got %d", sum.PrunedProcessedEvents)
	}
	var dlqStillThere int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM event_inbox WHERE id = $1`, dlqEvt.ID).Scan(&dlqStillThere); err != nil {
		t.Fatal(err)
	}
	if dlqStillThere != 1 {
		t.Fatalf("dead-letter event must never be pruned by retention cleanup")
	}
}
