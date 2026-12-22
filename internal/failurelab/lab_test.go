package failurelab

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Aparnap2/flowguard/internal/domain"
)

func TestFailureLabTimeoutAfterCommitAndZeroDuplicates(t *testing.T) {
	sim := NewProviderSimulator("courier")
	sim.SetApplyMode(ModeTimeoutAfterCommit, nil)

	// 1. Call times out after provider committed to durable ledger.
	err := sim.Apply("ord-100:courier", "awb_77", json.RawMessage(`{"status":"booked"}`))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}

	// 2. Read-only verification resolves ambiguity WITHOUT a second write!
	obs, vErr := sim.VerifyEffect(context.Background(), domain.ExternalEffect{IdempotencyKey: "ord-100:courier"})
	if vErr != nil || !obs.Found || obs.ExternalRef != "awb_77" {
		t.Fatalf("expected confirmed ledger entry without retry: obs=%+v err=%v", obs, vErr)
	}
	if sim.TotalEntries() != 1 || sim.DuplicateWrites() != 0 {
		t.Fatalf("expected 1 entry and 0 duplicate writes, got total=%d dups=%d", sim.TotalEntries(), sim.DuplicateWrites())
	}
}

func TestFailureLabRetailFulfillmentReferenceScenario(t *testing.T) {
	ctx := context.Background()
	courier := NewProviderSimulator("courier")
	packing := NewProviderSimulator("packing_evidence")
	billing := NewProviderSimulator("accounting")

	// Simulate retail fulfillment:
	// - courier booked (normal)
	// - packing video upload times out AFTER committing
	// - accounting invoice fails to match expected amount (conflict)
	if err := courier.Apply("ord-202:courier", "awb_901", json.RawMessage(`{"status":"booked"}`)); err != nil {
		t.Fatal(err)
	}
	packing.SetApplyMode(ModeTimeoutAfterCommit, nil)
	if err := packing.Apply("ord-202:video", "vid_55", json.RawMessage(`{"uploaded":true}`)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("expected simulated timeout after commit")
	}
	billing.SetApplyMode(ModeConflict, json.RawMessage(`{"status":"invoiced","total":99}`))
	if err := billing.Apply("ord-202:inv", "inv_88", json.RawMessage(`{"status":"invoiced","total":150}`)); err != nil {
		t.Fatal(err)
	}

	// Independent read-only checks expose exact truth with 0 duplicate writes.
	cObs, _ := courier.VerifyEffect(ctx, domain.ExternalEffect{IdempotencyKey: "ord-202:courier"})
	pObs, _ := packing.VerifyEffect(ctx, domain.ExternalEffect{IdempotencyKey: "ord-202:video"})
	bObs, _ := billing.VerifyEffect(ctx, domain.ExternalEffect{IdempotencyKey: "ord-202:inv"})

	if !cObs.Found || !pObs.Found || !bObs.Found {
		t.Fatalf("expected all 3 entries observable in ledgers: c=%+v p=%+v b=%+v", cObs, pObs, bObs)
	}
	if string(bObs.ObservedState) != `{"status":"invoiced","total":99}` {
		t.Fatalf("expected billing conflict preserved, got %s", string(bObs.ObservedState))
	}
	if courier.DuplicateWrites()+packing.DuplicateWrites()+billing.DuplicateWrites() != 0 {
		t.Fatal("unexpected duplicate side effect")
	}
}
