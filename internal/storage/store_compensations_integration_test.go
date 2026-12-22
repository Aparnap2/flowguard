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

func TestCompensationConcurrentClaimAndApprovalBinding(t *testing.T) {
	store, ctx := integrationStore(t)

	op, _, err := store.OpenOperation(ctx, OpenOperationParams{
		OperationType: "payment.charge", BusinessKey: "CHG-M10", Actor: "system",
	})
	if err != nil {
		t.Fatal(err)
	}
	eff, _, err := store.RegisterExternalEffect(ctx, RegisterEffectParams{
		OperationID: op.ID, CheckpointName: "charge", Provider: "stripe",
		EffectType: "charge.create", IdempotencyKey: "stripe-m10",
		ExpectedState: json.RawMessage(`{"status":"paid"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	contract, err := store.CreateCompensationContract(ctx, domain.CompensationContract{
		Provider: "stripe", EffectType: "charge.create", Version: 1,
		ActionName: "refund.create", Reversible: true, RequiresApproval: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.CreateCompensationPlan(ctx, CreateCompensationPlanParams{
		Plan: domain.CompensationPlan{
			ID: uuid.New(), OperationID: op.ID, EffectID: eff.ID,
			ContractID: contract.ID, ContractVersion: 1,
			IdempotencyKey: "comp-m10-1", Parameters: json.RawMessage(`{"amount":100}`),
			ParametersHash: "abc123", ExpiresAt: time.Now().UTC().Add(30 * time.Minute),
			Reason: "duplicate charge",
		},
		Audit: domain.AuditEvent{Action: "compensation.plan.proposed"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Wrong parameters hash rejected.
	if _, err := store.ApproveCompensationPlan(ctx, ApproveCompensationPlanParams{
		PlanID: plan.ID, ExpectedVersion: 1, ExpectedParametersHash: "wrong-hash",
		Audit: domain.AuditEvent{Action: "compensation.plan.approved"},
	}); !errors.Is(err, ErrCompensationConflict) {
		t.Fatalf("expected conflict on wrong hash, got %v", err)
	}

	approved, err := store.ApproveCompensationPlan(ctx, ApproveCompensationPlanParams{
		PlanID: plan.ID, ExpectedVersion: 1, ExpectedParametersHash: "abc123",
		Audit: domain.AuditEvent{Action: "compensation.plan.approved"},
	})
	if err != nil || approved.Status != domain.CompensationApproved {
		t.Fatalf("approve = %+v err=%v", approved, err)
	}

	// Concurrent claims: exactly 1 worker wins executing transition.
	var wg sync.WaitGroup
	var mu sync.Mutex
	var wins, conflicts int
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, cErr := store.ClaimCompensationExecution(ctx, approved.ID, approved.Version)
			mu.Lock()
			switch {
			case cErr == nil:
				wins++
			case errors.Is(cErr, ErrCompensationConflict):
				conflicts++
			default:
				t.Errorf("unexpected claim err: %v", cErr)
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	if wins != 1 || conflicts != 3 {
		t.Fatalf("expected 1 win and 3 conflicts, got wins=%d conflicts=%d", wins, conflicts)
	}

	// Finish execution atomically.
	att, finalPlan, err := store.FinishCompensationExecution(ctx, FinishCompensationParams{
		PlanID: approved.ID, OperationID: op.ID, EffectID: eff.ID,
		IdempotencyKey: approved.IdempotencyKey, AttemptStatus: "succeeded",
		PlanStatus: domain.CompensationCompensated, ExternalRef: "re_123",
		VerificationStatus: domain.VerificationConfirmed,
		Audit:              domain.AuditEvent{Action: "compensation.execution.succeeded"},
	})
	if err != nil || finalPlan.Status != domain.CompensationCompensated || att.VerificationStatus != domain.VerificationConfirmed {
		t.Fatalf("finish = %+v %+v err=%v", att, finalPlan, err)
	}
}
