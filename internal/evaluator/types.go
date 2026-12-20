// Package evaluator provides deterministic, in-process evaluation of Workflow
// Contract assertions. Built-in evaluators run entirely in Go and require no
// external AI provider or separate runtime. An optional LLM-as-judge evaluator
// plugs in behind the Judge interface and is never required for core operation.
package evaluator

import (
	"context"
	"encoding/json"
	"errors"
)

// Kind identifies the evaluation strategy for a rule.
type Kind string

// Supported rule kinds.
const (
	KindSchema       Kind = "schema"
	KindExact        Kind = "exact"
	KindRegex        Kind = "regex"
	KindBusinessRule Kind = "business_rule"
	KindLLMJudge     Kind = "llm_judge"
)

// Target selects which part of a Request is evaluated.
type Target string

// Supported rule targets.
const (
	TargetOutput Target = "output"
	TargetInput  Target = "input"
)

// Condition is one declarative business-rule predicate.
type Condition struct {
	// Path is a dot-separated path into the target value, e.g. "invoice.total".
	Path string `json:"path"`
	// Op is one of: exists, not_exists, eq, ne, gt, gte, lt, lte, contains, in, matches.
	Op string `json:"op"`
	// Value is the comparison operand for ops other than exists/not_exists.
	Value any `json:"value,omitempty"`
}

// Rule is a single testable expectation.
type Rule struct {
	ID         string          `json:"id"`
	Kind       Kind            `json:"kind"`
	Target     Target          `json:"target,omitempty"`
	Schema     json.RawMessage `json:"schema,omitempty"`
	Expected   any             `json:"expected,omitempty"`
	Pattern    string          `json:"pattern,omitempty"`
	Conditions []Condition     `json:"conditions,omitempty"`
	// Prompt and Criteria are optional inputs for an LLM-as-judge rule.
	Prompt   string `json:"prompt,omitempty"`
	Criteria string `json:"criteria,omitempty"`
}

// Request is the input to a single evaluation.
type Request struct {
	Rule   Rule
	Input  any
	Output any
}

// Result is the outcome of an evaluation.
type Result struct {
	Passed    bool           `json:"passed"`
	Evaluator string         `json:"evaluator"`
	Message   string         `json:"message,omitempty"`
	Details   map[string]any `json:"details,omitempty"`
}

// Evaluator evaluates one rule kind.
type Evaluator interface {
	Name() string
	Evaluate(ctx context.Context, req Request) (Result, error)
}

// JudgeRequest is the bounded input handed to an optional LLM judge provider.
type JudgeRequest struct {
	Prompt   string `json:"prompt"`
	Criteria string `json:"criteria,omitempty"`
	Output   any    `json:"output"`
}

// JudgeVerdict is the structured result of an optional LLM judge call.
type JudgeVerdict struct {
	Passed bool   `json:"passed"`
	Reason string `json:"reason,omitempty"`
}

// Judge is an optional LLM-as-judge provider. Implementations are responsible
// for outbound networking, authentication, redaction, timeouts and budgets.
type Judge interface {
	Judge(ctx context.Context, req JudgeRequest) (JudgeVerdict, error)
}

// Sentinel errors returned by the evaluator package.
var (
	ErrUnsupportedKind = errors.New("evaluator: unsupported rule kind")
	ErrInvalidRule     = errors.New("evaluator: invalid rule")
)
