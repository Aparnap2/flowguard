package compensation

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage"
)

type fakeCompStore struct {
	effects   map[uuid.UUID]domain.ExternalEffect
	contracts map[uuid.UUID]domain.CompensationContract
	plans     map[uuid.UUID]domain.CompensationPlan
	attempts  map[uuid.UUID][]domain.CompensationAttempt
}

func newFakeCompStore() *fakeCompStore {
	return &fakeCompStore{
		effects:   map[uuid.UUID]domain.ExternalEffect{},
		contracts: map[uuid.UUID]domain.CompensationContract{},
		plans:     map[uuid.UUID]domain.CompensationPlan{},
		attempts:  map[uuid.UUID][]domain.CompensationAttempt{},
	}
}

func (f *fakeCompStore) GetExternalEffect(_ context.Context, id uuid.UUID) (domain.ExternalEffect, error) {
	e, ok := f.effects[id]
	if !ok {
		return domain.ExternalEffect{}, storage.ErrNotFound
	}
	return e, nil
}
func (f *fakeCompStore) GetLatestCompensationContract(_ context.Context, provider, effectType string) (domain.CompensationContract, error) {
	for _, c := range f.contracts {
		if c.Provider == provider && c.EffectType == effectType {
			return c, nil
		}
	}
	return domain.CompensationContract{}, storage.ErrNotFound
}
func (f *fakeCompStore) GetCompensationContractByID(_ context.Context, id uuid.UUID) (domain.CompensationContract, error) {
	c, ok := f.contracts[id]
	if !ok {
		return domain.CompensationContract{}, storage.ErrNotFound
	}
	return c, nil
}
func (f *fakeCompStore) CreateCompensationPlan(_ context.Context, p storage.CreateCompensationPlanParams) (domain.CompensationPlan, error) {
	pl := p.Plan
	pl.Status = domain.CompensationProposed
	pl.Version = 1
	f.plans[pl.ID] = pl
	return pl, nil
}
func (f *fakeCompStore) GetCompensationPlan(_ context.Context, id uuid.UUID) (domain.CompensationPlan, error) {
	pl, ok := f.plans[id]
	if !ok {
		return domain.CompensationPlan{}, storage.ErrNotFound
	}
	return pl, nil
}
func (f *fakeCompStore) ApproveCompensationPlan(_ context.Context, p storage.ApproveCompensationPlanParams) (domain.CompensationPlan, error) {
	pl, ok := f.plans[p.PlanID]
	if !ok || pl.Status != domain.CompensationProposed || pl.Version != p.ExpectedVersion || pl.ParametersHash != p.ExpectedParametersHash || !pl.ExpiresAt.After(time.Now().UTC()) {
		return domain.CompensationPlan{}, storage.ErrCompensationConflict
	}
	pl.Status = domain.CompensationApproved
	pl.Version++
	f.plans[pl.ID] = pl
	return pl, nil
}
func (f *fakeCompStore) ClaimCompensationExecution(_ context.Context, planID uuid.UUID, expectedVersion int) (domain.CompensationPlan, error) {
	pl, ok := f.plans[planID]
	if !ok || pl.Status != domain.CompensationApproved || pl.Version != expectedVersion || !pl.ExpiresAt.After(time.Now().UTC()) {
		return domain.CompensationPlan{}, storage.ErrCompensationConflict
	}
	pl.Status = domain.CompensationExecuting
	pl.Version++
	f.plans[pl.ID] = pl
	return pl, nil
}
func (f *fakeCompStore) FinishCompensationExecution(_ context.Context, p storage.FinishCompensationParams) (domain.CompensationAttempt, domain.CompensationPlan, error) {
	a := domain.CompensationAttempt{
		PlanID: p.PlanID, OperationID: p.OperationID, EffectID: p.EffectID,
		IdempotencyKey: p.IdempotencyKey, Status: p.AttemptStatus,
		ExternalRef: p.ExternalRef, VerificationStatus: p.VerificationStatus, ErrorMessage: p.ErrorMessage,
	}
	f.attempts[p.PlanID] = append(f.attempts[p.PlanID], a)
	pl := f.plans[p.PlanID]
	pl.Status = p.PlanStatus
	pl.Version++
	f.plans[p.PlanID] = pl
	return a, pl, nil
}
func (f *fakeCompStore) ListCompensationPlansByOperation(_ context.Context, _ uuid.UUID) ([]domain.CompensationPlan, error) {
	return nil, nil
}
func (f *fakeCompStore) ListCompensationAttemptsByPlan(_ context.Context, id uuid.UUID) ([]domain.CompensationAttempt, error) {
	return f.attempts[id], nil
}

type stubExecutor struct {
	provider, action string
	fn               func(ctx context.Context, req ExecuteRequest) (ExecuteResult, error)
}

func (s stubExecutor) Provider() string { return s.provider }
func (s stubExecutor) Action() string   { return s.action }
func (s stubExecutor) Compensate(ctx context.Context, req ExecuteRequest) (ExecuteResult, error) {
	return s.fn(ctx, req)
}

type stubPostVerifier struct {
	status domain.VerificationStatus
	msg    string
	err    error
}

func (v stubPostVerifier) VerifyPostcondition(context.Context, domain.ExternalEffect, json.RawMessage) (domain.VerificationStatus, string, error) {
	return v.status, v.msg, v.err
}

func TestCompensationSafetyInvariants(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := newFakeCompStore()

	// 1. Refuse unconfirmed original effect.
	eff := domain.ExternalEffect{
		ID: uuid.New(), OperationID: uuid.New(), Provider: "stripe",
		EffectType: "charge.create", VerificationStatus: domain.VerificationUnknown,
	}
	store.effects[eff.ID] = eff
	svc, _ := NewService(store, log, stubPostVerifier{status: domain.VerificationConfirmed})
	if _, err := svc.Propose(ctx, Actor{}, ProposeInput{EffectID: eff.ID}); !errors.Is(err, ErrPreconditionFailed) {
		t.Fatalf("expected ErrPreconditionFailed, got %v", err)
	}

	// 2. Refuse irreversible contract.
	eff.VerificationStatus = domain.VerificationConfirmed
	store.effects[eff.ID] = eff
	cIrrev := domain.CompensationContract{
		ID: uuid.New(), Provider: "stripe", EffectType: "charge.create", Version: 1,
		ActionName: "refund.create", Reversible: false,
	}
	store.contracts[cIrrev.ID] = cIrrev
	if _, err := svc.Propose(ctx, Actor{}, ProposeInput{EffectID: eff.ID}); !errors.Is(err, ErrIrreversibleEffect) {
		t.Fatalf("expected ErrIrreversibleEffect, got %v", err)
	}

	// 3. Reversible contract -> propose -> hash-mismatch rejected -> approve -> execute.
	cIrrev.Reversible = true
	store.contracts[cIrrev.ID] = cIrrev
	plan, err := svc.Propose(ctx, Actor{}, ProposeInput{EffectID: eff.ID, Parameters: json.RawMessage(`{"amount":50}`), Reason: "refund"})
	if err != nil || plan.Status != domain.CompensationProposed {
		t.Fatalf("propose = %+v err=%v", plan, err)
	}
	if _, err := svc.Approve(ctx, Actor{}, ApproveInput{PlanID: plan.ID, ExpectedVersion: 1, ExpectedParametersHash: "wrong"}); !errors.Is(err, storage.ErrCompensationConflict) {
		t.Fatalf("expected conflict on hash mismatch, got %v", err)
	}
	plan, err = svc.Approve(ctx, Actor{}, ApproveInput{PlanID: plan.ID, ExpectedVersion: 1, ExpectedParametersHash: plan.ParametersHash})
	if err != nil || plan.Status != domain.CompensationApproved {
		t.Fatalf("approve = %+v err=%v", plan, err)
	}

	// Missing executor fails closed -> manual_review.
	attempt, updated, err := svc.Execute(ctx, Actor{}, ExecuteInput{PlanID: plan.ID, ExpectedVersion: plan.Version})
	if err != nil || updated.Status != domain.CompensationManualReview || attempt.Status != "manual_review" {
		t.Fatalf("missing executor should fail closed to manual_review: %+v %+v err=%v", attempt, updated, err)
	}

	// 4. Execution timeout -> unknown (never blindly retried or marked failed).
	_ = svc.RegisterExecutor(stubExecutor{
		provider: "stripe", action: "refund.create",
		fn: func(context.Context, ExecuteRequest) (ExecuteResult, error) {
			return ExecuteResult{}, context.DeadlineExceeded
		},
	})
	p2, _ := svc.Propose(ctx, Actor{}, ProposeInput{EffectID: eff.ID, Parameters: json.RawMessage(`{"amount":25}`)})
	p2, _ = svc.Approve(ctx, Actor{}, ApproveInput{PlanID: p2.ID, ExpectedVersion: 1, ExpectedParametersHash: p2.ParametersHash})
	_, updated, err = svc.Execute(ctx, Actor{}, ExecuteInput{PlanID: p2.ID, ExpectedVersion: p2.Version})
	if err != nil || updated.Status != domain.CompensationUnknown {
		t.Fatalf("timeout should yield unknown: %+v err=%v", updated, err)
	}

	// 5. Executor succeeds, postcondition NOT confirmed -> manual_review.
	svcBadPost, _ := NewService(store, log, stubPostVerifier{status: domain.VerificationConflicting, msg: "still charged"})
	_ = svcBadPost.RegisterExecutor(stubExecutor{
		provider: "stripe", action: "refund.create",
		fn: func(context.Context, ExecuteRequest) (ExecuteResult, error) {
			return ExecuteResult{ExternalRef: "re_1"}, nil
		},
	})
	p3, _ := svcBadPost.Propose(ctx, Actor{}, ProposeInput{EffectID: eff.ID, Parameters: json.RawMessage(`{"amount":30}`)})
	p3, _ = svcBadPost.Approve(ctx, Actor{}, ApproveInput{PlanID: p3.ID, ExpectedVersion: 1, ExpectedParametersHash: p3.ParametersHash})
	_, updated, err = svcBadPost.Execute(ctx, Actor{}, ExecuteInput{PlanID: p3.ID, ExpectedVersion: p3.Version})
	if err != nil || updated.Status != domain.CompensationManualReview {
		t.Fatalf("unconfirmed postcondition should yield manual_review: %+v err=%v", updated, err)
	}

	// 6. Executor succeeds AND postcondition confirmed -> compensated.
	svcOK, _ := NewService(store, log, stubPostVerifier{status: domain.VerificationConfirmed})
	_ = svcOK.RegisterExecutor(stubExecutor{
		provider: "stripe", action: "refund.create",
		fn: func(context.Context, ExecuteRequest) (ExecuteResult, error) {
			return ExecuteResult{ExternalRef: "re_2"}, nil
		},
	})
	p4, _ := svcOK.Propose(ctx, Actor{}, ProposeInput{EffectID: eff.ID, Parameters: json.RawMessage(`{"amount":10}`)})
	p4, _ = svcOK.Approve(ctx, Actor{}, ApproveInput{PlanID: p4.ID, ExpectedVersion: 1, ExpectedParametersHash: p4.ParametersHash})
	_, updated, err = svcOK.Execute(ctx, Actor{}, ExecuteInput{PlanID: p4.ID, ExpectedVersion: p4.Version})
	if err != nil || updated.Status != domain.CompensationCompensated {
		t.Fatalf("confirmed postcondition should yield compensated: %+v err=%v", updated, err)
	}
}
