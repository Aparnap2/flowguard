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

// Recovery and reconciliation persistence errors.
var (
	ErrRecoveryPlanActive       = errors.New("active recovery plan already exists for operation")
	ErrRecoveryPlanConflict     = errors.New("recovery plan version conflict")
	ErrRecoveryInProgress       = errors.New("recovery attempt already in progress for operation")
	ErrRecoveryRequestConflict  = errors.New("recovery request key already used for another operation")
	ErrRecoveryBudgetExhausted  = errors.New("recovery attempt budget exhausted")
	ErrRecoveryLeaseLost        = errors.New("recovery attempt lease lost")
	ErrReconciliationInProgress = errors.New("reconciliation already in progress for operation")
	ErrReconciliationLeaseLost  = errors.New("reconciliation lease lost")
	ErrReconciliationLimit      = errors.New("reconciliation attempt limit exceeded")
)

// CreateRecoveryPlanParams describes an immutable recovery plan snapshot.
type CreateRecoveryPlanParams struct {
	ID                     uuid.UUID
	OperationID            uuid.UUID
	OperationVersion       int
	ContractVersionID      *uuid.UUID
	Safety                 domain.RecoverySafety
	Action                 domain.RecoveryAction
	DecisionReason         string
	EvidenceRefs           []string
	PolicyVersion          string
	LastVerifiedCheckpoint string
	PendingCheckpoints     []string
	ContentHash            string
	CreatedAt              time.Time
	ExpiresAt              time.Time
	Audit                  domain.AuditEvent
}

// CreateRecoveryPlan persists a plan and its audit event in one transaction.
// Only one active plan may exist per operation.
func (s *Store) CreateRecoveryPlan(ctx context.Context, p CreateRecoveryPlanParams) (domain.RecoveryPlan, error) {
	var out domain.RecoveryPlan
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		row, err := q.InsertRecoveryPlan(ctx, sqlcgen.InsertRecoveryPlanParams{
			ID:                     p.ID,
			OperationID:            p.OperationID,
			OperationVersion:       int32(p.OperationVersion), //nolint:gosec // bounded by domain version
			ContractVersionID:      p.ContractVersionID,
			Safety:                 string(p.Safety),
			Action:                 string(p.Action),
			DecisionReason:         p.DecisionReason,
			EvidenceRefs:           mustJSONStrings(p.EvidenceRefs),
			PolicyVersion:          p.PolicyVersion,
			LastVerifiedCheckpoint: p.LastVerifiedCheckpoint,
			PendingCheckpoints:     mustJSONStrings(p.PendingCheckpoints),
			ContentHash:            p.ContentHash,
			CreatedAt:              pgtype.Timestamptz{Time: p.CreatedAt.UTC(), Valid: true},
			ExpiresAt:              pgtype.Timestamptz{Time: p.ExpiresAt.UTC(), Valid: true},
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrRecoveryPlanActive
			}
			return err
		}
		out = recoveryPlanFromRow(row)
		audit := p.Audit
		audit.TargetType = "recovery_plan"
		audit.TargetID = out.ID.String()
		return insertAudit(ctx, q, audit)
	})
	return out, err
}

// GetRecoveryPlan loads a plan by ID.
func (s *Store) GetRecoveryPlan(ctx context.Context, id uuid.UUID) (domain.RecoveryPlan, error) {
	row, err := s.q.GetRecoveryPlan(ctx, id)
	if err != nil {
		return domain.RecoveryPlan{}, mapErr(err)
	}
	return recoveryPlanFromRow(row), nil
}

// GetActiveRecoveryPlan loads the live plan for an operation, if any.
func (s *Store) GetActiveRecoveryPlan(ctx context.Context, operationID uuid.UUID) (domain.RecoveryPlan, error) {
	row, err := s.q.GetActiveRecoveryPlan(ctx, operationID)
	if err != nil {
		return domain.RecoveryPlan{}, mapErr(err)
	}
	return recoveryPlanFromRow(row), nil
}

// ListRecoveryPlans lists all plans for an operation, newest first.
func (s *Store) ListRecoveryPlans(ctx context.Context, operationID uuid.UUID) ([]domain.RecoveryPlan, error) {
	rows, err := s.q.ListRecoveryPlans(ctx, operationID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.RecoveryPlan, 0, len(rows))
	for _, r := range rows {
		out = append(out, recoveryPlanFromRow(r))
	}
	return out, nil
}

// ApproveRecoveryPlan transitions a proposed plan to approved with optimistic
// locking and records the audit event in the same transaction.
func (s *Store) ApproveRecoveryPlan(ctx context.Context, planID uuid.UUID, expectedVersion int, approver string, audit domain.AuditEvent) (domain.RecoveryPlan, error) {
	var out domain.RecoveryPlan
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		row, err := q.ApproveRecoveryPlan(ctx, sqlcgen.ApproveRecoveryPlanParams{
			ID:         planID,
			ApprovedBy: approver,
			Version:    int32(expectedVersion), //nolint:gosec // bounded version
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrRecoveryPlanConflict
			}
			return err
		}
		out = recoveryPlanFromRow(row)
		audit.TargetType = "recovery_plan"
		audit.TargetID = out.ID.String()
		return insertAudit(ctx, q, audit)
	})
	return out, err
}

// SetRecoveryPlanStatus applies an optimistic-locked status change.
func (s *Store) SetRecoveryPlanStatus(ctx context.Context, planID uuid.UUID, expectedVersion int, from, to domain.RecoveryPlanStatus, audit domain.AuditEvent) (domain.RecoveryPlan, error) {
	var out domain.RecoveryPlan
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		row, err := q.SetRecoveryPlanStatus(ctx, sqlcgen.SetRecoveryPlanStatusParams{
			ID:       planID,
			Status:   string(to),
			Version:  int32(expectedVersion), //nolint:gosec // bounded version
			Status_2: string(from),
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrRecoveryPlanConflict
			}
			return err
		}
		out = recoveryPlanFromRow(row)
		audit.TargetType = "recovery_plan"
		audit.TargetID = out.ID.String()
		return insertAudit(ctx, q, audit)
	})
	return out, err
}

// ExpireRecoveryPlans marks every expired live plan as expired.
func (s *Store) ExpireRecoveryPlans(ctx context.Context) (int64, error) {
	return s.q.ExpireRecoveryPlans(ctx)
}

// ExpireOperationRecoveryPlans marks expired live plans for one operation.
func (s *Store) ExpireOperationRecoveryPlans(ctx context.Context, operationID uuid.UUID) (int64, error) {
	return s.q.ExpireOperationRecoveryPlans(ctx, operationID)
}

// StartRecoveryAttemptParams describes an idempotent recovery attempt start.
type StartRecoveryAttemptParams struct {
	ID                     uuid.UUID
	OperationID            uuid.UUID
	PlanID                 *uuid.UUID
	RequestKey             string
	SourceOperationVersion int
	PolicyVersion          string
	Safety                 domain.RecoverySafety
	Action                 domain.RecoveryAction
	DecisionReason         string
	EvidenceRefs           []string
	Initiator              string
	CorrelationID          string
	LeaseOwner             string
	LeaseExpiresAt         time.Time
	StartedAt              time.Time
	MaxAttempts            int
	Audit                  domain.AuditEvent
}

// StartRecoveryAttempt acquires per-operation recovery ownership. It is
// idempotent by request_key and enforces the attempt budget inside the same
// transaction so concurrent callers cannot overshoot it. A row lock on the
// operation serialises concurrent starters for the same operation.
func (s *Store) StartRecoveryAttempt(ctx context.Context, p StartRecoveryAttemptParams) (domain.RecoveryAttempt, bool, error) {
	var out domain.RecoveryAttempt
	var created bool
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		if _, err := q.LockOperationForRecovery(ctx, p.OperationID); err != nil {
			return mapErr(err)
		}
		if p.RequestKey != "" {
			existing, err := q.GetRecoveryAttemptByRequestKey(ctx, p.RequestKey)
			if err == nil {
				if !sameAttemptPlan(existing.OperationID, existing.PlanID, p.OperationID, p.PlanID) {
					return ErrRecoveryRequestConflict
				}
				out = recoveryAttemptFromRow(existing)
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		if p.MaxAttempts > 0 {
			count, err := q.CountRecoveryAttempts(ctx, p.OperationID)
			if err != nil {
				return err
			}
			if count >= int64(p.MaxAttempts) {
				return ErrRecoveryBudgetExhausted
			}
		}
		row, err := q.InsertRecoveryAttempt(ctx, sqlcgen.InsertRecoveryAttemptParams{
			ID:                     p.ID,
			OperationID:            p.OperationID,
			PlanID:                 p.PlanID,
			RequestKey:             p.RequestKey,
			SourceOperationVersion: int32(p.SourceOperationVersion), //nolint:gosec // bounded version
			PolicyVersion:          p.PolicyVersion,
			Safety:                 string(p.Safety),
			Action:                 string(p.Action),
			DecisionReason:         p.DecisionReason,
			EvidenceRefs:           mustJSONStrings(p.EvidenceRefs),
			Initiator:              p.Initiator,
			CorrelationID:          p.CorrelationID,
			LeaseOwner:             p.LeaseOwner,
			LeaseExpiresAt:         pgtype.Timestamptz{Time: p.LeaseExpiresAt.UTC(), Valid: true},
			StartedAt:              pgtype.Timestamptz{Time: p.StartedAt.UTC(), Valid: true},
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				// A race on request_key inserted first (cross-operation). Re-check
				// the idempotency key; everything else is an active attempt.
				if p.RequestKey != "" {
					existing, gErr := q.GetRecoveryAttemptByRequestKey(ctx, p.RequestKey)
					if gErr == nil {
						if !sameAttemptPlan(existing.OperationID, existing.PlanID, p.OperationID, p.PlanID) {
							return ErrRecoveryRequestConflict
						}
						out = recoveryAttemptFromRow(existing)
						return nil
					}
				}
				return ErrRecoveryInProgress
			}
			return err
		}
		out = recoveryAttemptFromRow(row)
		created = true
		audit := p.Audit
		audit.TargetType = "recovery_attempt"
		audit.TargetID = out.ID.String()
		return insertAudit(ctx, q, audit)
	})
	return out, created, err
}

func sameAttemptPlan(oldOp uuid.UUID, oldPlan *uuid.UUID, newOp uuid.UUID, newPlan *uuid.UUID) bool {
	if oldOp != newOp {
		return false
	}
	if oldPlan == nil || newPlan == nil {
		return oldPlan == nil && newPlan == nil
	}
	return *oldPlan == *newPlan
}

// CompleteRecoveryAttempt finalizes a started attempt only if the caller still
// owns the lease. Terminal attempts are immutable at the database level.
func (s *Store) CompleteRecoveryAttempt(ctx context.Context, attemptID uuid.UUID, leaseOwner string, status domain.RecoveryAttemptStatus, errorClass string, audit domain.AuditEvent) (domain.RecoveryAttempt, error) {
	if status == domain.RecoveryAttemptStarted || !status.Valid() {
		return domain.RecoveryAttempt{}, errors.New("storage: recovery attempt must be finalized")
	}
	var out domain.RecoveryAttempt
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		row, err := q.CompleteRecoveryAttempt(ctx, sqlcgen.CompleteRecoveryAttemptParams{
			ID:         attemptID,
			Status:     string(status),
			ErrorClass: errorClass,
			LeaseOwner: leaseOwner,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrRecoveryLeaseLost
			}
			return err
		}
		out = recoveryAttemptFromRow(row)
		audit.TargetType = "recovery_attempt"
		audit.TargetID = out.ID.String()
		return insertAudit(ctx, q, audit)
	})
	return out, err
}

// GetRecoveryAttempt loads an attempt by ID.
func (s *Store) GetRecoveryAttempt(ctx context.Context, id uuid.UUID) (domain.RecoveryAttempt, error) {
	row, err := s.q.GetRecoveryAttempt(ctx, id)
	if err != nil {
		return domain.RecoveryAttempt{}, mapErr(err)
	}
	return recoveryAttemptFromRow(row), nil
}

// GetRecoveryAttemptByRequestKey loads an attempt by its idempotency key.
func (s *Store) GetRecoveryAttemptByRequestKey(ctx context.Context, requestKey string) (domain.RecoveryAttempt, error) {
	row, err := s.q.GetRecoveryAttemptByRequestKey(ctx, requestKey)
	if err != nil {
		return domain.RecoveryAttempt{}, mapErr(err)
	}
	return recoveryAttemptFromRow(row), nil
}

// ListRecoveryAttempts lists attempts for an operation, newest first.
func (s *Store) ListRecoveryAttempts(ctx context.Context, operationID uuid.UUID) ([]domain.RecoveryAttempt, error) {
	rows, err := s.q.ListRecoveryAttempts(ctx, operationID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.RecoveryAttempt, 0, len(rows))
	for _, r := range rows {
		out = append(out, recoveryAttemptFromRow(r))
	}
	return out, nil
}

// CountRecoveryAttempts counts every recovery attempt for an operation,
// including failed and lease-abandoned attempts, because all consume budget.
func (s *Store) CountRecoveryAttempts(ctx context.Context, operationID uuid.UUID) (int64, error) {
	return s.q.CountRecoveryAttempts(ctx, operationID)
}

// CountRecoveryAttemptsByAction counts non-abandoned attempts for an action.
func (s *Store) CountRecoveryAttemptsByAction(ctx context.Context, operationID uuid.UUID, action domain.RecoveryAction) (int64, error) {
	return s.q.CountRecoveryAttemptsByAction(ctx, sqlcgen.CountRecoveryAttemptsByActionParams{
		OperationID: operationID,
		Action:      string(action),
	})
}

// AbandonExpiredRecoveryAttempts releases leases whose owner stopped renewing.
func (s *Store) AbandonExpiredRecoveryAttempts(ctx context.Context) (int64, error) {
	return s.q.AbandonExpiredRecoveryAttempts(ctx)
}

// StartReconciliationAttemptParams describes a leased reconciliation start.
type StartReconciliationAttemptParams struct {
	ID             uuid.UUID
	OperationID    uuid.UUID
	Strategy       string
	MaxAttempts    int
	LeaseOwner     string
	LeaseExpiresAt time.Time
	StartedAt      time.Time
	Audit          domain.AuditEvent
}

// StartReconciliationAttempt acquires the single reconciliation lease for an
// operation. Concurrent callers receive ErrReconciliationInProgress, and the
// attempt budget is enforced transactionally under an operation row lock.
func (s *Store) StartReconciliationAttempt(ctx context.Context, p StartReconciliationAttemptParams) (domain.ReconciliationAttempt, error) {
	var out domain.ReconciliationAttempt
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		if _, err := q.LockOperationForRecovery(ctx, p.OperationID); err != nil {
			return mapErr(err)
		}
		count, err := q.CountReconciliationAttempts(ctx, sqlcgen.CountReconciliationAttemptsParams{
			OperationID: p.OperationID,
			Strategy:    p.Strategy,
		})
		if err != nil {
			return err
		}
		if p.MaxAttempts > 0 && count >= int64(p.MaxAttempts) {
			return ErrReconciliationLimit
		}
		row, err := q.InsertReconciliationAttempt(ctx, sqlcgen.InsertReconciliationAttemptParams{
			ID:             p.ID,
			OperationID:    p.OperationID,
			Strategy:       p.Strategy,
			Attempt:        int32(count) + 1, //nolint:gosec // bounded by policy max attempts
			LeaseOwner:     p.LeaseOwner,
			LeaseExpiresAt: pgtype.Timestamptz{Time: p.LeaseExpiresAt.UTC(), Valid: true},
			StartedAt:      pgtype.Timestamptz{Time: p.StartedAt.UTC(), Valid: true},
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrReconciliationInProgress
			}
			return err
		}
		out = reconciliationAttemptFromRow(row)
		audit := p.Audit
		audit.TargetType = "reconciliation_attempt"
		audit.TargetID = out.ID.String()
		return insertAudit(ctx, q, audit)
	})
	return out, err
}

// CompleteReconciliationAttempt records the read-only inspection outcome.
func (s *Store) CompleteReconciliationAttempt(ctx context.Context, attemptID uuid.UUID, leaseOwner string, outcome domain.ReconciliationOutcome, expected, observed json.RawMessage, detail string, audit domain.AuditEvent) (domain.ReconciliationAttempt, error) {
	if !outcome.Valid() {
		return domain.ReconciliationAttempt{}, errors.New("storage: unsupported reconciliation outcome")
	}
	var out domain.ReconciliationAttempt
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		row, err := q.CompleteReconciliationAttempt(ctx, sqlcgen.CompleteReconciliationAttemptParams{
			ID:         attemptID,
			Outcome:    string(outcome),
			Expected:   defaultJSONObject(expected),
			Observed:   defaultJSONObject(observed),
			Detail:     detail,
			LeaseOwner: leaseOwner,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrReconciliationLeaseLost
			}
			return err
		}
		out = reconciliationAttemptFromRow(row)
		audit.TargetType = "reconciliation_attempt"
		audit.TargetID = out.ID.String()
		return insertAudit(ctx, q, audit)
	})
	return out, err
}

// FailReconciliationAttempt closes a started attempt after an inspection error.
func (s *Store) FailReconciliationAttempt(ctx context.Context, attemptID uuid.UUID, leaseOwner, detail string, audit domain.AuditEvent) (domain.ReconciliationAttempt, error) {
	var out domain.ReconciliationAttempt
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		row, err := q.FailReconciliationAttempt(ctx, sqlcgen.FailReconciliationAttemptParams{
			ID:         attemptID,
			Detail:     detail,
			LeaseOwner: leaseOwner,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrReconciliationLeaseLost
			}
			return err
		}
		out = reconciliationAttemptFromRow(row)
		audit.TargetType = "reconciliation_attempt"
		audit.TargetID = out.ID.String()
		return insertAudit(ctx, q, audit)
	})
	return out, err
}

// AbandonExpiredReconciliationAttempts fails attempts whose lease expired.
func (s *Store) AbandonExpiredReconciliationAttempts(ctx context.Context) (int64, error) {
	return s.q.AbandonExpiredReconciliationAttempts(ctx)
}

// CountReconciliationAttempts counts attempts for an operation and strategy.
func (s *Store) CountReconciliationAttempts(ctx context.Context, operationID uuid.UUID, strategy string) (int64, error) {
	return s.q.CountReconciliationAttempts(ctx, sqlcgen.CountReconciliationAttemptsParams{
		OperationID: operationID,
		Strategy:    strategy,
	})
}

// ListReconciliationAttempts lists inspection attempts for an operation.
func (s *Store) ListReconciliationAttempts(ctx context.Context, operationID uuid.UUID) ([]domain.ReconciliationAttempt, error) {
	rows, err := s.q.ListReconciliationAttempts(ctx, operationID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.ReconciliationAttempt, 0, len(rows))
	for _, r := range rows {
		out = append(out, reconciliationAttemptFromRow(r))
	}
	return out, nil
}

// GetLatestReconciliationAttempt loads the most recent attempt for an operation.
func (s *Store) GetLatestReconciliationAttempt(ctx context.Context, operationID uuid.UUID) (domain.ReconciliationAttempt, error) {
	row, err := s.q.GetLatestReconciliationAttempt(ctx, operationID)
	if err != nil {
		return domain.ReconciliationAttempt{}, mapErr(err)
	}
	return reconciliationAttemptFromRow(row), nil
}

// Recovery Center queue bounds.
const (
	defaultRecoveryQueueLimit = 50
	maxRecoveryQueueLimit     = 100
)

// ListRecoveryQueue returns one bounded read-model query for the Recovery
// Center queue. An empty state returns operations needing attention (all
// non-verified states); an explicit state filters exactly and can include
// verified history. Latest plan, attempt, reconciliation and checkpoint counts
// are fetched in this single query (no per-operation N+1 reads).
func (s *Store) ListRecoveryQueue(ctx context.Context, state domain.OperationState, limit int) ([]domain.RecoveryQueueItem, error) {
	if limit <= 0 {
		limit = defaultRecoveryQueueLimit
	}
	if limit > maxRecoveryQueueLimit {
		limit = maxRecoveryQueueLimit
	}
	rows, err := s.q.ListRecoveryQueue(ctx, sqlcgen.ListRecoveryQueueParams{
		State:    string(state),
		RowLimit: int32(limit),
	})
	if err != nil {
		return nil, err
	}
	out := make([]domain.RecoveryQueueItem, 0, len(rows))
	for _, r := range rows {
		item := domain.RecoveryQueueItem{
			Operation: operationFromRow(sqlcgen.BusinessOperation{
				ID:             r.ID,
				ContractID:     r.ContractID,
				OperationType:  r.OperationType,
				BusinessKey:    r.BusinessKey,
				State:          r.State,
				OutcomeSummary: r.OutcomeSummary,
				Version:        r.Version,
				CorrelationID:  r.CorrelationID,
				OpenedAt:       r.OpenedAt,
				ClosedAt:       r.ClosedAt,
				CreatedAt:      r.CreatedAt,
				UpdatedAt:      r.UpdatedAt,
			}),
			CheckpointTotal:             int(r.CheckpointTotal),
			CheckpointCompleted:         int(r.CheckpointCompleted),
			CheckpointFailed:            int(r.CheckpointFailed),
			CheckpointPending:           int(r.CheckpointPending),
			CheckpointUnknown:           int(r.CheckpointUnknown),
			LatestPlanStatus:            domain.RecoveryPlanStatus(r.LatestPlanStatus),
			LatestPlanAction:            domain.RecoveryAction(r.LatestPlanAction),
			LatestAttemptStatus:         domain.RecoveryAttemptStatus(r.LatestAttemptStatus),
			LatestAttemptAction:         domain.RecoveryAction(r.LatestAttemptAction),
			LatestAttemptErrorClass:     r.LatestAttemptErrorClass,
			LatestReconciliationStatus:  domain.ReconciliationAttemptStatus(r.LatestReconciliationStatus),
			LatestReconciliationOutcome: domain.ReconciliationOutcome(r.LatestReconciliationOutcome),
			LatestReconciliationDetail:  r.LatestReconciliationDetail,
		}
		if r.LatestPlanID != uuid.Nil {
			id := r.LatestPlanID
			item.LatestPlanID = &id
		}
		if r.LatestAttemptID != uuid.Nil {
			id := r.LatestAttemptID
			item.LatestAttemptID = &id
		}
		if r.LatestReconciliationID != uuid.Nil {
			id := r.LatestReconciliationID
			item.LatestReconciliationID = &id
		}
		out = append(out, item)
	}
	return out, nil
}

// ListOperationsForReconciliation returns a bounded set of operations whose
// state warrants a read-only inspection: unknown or partially completed, or
// stuck in processing/verifying past staleBefore. Operations that already
// started an attempt, or exhausted maxAttempts, are excluded. Least recently
// attempted operations come first so exhausted ones cannot starve newer ones.
func (s *Store) ListOperationsForReconciliation(ctx context.Context, staleBefore time.Time, maxAttempts, limit int) ([]domain.BusinessOperation, error) {
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	if limit <= 0 {
		limit = 25
	}
	rows, err := s.q.ListOperationsForReconciliation(ctx, sqlcgen.ListOperationsForReconciliationParams{
		StaleBefore:  pgtype.Timestamptz{Time: staleBefore.UTC(), Valid: true},
		AttemptLimit: int64(maxAttempts),
		RowLimit:     int32(limit),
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

func recoveryPlanFromRow(r sqlcgen.RecoveryPlan) domain.RecoveryPlan {
	var approvedAt *time.Time
	if r.ApprovedAt.Valid {
		t := r.ApprovedAt.Time.UTC()
		approvedAt = &t
	}
	return domain.RecoveryPlan{
		ID:                     r.ID,
		OperationID:            r.OperationID,
		OperationVersion:       int(r.OperationVersion),
		ContractVersionID:      r.ContractVersionID,
		Safety:                 domain.RecoverySafety(r.Safety),
		Action:                 domain.RecoveryAction(r.Action),
		Status:                 domain.RecoveryPlanStatus(r.Status),
		DecisionReason:         r.DecisionReason,
		EvidenceRefs:           parseJSONStrings(r.EvidenceRefs),
		PolicyVersion:          r.PolicyVersion,
		LastVerifiedCheckpoint: r.LastVerifiedCheckpoint,
		PendingCheckpoints:     parseJSONStrings(r.PendingCheckpoints),
		ContentHash:            r.ContentHash,
		Version:                int(r.Version),
		CreatedAt:              r.CreatedAt.Time.UTC(),
		ExpiresAt:              r.ExpiresAt.Time.UTC(),
		ApprovedBy:             r.ApprovedBy,
		ApprovedAt:             approvedAt,
		UpdatedAt:              r.UpdatedAt.Time.UTC(),
	}
}

func recoveryAttemptFromRow(r sqlcgen.RecoveryAttempt) domain.RecoveryAttempt {
	var leaseExpires *time.Time
	if r.LeaseExpiresAt.Valid {
		t := r.LeaseExpiresAt.Time.UTC()
		leaseExpires = &t
	}
	var completedAt *time.Time
	if r.CompletedAt.Valid {
		t := r.CompletedAt.Time.UTC()
		completedAt = &t
	}
	return domain.RecoveryAttempt{
		ID:                     r.ID,
		OperationID:            r.OperationID,
		PlanID:                 r.PlanID,
		RequestKey:             r.RequestKey,
		SourceOperationVersion: int(r.SourceOperationVersion),
		PolicyVersion:          r.PolicyVersion,
		Safety:                 domain.RecoverySafety(r.Safety),
		Action:                 domain.RecoveryAction(r.Action),
		Status:                 domain.RecoveryAttemptStatus(r.Status),
		DecisionReason:         r.DecisionReason,
		EvidenceRefs:           parseJSONStrings(r.EvidenceRefs),
		ErrorClass:             r.ErrorClass,
		Initiator:              r.Initiator,
		CorrelationID:          r.CorrelationID,
		LeaseOwner:             r.LeaseOwner,
		LeaseExpiresAt:         leaseExpires,
		StartedAt:              r.StartedAt.Time.UTC(),
		CompletedAt:            completedAt,
	}
}

func reconciliationAttemptFromRow(r sqlcgen.ReconciliationAttempt) domain.ReconciliationAttempt {
	var leaseExpires *time.Time
	if r.LeaseExpiresAt.Valid {
		t := r.LeaseExpiresAt.Time.UTC()
		leaseExpires = &t
	}
	var completedAt *time.Time
	if r.CompletedAt.Valid {
		t := r.CompletedAt.Time.UTC()
		completedAt = &t
	}
	return domain.ReconciliationAttempt{
		ID:             r.ID,
		OperationID:    r.OperationID,
		Strategy:       r.Strategy,
		Status:         domain.ReconciliationAttemptStatus(r.Status),
		Outcome:        domain.ReconciliationOutcome(r.Outcome),
		Expected:       json.RawMessage(defaultJSONObject(r.Expected)),
		Observed:       json.RawMessage(defaultJSONObject(r.Observed)),
		Detail:         r.Detail,
		Attempt:        int(r.Attempt),
		LeaseOwner:     r.LeaseOwner,
		LeaseExpiresAt: leaseExpires,
		StartedAt:      r.StartedAt.Time.UTC(),
		CompletedAt:    completedAt,
	}
}

func mustJSONStrings(in []string) []byte {
	if len(in) == 0 {
		return []byte("[]")
	}
	b, err := json.Marshal(in)
	if err != nil {
		return []byte("[]")
	}
	return b
}

func parseJSONStrings(raw []byte) []string {
	if len(raw) == 0 {
		return nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

func defaultJSONObject(raw json.RawMessage) []byte {
	if len(raw) == 0 || !json.Valid(raw) {
		return []byte("{}")
	}
	return raw
}
