//go:build integration

package storage

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
)

func TestConsistencyEvaluationIdempotencyAndResolution(t *testing.T) {
	store, ctx := integrationStore(t)

	op, _, err := store.OpenOperation(ctx, OpenOperationParams{
		OperationType: "onboarding.run", BusinessKey: "CUST-M9", Actor: "system",
	})
	if err != nil {
		t.Fatal(err)
	}
	eff, _, err := store.RegisterExternalEffect(ctx, RegisterEffectParams{
		OperationID: op.ID, CheckpointName: "crm_sync", Provider: "hubspot",
		EffectType: "contact.upsert", IdempotencyKey: "hs-m9",
		ExpectedState: json.RawMessage(`{"email":"a@example.com"}`),
	})
	if err != nil {
		t.Fatal(err)
	}

	fp := eff.ID.String() + ":field_mismatch"
	effID := eff.ID

	// Run 1 & Run 2 with same discrepancy: 2 historical runs, ONLY 1 discrepancy row!
	for range 2 {
		if _, err := store.SaveConsistencyEvaluation(ctx, SaveConsistencyParams{
			Run: domain.ConsistencyRun{
				ID: uuid.New(), OperationID: op.ID, Status: domain.ConsistencyInconsistent,
				EvaluatorVersion: "consistency-v1", TotalEffects: 1, DiscrepancyCount: 1,
				Summary: "1 mismatch",
			},
			Items: []domain.ConsistencyItem{{
				ID: uuid.New(), EffectID: eff.ID, Provider: "hubspot", EffectType: "contact.upsert",
				Status: domain.ConsistencyInconsistent, Provenance: json.RawMessage(`{"provider":"hubspot"}`),
				Reason: "email mismatch",
			}},
			Discrepancies: []domain.Discrepancy{{
				OperationID: op.ID, EffectID: &effID, Fingerprint: fp,
				Provider: "hubspot", Category: domain.DiscrepancyFieldMismatch,
				Severity: domain.SeverityError, ExpectedSummary: "a@example.com", ObservedSummary: "b@example.com",
				EvidenceRefs: json.RawMessage(`["effect:` + eff.ID.String() + `"]`),
			}},
		}); err != nil {
			t.Fatalf("save evaluation: %v", err)
		}
	}

	runs, err := store.ListConsistencyRunsByOperation(ctx, op.ID, 10)
	if err != nil || len(runs) != 2 {
		t.Fatalf("expected 2 historical runs, got %d err=%v", len(runs), err)
	}
	discs, err := store.ListDiscrepanciesByOperation(ctx, op.ID)
	if err != nil || len(discs) != 1 || discs[0].ResolutionStatus != "open" {
		t.Fatalf("expected 1 open deduplicated discrepancy, got %+v err=%v", discs, err)
	}

	// Run 3 with zero discrepancies auto-resolves the open discrepancy.
	if _, err := store.SaveConsistencyEvaluation(ctx, SaveConsistencyParams{
		Run: domain.ConsistencyRun{
			ID: uuid.New(), OperationID: op.ID, Status: domain.ConsistencyConsistent,
			EvaluatorVersion: "consistency-v1", TotalEffects: 1, ConfirmedCount: 1,
			Summary: "1/1 confirmed",
		},
		Items: []domain.ConsistencyItem{{
			ID: uuid.New(), EffectID: eff.ID, Provider: "hubspot", EffectType: "contact.upsert",
			Status: domain.ConsistencyConsistent, Provenance: json.RawMessage(`{"provider":"hubspot"}`),
			Reason: "matched",
		}},
		Discrepancies: nil,
	}); err != nil {
		t.Fatalf("save resolving evaluation: %v", err)
	}

	discs, err = store.ListDiscrepanciesByOperation(ctx, op.ID)
	if err != nil || len(discs) != 1 || discs[0].ResolutionStatus != "resolved" || discs[0].ResolvedAt == nil {
		t.Fatalf("expected discrepancy resolved, got %+v err=%v", discs, err)
	}
	runs, err = store.ListConsistencyRunsByOperation(ctx, op.ID, 10)
	if err != nil || len(runs) != 3 {
		t.Fatalf("expected 3 preserved historical runs, got %d err=%v", len(runs), err)
	}
}
