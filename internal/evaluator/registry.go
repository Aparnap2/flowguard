package evaluator

import (
	"context"
	"fmt"
)

// Registry dispatches rules to the evaluator registered for their kind.
// Deterministic evaluators are always available; an LLM judge is opt-in.
type Registry struct {
	evaluators map[Kind]Evaluator
}

// Option configures a Registry.
type Option func(*Registry)

// WithJudge registers an optional LLM-as-judge provider for KindLLMJudge.
func WithJudge(judge Judge) Option {
	return func(r *Registry) {
		if judge != nil {
			r.evaluators[KindLLMJudge] = newLLMJudgeEvaluator(judge)
		}
	}
}

// NewRegistry builds a registry with the deterministic Go evaluators
// (schema, exact, regex, business_rule) and any supplied options.
func NewRegistry(opts ...Option) *Registry {
	r := &Registry{evaluators: make(map[Kind]Evaluator, 5)}
	r.evaluators[KindSchema] = schemaEvaluator{}
	r.evaluators[KindExact] = exactEvaluator{}
	r.evaluators[KindRegex] = regexEvaluator{}
	r.evaluators[KindBusinessRule] = businessRuleEvaluator{}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// Register binds an evaluator to one or more rule kinds, replacing any prior
// registration for those kinds.
func (r *Registry) Register(eval Evaluator, kinds ...Kind) error {
	if eval == nil {
		return fmt.Errorf("%w: nil evaluator", ErrInvalidRule)
	}
	for _, kind := range kinds {
		if kind == "" {
			return fmt.Errorf("%w: empty kind", ErrInvalidRule)
		}
		r.evaluators[kind] = eval
	}
	return nil
}

// Evaluate dispatches a request to the evaluator for its rule kind.
func (r *Registry) Evaluate(ctx context.Context, req Request) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, fmt.Errorf("evaluator: context: %w", err)
	}
	eval, ok := r.evaluators[req.Rule.Kind]
	if !ok {
		return Result{}, fmt.Errorf("%w: %q", ErrUnsupportedKind, req.Rule.Kind)
	}
	res, err := eval.Evaluate(ctx, req)
	if err != nil {
		return Result{}, err
	}
	if res.Evaluator == "" {
		res.Evaluator = eval.Name()
	}
	return res, nil
}
