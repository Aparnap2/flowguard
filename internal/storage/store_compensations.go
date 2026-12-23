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

// ErrCompensationConflict is returned when approval or execution fails due to
// stale version, mismatched parameters hash, wrong state, or expired plan.
var ErrCompensationConflict = errors.New("compensation plan conflict, hash mismatch, or expired")

// CreateCompensationContract stores a versioned opt-in compensation contract.
func (s *Store) CreateCompensationContract(ctx context.Context, c domain.CompensationContract) (domain.CompensationContract, error) {
	id := c.ID
	if id == uuid.Nil {
		id = uuid.New()
	}
	pre := c.PreconditionState
	if len(pre) == 0 {
		pre = json.RawMessage("{}")
	}
	post := c.PostconditionState
	if len(post) == 0 {
		post = json.RawMessage("{}")
	}
	row, err := s.q.CreateCompensationContract(ctx, sqlcgen.CreateCompensationContractParams{
		ID:                 id,
		Provider:           c.Provider,
		EffectType:         c.EffectType,
		Version:            int32(c.Version), //nolint:gosec // small positive contract version
		ActionName:         c.ActionName,
		Reversible:         c.Reversible,
		RequiresApproval:   c.RequiresApproval,
		PreconditionState:  pre,
		PostconditionState: post,
	})
	if err != nil {
		return domain.CompensationContract{}, err
	}
	return compContractFromRow(row), nil
}

// GetLatestCompensationContract returns the newest compensation contract for (provider, effectType).
func (s *Store) GetLatestCompensationContract(ctx context.Context, provider, effectType string) (domain.CompensationContract, error) {
	row, err := s.q.GetLatestCompensationContract(ctx, sqlcgen.GetLatestCompensationContractParams{
		Provider:   provider,
		EffectType: effectType,
	})
	if err != nil {
		return domain.CompensationContract{}, mapErr(err)
	}
	return compContractFromRow(row), nil
}

// GetCompensationContractByID loads a compensation contract by ID.
func (s *Store) GetCompensationContractByID(ctx context.Context, id uuid.UUID) (domain.CompensationContract, error) {
	row, err := s.q.GetCompensationContractByID(ctx, id)
	if err != nil {
		return domain.CompensationContract{}, mapErr(err)
	}
	return compContractFromRow(row), nil
}

// CreateCompensationPlanParams describes a proposed compensation plan + audit.
type CreateCompensationPlanParams struct {
	Plan  domain.CompensationPlan
	Audit domain.AuditEvent
}

// CreateCompensationPlan persists a proposed plan and its audit event atomically.
func (s *Store) CreateCompensationPlan(ctx context.Context, p CreateCompensationPlanParams) (domain.CompensationPlan, error) {
	var out domain.CompensationPlan
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		id := p.Plan.ID
		if id == uuid.Nil {
			id = uuid.New()
		}
		params := p.Plan.Parameters
		if len(params) == 0 {
			params = json.RawMessage("{}")
		}
		row, err := q.CreateCompensationPlan(ctx, sqlcgen.CreateCompensationPlanParams{
			ID:              id,
			OperationID:     p.Plan.OperationID,
			EffectID:        p.Plan.EffectID,
			ContractID:      p.Plan.ContractID,
			ContractVersion: int32(p.Plan.ContractVersion), //nolint:gosec // small positive contract version
			IdempotencyKey:  p.Plan.IdempotencyKey,
			Parameters:      params,
			ParametersHash:  p.Plan.ParametersHash,
			ProposedBy:      p.Plan.ProposedBy,
			ExpiresAt:       pgtype.Timestamptz{Time: p.Plan.ExpiresAt.UTC(), Valid: true},
			Reason:          p.Plan.Reason,
		})
		if err != nil {
			return err
		}
		out = compPlanFromRow(row)
		audit := p.Audit
		audit.TargetType = "compensation_plan"
		audit.TargetID = out.ID.String()
		return insertAudit(ctx, q, audit)
	})
	return out, err
}

// ApproveCompensationPlanParams binds approval to exact plan version and params hash.
type ApproveCompensationPlanParams struct {
	PlanID                 uuid.UUID
	ExpectedVersion        int
	ExpectedParametersHash string
	ApprovedBy             *uuid.UUID
	Audit                  domain.AuditEvent
}

// ApproveCompensationPlan transitions a proposed plan to approved only if version,
// parameters hash, and expiry all match.
func (s *Store) ApproveCompensationPlan(ctx context.Context, p ApproveCompensationPlanParams) (domain.CompensationPlan, error) {
	var out domain.CompensationPlan
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		if p.ExpectedVersion < 1 || p.ExpectedVersion > (1<<31-1) {
			return ErrCompensationConflict
		}
		row, err := q.ApproveCompensationPlan(ctx, sqlcgen.ApproveCompensationPlanParams{
			ID:             p.PlanID,
			Version:        int32(p.ExpectedVersion),
			ParametersHash: p.ExpectedParametersHash,
			ApprovedBy:     p.ApprovedBy,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrCompensationConflict
			}
			return err
		}
		out = compPlanFromRow(row)
		audit := p.Audit
		audit.TargetType = "compensation_plan"
		audit.TargetID = out.ID.String()
		return insertAudit(ctx, q, audit)
	})
	return out, err
}

// ClaimCompensationExecution atomically moves an approved, unexpired plan to
// executing so concurrent workers can never run the same compensation twice.
func (s *Store) ClaimCompensationExecution(ctx context.Context, planID uuid.UUID, expectedVersion int) (domain.CompensationPlan, error) {
	if expectedVersion < 1 || expectedVersion > (1<<31-1) {
		return domain.CompensationPlan{}, ErrCompensationConflict
	}
	row, err := s.q.ClaimCompensationExecution(ctx, sqlcgen.ClaimCompensationExecutionParams{
		ID:      planID,
		Version: int32(expectedVersion),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.CompensationPlan{}, ErrCompensationConflict
		}
		return domain.CompensationPlan{}, err
	}
	return compPlanFromRow(row), nil
}

// FinishCompensationParams persists an attempt, final plan outcome, and audit atomically.
type FinishCompensationParams struct {
	PlanID             uuid.UUID
	OperationID        uuid.UUID
	EffectID           uuid.UUID
	IdempotencyKey     string
	AttemptStatus      string
	PlanStatus         domain.CompensationStatus
	ExternalRef        string
	VerificationStatus domain.VerificationStatus
	ErrorMessage       string
	ExecutedBy         *uuid.UUID
	Audit              domain.AuditEvent
}

// FinishCompensationExecution records the append-only attempt, updates plan
// outcome, and writes the audit event in one transaction.
func (s *Store) FinishCompensationExecution(ctx context.Context, p FinishCompensationParams) (domain.CompensationAttempt, domain.CompensationPlan, error) {
	var attempt domain.CompensationAttempt
	var plan domain.CompensationPlan
	errMsg := p.ErrorMessage
	if len(errMsg) > 1000 {
		errMsg = errMsg[:1000]
	}
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		aRow, err := q.InsertCompensationAttempt(ctx, sqlcgen.InsertCompensationAttemptParams{
			PlanID:             p.PlanID,
			OperationID:        p.OperationID,
			EffectID:           p.EffectID,
			IdempotencyKey:     p.IdempotencyKey,
			Status:             p.AttemptStatus,
			ExternalRef:        p.ExternalRef,
			VerificationStatus: string(p.VerificationStatus),
			ErrorMessage:       errMsg,
			ExecutedBy:         p.ExecutedBy,
		})
		if err != nil {
			return err
		}
		pRow, err := q.UpdateCompensationPlanOutcome(ctx, sqlcgen.UpdateCompensationPlanOutcomeParams{
			ID:           p.PlanID,
			Status:       string(p.PlanStatus),
			ErrorMessage: errMsg,
		})
		if err != nil {
			return mapErr(err)
		}
		attempt = compAttemptFromRow(aRow)
		plan = compPlanFromRow(pRow)
		audit := p.Audit
		audit.TargetType = "compensation_plan"
		audit.TargetID = plan.ID.String()
		return insertAudit(ctx, q, audit)
	})
	return attempt, plan, err
}

// GetCompensationPlan loads one plan by ID.
func (s *Store) GetCompensationPlan(ctx context.Context, id uuid.UUID) (domain.CompensationPlan, error) {
	row, err := s.q.GetCompensationPlan(ctx, id)
	if err != nil {
		return domain.CompensationPlan{}, mapErr(err)
	}
	return compPlanFromRow(row), nil
}

// ListCompensationPlansByOperation lists plans for an operation, newest first.
func (s *Store) ListCompensationPlansByOperation(ctx context.Context, opID uuid.UUID) ([]domain.CompensationPlan, error) {
	rows, err := s.q.ListCompensationPlansByOperation(ctx, opID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.CompensationPlan, 0, len(rows))
	for _, r := range rows {
		out = append(out, compPlanFromRow(r))
	}
	return out, nil
}

// ListCompensationAttemptsByPlan lists append-only attempts for a plan.
func (s *Store) ListCompensationAttemptsByPlan(ctx context.Context, planID uuid.UUID) ([]domain.CompensationAttempt, error) {
	rows, err := s.q.ListCompensationAttemptsByPlan(ctx, planID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.CompensationAttempt, 0, len(rows))
	for _, r := range rows {
		out = append(out, compAttemptFromRow(r))
	}
	return out, nil
}

// ListCompensationContracts returns bounded versioned compensation contracts.
func (s *Store) ListCompensationContracts(ctx context.Context, limit int) ([]domain.CompensationContract, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.q.ListCompensationContracts(ctx, int32(limit))
	if err != nil {
		return nil, err
	}
	out := make([]domain.CompensationContract, 0, len(rows))
	for _, r := range rows {
		out = append(out, compContractFromRow(r))
	}
	return out, nil
}

// ListRecentCompensationPlans returns bounded recent compensation plans.
func (s *Store) ListRecentCompensationPlans(ctx context.Context, limit int) ([]domain.CompensationPlan, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.q.ListRecentCompensationPlans(ctx, int32(limit))
	if err != nil {
		return nil, err
	}
	out := make([]domain.CompensationPlan, 0, len(rows))
	for _, r := range rows {
		out = append(out, compPlanFromRow(r))
	}
	return out, nil
}

func compContractFromRow(r sqlcgen.CompensationContract) domain.CompensationContract {
	return domain.CompensationContract{
		ID:                 r.ID,
		Provider:           r.Provider,
		EffectType:         r.EffectType,
		Version:            int(r.Version),
		ActionName:         r.ActionName,
		Reversible:         r.Reversible,
		RequiresApproval:   r.RequiresApproval,
		PreconditionState:  json.RawMessage(r.PreconditionState),
		PostconditionState: json.RawMessage(r.PostconditionState),
		CreatedAt:          r.CreatedAt.Time.UTC(),
	}
}

func compPlanFromRow(r sqlcgen.CompensationPlan) domain.CompensationPlan {
	var approvedAt *time.Time
	if r.ApprovedAt.Valid {
		t := r.ApprovedAt.Time.UTC()
		approvedAt = &t
	}
	return domain.CompensationPlan{
		ID:              r.ID,
		OperationID:     r.OperationID,
		EffectID:        r.EffectID,
		ContractID:      r.ContractID,
		ContractVersion: int(r.ContractVersion),
		IdempotencyKey:  r.IdempotencyKey,
		Parameters:      json.RawMessage(r.Parameters),
		ParametersHash:  r.ParametersHash,
		Status:          domain.CompensationStatus(r.Status),
		Version:         int(r.Version),
		ProposedBy:      r.ProposedBy,
		ApprovedBy:      r.ApprovedBy,
		ApprovedAt:      approvedAt,
		ExpiresAt:       r.ExpiresAt.Time.UTC(),
		Reason:          r.Reason,
		ErrorMessage:    r.ErrorMessage,
		CreatedAt:       r.CreatedAt.Time.UTC(),
		UpdatedAt:       r.UpdatedAt.Time.UTC(),
	}
}

func compAttemptFromRow(r sqlcgen.CompensationAttempt) domain.CompensationAttempt {
	return domain.CompensationAttempt{
		ID:                 r.ID,
		PlanID:             r.PlanID,
		OperationID:        r.OperationID,
		EffectID:           r.EffectID,
		IdempotencyKey:     r.IdempotencyKey,
		Status:             r.Status,
		ExternalRef:        r.ExternalRef,
		VerificationStatus: domain.VerificationStatus(r.VerificationStatus),
		ErrorMessage:       r.ErrorMessage,
		ExecutedBy:         r.ExecutedBy,
		ExecutedAt:         r.ExecutedAt.Time.UTC(),
	}
}
