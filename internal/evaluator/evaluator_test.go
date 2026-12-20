package evaluator

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestSchemaEvaluator(t *testing.T) {
	t.Parallel()
	registry := NewRegistry()
	schema := json.RawMessage(`{
		"type": "object",
		"required": ["invoice_id", "total"],
		"properties": {
			"invoice_id": {"type": "string", "minLength": 1},
			"total": {"type": "number", "minimum": 0}
		}
	}`)

	cases := []struct {
		name   string
		output any
		want   bool
	}{
		{
			name:   "valid output",
			output: map[string]any{"invoice_id": "inv-1", "total": 42.5},
			want:   true,
		},
		{
			name:   "missing required field",
			output: map[string]any{"invoice_id": "inv-1"},
			want:   false,
		},
		{
			name:   "negative total",
			output: map[string]any{"invoice_id": "inv-1", "total": -1},
			want:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res, err := registry.Evaluate(context.Background(), Request{
				Rule:   Rule{ID: "invoice-output", Kind: KindSchema, Schema: schema},
				Output: tc.output,
			})
			if err != nil {
				t.Fatalf("evaluate: %v", err)
			}
			if res.Passed != tc.want {
				t.Fatalf("passed = %v, want %v (message: %s)", res.Passed, tc.want, res.Message)
			}
			if res.Evaluator != string(KindSchema) {
				t.Fatalf("evaluator = %q", res.Evaluator)
			}
		})
	}
}

func TestSchemaEvaluatorRejectsInvalidRule(t *testing.T) {
	t.Parallel()
	registry := NewRegistry()
	_, err := registry.Evaluate(context.Background(), Request{Rule: Rule{ID: "bad", Kind: KindSchema}})
	if !errors.Is(err, ErrInvalidRule) {
		t.Fatalf("error = %v, want ErrInvalidRule", err)
	}
}

func TestSchemaEvaluatorInputTarget(t *testing.T) {
	t.Parallel()
	registry := NewRegistry()
	res, err := registry.Evaluate(context.Background(), Request{
		Rule: Rule{
			ID:     "input-schema",
			Kind:   KindSchema,
			Target: TargetInput,
			Schema: json.RawMessage(`{"type":"object","required":["order_id"]}`),
		},
		Input:  map[string]any{"order_id": "order-1"},
		Output: map[string]any{"unrelated": true},
	})
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if !res.Passed {
		t.Fatalf("expected pass, got: %s", res.Message)
	}
}

func TestExactEvaluator(t *testing.T) {
	t.Parallel()
	registry := NewRegistry()
	rule := Rule{ID: "exact", Kind: KindExact, Expected: map[string]any{"status": "paid", "amount": 10}}

	res, err := registry.Evaluate(context.Background(), Request{Rule: rule, Output: map[string]any{"amount": 10, "status": "paid"}})
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if !res.Passed {
		t.Fatalf("expected exact match, got: %s", res.Message)
	}

	res, err = registry.Evaluate(context.Background(), Request{Rule: rule, Output: map[string]any{"status": "pending", "amount": 10}})
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if res.Passed {
		t.Fatal("expected exact mismatch to fail")
	}
}

func TestRegexEvaluator(t *testing.T) {
	t.Parallel()
	registry := NewRegistry()
	rule := Rule{ID: "invoice-id", Kind: KindRegex, Pattern: `^INV-[0-9]+$`}

	res, err := registry.Evaluate(context.Background(), Request{Rule: rule, Output: "INV-1042"})
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if !res.Passed {
		t.Fatalf("expected regex match, got: %s", res.Message)
	}

	res, err = registry.Evaluate(context.Background(), Request{Rule: rule, Output: 1042})
	if err != nil {
		t.Fatalf("evaluate non-string: %v", err)
	}
	if res.Passed {
		t.Fatal("expected non-string target to fail")
	}

	_, err = registry.Evaluate(context.Background(), Request{Rule: Rule{ID: "bad", Kind: KindRegex, Pattern: "["}, Output: "x"})
	if !errors.Is(err, ErrInvalidRule) {
		t.Fatalf("invalid pattern error = %v, want ErrInvalidRule", err)
	}
}

func TestBusinessRuleEvaluator(t *testing.T) {
	t.Parallel()
	registry := NewRegistry()
	rule := Rule{
		ID:   "invoice-business-rules",
		Kind: KindBusinessRule,
		Conditions: []Condition{
			{Path: "invoice.id", Op: "exists"},
			{Path: "invoice.id", Op: "matches", Value: `^INV-[0-9]+$`},
			{Path: "invoice.total", Op: "gte", Value: 0},
			{Path: "invoice.total", Op: "lt", Value: 1000},
			{Path: "invoice.status", Op: "in", Value: []string{"paid", "refunded"}},
			{Path: "invoice.tags", Op: "contains", Value: "verified"},
			{Path: "invoice.note", Op: "not_exists"},
		},
	}
	output := map[string]any{
		"invoice": map[string]any{
			"id":     "INV-1042",
			"total":  42.5,
			"status": "paid",
			"tags":   []string{"verified", "priority"},
		},
	}

	res, err := registry.Evaluate(context.Background(), Request{Rule: rule, Output: output})
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if !res.Passed {
		t.Fatalf("expected business rules to pass, got: %s", res.Message)
	}

	failing := map[string]any{
		"invoice": map[string]any{
			"id":     "INV-1042",
			"total":  1500,
			"status": "paid",
			"tags":   []string{"verified"},
		},
	}
	res, err = registry.Evaluate(context.Background(), Request{Rule: rule, Output: failing})
	if err != nil {
		t.Fatalf("evaluate failing: %v", err)
	}
	if res.Passed {
		t.Fatal("expected out-of-range total to fail")
	}
}

func TestBusinessRuleEvaluatorRejectsBadRule(t *testing.T) {
	t.Parallel()
	registry := NewRegistry()
	_, err := registry.Evaluate(context.Background(), Request{
		Rule:   Rule{ID: "empty", Kind: KindBusinessRule},
		Output: map[string]any{},
	})
	if !errors.Is(err, ErrInvalidRule) {
		t.Fatalf("empty conditions error = %v, want ErrInvalidRule", err)
	}
	_, err = registry.Evaluate(context.Background(), Request{
		Rule:   Rule{ID: "bad-op", Kind: KindBusinessRule, Conditions: []Condition{{Path: "x", Op: "wat"}}},
		Output: map[string]any{"x": 1},
	})
	if !errors.Is(err, ErrInvalidRule) {
		t.Fatalf("bad operator error = %v, want ErrInvalidRule", err)
	}
}

type fakeJudge struct {
	verdict JudgeVerdict
	err     error
	last    JudgeRequest
}

func (f *fakeJudge) Judge(_ context.Context, req JudgeRequest) (JudgeVerdict, error) {
	f.last = req
	return f.verdict, f.err
}

func TestLLMJudgeIsOptional(t *testing.T) {
	t.Parallel()
	rule := Rule{ID: "tone", Kind: KindLLMJudge, Prompt: "Is the reply polite and accurate?"}

	defaultRegistry := NewRegistry()
	_, err := defaultRegistry.Evaluate(context.Background(), Request{Rule: rule, Output: "Thanks for your patience."})
	if !errors.Is(err, ErrUnsupportedKind) {
		t.Fatalf("default registry error = %v, want ErrUnsupportedKind", err)
	}

	judge := &fakeJudge{verdict: JudgeVerdict{Passed: true, Reason: "polite and accurate"}}
	registry := NewRegistry(WithJudge(judge))
	res, err := registry.Evaluate(context.Background(), Request{Rule: rule, Output: "Thanks for your patience."})
	if err != nil {
		t.Fatalf("evaluate with judge: %v", err)
	}
	if !res.Passed || res.Message != "polite and accurate" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if judge.last.Prompt != rule.Prompt || judge.last.Output != "Thanks for your patience." {
		t.Fatalf("unexpected judge request: %+v", judge.last)
	}

	rejecting := NewRegistry(WithJudge(&fakeJudge{verdict: JudgeVerdict{Passed: false, Reason: "incorrect tone"}}))
	res, err = rejecting.Evaluate(context.Background(), Request{Rule: rule, Output: "whatever"})
	if err != nil {
		t.Fatalf("evaluate rejecting judge: %v", err)
	}
	if res.Passed || res.Message != "incorrect tone" {
		t.Fatalf("unexpected rejecting result: %+v", res)
	}
}

func TestRegistryRejectsUnknownKind(t *testing.T) {
	t.Parallel()
	_, err := NewRegistry().Evaluate(context.Background(), Request{Rule: Rule{ID: "x", Kind: "unknown"}})
	if !errors.Is(err, ErrUnsupportedKind) {
		t.Fatalf("error = %v, want ErrUnsupportedKind", err)
	}
}
