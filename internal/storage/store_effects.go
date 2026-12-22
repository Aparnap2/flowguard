package storage

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage/sqlcgen"
)

// RegisterEffectParams describes an idempotent ExternalEffect registration.
type RegisterEffectParams struct {
	ID             uuid.UUID
	OperationID    uuid.UUID
	CheckpointName string
	Provider       string
	EffectType     string
	IdempotencyKey string
	ExternalRef    string
	ExpectedState  json.RawMessage
}

// RegisterExternalEffect idempotently stores an ExternalEffect contract keyed by
// (provider, idempotency_key). Returns created=false with the existing effect on
// duplicate registration.
func (s *Store) RegisterExternalEffect(ctx context.Context, p RegisterEffectParams) (domain.ExternalEffect, bool, error) {
	id := p.ID
	if id == uuid.Nil {
		id = uuid.New()
	}
	expected := p.ExpectedState
	if len(expected) == 0 {
		expected = json.RawMessage("{}")
	}
	row, err := s.q.InsertExternalEffect(ctx, sqlcgen.InsertExternalEffectParams{
		ID:             id,
		OperationID:    p.OperationID,
		CheckpointName: p.CheckpointName,
		Provider:       p.Provider,
		EffectType:     p.EffectType,
		IdempotencyKey: p.IdempotencyKey,
		ExternalRef:    p.ExternalRef,
		ExpectedState:  expected,
	})
	if err == nil {
		return effectFromRow(row), true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.ExternalEffect{}, false, err
	}
	existing, gErr := s.q.GetExternalEffectByKey(ctx, sqlcgen.GetExternalEffectByKeyParams{
		Provider:       p.Provider,
		IdempotencyKey: p.IdempotencyKey,
	})
	if gErr != nil {
		return domain.ExternalEffect{}, false, gErr
	}
	return effectFromRow(existing), false, nil
}

// GetExternalEffect loads one ExternalEffect by ID.
func (s *Store) GetExternalEffect(ctx context.Context, id uuid.UUID) (domain.ExternalEffect, error) {
	row, err := s.q.GetExternalEffect(ctx, id)
	if err != nil {
		return domain.ExternalEffect{}, mapErr(err)
	}
	return effectFromRow(row), nil
}

// ListExternalEffectsByOperation lists all effects declared for an operation.
func (s *Store) ListExternalEffectsByOperation(ctx context.Context, operationID uuid.UUID) ([]domain.ExternalEffect, error) {
	rows, err := s.q.ListExternalEffectsByOperation(ctx, operationID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.ExternalEffect, 0, len(rows))
	for _, r := range rows {
		out = append(out, effectFromRow(r))
	}
	return out, nil
}

// RecordVerificationParams describes one verification observation to persist.
type RecordVerificationParams struct {
	EffectID      uuid.UUID
	OperationID   uuid.UUID
	Provider      string
	Status        domain.VerificationStatus
	ObservedRef   string
	ObservedState json.RawMessage
	Discrepancy   string
	Reason        string
	ErrorMessage  string
}

// RecordVerification atomically appends an external_verifications record and
// updates external_effects.verification_status, external_ref, and last_verified_at.
func (s *Store) RecordVerification(ctx context.Context, p RecordVerificationParams) (domain.ExternalVerification, domain.ExternalEffect, error) {
	var ver domain.ExternalVerification
	var eff domain.ExternalEffect
	observed := p.ObservedState
	if len(observed) == 0 {
		observed = json.RawMessage("{}")
	}
	errMsg := p.ErrorMessage
	if len(errMsg) > 1000 {
		errMsg = errMsg[:1000]
	}
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		vRow, err := q.InsertExternalVerification(ctx, sqlcgen.InsertExternalVerificationParams{
			EffectID:      p.EffectID,
			OperationID:   p.OperationID,
			Provider:      p.Provider,
			Status:        string(p.Status),
			ObservedRef:   p.ObservedRef,
			ObservedState: observed,
			Discrepancy:   p.Discrepancy,
			Reason:        p.Reason,
			ErrorMessage:  errMsg,
		})
		if err != nil {
			return err
		}
		eRow, err := q.UpdateExternalEffectVerification(ctx, sqlcgen.UpdateExternalEffectVerificationParams{
			ID:                 p.EffectID,
			VerificationStatus: string(p.Status),
			Column3:            p.ObservedRef,
		})
		if err != nil {
			return mapErr(err)
		}
		ver = verificationFromRow(vRow)
		eff = effectFromRow(eRow)
		return nil
	})
	return ver, eff, err
}

// ListExternalVerificationsByEffect returns recent verification history for an effect.
func (s *Store) ListExternalVerificationsByEffect(ctx context.Context, effectID uuid.UUID, limit int) ([]domain.ExternalVerification, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.q.ListExternalVerificationsByEffect(ctx, sqlcgen.ListExternalVerificationsByEffectParams{
		EffectID: effectID,
		Limit:    int32(limit),
	})
	if err != nil {
		return nil, err
	}
	out := make([]domain.ExternalVerification, 0, len(rows))
	for _, r := range rows {
		out = append(out, verificationFromRow(r))
	}
	return out, nil
}

func effectFromRow(r sqlcgen.ExternalEffect) domain.ExternalEffect {
	var lastVerified *time.Time
	if r.LastVerifiedAt.Valid {
		t := r.LastVerifiedAt.Time.UTC()
		lastVerified = &t
	}
	return domain.ExternalEffect{
		ID:                 r.ID,
		OperationID:        r.OperationID,
		CheckpointName:     r.CheckpointName,
		Provider:           r.Provider,
		EffectType:         r.EffectType,
		IdempotencyKey:     r.IdempotencyKey,
		ExternalRef:        r.ExternalRef,
		ExpectedState:      json.RawMessage(r.ExpectedState),
		VerificationStatus: domain.VerificationStatus(r.VerificationStatus),
		LastVerifiedAt:     lastVerified,
		CreatedAt:          r.CreatedAt.Time.UTC(),
		UpdatedAt:          r.UpdatedAt.Time.UTC(),
	}
}

func verificationFromRow(r sqlcgen.ExternalVerification) domain.ExternalVerification {
	return domain.ExternalVerification{
		ID:            r.ID,
		EffectID:      r.EffectID,
		OperationID:   r.OperationID,
		Provider:      r.Provider,
		Status:        domain.VerificationStatus(r.Status),
		ObservedRef:   r.ObservedRef,
		ObservedState: json.RawMessage(r.ObservedState),
		Discrepancy:   r.Discrepancy,
		Reason:        r.Reason,
		ErrorMessage:  r.ErrorMessage,
		VerifiedAt:    r.VerifiedAt.Time.UTC(),
	}
}
