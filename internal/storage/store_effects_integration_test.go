//go:build integration

package storage

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
)

func TestExternalEffectsIdempotencyAndHistory(t *testing.T) {
	store, ctx := integrationStore(t)

	op, _, err := store.OpenOperation(ctx, OpenOperationParams{
		OperationType: "invoice.process",
		BusinessKey:   "INV-M8",
		Actor:         "system",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Concurrent registration with same (provider, idempotency_key) -> 1 row.
	const callers = 5
	var wg sync.WaitGroup
	var mu sync.Mutex
	var created, existing int
	var effectID uuid.UUID
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			eff, c, rErr := store.RegisterExternalEffect(ctx, RegisterEffectParams{
				OperationID:    op.ID,
				CheckpointName: "create_invoice",
				Provider:       "quickbooks",
				EffectType:     "invoice.create",
				IdempotencyKey: "qb-idem-8",
				ExpectedState:  json.RawMessage(`{"status":"open","total":250}`),
			})
			if rErr != nil {
				t.Errorf("register effect: %v", rErr)
				return
			}
			mu.Lock()
			effectID = eff.ID
			if c {
				created++
			} else {
				existing++
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	if created != 1 || existing != callers-1 {
		t.Fatalf("expected 1 created and %d existing, got %d / %d", callers-1, created, existing)
	}

	// Record sequence: unknown -> conflicting -> confirmed.
	for _, step := range []struct {
		status domain.VerificationStatus
		ref    string
		obs    string
		diff   string
	}{
		{domain.VerificationUnknown, "", `{}`, ""},
		{domain.VerificationConflicting, "qb_42", `{"status":"draft","total":250}`, "status: expected open, observed draft"},
		{domain.VerificationConfirmed, "qb_42", `{"status":"open","total":250}`, ""},
	} {
		if _, _, err := store.RecordVerification(ctx, RecordVerificationParams{
			EffectID: effectID, OperationID: op.ID, Provider: "quickbooks",
			Status: step.status, ObservedRef: step.ref, ObservedState: json.RawMessage(step.obs),
			Discrepancy: step.diff, Reason: "test check",
		}); err != nil {
			t.Fatalf("record verification %s: %v", step.status, err)
		}
	}

	eff, err := store.GetExternalEffect(ctx, effectID)
	if err != nil || eff.VerificationStatus != domain.VerificationConfirmed || eff.ExternalRef != "qb_42" || eff.LastVerifiedAt == nil {
		t.Fatalf("unexpected effect after checks: %+v err=%v", eff, err)
	}

	hist, err := store.ListExternalVerificationsByEffect(ctx, effectID, 10)
	if err != nil || len(hist) != 3 {
		t.Fatalf("expected 3 verification records, got %d err=%v", len(hist), err)
	}
	if hist[0].Status != domain.VerificationConfirmed || hist[1].Status != domain.VerificationConflicting || hist[2].Status != domain.VerificationUnknown {
		t.Fatalf("unexpected history ordering: %+v", hist)
	}
}
