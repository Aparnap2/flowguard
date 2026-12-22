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

func TestBusinessOperationIdempotencyAndConcurrency(t *testing.T) {
	store, ctx := integrationStore(t)

	// 1. Concurrent OpenOperation calls with same key create exactly 1 row.
	const callers = 6
	var wg sync.WaitGroup
	var mu sync.Mutex
	var createdCount, existingCount int
	var opIDs []string
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			op, created, err := store.OpenOperation(ctx, OpenOperationParams{
				OperationType: "invoice.process",
				BusinessKey:   "INV-9001",
				CorrelationID: "corr-1",
				Actor:         "system",
			})
			if err != nil {
				t.Errorf("open operation: %v", err)
				return
			}
			mu.Lock()
			if created {
				createdCount++
			} else {
				existingCount++
			}
			opIDs = append(opIDs, op.ID.String())
			mu.Unlock()
		}()
	}
	wg.Wait()
	if createdCount != 1 || existingCount != callers-1 {
		t.Fatalf("expected 1 created and %d existing, got %d / %d", callers-1, createdCount, existingCount)
	}

	op, err := store.GetOperation(ctx, uuid.MustParse(opIDs[0]))
	if err != nil {
		t.Fatal(err)
	}

	// 2. Concurrent TransitionOperation: only ONE worker wins version 1 -> 2.
	var tWG sync.WaitGroup
	var tMu sync.Mutex
	var wins, conflicts int
	for _, actor := range []string{"worker-1", "worker-2"} {
		tWG.Add(1)
		go func(a string) {
			defer tWG.Done()
			_, tErr := store.TransitionOperation(ctx, TransitionOperationParams{
				ID:              op.ID,
				ExpectedState:   domain.OperationStateReceived,
				ExpectedVersion: 1,
				ToState:         domain.OperationStateValidating,
				Reason:          "start validation",
				Actor:           a,
			})
			tMu.Lock()
			switch {
			case tErr == nil:
				wins++
			case errors.Is(tErr, ErrOperationConflict):
				conflicts++
			default:
				t.Errorf("unexpected transition err: %v", tErr)
			}
			tMu.Unlock()
		}(actor)
	}
	tWG.Wait()
	if wins != 1 || conflicts != 1 {
		t.Fatalf("expected 1 win and 1 conflict, got wins=%d conflicts=%d", wins, conflicts)
	}

	// 3. Correlate an inbound event + execution ID and upsert a checkpoint.
	evt, _, err := store.IngestEvent(ctx, IngestEventParams{
		Source: "n8n", SourceInstanceID: "i1", SourceEventID: "e-9001",
		EventType: "execution.finished", WorkflowExternalID: "wf-1", ExecutionExternalID: "exec-9001",
		OccurredAt: time.Now().UTC(), Payload: json.RawMessage(`{}`), MaxAttempts: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.LinkOperationEvent(ctx, LinkOperationEventParams{
		OperationID: op.ID, EventInboxID: &evt.ID,
		WorkflowExternalID: "wf-1", ExecutionExternalID: "exec-9001",
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	cp, err := store.UpsertCheckpoint(ctx, UpsertCheckpointParams{
		OperationID: op.ID, Name: "create_invoice", Status: domain.CheckpointCompleted,
		ExternalRef: "qb-77", ReplaySafety: domain.ReplaySafetyUnsafe,
		Evidence: json.RawMessage(`{"http_status":201}`), VerifiedAt: &now,
	})
	if err != nil || cp.Status != domain.CheckpointCompleted {
		t.Fatalf("upsert checkpoint = %+v err=%v", cp, err)
	}

	// 4. Verify append-only transition history (initial + 1 winning transition).
	history, err := store.ListOperationTransitions(ctx, op.ID)
	if err != nil || len(history) != 2 {
		t.Fatalf("expected 2 transitions, got %d err=%v", len(history), err)
	}
	if history[0].ToState != domain.OperationStateReceived || history[1].ToState != domain.OperationStateValidating {
		t.Fatalf("unexpected history: %+v", history)
	}
}
