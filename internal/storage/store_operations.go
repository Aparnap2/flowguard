package storage

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage/sqlcgen"
)

// ErrOperationConflict is returned when a concurrent writer changed an
// operation's state or version before this transition committed.
var ErrOperationConflict = errors.New("business operation version conflict")

// OpenOperationParams describes an idempotent operation creation.
type OpenOperationParams struct {
	ID            uuid.UUID
	ContractID    *uuid.UUID
	OperationType string
	BusinessKey   string
	CorrelationID string
	Actor         string
	Reason        string
}

// OpenOperation idempotently creates a BusinessOperation keyed by
// (operation_type, business_key) and records the initial transition in one
// transaction. Returns created=false with the existing operation on duplicate.
func (s *Store) OpenOperation(ctx context.Context, p OpenOperationParams) (domain.BusinessOperation, bool, error) {
	var out domain.BusinessOperation
	var created bool
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		id := p.ID
		if id == uuid.Nil {
			id = uuid.New()
		}
		row, err := q.InsertBusinessOperation(ctx, sqlcgen.InsertBusinessOperationParams{
			ID:            id,
			ContractID:    p.ContractID,
			OperationType: p.OperationType,
			BusinessKey:   p.BusinessKey,
			CorrelationID: p.CorrelationID,
		})
		if err == nil {
			out = operationFromRow(row)
			created = true
			reason := p.Reason
			if reason == "" {
				reason = "operation opened"
			}
			_, err = q.InsertOperationTransition(ctx, sqlcgen.InsertOperationTransitionParams{
				OperationID: out.ID,
				FromState:   "",
				ToState:     string(domain.OperationStateReceived),
				Reason:      reason,
				Actor:       p.Actor,
			})
			return err
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		existing, gErr := q.GetBusinessOperationByKey(ctx, sqlcgen.GetBusinessOperationByKeyParams{
			OperationType: p.OperationType,
			BusinessKey:   p.BusinessKey,
		})
		if gErr != nil {
			return gErr
		}
		out = operationFromRow(existing)
		return nil
	})
	return out, created, err
}

// TransitionOperationParams describes an optimistic-locked state transition.
type TransitionOperationParams struct {
	ID              uuid.UUID
	ExpectedState   domain.OperationState
	ExpectedVersion int
	ToState         domain.OperationState
	OutcomeSummary  string
	Reason          string
	Actor           string
	ClosedAt        *time.Time
}

// TransitionOperation atomically transitions an operation if its current state
// and version match, and appends an operation_transitions history row.
func (s *Store) TransitionOperation(ctx context.Context, p TransitionOperationParams) (domain.BusinessOperation, error) {
	var out domain.BusinessOperation
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		var closedAt pgtype.Timestamptz
		if p.ClosedAt != nil {
			closedAt = pgtype.Timestamptz{Time: p.ClosedAt.UTC(), Valid: true}
		}
		if p.ExpectedVersion < 1 || p.ExpectedVersion > (1<<31-1) {
			return ErrOperationConflict
		}
		row, err := q.TransitionBusinessOperation(ctx, sqlcgen.TransitionBusinessOperationParams{
			ID:             p.ID,
			State:          string(p.ExpectedState),
			State_2:        string(p.ToState),
			OutcomeSummary: p.OutcomeSummary,
			ClosedAt:       closedAt,
			Version:        int32(p.ExpectedVersion),
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrOperationConflict
			}
			return err
		}
		out = operationFromRow(row)
		_, err = q.InsertOperationTransition(ctx, sqlcgen.InsertOperationTransitionParams{
			OperationID: out.ID,
			FromState:   string(p.ExpectedState),
			ToState:     string(p.ToState),
			Reason:      p.Reason,
			Actor:       p.Actor,
		})
		return err
	})
	return out, err
}

// LinkOperationEventParams correlates an inbound event and/or n8n execution.
type LinkOperationEventParams struct {
	OperationID         uuid.UUID
	EventInboxID        *uuid.UUID
	WorkflowExternalID  string
	ExecutionExternalID string
}

// LinkOperationEvent idempotently links an event/execution to an operation.
func (s *Store) LinkOperationEvent(ctx context.Context, p LinkOperationEventParams) error {
	_, err := s.q.LinkOperationEvent(ctx, sqlcgen.LinkOperationEventParams{
		ID:                  uuid.New(),
		OperationID:         p.OperationID,
		EventInboxID:        p.EventInboxID,
		WorkflowExternalID:  p.WorkflowExternalID,
		ExecutionExternalID: p.ExecutionExternalID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}

// UpsertCheckpointParams describes a checkpoint status/evidence update.
type UpsertCheckpointParams struct {
	OperationID  uuid.UUID
	Name         string
	Status       domain.CheckpointStatus
	ExternalRef  string
	ReplaySafety domain.ReplaySafety
	Evidence     json.RawMessage
	VerifiedAt   *time.Time
}

// UpsertCheckpoint inserts or updates a named checkpoint for an operation.
func (s *Store) UpsertCheckpoint(ctx context.Context, p UpsertCheckpointParams) (domain.OperationCheckpoint, error) {
	evidence := p.Evidence
	if len(evidence) == 0 {
		evidence = json.RawMessage("{}")
	}
	var verifiedAt pgtype.Timestamptz
	if p.VerifiedAt != nil {
		verifiedAt = pgtype.Timestamptz{Time: p.VerifiedAt.UTC(), Valid: true}
	}
	row, err := s.q.UpsertOperationCheckpoint(ctx, sqlcgen.UpsertOperationCheckpointParams{
		ID:           uuid.New(),
		OperationID:  p.OperationID,
		Name:         p.Name,
		Status:       string(p.Status),
		ExternalRef:  p.ExternalRef,
		ReplaySafety: string(p.ReplaySafety),
		Evidence:     evidence,
		VerifiedAt:   verifiedAt,
	})
	if err != nil {
		return domain.OperationCheckpoint{}, err
	}
	return checkpointFromRow(row), nil
}

// CountOperationCheckpoints returns the number of checkpoints for an operation.
func (s *Store) CountOperationCheckpoints(ctx context.Context, operationID uuid.UUID) (int64, error) {
	return s.q.CountOperationCheckpoints(ctx, operationID)
}

// GetOperationCheckpointByName loads a named checkpoint if it exists.
func (s *Store) GetOperationCheckpointByName(ctx context.Context, operationID uuid.UUID, name string) (domain.OperationCheckpoint, error) {
	row, err := s.q.GetOperationCheckpointByName(ctx, sqlcgen.GetOperationCheckpointByNameParams{
		OperationID: operationID,
		Name:        name,
	})
	if err != nil {
		return domain.OperationCheckpoint{}, mapErr(err)
	}
	return checkpointFromRow(row), nil
}

// GetOperation loads a BusinessOperation by ID.
func (s *Store) GetOperation(ctx context.Context, id uuid.UUID) (domain.BusinessOperation, error) {
	row, err := s.q.GetBusinessOperation(ctx, id)
	if err != nil {
		return domain.BusinessOperation{}, mapErr(err)
	}
	return operationFromRow(row), nil
}

// ListOperations lists recent operations, optionally filtered by state.
func (s *Store) ListOperations(ctx context.Context, state domain.OperationState, limit int) ([]domain.BusinessOperation, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.q.ListBusinessOperations(ctx, sqlcgen.ListBusinessOperationsParams{
		Column1: string(state),
		Limit:   int32(limit),
	})
	if err != nil {
		return nil, err
	}
	out := make([]domain.BusinessOperation, 0, len(rows))
	for _, r := range rows {
		out = append(out, operationFromRow(r))
	}
	return out, nil
}

// ListOperationEvents loads correlated events/executions for an operation.
func (s *Store) ListOperationEvents(ctx context.Context, operationID uuid.UUID) ([]domain.OperationEvent, error) {
	rows, err := s.q.ListOperationEvents(ctx, operationID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.OperationEvent, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.OperationEvent{
			ID:                  r.ID,
			OperationID:         r.OperationID,
			EventInboxID:        r.EventInboxID,
			WorkflowExternalID:  r.WorkflowExternalID,
			ExecutionExternalID: r.ExecutionExternalID,
			LinkedAt:            r.LinkedAt.Time.UTC(),
		})
	}
	return out, nil
}

// ListOperationCheckpoints loads checkpoints for an operation in creation order.
func (s *Store) ListOperationCheckpoints(ctx context.Context, operationID uuid.UUID) ([]domain.OperationCheckpoint, error) {
	rows, err := s.q.ListOperationCheckpoints(ctx, operationID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.OperationCheckpoint, 0, len(rows))
	for _, r := range rows {
		out = append(out, checkpointFromRow(r))
	}
	return out, nil
}

// ListOperationTransitions loads the append-only transition history for an operation.
func (s *Store) ListOperationTransitions(ctx context.Context, operationID uuid.UUID) ([]domain.OperationTransition, error) {
	rows, err := s.q.ListOperationTransitions(ctx, operationID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.OperationTransition, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.OperationTransition{
			ID:          r.ID,
			OperationID: r.OperationID,
			FromState:   r.FromState,
			ToState:     domain.OperationState(r.ToState),
			Reason:      r.Reason,
			Actor:       r.Actor,
			OccurredAt:  r.OccurredAt.Time.UTC(),
		})
	}
	return out, nil
}

func operationFromRow(r sqlcgen.BusinessOperation) domain.BusinessOperation {
	var closedAt *time.Time
	if r.ClosedAt.Valid {
		t := r.ClosedAt.Time.UTC()
		closedAt = &t
	}
	return domain.BusinessOperation{
		ID:             r.ID,
		ContractID:     r.ContractID,
		OperationType:  r.OperationType,
		BusinessKey:    r.BusinessKey,
		State:          domain.OperationState(r.State),
		OutcomeSummary: r.OutcomeSummary,
		Version:        int(r.Version),
		CorrelationID:  r.CorrelationID,
		OpenedAt:       r.OpenedAt.Time.UTC(),
		ClosedAt:       closedAt,
		CreatedAt:      r.CreatedAt.Time.UTC(),
		UpdatedAt:      r.UpdatedAt.Time.UTC(),
	}
}

func checkpointFromRow(r sqlcgen.OperationCheckpoint) domain.OperationCheckpoint {
	var verifiedAt *time.Time
	if r.VerifiedAt.Valid {
		t := r.VerifiedAt.Time.UTC()
		verifiedAt = &t
	}
	return domain.OperationCheckpoint{
		ID:           r.ID,
		OperationID:  r.OperationID,
		Name:         r.Name,
		Status:       domain.CheckpointStatus(r.Status),
		ExternalRef:  r.ExternalRef,
		ReplaySafety: domain.ReplaySafety(r.ReplaySafety),
		Evidence:     json.RawMessage(r.Evidence),
		VerifiedAt:   verifiedAt,
		CreatedAt:    r.CreatedAt.Time.UTC(),
		UpdatedAt:    r.UpdatedAt.Time.UTC(),
	}
}
