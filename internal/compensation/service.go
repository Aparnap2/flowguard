// Package compensation implements M10 Explicit Opt-In Compensation:
// compensation is treated as a new, authorized, idempotent, postcondition-verified
// business operation — never a generic rollback or AI-driven action.
package compensation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage"
)

// Default limits for compensation planning and execution.
const (
	DefaultPlanTTL     = 30 * time.Minute
	DefaultExecTimeout = 15 * time.Second
	MaxParamsBytes     = 32 << 10 // 32 KiB
)

// Explicit refusal and validation errors.
var (
	ErrContractMissing    = errors.New("compensation contract not found for effect")
	ErrIrreversibleEffect = errors.New("effect is marked irreversible; compensation refused")
	ErrPreconditionFailed = errors.New("precondition not met: original effect is not independently confirmed")
	ErrInvalidParameters  = errors.New("invalid compensation parameters")
	ErrInvalidExecutor    = errors.New("invalid compensation executor")
)

// Actor identifies the operator authorizing or executing compensation.
type Actor struct {
	UserID    *uuid.UUID
	IP        string
	RequestID string
}

// ExecuteRequest is passed to a registered Compensation Executor.
type ExecuteRequest struct {
	Plan           domain.CompensationPlan
	Effect         domain.ExternalEffect
	Contract       domain.CompensationContract
	IdempotencyKey string
}

// ExecuteResult is returned by a Compensation Executor.
type ExecuteResult struct {
	ExternalRef string
}

// Executor performs a single explicitly registered compensation action.
type Executor interface {
	Provider() string
	Action() string
	Compensate(ctx context.Context, req ExecuteRequest) (ExecuteResult, error)
}

// PostVerifier independently verifies the post-compensation external state.
type PostVerifier interface {
	VerifyPostcondition(ctx context.Context, eff domain.ExternalEffect, expected json.RawMessage) (domain.VerificationStatus, string, error)
}

// Store is the persistence surface required by Service.
type Store interface {
	GetExternalEffect(ctx context.Context, id uuid.UUID) (domain.ExternalEffect, error)
	GetLatestCompensationContract(ctx context.Context, provider, effectType string) (domain.CompensationContract, error)
	GetCompensationContractByID(ctx context.Context, id uuid.UUID) (domain.CompensationContract, error)
	CreateCompensationPlan(ctx context.Context, p storage.CreateCompensationPlanParams) (domain.CompensationPlan, error)
	GetCompensationPlan(ctx context.Context, id uuid.UUID) (domain.CompensationPlan, error)
	ApproveCompensationPlan(ctx context.Context, p storage.ApproveCompensationPlanParams) (domain.CompensationPlan, error)
	ClaimCompensationExecution(ctx context.Context, planID uuid.UUID, expectedVersion int) (domain.CompensationPlan, error)
	FinishCompensationExecution(ctx context.Context, p storage.FinishCompensationParams) (domain.CompensationAttempt, domain.CompensationPlan, error)
	ListCompensationPlansByOperation(ctx context.Context, opID uuid.UUID) ([]domain.CompensationPlan, error)
	ListCompensationAttemptsByPlan(ctx context.Context, planID uuid.UUID) ([]domain.CompensationAttempt, error)
}

// ProposeInput describes a compensation dry-run / proposal request.
type ProposeInput struct {
	EffectID   uuid.UUID
	Parameters json.RawMessage
	Reason     string
	TTL        time.Duration
}

// ApproveInput binds human approval to the exact version and parameters hash.
type ApproveInput struct {
	PlanID                 uuid.UUID
	ExpectedVersion        int
	ExpectedParametersHash string
}

// ExecuteInput runs a previously approved compensation plan.
type ExecuteInput struct {
	PlanID          uuid.UUID
	ExpectedVersion int
}

// Service manages opt-in compensation contracts, approvals, and execution.
type Service struct {
	store        Store
	log          *slog.Logger
	postVerifier PostVerifier
	execTimeout  time.Duration
	now          func() time.Time
	mu           sync.RWMutex
	executors    map[string]Executor
}

// NewService constructs a compensation Service.
func NewService(store Store, logger *slog.Logger, pv PostVerifier) (*Service, error) {
	if store == nil {
		return nil, errors.New("compensation: store is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		store:        store,
		log:          logger,
		postVerifier: pv,
		execTimeout:  DefaultExecTimeout,
		now:          time.Now,
		executors:    map[string]Executor{},
	}, nil
}

// RegisterExecutor registers an explicit handler for (provider, action).
func (s *Service) RegisterExecutor(exec Executor) error {
	if exec == nil {
		return fmt.Errorf("%w: executor is nil", ErrInvalidExecutor)
	}
	key := executorKey(exec.Provider(), exec.Action())
	if strings.TrimSpace(exec.Provider()) == "" || strings.TrimSpace(exec.Action()) == "" {
		return fmt.Errorf("%w: provider and action are required", ErrInvalidExecutor)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.executors[key] = exec
	return nil
}

// Propose prepares an immutable compensation plan after checking contract
// reversibility and verifying the original external effect is confirmed.
func (s *Service) Propose(ctx context.Context, actor Actor, in ProposeInput) (domain.CompensationPlan, error) {
	eff, err := s.store.GetExternalEffect(ctx, in.EffectID)
	if err != nil {
		return domain.CompensationPlan{}, err
	}
	if eff.VerificationStatus != domain.VerificationConfirmed {
		return domain.CompensationPlan{}, fmt.Errorf("%w: status=%s", ErrPreconditionFailed, eff.VerificationStatus)
	}
	contract, err := s.store.GetLatestCompensationContract(ctx, eff.Provider, eff.EffectType)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return domain.CompensationPlan{}, fmt.Errorf("%w: %s/%s", ErrContractMissing, eff.Provider, eff.EffectType)
		}
		return domain.CompensationPlan{}, err
	}
	if !contract.Reversible {
		return domain.CompensationPlan{}, fmt.Errorf("%w: %s/%s v%d", ErrIrreversibleEffect, eff.Provider, eff.EffectType, contract.Version)
	}

	params := in.Parameters
	if len(params) == 0 {
		params = json.RawMessage("{}")
	}
	if len(params) > MaxParamsBytes || !json.Valid(params) {
		return domain.CompensationPlan{}, ErrInvalidParameters
	}
	sum := sha256.Sum256(params)
	paramsHash := hex.EncodeToString(sum[:])
	idemKey := fmt.Sprintf("comp:%s:v%d:%s", eff.ID.String(), contract.Version, paramsHash[:12])

	ttl := in.TTL
	if ttl <= 0 {
		ttl = DefaultPlanTTL
	}
	expiresAt := s.now().UTC().Add(ttl)

	meta, _ := json.Marshal(map[string]any{
		"effect_id":        eff.ID.String(),
		"contract_version": contract.Version,
		"parameters_hash":  paramsHash,
		"expires_at":       expiresAt.Format(time.RFC3339),
	})
	return s.store.CreateCompensationPlan(ctx, storage.CreateCompensationPlanParams{
		Plan: domain.CompensationPlan{
			ID:              uuid.New(),
			OperationID:     eff.OperationID,
			EffectID:        eff.ID,
			ContractID:      contract.ID,
			ContractVersion: contract.Version,
			IdempotencyKey:  idemKey,
			Parameters:      params,
			ParametersHash:  paramsHash,
			ProposedBy:      actor.UserID,
			ExpiresAt:       expiresAt,
			Reason:          strings.TrimSpace(in.Reason),
		},
		Audit: domain.AuditEvent{
			ActorUserID: actor.UserID,
			Action:      "compensation.plan.proposed",
			Metadata:    meta,
			IP:          actor.IP,
			RequestID:   actor.RequestID,
		},
	})
}

// Approve binds explicit approval to planID, expectedVersion, and parametersHash.
func (s *Service) Approve(ctx context.Context, actor Actor, in ApproveInput) (domain.CompensationPlan, error) {
	meta, _ := json.Marshal(map[string]any{
		"expected_version": in.ExpectedVersion,
		"parameters_hash":  in.ExpectedParametersHash,
	})
	return s.store.ApproveCompensationPlan(ctx, storage.ApproveCompensationPlanParams{
		PlanID:                 in.PlanID,
		ExpectedVersion:        in.ExpectedVersion,
		ExpectedParametersHash: in.ExpectedParametersHash,
		ApprovedBy:             actor.UserID,
		Audit: domain.AuditEvent{
			ActorUserID: actor.UserID,
			Action:      "compensation.plan.approved",
			Metadata:    meta,
			IP:          actor.IP,
			RequestID:   actor.RequestID,
		},
	})
}

// Execute claims an approved, unexpired plan atomically, runs the registered
// executor (failing closed if missing), marks timeouts/errors as unknown, and
// requires independent post-compensation verification before marking compensated.
func (s *Service) Execute(ctx context.Context, actor Actor, in ExecuteInput) (domain.CompensationAttempt, domain.CompensationPlan, error) {
	plan, err := s.store.ClaimCompensationExecution(ctx, in.PlanID, in.ExpectedVersion)
	if err != nil {
		return domain.CompensationAttempt{}, domain.CompensationPlan{}, err
	}
	eff, err := s.store.GetExternalEffect(ctx, plan.EffectID)
	if err != nil {
		return s.finish(ctx, actor, plan, "manual_review", domain.CompensationManualReview, "", domain.VerificationUnknown, "load effect: "+err.Error())
	}
	contract, err := s.store.GetCompensationContractByID(ctx, plan.ContractID)
	if err != nil {
		return s.finish(ctx, actor, plan, "manual_review", domain.CompensationManualReview, "", domain.VerificationUnknown, "load contract: "+err.Error())
	}

	s.mu.RLock()
	exec, ok := s.executors[executorKey(contract.Provider, contract.ActionName)]
	s.mu.RUnlock()
	if !ok {
		return s.finish(ctx, actor, plan, "manual_review", domain.CompensationManualReview, "", domain.VerificationUnknown, "no executor registered for "+contract.Provider+"/"+contract.ActionName)
	}

	execCtx, cancel := context.WithTimeout(ctx, s.execTimeout)
	res, eErr := exec.Compensate(execCtx, ExecuteRequest{
		Plan:           plan,
		Effect:         eff,
		Contract:       contract,
		IdempotencyKey: plan.IdempotencyKey,
	})
	cancel()
	if eErr != nil {
		// Critical safety rule: timeout or error after external call may have
		// committed -> mark UNKNOWN, never retry blindly or assume failure.
		return s.finish(ctx, actor, plan, "unknown", domain.CompensationUnknown, "", domain.VerificationUnknown, eErr.Error())
	}

	if s.postVerifier == nil {
		return s.finish(ctx, actor, plan, "manual_review", domain.CompensationManualReview, res.ExternalRef, domain.VerificationUnknown, "no post-compensation verifier configured")
	}

	vCtx, vCancel := context.WithTimeout(ctx, s.execTimeout)
	vStatus, vMsg, vErr := s.postVerifier.VerifyPostcondition(vCtx, eff, contract.PostconditionState)
	vCancel()
	if vErr != nil {
		return s.finish(ctx, actor, plan, "unknown", domain.CompensationUnknown, res.ExternalRef, domain.VerificationUnknown, "post-verification error: "+vErr.Error())
	}
	if vStatus == domain.VerificationConfirmed {
		return s.finish(ctx, actor, plan, "succeeded", domain.CompensationCompensated, res.ExternalRef, domain.VerificationConfirmed, "")
	}
	return s.finish(ctx, actor, plan, "manual_review", domain.CompensationManualReview, res.ExternalRef, vStatus, "postcondition not confirmed: "+vMsg)
}

func (s *Service) finish(ctx context.Context, actor Actor, plan domain.CompensationPlan, attemptStatus string, planStatus domain.CompensationStatus, extRef string, vStatus domain.VerificationStatus, errMsg string) (domain.CompensationAttempt, domain.CompensationPlan, error) {
	meta, _ := json.Marshal(map[string]any{
		"attempt_status":      attemptStatus,
		"plan_status":         string(planStatus),
		"verification_status": string(vStatus),
		"external_ref":        extRef,
	})
	return s.store.FinishCompensationExecution(ctx, storage.FinishCompensationParams{
		PlanID:             plan.ID,
		OperationID:        plan.OperationID,
		EffectID:           plan.EffectID,
		IdempotencyKey:     plan.IdempotencyKey,
		AttemptStatus:      attemptStatus,
		PlanStatus:         planStatus,
		ExternalRef:        extRef,
		VerificationStatus: vStatus,
		ErrorMessage:       errMsg,
		ExecutedBy:         actor.UserID,
		Audit: domain.AuditEvent{
			ActorUserID: actor.UserID,
			Action:      "compensation.execution." + attemptStatus,
			Metadata:    meta,
			IP:          actor.IP,
			RequestID:   actor.RequestID,
		},
	})
}

func executorKey(provider, action string) string {
	return strings.ToLower(strings.TrimSpace(provider)) + ":" + strings.ToLower(strings.TrimSpace(action))
}
