# Change: Add the Go evaluator capability

## Why

FlowGuard must decide whether a workflow's business output is correct, not just
whether n8n reported success. The decision has to be deterministic, in-process
and available without any external AI provider, so the core product works
offline and on a single Go binary. An optional LLM-as-judge is useful for
subjective checks but must never be required.

## What Changes

- Add a Go `Evaluator` interface and a registry that dispatches rules by kind.
- Add deterministic built-in evaluators: JSON Schema, exact value, regex and
  declarative business rules (exists/not_exists/eq/ne/gt/gte/lt/lte/contains/in/
  matches over dot paths).
- Add an optional `Judge` interface for LLM-as-judge rules; it is only
  registered when a provider is injected and is never on the critical path.
- Reject invalid rules and cancelled contexts as errors; never treat an
  unevaluable rule as a pass.
- Use `santhosh-tekuri/jsonschema/v6` for schema validation and normalize
  values through JSON so numeric comparisons and nested structures agree.

## Impact

- Affected specs: `evaluator` (new capability).
- Affected code: `internal/evaluator`, `go.mod`/`go.sum`.
- No network I/O in deterministic evaluation; no new runtime or service.

## Non-goals

- Contract persistence, fixture management and Test Lab orchestration
  (Milestone 3).
- A concrete LLM provider implementation (Milestone 5); only the interface and
  gating exist.
- Embedding similarity or statistical scoring.
