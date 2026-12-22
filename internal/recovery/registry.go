package recovery

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/Aparnap2/flowguard/internal/domain"
)

// ErrActionNotRegistered is returned when no executor is registered for an
// action that requires replay. It always fails closed.
var ErrActionNotRegistered = errors.New("recovery action is not registered")

// ExecuteRequest carries the revalidated context for one recovery execution.
type ExecuteRequest struct {
	Operation      domain.BusinessOperation
	Plan           domain.RecoveryPlan
	Attempt        domain.RecoveryAttempt
	IdempotencyKey string
}

// ExecuteResult reports a successful executor call before postcondition
// verification.
type ExecuteResult struct {
	Detail       string
	EvidenceRefs []string
}

// Executor performs one registered replay action.
type Executor interface {
	Action() domain.RecoveryAction
	Execute(ctx context.Context, req ExecuteRequest) (ExecuteResult, error)
}

// Registry holds the only recovery actions FlowGuard is permitted to execute.
// Read-only and terminal actions are rejected so they cannot be invoked as
// side-effecting executors.
type Registry struct {
	mu        sync.RWMutex
	executors map[domain.RecoveryAction]Executor
}

// NewRegistry returns an empty action registry.
func NewRegistry() *Registry {
	return &Registry{executors: make(map[domain.RecoveryAction]Executor)}
}

// Register adds an executor for a replay action.
func (r *Registry) Register(e Executor) error {
	if e == nil {
		return errors.New("recovery: executor is required")
	}
	action := e.Action()
	if !action.Valid() {
		return fmt.Errorf("recovery: invalid action %q", action)
	}
	if !action.RequiresReplay() {
		return fmt.Errorf("%w: %s is not a replay action", ErrActionNotExecutable, action)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.executors[action]; exists {
		return fmt.Errorf("recovery: executor already registered for %s", action)
	}
	r.executors[action] = e
	return nil
}

// Lookup returns the executor registered for action, if any.
func (r *Registry) Lookup(action domain.RecoveryAction) (Executor, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.executors[action]
	return e, ok
}

// Actions lists the registered actions in deterministic order.
func (r *Registry) Actions() []domain.RecoveryAction {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]domain.RecoveryAction, 0, len(r.executors))
	for a := range r.executors {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
