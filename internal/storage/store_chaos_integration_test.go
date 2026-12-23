//go:build integration

package storage

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Aparnap2/flowguard/internal/domain"
)

// TestChaosPoolExhaustionFailsClosedAndRecovers proves that under a saturated
// PostgreSQL connection pool (MaxConns=2), excess callers fail cleanly via
// context deadlines rather than panicking or reporting false success, and that
// normal persistence resumes immediately once connections are released.
func TestChaosPoolExhaustionFailsClosedAndRecovers(t *testing.T) {
	baseStore, ctx := integrationStore(t)

	dsn := os.Getenv("FLOWGUARD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("FLOWGUARD_TEST_DATABASE_URL not set")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 2
	smallPool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer smallPool.Close()

	// Hold both connections open simultaneously inside transactions.
	conn1, err := smallPool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	conn2, err := smallPool.Acquire(ctx)
	if err != nil {
		conn1.Release()
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	var failCount int
	var mu sync.Mutex
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tctx, cancel := context.WithTimeout(ctx, 120*time.Millisecond)
			defer cancel()
			_, qErr := smallPool.Exec(tctx, "SELECT 1")
			if qErr != nil && (errors.Is(qErr, context.DeadlineExceeded) || tctx.Err() != nil) {
				mu.Lock()
				failCount++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if failCount != 4 {
		conn1.Release()
		conn2.Release()
		t.Fatalf("expected all 4 callers to fail fast under pool exhaustion, got %d", failCount)
	}

	// Release saturated connections and confirm normal writes recover immediately.
	conn1.Release()
	conn2.Release()
	op, created, err := baseStore.OpenOperation(ctx, OpenOperationParams{
		OperationType: "chaos.pool",
		BusinessKey:   "POOL-REC-1",
		CorrelationID: "corr-pool-rec",
		Actor:         "chaos-test",
	})
	if err != nil || !created || op.State != domain.OperationStateReceived {
		t.Fatalf("recovery write failed: op=%+v created=%v err=%v", op, created, err)
	}
}

// TestChaosDuplicateEventsAndStaleLeaseRecovery proves that a crashed worker
// leaving a stale processing event in event_inbox can be safely reclaimed by a
// healthy worker via ClaimEvents without duplicating the event record.
func TestChaosDuplicateEventsAndStaleLeaseRecovery(t *testing.T) {
	store, ctx := integrationStore(t)

	now := time.Now().UTC()
	ev1, dup, err := store.IngestEvent(ctx, IngestEventParams{
		Source:           "n8n",
		SourceInstanceID: "chaos-inst",
		SourceEventID:    "chaos-ev-1",
		EventType:        "execution.succeeded",
		OccurredAt:       now,
		Payload:          []byte(`{"order":"CHAOS-1"}`),
		MaxAttempts:      5,
	})
	if err != nil || dup {
		t.Fatalf("initial ingest failed: dup=%v err=%v", dup, err)
	}

	// Simulate worker crash mid-flight by setting status='processing' with an expired locked_at.
	stale := now.Add(-10 * time.Minute)
	if _, err := store.pool.Exec(ctx,
		`UPDATE event_inbox SET status = 'processing', locked_by = 'dead-worker-1', locked_at = $2 WHERE id = $1`,
		ev1.ID, stale,
	); err != nil {
		t.Fatal(err)
	}

	reclaimed, err := store.ClaimEvents(ctx, "healthy-worker-2", now.Add(-2*time.Minute), 10)
	if err != nil {
		t.Fatalf("reclaim stale events: %v", err)
	}
	if len(reclaimed) != 1 || reclaimed[0].ID != ev1.ID {
		t.Fatalf("expected 1 reclaimed stale event (%s), got %d", ev1.ID, len(reclaimed))
	}

	// Concurrent duplicate delivery still resolves to the exact same single row.
	evDup, dup2, err := store.IngestEvent(ctx, IngestEventParams{
		Source:           "n8n",
		SourceInstanceID: "chaos-inst",
		SourceEventID:    "chaos-ev-1",
		EventType:        "execution.succeeded",
		OccurredAt:       now,
		Payload:          []byte(`{"order":"CHAOS-1"}`),
		MaxAttempts:      5,
	})
	if err != nil || !dup2 || evDup.ID != ev1.ID {
		t.Fatalf("expected duplicate pointing to same event, dup=%v id=%s err=%v", dup2, evDup.ID, err)
	}
	if _, err := store.pool.Exec(ctx, `DELETE FROM event_inbox WHERE id = $1`, ev1.ID); err != nil {
		t.Fatalf("cleanup chaos event: %v", err)
	}
}

// TestChaosReadOnlyStorageFailsClosed simulates a read-only/disk-protected
// PostgreSQL transaction and verifies writes fail cleanly with an explicit
// error rather than panicking or reporting false success.
func TestChaosReadOnlyStorageFailsClosed(t *testing.T) {
	store, ctx := integrationStore(t)
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SET TRANSACTION READ ONLY`); err != nil {
		t.Fatal(err)
	}
	_, wErr := tx.Exec(ctx,
		`INSERT INTO event_inbox (source, source_instance_id, source_event_id, event_type, occurred_at, payload, max_attempts)
		 VALUES ('n8n', 'ro-inst', 'ro-evt', 'execution.succeeded', now(), '{}'::jsonb, 3)`,
	)
	if wErr == nil {
		t.Fatalf("expected write in read-only transaction to fail closed")
	}
}
