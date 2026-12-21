// Package operation owns BusinessOperation lifecycle state, correlation with
// inbound events and n8n executions, checkpoint evidence, honest completion
// evaluation, and append-only transition history.
package operation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage"
)

// Resource limits protecting storage and verification runtime.
const (
	MaxCheckpointsPerOperation = 100
	MaxEvidenceBytes           = 64 << 10 // 64 KiB
)

// Validation and lifecycle errors.
var (
	ErrInvalidOperation  = errors.New("invalid business operation")
	ErrInvalidTransition = errors.New("invalid business operation state transition")
	ErrInvalidCheckpoint = errors.New("invalid operation checkpoint")
	ErrCheckpointLimit   = errors.New("checkpoint limit exceeded for operation")
)

// Store is the persistence surface required by Service.
type Store interface {
	OpenOperation(ctx context.Context, p storage.OpenOperationParams) (domain.BusinessOperation, bool, error)
	TransitionOperation(ctx context.Context, p storage.TransitionOperationParams) (domain.BusinessOperation, error)
	LinkOperationEvent(ctx context.Context, p storage.LinkOperationEventParams) error
	UpsertCheckpoint(ctx context.Context, p storage.UpsertCheckpointParams) (domain.OperationCheckpoint, error)
	CountOperationCheckpoints(ctx context.Context, operationID uuid.UUID) (int64, error)
	GetOperationCheckpointByName(ctx context.Context, operationID uuid.UUID, name string) (domain.OperationCheckpoint, error)
	GetOperation(ctx context.Context, id uuid.UUID) (domain.BusinessOperation, error)
	ListOperations(ctx context.Context, state domain.OperationState, limit int) ([]domain.BusinessOperation, error)
	ListOperationEvents(ctx context.Context, operationID uuid.UUID) ([]domain.OperationEvent, error)
	ListOperationCheckpoints(ctx context.Context, operationID uuid.UUID) ([]domain.OperationCheckpoint, error)
	ListOperationTransitions(ctx context.Context, operationID uuid.UUID) ([]domain.OperationTransition, error)
}

// OpenInput describes an idempotent operation creation request.
type OpenInput struct {
	ContractID    *uuid.UUID
	OperationType string
	BusinessKey   string
	CorrelationID string
	Actor         string
	Reason        string
}

// TransitionInput describes a guarded state transition.
type TransitionInput struct {
	ID              uuid.UUID
	ExpectedState   domain.OperationState
	ExpectedVersion int
	ToState         domain.OperationState
	OutcomeSummary  string
	Reason          string
	Actor           string
}

// LinkEventInput correlates an inbound event and/or n8n execution to an operation.
type LinkEventInput struct {
	OperationID         uuid.UUID
	EventInboxID        *uuid.UUID
	WorkflowExternalID  string
	ExecutionExternalID string
}

// CheckpointInput records the verified state and evidence of one step.
type CheckpointInput struct {
	OperationID  uuid.UUID
	Name         string
	Status       domain.CheckpointStatus
	ExternalRef  string
	ReplaySafety domain.ReplaySafety
	Evidence     json.RawMessage
}

// Service manages business operations, checkpoints, and honest outcome verification.
type Service struct {
	store Store
	log   *slog.Logger
	now   func() time.Time
}

// NewService constructs an operation Service.
func NewService(store Store, logger *slog.Logger) (*Service, error) {
	if store == nil {
		return nil, errors.New("operation: store is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{store: store, log: logger, now: time.Now}, nil
}

// OpenOrGet idempotently opens a BusinessOperation keyed by (OperationType, BusinessKey).
func (s *Service) OpenOrGet(ctx context.Context, in OpenInput) (domain.BusinessOperation, bool, error) {
	opType := strings.TrimSpace(in.OperationType)
	bizKey := strings.TrimSpace(in.BusinessKey)
	if opType == "" || len(opType) > 128 {
		return domain.BusinessOperation{}, false, fmt.Errorf("%w: operation_type is required (1..128 chars)", ErrInvalidOperation)
	}
	if bizKey == "" || len(bizKey) > 256 {
		return domain.BusinessOperation{}, false, fmt.Errorf("%w: business_key is required (1..256 chars)", ErrInvalidOperation)
	}
	return s.store.OpenOperation(ctx, storage.OpenOperationParams{
		ID:            uuid.New(),
		ContractID:    in.ContractID,
		OperationType: opType,
		BusinessKey:   bizKey,
		CorrelationID: strings.TrimSpace(in.CorrelationID),
		Actor:         strings.TrimSpace(in.Actor),
		Reason:        strings.TrimSpace(in.Reason),
	})
}

// Transition validates the lifecycle edge and applies an optimistic-locked transition.
func (s *Service) Transition(ctx context.Context, in TransitionInput) (domain.BusinessOperation, error) {
	if !domain.CanTransition(in.ExpectedState, in.ToState) {
		return domain.BusinessOperation{}, fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, in.ExpectedState, in.ToState)
	}
	var closedAt *time.Time
	if in.ToState.IsTerminal() {
		t := s.now().UTC()
		closedAt = &t
	}
	return s.store.TransitionOperation(ctx, storage.TransitionOperationParams{
		ID:              in.ID,
		ExpectedState:   in.ExpectedState,
		ExpectedVersion: in.ExpectedVersion,
		ToState:         in.ToState,
		OutcomeSummary:  strings.TrimSpace(in.OutcomeSummary),
		Reason:          strings.TrimSpace(in.Reason),
		Actor:           strings.TrimSpace(in.Actor),
		ClosedAt:        closedAt,
	})
}

// LinkEvent correlates an inbound event and/or n8n execution to an operation.
func (s *Service) LinkEvent(ctx context.Context, in LinkEventInput) error {
	if in.OperationID == uuid.Nil {
		return fmt.Errorf("%w: operation_id is required", ErrInvalidOperation)
	}
	return s.store.LinkOperationEvent(ctx, storage.LinkOperationEventParams{
		OperationID:         in.OperationID,
		EventInboxID:        in.EventInboxID,
		WorkflowExternalID:  strings.TrimSpace(in.WorkflowExternalID),
		ExecutionExternalID: strings.TrimSpace(in.ExecutionExternalID),
	})
}

// RecordCheckpoint validates and persists a named checkpoint with bounded evidence.
func (s *Service) RecordCheckpoint(ctx context.Context, in CheckpointInput) (domain.OperationCheckpoint, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 128 {
		return domain.OperationCheckpoint{}, fmt.Errorf("%w: checkpoint name is required (1..128 chars)", ErrInvalidCheckpoint)
	}
	if !in.Status.Valid() {
		return domain.OperationCheckpoint{}, fmt.Errorf("%w: unsupported status %q", ErrInvalidCheckpoint, in.Status)
	}
	safety := in.ReplaySafety
	if safety == "" {
		safety = domain.ReplaySafetyUnknown
	}
	if !safety.Valid() {
		return domain.OperationCheckpoint{}, fmt.Errorf("%w: unsupported replay_safety %q", ErrInvalidCheckpoint, safety)
	}
	evidence := in.Evidence
	if len(evidence) == 0 {
		evidence = json.RawMessage("{}")
	}
	if len(evidence) > MaxEvidenceBytes {
		return domain.OperationCheckpoint{}, fmt.Errorf("%w: evidence exceeds %d bytes", ErrInvalidCheckpoint, MaxEvidenceBytes)
	}
	if !json.Valid(evidence) {
		return domain.OperationCheckpoint{}, fmt.Errorf("%w: evidence must be valid JSON", ErrInvalidCheckpoint)
	}

	// Enforce per-operation checkpoint cap when adding a new checkpoint name.
	if _, err := s.store.GetOperationCheckpointByName(ctx, in.OperationID, name); errors.Is(err, storage.ErrNotFound) {
		count, cErr := s.store.CountOperationCheckpoints(ctx, in.OperationID)
		if cErr != nil {
			return domain.OperationCheckpoint{}, cErr
		}
		if count >= MaxCheckpointsPerOperation {
			return domain.OperationCheckpoint{}, fmt.Errorf("%w: max %d", ErrCheckpointLimit, MaxCheckpointsPerOperation)
		}
	} else if err != nil {
		return domain.OperationCheckpoint{}, err
	}

	var verifiedAt *time.Time
	if in.Status == domain.CheckpointCompleted {
		t := s.now().UTC()
		verifiedAt = &t
	}
	return s.store.UpsertCheckpoint(ctx, storage.UpsertCheckpointParams{
		OperationID:  in.OperationID,
		Name:         name,
		Status:       in.Status,
		ExternalRef:  strings.TrimSpace(in.ExternalRef),
		ReplaySafety: safety,
		Evidence:     evidence,
		VerifiedAt:   verifiedAt,
	})
}

// EvaluateCompletion computes the honest business outcome from recorded
// checkpoints and transitions the operation. Unknown checkpoints always yield
// Unknown; partial completion never yields Verified.
func (s *Service) EvaluateCompletion(ctx context.Context, opID uuid.UUID, actor string) (domain.BusinessOperation, error) {
	op, err := s.store.GetOperation(ctx, opID)
	if err != nil {
		return domain.BusinessOperation{}, err
	}
	checkpoints, err := s.store.ListOperationCheckpoints(ctx, opID)
	if err != nil {
		return domain.BusinessOperation{}, err
	}
	target, summary := classifyCheckpoints(checkpoints)
	if op.State == target {
		return op, nil
	}
	return s.Transition(ctx, TransitionInput{
		ID:              op.ID,
		ExpectedState:   op.State,
		ExpectedVersion: op.Version,
		ToState:         target,
		OutcomeSummary:  summary,
		Reason:          "checkpoint verification",
		Actor:           actor,
	})
}

// Get loads an operation with all correlated events, checkpoints, and transitions.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (domain.OperationDetail, error) {
	op, err := s.store.GetOperation(ctx, id)
	if err != nil {
		return domain.OperationDetail{}, err
	}
	events, err := s.store.ListOperationEvents(ctx, id)
	if err != nil {
		return domain.OperationDetail{}, err
	}
	checkpoints, err := s.store.ListOperationCheckpoints(ctx, id)
	if err != nil {
		return domain.OperationDetail{}, err
	}
	transitions, err := s.store.ListOperationTransitions(ctx, id)
	if err != nil {
		return domain.OperationDetail{}, err
	}
	return domain.OperationDetail{
		Operation:   op,
		Events:      events,
		Checkpoints: checkpoints,
		Transitions: transitions,
	}, nil
}

// List returns recent business operations, optionally filtered by state.
func (s *Service) List(ctx context.Context, state domain.OperationState, limit int) ([]domain.BusinessOperation, error) {
	return s.store.ListOperations(ctx, state, limit)
}

func classifyCheckpoints(checkpoints []domain.OperationCheckpoint) (domain.OperationState, string) {
	if len(checkpoints) == 0 {
		return domain.OperationStateUnknown, "no checkpoints recorded; outcome unconfirmed"
	}
	var completed, failed, unknown, pending int
	for _, cp := range checkpoints {
		switch cp.Status {
		case domain.CheckpointCompleted:
			completed++
		case domain.CheckpointFailed:
			failed++
		case domain.CheckpointUnknown:
			unknown++
		case domain.CheckpointPending:
			pending++
		}
	}
	total := len(checkpoints)
	switch {
	case unknown > 0:
		return domain.OperationStateUnknown, fmt.Sprintf("%d/%d checkpoints unknown; external state unconfirmed", unknown, total)
	case completed == total:
		return domain.OperationStateVerified, fmt.Sprintf("%d/%d checkpoints verified", completed, total)
	case completed > 0 && (failed > 0 || pending > 0):
		return domain.OperationStatePartiallyCompleted, fmt.Sprintf("%d/%d completed, %d failed, %d pending", completed, total, failed, pending)
	case failed > 0:
		return domain.OperationStateFailed, fmt.Sprintf("%d/%d checkpoints failed", failed, total)
	default:
		return domain.OperationStateUnknown, fmt.Sprintf("%d/%d checkpoints pending; outcome unconfirmed", pending, total)
	}
}
