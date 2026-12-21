package operation

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage"
)

type fakeOpStore struct {
	ops         map[uuid.UUID]domain.BusinessOperation
	byKey       map[string]uuid.UUID
	events      map[uuid.UUID][]domain.OperationEvent
	checkpoints map[uuid.UUID]map[string]domain.OperationCheckpoint
	transitions map[uuid.UUID][]domain.OperationTransition
}

func newFakeOpStore() *fakeOpStore {
	return &fakeOpStore{
		ops:         map[uuid.UUID]domain.BusinessOperation{},
		byKey:       map[string]uuid.UUID{},
		events:      map[uuid.UUID][]domain.OperationEvent{},
		checkpoints: map[uuid.UUID]map[string]domain.OperationCheckpoint{},
		transitions: map[uuid.UUID][]domain.OperationTransition{},
	}
}

func (f *fakeOpStore) OpenOperation(_ context.Context, p storage.OpenOperationParams) (domain.BusinessOperation, bool, error) {
	k := p.OperationType + "\x00" + p.BusinessKey
	if id, ok := f.byKey[k]; ok {
		return f.ops[id], false, nil
	}
	op := domain.BusinessOperation{
		ID: p.ID, ContractID: p.ContractID, OperationType: p.OperationType,
		BusinessKey: p.BusinessKey, State: domain.OperationStateReceived,
		Version: 1, CorrelationID: p.CorrelationID, OpenedAt: time.Now().UTC(),
	}
	f.ops[op.ID] = op
	f.byKey[k] = op.ID
	f.checkpoints[op.ID] = map[string]domain.OperationCheckpoint{}
	f.transitions[op.ID] = append(f.transitions[op.ID], domain.OperationTransition{
		OperationID: op.ID, ToState: domain.OperationStateReceived, Reason: p.Reason, Actor: p.Actor,
	})
	return op, true, nil
}

func (f *fakeOpStore) TransitionOperation(_ context.Context, p storage.TransitionOperationParams) (domain.BusinessOperation, error) {
	op, ok := f.ops[p.ID]
	if !ok || op.State != p.ExpectedState || op.Version != p.ExpectedVersion {
		return domain.BusinessOperation{}, storage.ErrOperationConflict
	}
	op.State = p.ToState
	op.Version++
	op.OutcomeSummary = p.OutcomeSummary
	op.ClosedAt = p.ClosedAt
	f.ops[op.ID] = op
	f.transitions[op.ID] = append(f.transitions[op.ID], domain.OperationTransition{
		OperationID: op.ID, FromState: string(p.ExpectedState), ToState: p.ToState, Reason: p.Reason, Actor: p.Actor,
	})
	return op, nil
}

func (f *fakeOpStore) LinkOperationEvent(_ context.Context, p storage.LinkOperationEventParams) error {
	f.events[p.OperationID] = append(f.events[p.OperationID], domain.OperationEvent{
		ID: uuid.New(), OperationID: p.OperationID, EventInboxID: p.EventInboxID,
		WorkflowExternalID: p.WorkflowExternalID, ExecutionExternalID: p.ExecutionExternalID,
	})
	return nil
}

func (f *fakeOpStore) UpsertCheckpoint(_ context.Context, p storage.UpsertCheckpointParams) (domain.OperationCheckpoint, error) {
	cp := domain.OperationCheckpoint{
		ID: uuid.New(), OperationID: p.OperationID, Name: p.Name, Status: p.Status,
		ExternalRef: p.ExternalRef, ReplaySafety: p.ReplaySafety, Evidence: p.Evidence, VerifiedAt: p.VerifiedAt,
	}
	f.checkpoints[p.OperationID][p.Name] = cp
	return cp, nil
}

func (f *fakeOpStore) CountOperationCheckpoints(_ context.Context, operationID uuid.UUID) (int64, error) {
	return int64(len(f.checkpoints[operationID])), nil
}

func (f *fakeOpStore) GetOperationCheckpointByName(_ context.Context, operationID uuid.UUID, name string) (domain.OperationCheckpoint, error) {
	cp, ok := f.checkpoints[operationID][name]
	if !ok {
		return domain.OperationCheckpoint{}, storage.ErrNotFound
	}
	return cp, nil
}

func (f *fakeOpStore) GetOperation(_ context.Context, id uuid.UUID) (domain.BusinessOperation, error) {
	op, ok := f.ops[id]
	if !ok {
		return domain.BusinessOperation{}, storage.ErrNotFound
	}
	return op, nil
}

func (f *fakeOpStore) ListOperations(_ context.Context, _ domain.OperationState, _ int) ([]domain.BusinessOperation, error) {
	return nil, nil
}

func (f *fakeOpStore) ListOperationEvents(_ context.Context, id uuid.UUID) ([]domain.OperationEvent, error) {
	return f.events[id], nil
}

func (f *fakeOpStore) ListOperationCheckpoints(_ context.Context, id uuid.UUID) ([]domain.OperationCheckpoint, error) {
	out := make([]domain.OperationCheckpoint, 0, len(f.checkpoints[id]))
	for _, cp := range f.checkpoints[id] {
		out = append(out, cp)
	}
	return out, nil
}

func (f *fakeOpStore) ListOperationTransitions(_ context.Context, id uuid.UUID) ([]domain.OperationTransition, error) {
	return f.transitions[id], nil
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestClassifyCheckpointsHonesty(t *testing.T) {
	tests := []struct {
		name  string
		cps   []domain.OperationCheckpoint
		state domain.OperationState
	}{
		{"empty yields unknown", nil, domain.OperationStateUnknown},
		{"all completed yields verified", []domain.OperationCheckpoint{
			{Status: domain.CheckpointCompleted}, {Status: domain.CheckpointCompleted},
		}, domain.OperationStateVerified},
		{"completed plus failed yields partial", []domain.OperationCheckpoint{
			{Status: domain.CheckpointCompleted}, {Status: domain.CheckpointFailed},
		}, domain.OperationStatePartiallyCompleted},
		{"completed plus pending yields partial", []domain.OperationCheckpoint{
			{Status: domain.CheckpointCompleted}, {Status: domain.CheckpointPending},
		}, domain.OperationStatePartiallyCompleted},
		{"any unknown yields unknown even with completed", []domain.OperationCheckpoint{
			{Status: domain.CheckpointCompleted}, {Status: domain.CheckpointUnknown},
		}, domain.OperationStateUnknown},
		{"only failed yields failed", []domain.OperationCheckpoint{
			{Status: domain.CheckpointFailed},
		}, domain.OperationStateFailed},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := classifyCheckpoints(tc.cps)
			if got != tc.state {
				t.Fatalf("expected %s, got %s", tc.state, got)
			}
		})
	}
}

func TestOperationLifecycleAndGuards(t *testing.T) {
	store := newFakeOpStore()
	svc, err := NewService(store, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Idempotent open.
	op1, created, err := svc.OpenOrGet(ctx, OpenInput{OperationType: "invoice.process", BusinessKey: "INV-100"})
	if err != nil || !created || op1.State != domain.OperationStateReceived {
		t.Fatalf("open1 = %+v created=%v err=%v", op1, created, err)
	}
	opDup, created, err := svc.OpenOrGet(ctx, OpenInput{OperationType: "invoice.process", BusinessKey: "INV-100"})
	if err != nil || created || opDup.ID != op1.ID {
		t.Fatalf("openDup = %+v created=%v err=%v", opDup, created, err)
	}

	// Cannot jump directly from received -> verified.
	if _, err := svc.Transition(ctx, TransitionInput{
		ID: op1.ID, ExpectedState: op1.State, ExpectedVersion: op1.Version, ToState: domain.OperationStateVerified,
	}); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("expected ErrInvalidTransition, got %v", err)
	}

	// Valid path: received -> validating -> processing -> verifying -> verified.
	op, _ := svc.Transition(ctx, TransitionInput{ID: op1.ID, ExpectedState: domain.OperationStateReceived, ExpectedVersion: 1, ToState: domain.OperationStateValidating})
	op, _ = svc.Transition(ctx, TransitionInput{ID: op.ID, ExpectedState: op.State, ExpectedVersion: op.Version, ToState: domain.OperationStateProcessing})
	op, _ = svc.Transition(ctx, TransitionInput{ID: op.ID, ExpectedState: op.State, ExpectedVersion: op.Version, ToState: domain.OperationStateVerifying})

	// Reject oversized evidence.
	huge := json.RawMessage(`{"x":"` + strings.Repeat("a", MaxEvidenceBytes) + `"}`)
	if _, err := svc.RecordCheckpoint(ctx, CheckpointInput{
		OperationID: op.ID, Name: "charge", Status: domain.CheckpointCompleted, Evidence: huge,
	}); !errors.Is(err, ErrInvalidCheckpoint) {
		t.Fatalf("expected ErrInvalidCheckpoint for huge evidence, got %v", err)
	}

	// Record completed checkpoint and verify completion.
	if _, err := svc.RecordCheckpoint(ctx, CheckpointInput{
		OperationID: op.ID, Name: "charge", Status: domain.CheckpointCompleted,
		ExternalRef: "ch_123", ReplaySafety: domain.ReplaySafetyUnsafe, Evidence: json.RawMessage(`{"status":"paid"}`),
	}); err != nil {
		t.Fatal(err)
	}
	op, err = svc.EvaluateCompletion(ctx, op.ID, "verifier")
	if err != nil || op.State != domain.OperationStateVerified || op.ClosedAt == nil {
		t.Fatalf("expected verified terminal op, got %+v err=%v", op, err)
	}

	// Terminal state cannot transition again.
	if _, err := svc.Transition(ctx, TransitionInput{
		ID: op.ID, ExpectedState: op.State, ExpectedVersion: op.Version, ToState: domain.OperationStateFailed,
	}); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("expected ErrInvalidTransition from terminal state, got %v", err)
	}
}
