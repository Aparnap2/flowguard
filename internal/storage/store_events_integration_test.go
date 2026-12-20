//go:build integration

package storage

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
)

func TestEventInboxDedupeAndConcurrentClaim(t *testing.T) {
	store, ctx := integrationStore(t)

	// 1. Concurrent duplicate deliveries produce exactly 1 stored row.
	const callers = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	var inserted, dups int
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, dup, err := store.IngestEvent(ctx, IngestEventParams{
				Source:           "n8n",
				SourceInstanceID: "inst-1",
				SourceEventID:    "evt-same",
				EventType:        "execution.finished",
				OccurredAt:       time.Now().UTC(),
				Payload:          json.RawMessage(`{"amount":42}`),
				MaxAttempts:      3,
			})
			if err != nil {
				t.Errorf("ingest duplicate: %v", err)
				return
			}
			mu.Lock()
			if dup {
				dups++
			} else {
				inserted++
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	if inserted != 1 || dups != callers-1 {
		t.Fatalf("expected 1 insert and %d dups, got inserted=%d dups=%d", callers-1, inserted, dups)
	}

	// 2. Identical payload with DIFFERENT source_event_id inserts separately.
	_, dup, err := store.IngestEvent(ctx, IngestEventParams{
		Source:           "n8n",
		SourceInstanceID: "inst-1",
		SourceEventID:    "evt-distinct",
		EventType:        "execution.finished",
		OccurredAt:       time.Now().UTC(),
		Payload:          json.RawMessage(`{"amount":42}`),
		MaxAttempts:      3,
	})
	if err != nil || dup {
		t.Fatalf("expected distinct event to insert, dup=%v err=%v", dup, err)
	}

	// 3. Concurrent workers using FOR UPDATE SKIP LOCKED claim disjoint sets.
	claimedBy := make(map[uuid.UUID]string)
	var claimMu sync.Mutex
	var claimWG sync.WaitGroup
	for _, worker := range []string{"worker-a", "worker-b"} {
		claimWG.Add(1)
		go func(w string) {
			defer claimWG.Done()
			evts, cErr := store.ClaimEvents(ctx, w, time.Now().UTC().Add(-time.Minute), 10)
			if cErr != nil {
				t.Errorf("claim by %s: %v", w, cErr)
				return
			}
			claimMu.Lock()
			for _, e := range evts {
				if prev, seen := claimedBy[e.ID]; seen {
					t.Errorf("event %s claimed by both %s and %s", e.ID, prev, w)
				}
				claimedBy[e.ID] = w
			}
			claimMu.Unlock()
		}(worker)
	}
	claimWG.Wait()
	if len(claimedBy) != 2 {
		t.Fatalf("expected 2 claimed events, got %d", len(claimedBy))
	}

	// 4. Wrong worker cannot finalize an event it does not own.
	for id, owner := range claimedBy {
		wrong := "worker-x"
		if err := store.MarkEventProcessed(ctx, id, wrong); !errors.Is(err, ErrEventLockLost) {
			t.Fatalf("expected ErrEventLockLost for wrong worker, got %v", err)
		}
		if err := store.MarkEventProcessed(ctx, id, owner); err != nil {
			t.Fatalf("owner finalize failed: %v", err)
		}
	}

	stats, err := store.GetEventStats(ctx)
	if err != nil || stats.Processed != 2 || stats.Received != 0 {
		t.Fatalf("unexpected stats: %+v err=%v", stats, err)
	}
}

func TestEventStaleLeaseRecoveryAndDeadLetterReprocess(t *testing.T) {
	store, ctx := integrationStore(t)

	owner, err := store.CreateUser(ctx, CreateUserParams{
		Email: "ops@example.com", PasswordHash: "x", Role: domain.RoleOwner,
		Audit: domain.AuditEvent{Action: "user.created"},
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	evt, _, err := store.IngestEvent(ctx, IngestEventParams{
		Source:           "n8n",
		SourceInstanceID: "inst-1",
		SourceEventID:    "evt-crash",
		EventType:        "execution.finished",
		OccurredAt:       time.Now().UTC(),
		Payload:          json.RawMessage(`{}`),
		MaxAttempts:      2,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Worker-1 claims event and simulates crash (never finalizes).
	claimed, err := store.ClaimEvents(ctx, "worker-1", time.Now().UTC().Add(-time.Minute), 5)
	if err != nil || len(claimed) != 1 || claimed[0].Attempts != 1 {
		t.Fatalf("worker-1 claim = %+v err=%v", claimed, err)
	}

	// Fresh lease is NOT reclaimed.
	reclaimed, err := store.ClaimEvents(ctx, "worker-2", time.Now().UTC().Add(-time.Minute), 5)
	if err != nil || len(reclaimed) != 0 {
		t.Fatalf("expected 0 reclaimed before lease expires, got %+v err=%v", reclaimed, err)
	}

	// Once staleBefore moves past locked_at, worker-2 safely reclaims it.
	reclaimed, err = store.ClaimEvents(ctx, "worker-2", time.Now().UTC().Add(time.Minute), 5)
	if err != nil || len(reclaimed) != 1 || reclaimed[0].ID != evt.ID || reclaimed[0].Attempts != 2 {
		t.Fatalf("expected worker-2 reclaim, got %+v err=%v", reclaimed, err)
	}

	// Dead-letter transition and manual reprocess + audit.
	if err := store.MarkEventDeadLetter(ctx, evt.ID, "worker-2", "max attempts"); err != nil {
		t.Fatalf("dead letter: %v", err)
	}
	requeued, err := store.ReprocessDeadLetterEvent(ctx, ReprocessEventParams{
		ID:    evt.ID,
		Audit: domain.AuditEvent{ActorUserID: &owner.ID, Action: "event.reprocessed"},
	})
	if err != nil {
		t.Fatalf("reprocess: %v", err)
	}
	if requeued.Status != domain.EventStatusReceived || requeued.Attempts != 0 {
		t.Fatalf("unexpected requeued event: %+v", requeued)
	}
}
