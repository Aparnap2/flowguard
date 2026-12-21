package correlation

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/events"
	"github.com/Aparnap2/flowguard/internal/operation"
	"github.com/Aparnap2/flowguard/internal/storage"
)

type fakeOpService struct {
	ops         map[uuid.UUID]domain.BusinessOperation
	byKey       map[string]uuid.UUID
	linked      []operation.LinkEventInput
	checkpoints map[string]domain.OperationCheckpoint
}

func newFakeOpService() *fakeOpService {
	return &fakeOpService{
		ops:         map[uuid.UUID]domain.BusinessOperation{},
		byKey:       map[string]uuid.UUID{},
		checkpoints: map[string]domain.OperationCheckpoint{},
	}
}

func (f *fakeOpService) OpenOrGet(_ context.Context, in operation.OpenInput) (domain.BusinessOperation, bool, error) {
	k := in.OperationType + "\x00" + in.BusinessKey
	if id, ok := f.byKey[k]; ok {
		return f.ops[id], false, nil
	}
	op := domain.BusinessOperation{
		ID: uuid.New(), OperationType: in.OperationType, BusinessKey: in.BusinessKey,
		State: domain.OperationStateReceived, Version: 1, CorrelationID: in.CorrelationID,
	}
	f.ops[op.ID] = op
	f.byKey[k] = op.ID
	return op, true, nil
}

func (f *fakeOpService) Transition(_ context.Context, in operation.TransitionInput) (domain.BusinessOperation, error) {
	op, ok := f.ops[in.ID]
	if !ok || op.State != in.ExpectedState || op.Version != in.ExpectedVersion {
		return domain.BusinessOperation{}, storage.ErrOperationConflict
	}
	if !domain.CanTransition(op.State, in.ToState) {
		return domain.BusinessOperation{}, operation.ErrInvalidTransition
	}
	op.State = in.ToState
	op.Version++
	op.OutcomeSummary = in.OutcomeSummary
	f.ops[op.ID] = op
	return op, nil
}

func (f *fakeOpService) LinkEvent(_ context.Context, in operation.LinkEventInput) error {
	f.linked = append(f.linked, in)
	return nil
}

func (f *fakeOpService) RecordCheckpoint(_ context.Context, in operation.CheckpointInput) (domain.OperationCheckpoint, error) {
	cp := domain.OperationCheckpoint{
		ID: uuid.New(), OperationID: in.OperationID, Name: in.Name,
		Status: in.Status, ExternalRef: in.ExternalRef, ReplaySafety: in.ReplaySafety, Evidence: in.Evidence,
	}
	f.checkpoints[in.Name] = cp
	return cp, nil
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestAdapterExecutionLifecycle(t *testing.T) {
	ops := newFakeOpService()
	adapter, err := NewAdapter(ops, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// 1. Started moves received -> processing.
	if err := adapter.Process(ctx, domain.InboundEvent{
		ID: uuid.New(), Source: "n8n", SourceInstanceID: "i1", SourceEventID: "e1",
		EventType: EventExecutionStarted, WorkflowExternalID: "wf-1", ExecutionExternalID: "ex-1",
		Payload: json.RawMessage(`{"operation_type":"invoice.process","business_key":"INV-1"}`),
	}); err != nil {
		t.Fatalf("started: %v", err)
	}
	var op domain.BusinessOperation
	for _, o := range ops.ops {
		op = o
	}
	if op.State != domain.OperationStateProcessing {
		t.Fatalf("expected processing, got %s", op.State)
	}

	// 2. Succeeded moves processing -> verifying (NEVER directly to verified!).
	if err := adapter.Process(ctx, domain.InboundEvent{
		ID: uuid.New(), Source: "n8n", SourceInstanceID: "i1", SourceEventID: "e2",
		EventType: EventExecutionSucceeded, WorkflowExternalID: "wf-1", ExecutionExternalID: "ex-1",
		Payload: json.RawMessage(`{"operation_type":"invoice.process","business_key":"INV-1"}`),
	}); err != nil {
		t.Fatalf("succeeded: %v", err)
	}
	op = ops.ops[op.ID]
	if op.State != domain.OperationStateVerifying {
		t.Fatalf("expected verifying (not verified), got %s", op.State)
	}
	if cp := ops.checkpoints["n8n_execution:ex-1"]; cp.Status != domain.CheckpointCompleted {
		t.Fatalf("expected completed execution checkpoint, got %+v", cp)
	}

	// 3. Out-of-order started event is a harmless no-op.
	if err := adapter.Process(ctx, domain.InboundEvent{
		ID: uuid.New(), Source: "n8n", SourceInstanceID: "i1", SourceEventID: "e3",
		EventType: EventExecutionStarted, WorkflowExternalID: "wf-1", ExecutionExternalID: "ex-1",
		Payload: json.RawMessage(`{"operation_type":"invoice.process","business_key":"INV-1"}`),
	}); err != nil {
		t.Fatalf("out-of-order started: %v", err)
	}
	if ops.ops[op.ID].State != domain.OperationStateVerifying {
		t.Fatalf("state should remain verifying, got %s", ops.ops[op.ID].State)
	}
}

func TestAdapterTimeoutYieldsUnknownAndBadPayloadIsPermanent(t *testing.T) {
	ops := newFakeOpService()
	adapter, err := NewAdapter(ops, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Malformed payload -> permanent error so event moves straight to dead_letter.
	err = adapter.Process(ctx, domain.InboundEvent{
		ID: uuid.New(), Source: "n8n", SourceInstanceID: "i1", SourceEventID: "bad",
		EventType: EventExecutionFailed, Payload: json.RawMessage("{invalid"),
	})
	if !events.IsPermanent(err) {
		t.Fatalf("expected permanent error for invalid payload, got %v", err)
	}

	// Unsupported event type -> permanent error.
	err = adapter.Process(ctx, domain.InboundEvent{
		ID: uuid.New(), Source: "n8n", SourceInstanceID: "i1", SourceEventID: "unk",
		EventType: "execution.mystery", ExecutionExternalID: "ex-9", Payload: json.RawMessage(`{}`),
	})
	if !events.IsPermanent(err) {
		t.Fatalf("expected permanent error for unknown event type, got %v", err)
	}

	// Timeout -> Unknown (never Failed!).
	_ = adapter.Process(ctx, domain.InboundEvent{
		ID: uuid.New(), Source: "n8n", SourceInstanceID: "i1", SourceEventID: "t1",
		EventType: EventExecutionStarted, ExecutionExternalID: "ex-t", Payload: json.RawMessage(`{"business_key":"B-1"}`),
	})
	if err := adapter.Process(ctx, domain.InboundEvent{
		ID: uuid.New(), Source: "n8n", SourceInstanceID: "i1", SourceEventID: "t2",
		EventType: EventExecutionTimeout, ExecutionExternalID: "ex-t",
		Payload: json.RawMessage(`{"business_key":"B-1","error":"upstream timeout"}`),
	}); err != nil && !errors.Is(err, nil) {
		t.Fatal(err)
	}
	var got domain.BusinessOperation
	for _, o := range ops.ops {
		if o.BusinessKey == "B-1" {
			got = o
		}
	}
	if got.State != domain.OperationStateUnknown {
		t.Fatalf("expected unknown state on timeout, got %s", got.State)
	}
}
