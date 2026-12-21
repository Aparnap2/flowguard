package recovery

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage"
)

// Recovery service errors.
var (
	ErrInvalidPlanState       = errors.New("recovery plan is not in a valid state for this action")
	ErrPlanNotApproved        = errors.New("recovery plan is not approved")
	ErrPlanExpired            = errors.New("recovery plan has expired")
	ErrPlanStale              = errors.New("recovery plan is stale for the current operation state")
	ErrPlanPolicyMismatch     = errors.New("recovery plan policy version no longer active")
	ErrRetryBudgetExhausted   = errors.New("recovery attempt budget exhausted")
	ErrActionNotExecutable    = errors.New("recovery action cannot be executed")
	ErrIdempotencyKeyRequired = errors.New("idempotency key required for conditional recovery")
	ErrPostconditionFailed    = errors.New("recovery postcondition verification failed")
	ErrReconcilerUnavailable  = errors.New("reconciliation service unavailable")
)

// Store is the persistence surface required by Service.
type Store interface {
	GetOperation(ctx context.Context, id uuid.UUID) (domain.BusinessOperation, error)
	ListOperationCheckpoints(ctx context.Context, operationID uuid.UUID) ([]domain.OperationCheckpoint, error)
	CreateRecoveryPlan(ctx context.Context, p storage.CreateRecoveryPlanParams) (domain.RecoveryPlan, error)
	GetRecoveryPlan(ctx context.Context, id uuid.UUID) (domain.RecoveryPlan, error)
	GetRecoveryAttemptByRequestKey(ctx context.Context, requestKey string) (domain.RecoveryAttempt, error)
	GetActiveRecoveryPlan(ctx context.Context, operationID uuid.UUID) (domain.RecoveryPlan, error)
	ListRecoveryPlans(ctx context.Context, operationID uuid.UUID) ([]domain.RecoveryPlan, error)
	ApproveRecoveryPlan(ctx context.Context, planID uuid.UUID, expectedVersion int, approver string, audit domain.AuditEvent) (domain.RecoveryPlan, error)
	SetRecoveryPlanStatus(ctx context.Context, planID uuid.UUID, expectedVersion int, from, to domain.RecoveryPlanStatus, audit domain.AuditEvent) (domain.RecoveryPlan, error)
	ExpireOperationRecoveryPlans(ctx context.Context, operationID uuid.UUID) (int64, error)
	StartRecoveryAttempt(ctx context.Context, p storage.StartRecoveryAttemptParams) (domain.RecoveryAttempt, bool, error)
	CompleteRecoveryAttempt(ctx context.Context, attemptID uuid.UUID, leaseOwner string, status domain.RecoveryAttemptStatus, errorClass string, audit domain.AuditEvent) (domain.RecoveryAttempt, error)
	AbandonExpiredRecoveryAttempts(ctx context.Context) (int64, error)
	ListRecoveryAttempts(ctx context.Context, operationID uuid.UUID) ([]domain.RecoveryAttempt, error)
	CountRecoveryAttempts(ctx context.Context, operationID uuid.UUID) (int64, error)
	CountRecoveryAttemptsByAction(ctx context.Context, operationID uuid.UUID, action domain.RecoveryAction) (int64, error)
	ListReconciliationAttempts(ctx context.Context, operationID uuid.UUID) ([]domain.ReconciliationAttempt, error)
}

// ContractResolver validates whether an operation's contract version is valid.
type ContractResolver interface {
	ContractVersionForOperation(ctx context.Context, op domain.BusinessOperation) (valid bool, versionID *uuid.UUID, err error)
}

// PostconditionVerifier independently checks that an executed recovery action
// restored the expected business outcome.
type PostconditionVerifier interface {
	Verify(ctx context.Context, op domain.BusinessOperation, plan domain.RecoveryPlan) (verified bool, detail string, err error)
}

// Reconciler performs read-only external state inspection for an operation.
type Reconciler interface {
	Reconcile(ctx context.Context, operationID uuid.UUID, actor Actor) (domain.ReconciliationAttempt, error)
}

// Actor identifies who initiated a recovery action for audit records.
type Actor struct {
	UserID    *uuid.UUID
	IP        string
	RequestID string
	Name      string
}

func (a Actor) displayName() string {
	if name := strings.TrimSpace(a.Name); name != "" {
		return name
	}
	return "system"
}

func (a Actor) auditEvent(action string, metadata map[string]any) domain.AuditEvent {
	return domain.AuditEvent{
		ActorUserID: a.UserID,
		Action:      action,
		Metadata:    storage.MarshalMetadata(metadata),
		IP:          a.IP,
		RequestID:   a.RequestID,
	}
}

// ExecuteInput describes one approved recovery execution request. RequestKey is
// the caller's idempotency key and is mandatory when plan safety is conditional.
type ExecuteInput struct {
	RequestKey string
	Actor      Actor
}

// Service owns recovery planning, approval, and guarded execution.
type Service struct {
	store      Store
	planner    *Planner
	registry   *Registry
	contract   ContractResolver
	verifier   PostconditionVerifier
	reconciler Reconciler
	log        *slog.Logger
	now        func() time.Time
	leaseOwner func() string
}

// Option customises a recovery Service.
type Option func(*Service)

// WithContractResolver injects contract-validity resolution.
func WithContractResolver(c ContractResolver) Option {
	return func(s *Service) { s.contract = c }
}

// WithRegistry injects the action registry. Replay actions fail closed when no
// executor is registered.
func WithRegistry(r *Registry) Option {
	return func(s *Service) {
		if r != nil {
			s.registry = r
		}
	}
}

// WithPostconditionVerifier injects postcondition verification.
func WithPostconditionVerifier(v PostconditionVerifier) Option {
	return func(s *Service) { s.verifier = v }
}

// WithReconciler injects the read-only reconciliation service.
func WithReconciler(r Reconciler) Option {
	return func(s *Service) { s.reconciler = r }
}

// WithClock overrides the time source (tests only).
func WithClock(now func() time.Time) Option {
	return func(s *Service) {
		if now != nil {
			s.now = now
		}
	}
}

// WithLeaseOwner overrides the lease owner generator (tests only).
func WithLeaseOwner(fn func() string) Option {
	return func(s *Service) {
		if fn != nil {
			s.leaseOwner = fn
		}
	}
}

// NewService constructs a recovery Service with bounded defaults.
func NewService(store Store, policy Policy, logger *slog.Logger, opts ...Option) (*Service, error) {
	if store == nil {
		return nil, errors.New("recovery: store is required")
	}
	planner, err := NewPlanner(policy)
	if err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	s := &Service{
		store:      store,
		planner:    planner,
		registry:   NewRegistry(),
		verifier:   StatePostconditionVerifier{store: store},
		log:        logger,
		now:        time.Now,
		leaseOwner: func() string { return "recovery:" + uuid.NewString() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s, nil
}

// StatePostconditionVerifier treats an operation as recovered only when its
// durable state is Verified. Returning to processing/verifying is not success.
type StatePostconditionVerifier struct {
	store interface {
		GetOperation(ctx context.Context, id uuid.UUID) (domain.BusinessOperation, error)
	}
}

// Verify reloads the operation and checks its business state.
func (v StatePostconditionVerifier) Verify(ctx context.Context, op domain.BusinessOperation, _ domain.RecoveryPlan) (bool, string, error) {
	current, err := v.store.GetOperation(ctx, op.ID)
	if err != nil {
		return false, "", err
	}
	if current.State == domain.OperationStateVerified {
		return true, "operation verified", nil
	}
	return false, fmt.Sprintf("operation state is %s, not verified", current.State), nil
}

type snapshot struct {
	op                domain.BusinessOperation
	checkpoints       []domain.OperationCheckpoint
	contractValid     bool
	contractVersionID *uuid.UUID
}

func (s *Service) loadSnapshot(ctx context.Context, operationID uuid.UUID) (snapshot, error) {
	op, err := s.store.GetOperation(ctx, operationID)
	if err != nil {
		return snapshot{}, err
	}
	cps, err := s.store.ListOperationCheckpoints(ctx, operationID)
	if err != nil {
		return snapshot{}, err
	}
	snap := snapshot{op: op, checkpoints: cps, contractValid: true}
	if s.contract != nil {
		valid, versionID, cErr := s.contract.ContractVersionForOperation(ctx, op)
		if cErr != nil {
			// Fail closed: inability to validate the contract makes the safety
			// classification unknown rather than assuming it is valid.
			s.log.WarnContext(ctx, "resolve operation contract failed; failing closed", "operation_id", operationID, "error", cErr)
			snap.contractValid = false
		} else {
			snap.contractValid = valid
			snap.contractVersionID = versionID
		}
	}
	return snap, nil
}

func (s *Service) decide(snap snapshot) PlanDecision {
	return s.planner.Decide(PlanInput{
		Operation:     snap.op,
		Checkpoints:   snap.checkpoints,
		ContractValid: snap.contractValid,
		Policy:        s.planner.Policy(),
	})
}

func contractVersionString(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

// DryRun computes a recovery decision without persisting anything.
func (s *Service) DryRun(ctx context.Context, operationID uuid.UUID) (PlanDecision, error) {
	snap, err := s.loadSnapshot(ctx, operationID)
	if err != nil {
		return PlanDecision{}, err
	}
	return s.decide(snap), nil
}

// Plan creates and persists an immutable, expiring recovery plan. Only one
// active plan may exist per operation.
func (s *Service) Plan(ctx context.Context, operationID uuid.UUID, actor Actor) (domain.RecoveryPlan, error) {
	snap, err := s.loadSnapshot(ctx, operationID)
	if err != nil {
		return domain.RecoveryPlan{}, err
	}
	if _, err := s.store.ExpireOperationRecoveryPlans(ctx, operationID); err != nil {
		s.log.WarnContext(ctx, "expire stale recovery plans", "operation_id", operationID, "error", err)
	}
	decision := s.decide(snap)
	policy := s.planner.Policy()
	now := s.now().UTC()
	hash := PlanContentHash(snap.op, contractVersionString(snap.contractVersionID), policy.Version, decision)
	plan, err := s.store.CreateRecoveryPlan(ctx, storage.CreateRecoveryPlanParams{
		ID:                     uuid.New(),
		OperationID:            snap.op.ID,
		OperationVersion:       snap.op.Version,
		ContractVersionID:      snap.contractVersionID,
		Safety:                 decision.Safety,
		Action:                 decision.Action,
		DecisionReason:         decision.Reason,
		EvidenceRefs:           decision.EvidenceRefs,
		PolicyVersion:          policy.Version,
		LastVerifiedCheckpoint: decision.LastVerifiedCheckpoint,
		PendingCheckpoints:     decision.PendingCheckpoints,
		ContentHash:            hash,
		CreatedAt:              now,
		ExpiresAt:              now.Add(policy.PlanTTL),
		Audit: actor.auditEvent("recovery.plan.created", map[string]any{
			"operation_id":   snap.op.ID.String(),
			"action":         string(decision.Action),
			"safety":         string(decision.Safety),
			"policy_version": policy.Version,
		}),
	})
	if err != nil {
		return domain.RecoveryPlan{}, err
	}
	return plan, nil
}

// Approve transitions a proposed plan to approved after revalidating that the
// operation and its evidence still match the plan content hash.
func (s *Service) Approve(ctx context.Context, planID uuid.UUID, expectedVersion int, actor Actor) (domain.RecoveryPlan, error) {
	plan, err := s.store.GetRecoveryPlan(ctx, planID)
	if err != nil {
		return domain.RecoveryPlan{}, err
	}
	now := s.now().UTC()
	if plan.Status.IsActive() && !now.Before(plan.ExpiresAt) {
		_, _ = s.store.SetRecoveryPlanStatus(ctx, plan.ID, plan.Version, plan.Status, domain.RecoveryPlanExpired,
			actor.auditEvent("recovery.plan.expired", map[string]any{"operation_id": plan.OperationID.String()}))
		return domain.RecoveryPlan{}, ErrPlanExpired
	}
	if plan.Status != domain.RecoveryPlanProposed {
		return domain.RecoveryPlan{}, fmt.Errorf("%w: plan is %s", ErrInvalidPlanState, plan.Status)
	}
	if plan.PolicyVersion != s.planner.Policy().Version {
		return domain.RecoveryPlan{}, ErrPlanPolicyMismatch
	}
	snap, err := s.loadSnapshot(ctx, plan.OperationID)
	if err != nil {
		return domain.RecoveryPlan{}, err
	}
	if snap.op.Version != plan.OperationVersion {
		return domain.RecoveryPlan{}, ErrPlanStale
	}
	decision := s.decide(snap)
	hash := PlanContentHash(snap.op, contractVersionString(snap.contractVersionID), plan.PolicyVersion, decision)
	if hash != plan.ContentHash {
		return domain.RecoveryPlan{}, ErrPlanStale
	}
	approved, err := s.store.ApproveRecoveryPlan(ctx, plan.ID, expectedVersion, actor.displayName(), actor.auditEvent("recovery.plan.approved", map[string]any{
		"operation_id": plan.OperationID.String(),
		"action":       string(plan.Action),
		"safety":       string(plan.Safety),
	}))
	if err != nil {
		if errors.Is(err, storage.ErrRecoveryPlanConflict) {
			return domain.RecoveryPlan{}, ErrPlanStale
		}
		return domain.RecoveryPlan{}, err
	}
	return approved, nil
}

// Execute runs one approved, unexpired, revalidated recovery plan. It never
// executes replay work without a registered executor, an idempotency key for
// conditional safety, and a satisfied postcondition.
func (s *Service) Execute(ctx context.Context, planID uuid.UUID, in ExecuteInput) (domain.RecoveryAttempt, error) {
	plan, err := s.store.GetRecoveryPlan(ctx, planID)
	if err != nil {
		return domain.RecoveryAttempt{}, err
	}
	// Explicit idempotency replay: a request key that already produced a durable
	// attempt returns that attempt unchanged, even if the plan has since
	// completed, failed, or expired. It never re-executes side effects.
	if key := strings.TrimSpace(in.RequestKey); key != "" {
		existing, lErr := s.store.GetRecoveryAttemptByRequestKey(ctx, key)
		if lErr == nil {
			if existing.OperationID != plan.OperationID {
				return domain.RecoveryAttempt{}, storage.ErrRecoveryRequestConflict
			}
			return existing, nil
		}
		if !errors.Is(lErr, storage.ErrNotFound) {
			return domain.RecoveryAttempt{}, lErr
		}
	}

	actor := in.Actor
	now := s.now().UTC()
	if !now.Before(plan.ExpiresAt) {
		if plan.Status.IsActive() {
			_, _ = s.store.SetRecoveryPlanStatus(ctx, plan.ID, plan.Version, plan.Status, domain.RecoveryPlanExpired,
				actor.auditEvent("recovery.plan.expired", map[string]any{"operation_id": plan.OperationID.String()}))
		}
		return domain.RecoveryAttempt{}, ErrPlanExpired
	}
	switch plan.Status {
	case domain.RecoveryPlanApproved:
		// Ready to execute.
	case domain.RecoveryPlanExecuting:
		return domain.RecoveryAttempt{}, storage.ErrRecoveryInProgress
	case domain.RecoveryPlanProposed:
		return domain.RecoveryAttempt{}, fmt.Errorf("%w: plan is %s", ErrPlanNotApproved, plan.Status)
	default:
		return domain.RecoveryAttempt{}, fmt.Errorf("%w: plan is %s", ErrInvalidPlanState, plan.Status)
	}
	if plan.PolicyVersion != s.planner.Policy().Version {
		return domain.RecoveryAttempt{}, ErrPlanPolicyMismatch
	}
	snap, err := s.loadSnapshot(ctx, plan.OperationID)
	if err != nil {
		return domain.RecoveryAttempt{}, err
	}
	if snap.op.Version != plan.OperationVersion {
		return domain.RecoveryAttempt{}, ErrPlanStale
	}
	decision := s.decide(snap)
	hash := PlanContentHash(snap.op, contractVersionString(snap.contractVersionID), plan.PolicyVersion, decision)
	if hash != plan.ContentHash {
		return domain.RecoveryAttempt{}, ErrPlanStale
	}

	action := plan.Action
	if action == domain.RecoveryActionRequireHumanApproval {
		action = replayActionFor(snap.checkpoints)
	}
	if !action.Valid() {
		return domain.RecoveryAttempt{}, fmt.Errorf("%w: unknown action", ErrActionNotExecutable)
	}

	policy := s.planner.Policy()
	switch {
	case action == domain.RecoveryActionReconcileExternalState:
		if s.reconciler == nil {
			return domain.RecoveryAttempt{}, ErrReconcilerUnavailable
		}
	case action.RequiresReplay():
		if plan.Safety != domain.RecoverySafetySafe && plan.Safety != domain.RecoverySafetyConditional {
			return domain.RecoveryAttempt{}, fmt.Errorf("%w: safety %s forbids replay", ErrActionNotExecutable, plan.Safety)
		}
		if plan.Safety == domain.RecoverySafetyConditional && strings.TrimSpace(in.RequestKey) == "" {
			return domain.RecoveryAttempt{}, ErrIdempotencyKeyRequired
		}
		if _, ok := s.registry.Lookup(action); !ok {
			return domain.RecoveryAttempt{}, fmt.Errorf("%w: %s", ErrActionNotRegistered, action)
		}
	default:
		return domain.RecoveryAttempt{}, fmt.Errorf("%w: %s", ErrActionNotExecutable, plan.Action)
	}

	// Stale leases from crashed workers must be abandoned before ownership can
	// be acquired again; they still count toward the bounded attempt budget.
	if _, err := s.store.AbandonExpiredRecoveryAttempts(ctx); err != nil {
		s.log.WarnContext(ctx, "abandon expired recovery attempts", "operation_id", snap.op.ID, "error", err)
	}
	// Per-action budget is checked before acquiring ownership; the store also
	// enforces the total budget transactionally.
	perAction, err := s.store.CountRecoveryAttemptsByAction(ctx, snap.op.ID, action)
	if err != nil {
		return domain.RecoveryAttempt{}, err
	}
	if perAction >= int64(policy.MaxAttemptsPerAction) {
		return domain.RecoveryAttempt{}, ErrRetryBudgetExhausted
	}

	leaseOwner := s.leaseOwner()
	attempt, created, err := s.store.StartRecoveryAttempt(ctx, storage.StartRecoveryAttemptParams{
		ID:                     uuid.New(),
		OperationID:            snap.op.ID,
		PlanID:                 &plan.ID,
		RequestKey:             strings.TrimSpace(in.RequestKey),
		SourceOperationVersion: snap.op.Version,
		PolicyVersion:          policy.Version,
		Safety:                 plan.Safety,
		Action:                 action,
		DecisionReason:         plan.DecisionReason,
		EvidenceRefs:           plan.EvidenceRefs,
		Initiator:              actor.displayName(),
		CorrelationID:          actor.RequestID,
		LeaseOwner:             leaseOwner,
		LeaseExpiresAt:         now.Add(policy.AttemptLease),
		StartedAt:              now,
		MaxAttempts:            policy.MaxAttempts,
		Audit: actor.auditEvent("recovery.attempt.started", map[string]any{
			"operation_id": snap.op.ID.String(),
			"plan_id":      plan.ID.String(),
			"action":       string(action),
			"safety":       string(plan.Safety),
		}),
	})
	if err != nil {
		if errors.Is(err, storage.ErrRecoveryBudgetExhausted) {
			return domain.RecoveryAttempt{}, ErrRetryBudgetExhausted
		}
		return domain.RecoveryAttempt{}, err
	}
	if !created {
		// Idempotent duplicate request: return the durable attempt unchanged.
		return attempt, nil
	}

	executingPlan, ok := s.setPlanStatus(ctx, plan, domain.RecoveryPlanExecuting, actor)
	if !ok {
		completed, cErr := s.store.CompleteRecoveryAttempt(ctx, attempt.ID, leaseOwner, domain.RecoveryAttemptFailed, "plan_state_conflict",
			actor.auditEvent("recovery.attempt.failed", map[string]any{
				"operation_id": snap.op.ID.String(),
				"action":       string(action),
				"error_class":  "plan_state_conflict",
			}))
		if cErr != nil {
			return attempt, errors.Join(ErrInvalidPlanState, cErr)
		}
		return completed, ErrInvalidPlanState
	}
	plan = executingPlan

	var completed domain.RecoveryAttempt
	if action == domain.RecoveryActionReconcileExternalState {
		completed, err = s.executeReconcile(ctx, snap, plan, attempt, leaseOwner, actor)
	} else {
		completed, err = s.executeReplay(ctx, snap, plan, attempt, leaseOwner, action, strings.TrimSpace(in.RequestKey), actor)
	}
	switch completed.Status {
	case domain.RecoveryAttemptSucceeded:
		s.setPlanStatus(ctx, plan, domain.RecoveryPlanCompleted, actor)
	case domain.RecoveryAttemptFailed:
		s.setPlanStatus(ctx, plan, domain.RecoveryPlanFailed, actor)
	}
	return completed, err
}

// setPlanStatus applies an optimistic-locked plan status transition. It returns
// false when the plan has moved on (conflict or expired) and logs the reason.
func (s *Service) setPlanStatus(ctx context.Context, plan domain.RecoveryPlan, to domain.RecoveryPlanStatus, actor Actor) (domain.RecoveryPlan, bool) {
	updated, err := s.store.SetRecoveryPlanStatus(ctx, plan.ID, plan.Version, plan.Status, to,
		actor.auditEvent("recovery.plan."+string(to), map[string]any{
			"operation_id": plan.OperationID.String(),
			"plan_id":      plan.ID.String(),
			"status":       string(to),
		}))
	if err != nil {
		s.log.WarnContext(ctx, "recovery plan status transition failed",
			"plan_id", plan.ID, "operation_id", plan.OperationID,
			"from", string(plan.Status), "to", string(to), "error", err)
		return plan, false
	}
	return updated, true
}

func (s *Service) executeReplay(ctx context.Context, snap snapshot, plan domain.RecoveryPlan, attempt domain.RecoveryAttempt, leaseOwner string, action domain.RecoveryAction, idempotencyKey string, actor Actor) (domain.RecoveryAttempt, error) {
	exec, ok := s.registry.Lookup(action)
	if !ok {
		completed, cErr := s.store.CompleteRecoveryAttempt(ctx, attempt.ID, leaseOwner, domain.RecoveryAttemptFailed, "action_not_registered",
			actor.auditEvent("recovery.attempt.failed", map[string]any{"operation_id": snap.op.ID.String(), "action": string(action)}))
		if cErr != nil {
			return attempt, errors.Join(fmt.Errorf("%w: %s", ErrActionNotRegistered, action), cErr)
		}
		return completed, fmt.Errorf("%w: %s", ErrActionNotRegistered, action)
	}
	res, execErr := exec.Execute(ctx, ExecuteRequest{
		Operation:      snap.op,
		Plan:           plan,
		Attempt:        attempt,
		IdempotencyKey: idempotencyKey,
	})
	if execErr != nil {
		completed, cErr := s.store.CompleteRecoveryAttempt(ctx, attempt.ID, leaseOwner, domain.RecoveryAttemptFailed, errorClass(execErr),
			actor.auditEvent("recovery.attempt.failed", map[string]any{
				"operation_id": snap.op.ID.String(),
				"action":       string(action),
				"error_class":  errorClass(execErr),
			}))
		if cErr != nil {
			return attempt, errors.Join(execErr, cErr)
		}
		return completed, execErr
	}
	if s.verifier == nil {
		completed, cErr := s.store.CompleteRecoveryAttempt(ctx, attempt.ID, leaseOwner, domain.RecoveryAttemptFailed, "no_postcondition_verifier",
			actor.auditEvent("recovery.attempt.failed", map[string]any{"operation_id": snap.op.ID.String(), "action": string(action), "error_class": "no_postcondition_verifier"}))
		if cErr != nil {
			return attempt, errors.Join(ErrPostconditionFailed, cErr)
		}
		return completed, ErrPostconditionFailed
	}
	verified, detail, vErr := s.verifier.Verify(ctx, snap.op, plan)
	if vErr != nil {
		completed, cErr := s.store.CompleteRecoveryAttempt(ctx, attempt.ID, leaseOwner, domain.RecoveryAttemptFailed, "postcondition_error",
			actor.auditEvent("recovery.attempt.failed", map[string]any{"operation_id": snap.op.ID.String(), "action": string(action), "error_class": "postcondition_error"}))
		if cErr != nil {
			return attempt, errors.Join(vErr, cErr)
		}
		return completed, vErr
	}
	if !verified {
		completed, cErr := s.store.CompleteRecoveryAttempt(ctx, attempt.ID, leaseOwner, domain.RecoveryAttemptFailed, "postcondition_failed",
			actor.auditEvent("recovery.attempt.failed", map[string]any{
				"operation_id": snap.op.ID.String(),
				"action":       string(action),
				"error_class":  "postcondition_failed",
				"detail":       truncate(detail, 200),
			}))
		if cErr != nil {
			return attempt, errors.Join(fmt.Errorf("%w: %s", ErrPostconditionFailed, detail), cErr)
		}
		return completed, fmt.Errorf("%w: %s", ErrPostconditionFailed, detail)
	}
	completed, err := s.store.CompleteRecoveryAttempt(ctx, attempt.ID, leaseOwner, domain.RecoveryAttemptSucceeded, "",
		actor.auditEvent("recovery.attempt.succeeded", map[string]any{
			"operation_id": snap.op.ID.String(),
			"action":       string(action),
			"detail":       truncate(res.Detail, 200),
			"evidence":     res.EvidenceRefs,
		}))
	if err != nil {
		return attempt, err
	}
	return completed, nil
}

func (s *Service) executeReconcile(ctx context.Context, snap snapshot, plan domain.RecoveryPlan, attempt domain.RecoveryAttempt, leaseOwner string, actor Actor) (domain.RecoveryAttempt, error) {
	if s.reconciler == nil {
		completed, cErr := s.store.CompleteRecoveryAttempt(ctx, attempt.ID, leaseOwner, domain.RecoveryAttemptFailed, "reconciler_unavailable",
			actor.auditEvent("recovery.attempt.failed", map[string]any{"operation_id": snap.op.ID.String(), "action": string(plan.Action)}))
		if cErr != nil {
			return attempt, errors.Join(ErrReconcilerUnavailable, cErr)
		}
		return completed, ErrReconcilerUnavailable
	}
	rec, recErr := s.reconciler.Reconcile(ctx, snap.op.ID, actor)
	if recErr != nil {
		completed, cErr := s.store.CompleteRecoveryAttempt(ctx, attempt.ID, leaseOwner, domain.RecoveryAttemptFailed, "reconciliation_error",
			actor.auditEvent("recovery.attempt.failed", map[string]any{
				"operation_id": snap.op.ID.String(),
				"error_class":  "reconciliation_error",
			}))
		if cErr != nil {
			return attempt, errors.Join(recErr, cErr)
		}
		return completed, recErr
	}
	if rec.Outcome == domain.ReconciliationVerified {
		completed, err := s.store.CompleteRecoveryAttempt(ctx, attempt.ID, leaseOwner, domain.RecoveryAttemptSucceeded, "",
			actor.auditEvent("recovery.attempt.succeeded", map[string]any{
				"operation_id":              snap.op.ID.String(),
				"reconciliation_attempt_id": rec.ID.String(),
				"reconciliation_outcome":    string(rec.Outcome),
			}))
		if err != nil {
			return attempt, err
		}
		return completed, nil
	}
	class := "reconciliation_" + string(rec.Outcome)
	completed, cErr := s.store.CompleteRecoveryAttempt(ctx, attempt.ID, leaseOwner, domain.RecoveryAttemptFailed, class,
		actor.auditEvent("recovery.attempt.failed", map[string]any{
			"operation_id":              snap.op.ID.String(),
			"reconciliation_attempt_id": rec.ID.String(),
			"reconciliation_outcome":    string(rec.Outcome),
			"error_class":               class,
		}))
	if cErr != nil {
		return attempt, errors.Join(fmt.Errorf("%w: reconciliation outcome %s", ErrPostconditionFailed, rec.Outcome), cErr)
	}
	return completed, fmt.Errorf("%w: reconciliation outcome %s", ErrPostconditionFailed, rec.Outcome)
}

// GetPlan loads a plan by ID.
func (s *Service) GetPlan(ctx context.Context, planID uuid.UUID) (domain.RecoveryPlan, error) {
	return s.store.GetRecoveryPlan(ctx, planID)
}

// ListPlans lists every plan for an operation.
func (s *Service) ListPlans(ctx context.Context, operationID uuid.UUID) ([]domain.RecoveryPlan, error) {
	return s.store.ListRecoveryPlans(ctx, operationID)
}

// ListAttempts lists every recovery attempt for an operation.
func (s *Service) ListAttempts(ctx context.Context, operationID uuid.UUID) ([]domain.RecoveryAttempt, error) {
	return s.store.ListRecoveryAttempts(ctx, operationID)
}

// GetDetail loads the operation with its plans, attempts, and reconciliation
// history for diagnosis.
func (s *Service) GetDetail(ctx context.Context, operationID uuid.UUID) (domain.RecoveryDetail, error) {
	op, err := s.store.GetOperation(ctx, operationID)
	if err != nil {
		return domain.RecoveryDetail{}, err
	}
	plans, err := s.store.ListRecoveryPlans(ctx, operationID)
	if err != nil {
		return domain.RecoveryDetail{}, err
	}
	attempts, err := s.store.ListRecoveryAttempts(ctx, operationID)
	if err != nil {
		return domain.RecoveryDetail{}, err
	}
	recs, err := s.store.ListReconciliationAttempts(ctx, operationID)
	if err != nil {
		return domain.RecoveryDetail{}, err
	}
	return domain.RecoveryDetail{
		Operation:       op,
		Plans:           plans,
		Attempts:        attempts,
		Reconciliations: recs,
	}, nil
}

func replayActionFor(checkpoints []domain.OperationCheckpoint) domain.RecoveryAction {
	lastVerified, _, failed := checkpointSummary(checkpoints)
	switch {
	case failed > 0:
		return domain.RecoveryActionRetryIdempotentStep
	case lastVerified != "":
		return domain.RecoveryActionResumeFromCheckpoint
	default:
		return domain.RecoveryActionWaitForDependency
	}
}

func errorClass(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "timeout"
	case errors.Is(err, ErrActionNotRegistered):
		return "action_not_registered"
	case errors.Is(err, ErrPostconditionFailed):
		return "postcondition_failed"
	case errors.Is(err, storage.ErrRecoveryLeaseLost):
		return "lease_lost"
	default:
		return "execution_error"
	}
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}
