package reconciliation

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"

	"github.com/Aparnap2/flowguard/internal/domain"
)

// Reconciliation service errors.
var (
	ErrInvalidConfig                  = errors.New("invalid reconciliation configuration")
	ErrNotReconcilable                = errors.New("operation state is not eligible for reconciliation")
	ErrMaxAttemptsExceeded            = errors.New("reconciliation attempt limit exceeded")
	ErrReconciliationDeadlineExceeded = errors.New("reconciliation deadline exceeded")
	ErrReconciliationBackoff          = errors.New("reconciliation backoff has not elapsed")
)

// InspectRequest is the read-only input passed to a strategy.
type InspectRequest struct {
	Operation   domain.BusinessOperation
	Checkpoints []domain.OperationCheckpoint
}

// InspectResult is the observed comparison returned by a strategy.
type InspectResult struct {
	Outcome  domain.ReconciliationOutcome
	Expected json.RawMessage
	Observed json.RawMessage
	Detail   string
}

// Strategy performs read-only business-state inspection for one operation type.
// Implementations must never issue external side effects; the recovery engine
// and reconciliation service treat them as observation-only.
type Strategy interface {
	Name() string
	Supports(operationType string) bool
	Inspect(ctx context.Context, req InspectRequest) (InspectResult, error)
}

// Registry resolves a strategy by operation type.
type Registry struct {
	mu         sync.RWMutex
	strategies []Strategy
}

// NewRegistry returns an empty strategy registry.
func NewRegistry() *Registry {
	return &Registry{}
}

// Register adds a strategy. Names must be unique and non-empty.
func (r *Registry) Register(s Strategy) error {
	if s == nil {
		return errors.New("reconciliation: strategy is required")
	}
	name := strings.TrimSpace(s.Name())
	if name == "" || len(name) > 128 {
		return errors.New("reconciliation: strategy name is required (1..128 chars)")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.strategies {
		if existing.Name() == name {
			return errors.New("reconciliation: strategy already registered: " + name)
		}
	}
	r.strategies = append(r.strategies, s)
	return nil
}

// For returns the first registered strategy that supports operationType.
func (r *Registry) For(operationType string) (Strategy, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, s := range r.strategies {
		if s.Supports(operationType) {
			return s, true
		}
	}
	return nil, false
}

// Names lists registered strategy names in deterministic order.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.strategies))
	for _, s := range r.strategies {
		out = append(out, s.Name())
	}
	sort.Strings(out)
	return out
}

// EvidenceStrategy is the built-in read-only strategy for n8n-backed
// operations. It compares the expected completed checkpoint set with the
// durable checkpoint evidence and refuses to verify unless every checkpoint is
// completed and carries evidence.
type EvidenceStrategy struct{}

// NewEvidenceStrategy constructs the built-in strategy.
func NewEvidenceStrategy() EvidenceStrategy { return EvidenceStrategy{} }

// Name implements Strategy.
func (EvidenceStrategy) Name() string { return "checkpoint-evidence/v1" }

// Supports implements Strategy for n8n-derived operation types.
func (EvidenceStrategy) Supports(operationType string) bool {
	return strings.HasPrefix(operationType, "n8n.")
}

// Inspect implements Strategy without performing any external call.
func (EvidenceStrategy) Inspect(_ context.Context, req InspectRequest) (InspectResult, error) {
	expected, _ := json.Marshal(map[string]any{
		"operation_type": req.Operation.OperationType,
		"business_key":   req.Operation.BusinessKey,
		"state":          string(req.Operation.State),
	})
	observed, _ := json.Marshal(map[string]any{
		"checkpoints": checkpointEvidence(req.Checkpoints),
	})
	res := InspectResult{Expected: expected, Observed: observed}
	if len(req.Checkpoints) == 0 {
		res.Outcome = domain.ReconciliationUnavailable
		res.Detail = "no checkpoints recorded"
		return res, nil
	}
	var completed, unknown, failed, pending, missing int
	for _, cp := range req.Checkpoints {
		switch cp.Status {
		case domain.CheckpointCompleted:
			completed++
			if !hasEvidence(cp.Evidence) {
				missing++
			}
		case domain.CheckpointUnknown:
			unknown++
		case domain.CheckpointFailed:
			failed++
		case domain.CheckpointPending:
			pending++
		}
	}
	switch {
	case unknown > 0:
		res.Outcome = domain.ReconciliationInconclusive
		res.Detail = "one or more checkpoints have an unconfirmed external outcome"
	case missing > 0:
		res.Outcome = domain.ReconciliationInconclusive
		res.Detail = "one or more completed checkpoints are missing evidence"
	case failed > 0 || pending > 0:
		res.Outcome = domain.ReconciliationInconclusive
		res.Detail = "checkpoints are not all complete"
	default:
		res.Outcome = domain.ReconciliationVerified
		res.Detail = "all checkpoints completed with evidence"
	}
	_ = completed
	return res, nil
}

func checkpointEvidence(checkpoints []domain.OperationCheckpoint) []map[string]any {
	out := make([]map[string]any, 0, len(checkpoints))
	for _, cp := range checkpoints {
		out = append(out, map[string]any{
			"id":            cp.ID.String(),
			"name":          cp.Name,
			"status":        string(cp.Status),
			"replay_safety": string(cp.ReplaySafety),
			"external_ref":  cp.ExternalRef,
		})
	}
	return out
}
