// Package reconciliation performs bounded, read-only business-state inspection
// for operations with unconfirmed or partial outcomes. It never performs
// external side effects and never turns inconclusive evidence into success or
// failure.
package reconciliation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/operation"
	"github.com/Aparnap2/flowguard/internal/recovery"
	"github.com/Aparnap2/flowguard/internal/storage"
)

// Store is the persistence surface required by Service.
type Store interface {
	GetOperation(ctx context.Context, id uuid.UUID) (domain.BusinessOperation, error)
	ListOperationCheckpoints(ctx context.Context, operationID uuid.UUID) ([]domain.OperationCheckpoint, error)
	StartReconciliationAttempt(ctx context.Context, p storage.StartReconciliationAttemptParams) (domain.ReconciliationAttempt, error)
	CompleteReconciliationAttempt(ctx context.Context, attemptID uuid.UUID, leaseOwner string, outcome domain.ReconciliationOutcome, expected, observed json.RawMessage, detail string, audit domain.AuditEvent) (domain.ReconciliationAttempt, error)
	FailReconciliationAttempt(ctx context.Context, attemptID uuid.UUID, leaseOwner, detail string, audit domain.AuditEvent) (domain.ReconciliationAttempt, error)
	AbandonExpiredReconciliationAttempts(ctx context.Context) (int64, error)
	CountReconciliationAttempts(ctx context.Context, operationID uuid.UUID, strategy string) (int64, error)
	ListReconciliationAttempts(ctx context.Context, operationID uuid.UUID) ([]domain.ReconciliationAttempt, error)
	ListOperationsForReconciliation(ctx context.Context, staleBefore time.Time, maxAttempts, limit int) ([]domain.BusinessOperation, error)
}

// Transitioner applies guarded operation state transitions. It is used only
// after a strategy independently reports a verified outcome.
type Transitioner interface {
	Transition(ctx context.Context, in operation.TransitionInput) (domain.BusinessOperation, error)
}

// Option customises a reconciliation Service.
type Option func(*Service)

// WithClock overrides the time source (tests only).
func WithClock(now func() time.Time) Option {
	return func(s *Service) {
		if now != nil {
			s.now = now
		}
	}
}

// WithTransitioner injects guarded operation transitions.
func WithTransitioner(t Transitioner) Option {
	return func(s *Service) {
		if t != nil {
			s.transitioner = t
		}
	}
}

// Service coordinates bounded read-only reconciliation.
type Service struct {
	store        Store
	registry     *Registry
	transitioner Transitioner
	cfg          Config
	log          *slog.Logger
	now          func() time.Time
}

// NewService constructs a reconciliation Service.
func NewService(store Store, registry *Registry, cfg Config, logger *slog.Logger, opts ...Option) (*Service, error) {
	if store == nil {
		return nil, errors.New("reconciliation: store is required")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if registry == nil {
		registry = NewRegistry()
	}
	if logger == nil {
		logger = slog.Default()
	}
	s := &Service{
		store:    store,
		registry: registry,
		cfg:      cfg,
		log:      logger,
		now:      time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s, nil
}

// Reconcile runs one leased read-only inspection of an operation.
func (s *Service) Reconcile(ctx context.Context, operationID uuid.UUID, actor recovery.Actor) (domain.ReconciliationAttempt, error) {
	op, err := s.store.GetOperation(ctx, operationID)
	if err != nil {
		return domain.ReconciliationAttempt{}, err
	}
	if !reconcilable(op.State) {
		return domain.ReconciliationAttempt{}, fmt.Errorf("%w: state %s", ErrNotReconcilable, op.State)
	}
	now := s.now().UTC()
	if (op.State == domain.OperationStateProcessing || op.State == domain.OperationStateVerifying) &&
		s.cfg.StaleAfter > 0 && now.Sub(op.UpdatedAt) < s.cfg.StaleAfter {
		return domain.ReconciliationAttempt{}, fmt.Errorf("%w: operation is not yet stale", ErrNotReconcilable)
	}
	if _, err := s.store.AbandonExpiredReconciliationAttempts(ctx); err != nil {
		s.log.WarnContext(ctx, "abandon expired reconciliation leases", "error", err)
	}

	strategy, hasStrategy := s.registry.For(op.OperationType)
	strategyName := "unregistered"
	if hasStrategy {
		strategyName = strategy.Name()
	}

	attempts, err := s.store.ListReconciliationAttempts(ctx, operationID)
	if err != nil {
		return domain.ReconciliationAttempt{}, err
	}
	if len(attempts) > 0 {
		earliest := attempts[0].StartedAt
		for _, a := range attempts {
			if a.StartedAt.Before(earliest) {
				earliest = a.StartedAt
			}
		}
		if now.Sub(earliest) > s.cfg.MaxDuration {
			return domain.ReconciliationAttempt{}, ErrReconciliationDeadlineExceeded
		}
		for _, a := range attempts {
			if a.Strategy != strategyName {
				continue
			}
			ref := a.StartedAt
			if a.CompletedAt != nil {
				ref = *a.CompletedAt
			}
			if s.cfg.Backoff > 0 && now.Before(ref.Add(s.cfg.Backoff)) {
				return domain.ReconciliationAttempt{}, ErrReconciliationBackoff
			}
			break
		}
	}

	count, err := s.store.CountReconciliationAttempts(ctx, operationID, strategyName)
	if err != nil {
		return domain.ReconciliationAttempt{}, err
	}
	if count >= int64(s.cfg.MaxAttempts) {
		return domain.ReconciliationAttempt{}, ErrMaxAttemptsExceeded
	}

	leaseOwner := s.leaseOwner()
	started, err := s.store.StartReconciliationAttempt(ctx, storage.StartReconciliationAttemptParams{
		ID:             uuid.New(),
		OperationID:    operationID,
		Strategy:       strategyName,
		MaxAttempts:    s.cfg.MaxAttempts,
		LeaseOwner:     leaseOwner,
		LeaseExpiresAt: now.Add(s.cfg.LeaseTTL),
		StartedAt:      now,
		Audit: auditEvent(actor, "reconciliation.attempt.started", map[string]any{
			"operation_id": operationID.String(),
			"strategy":     strategyName,
		}),
	})
	if err != nil {
		if errors.Is(err, storage.ErrReconciliationLimit) {
			return domain.ReconciliationAttempt{}, ErrMaxAttemptsExceeded
		}
		return domain.ReconciliationAttempt{}, err
	}

	if !hasStrategy {
		expected, _ := json.Marshal(map[string]any{
			"operation_type": op.OperationType,
			"business_key":   op.BusinessKey,
			"state":          string(op.State),
		})
		observed, _ := json.Marshal(map[string]any{"strategy": "none"})
		return s.complete(ctx, started, leaseOwner, domain.ReconciliationUnavailable, expected, observed,
			"no reconciliation strategy registered for operation type "+op.OperationType, actor)
	}

	cps, err := s.store.ListOperationCheckpoints(ctx, operationID)
	if err != nil {
		failed, fErr := s.store.FailReconciliationAttempt(ctx, started.ID, leaseOwner, "checkpoint load failed",
			auditEvent(actor, "reconciliation.attempt.failed", map[string]any{"operation_id": operationID.String(), "strategy": strategyName, "error_class": "internal_error"}))
		if fErr != nil {
			return started, errors.Join(err, fErr)
		}
		return failed, err
	}

	result, inspectErr := strategy.Inspect(ctx, InspectRequest{Operation: op, Checkpoints: cps})
	if inspectErr != nil {
		s.log.WarnContext(ctx, "reconciliation inspection failed", "operation_id", operationID, "strategy", strategyName, "error", inspectErr)
		observed, _ := json.Marshal(map[string]any{"error": truncate(inspectErr.Error(), 200)})
		return s.complete(ctx, started, leaseOwner, domain.ReconciliationUnavailable, json.RawMessage("{}"), observed,
			"inspection error: "+truncate(inspectErr.Error(), 300), actor)
	}

	outcome := normalizeOutcome(result.Outcome)
	completed, cErr := s.complete(ctx, started, leaseOwner, outcome, clampEvidence(result.Expected), clampEvidence(result.Observed), truncate(result.Detail, 500), actor)
	if cErr != nil {
		return started, cErr
	}
	if outcome == domain.ReconciliationVerified {
		s.applyVerified(ctx, op, actor)
	}
	return completed, nil
}

func (s *Service) complete(ctx context.Context, started domain.ReconciliationAttempt, leaseOwner string, outcome domain.ReconciliationOutcome, expected, observed json.RawMessage, detail string, actor recovery.Actor) (domain.ReconciliationAttempt, error) {
	return s.store.CompleteReconciliationAttempt(ctx, started.ID, leaseOwner, outcome, expected, observed, detail,
		auditEvent(actor, "reconciliation.attempt.completed", map[string]any{
			"operation_id": started.OperationID.String(),
			"strategy":     started.Strategy,
			"outcome":      string(outcome),
			"attempt":      started.Attempt,
		}))
}

// applyVerified transitions the operation to Verified only when the lifecycle
// permits it. It never coerces an incompatible state.
func (s *Service) applyVerified(ctx context.Context, op domain.BusinessOperation, actor recovery.Actor) {
	if s.transitioner == nil {
		return
	}
	actorName := actor.Name
	if actorName == "" {
		actorName = "reconciliation"
	}
	current := op
	if current.State == domain.OperationStateProcessing {
		if !domain.CanTransition(current.State, domain.OperationStateVerifying) {
			return
		}
		next, err := s.transitioner.Transition(ctx, operation.TransitionInput{
			ID:              current.ID,
			ExpectedState:   current.State,
			ExpectedVersion: current.Version,
			ToState:         domain.OperationStateVerifying,
			OutcomeSummary:  "reconciliation verified external state",
			Reason:          "reconciliation inspection",
			Actor:           actorName,
		})
		if err != nil {
			s.log.WarnContext(ctx, "reconciliation transition to verifying failed", "operation_id", op.ID, "error", err)
			return
		}
		current = next
	}
	if !domain.CanTransition(current.State, domain.OperationStateVerified) {
		return
	}
	if _, err := s.transitioner.Transition(ctx, operation.TransitionInput{
		ID:              current.ID,
		ExpectedState:   current.State,
		ExpectedVersion: current.Version,
		ToState:         domain.OperationStateVerified,
		OutcomeSummary:  "reconciliation verified external business state",
		Reason:          "reconciliation inspection",
		Actor:           actorName,
	}); err != nil {
		s.log.WarnContext(ctx, "reconciliation transition to verified failed", "operation_id", op.ID, "error", err)
	}
}

func (s *Service) leaseOwner() string {
	if s.cfg.LeaseOwner != "" {
		return s.cfg.LeaseOwner
	}
	return "reconcile:" + uuid.NewString()
}

func reconcilable(state domain.OperationState) bool {
	switch state {
	case domain.OperationStateUnknown, domain.OperationStatePartiallyCompleted,
		domain.OperationStateProcessing, domain.OperationStateVerifying:
		return true
	}
	return false
}

func auditEvent(actor recovery.Actor, action string, metadata map[string]any) domain.AuditEvent {
	return domain.AuditEvent{
		ActorUserID: actor.UserID,
		Action:      action,
		Metadata:    storage.MarshalMetadata(metadata),
		IP:          actor.IP,
		RequestID:   actor.RequestID,
	}
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}
