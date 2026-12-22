# Evaluator Capability

## ADDED Requirements

### Requirement: Go-only deterministic evaluation

The system SHALL provide an `Evaluator` interface with in-process deterministic
evaluators for JSON Schema, exact values, regular expressions and declarative
business rules. Deterministic evaluation SHALL NOT perform network I/O, require
a second runtime, or depend on an external AI provider.

#### Scenario: Schema mismatch fails the rule
- **WHEN** a workflow output lacks a required field declared in a JSON Schema rule
- **THEN** the result is not passed and the message names the schema violation

#### Scenario: Business rule bounds a value
- **WHEN** a business-rule condition asserts `invoice.total` is at least 0 and the output has a negative total
- **THEN** the result is not passed and identifies the failing condition

#### Scenario: Input target
- **WHEN** a rule sets the target to `input`
- **THEN** the input value is evaluated instead of the output

### Requirement: Fail closed on invalid or unevaluable rules

The system SHALL return an error for an unsupported kind, an invalid rule
(missing schema, pattern or conditions, unknown operator), or a cancelled
context. It SHALL never treat an unevaluable rule as a pass.

#### Scenario: Unknown evaluator kind
- **WHEN** a rule has an unregistered kind
- **THEN** evaluation returns an error wrapping `ErrUnsupportedKind`

#### Scenario: Cancelled context
- **WHEN** the context is cancelled before evaluation
- **THEN** evaluation returns a context error and no pass result

### Requirement: Optional LLM-as-judge

The system SHALL expose a `Judge` interface for subjective checks. A judge
SHALL only be used when a provider is explicitly injected, SHALL receive a
bounded prompt/criteria/output request, and SHALL never change deterministic
results. The application SHALL start and operate fully without any judge.

#### Scenario: Judge not configured
- **WHEN** an LLM-judge rule runs in a registry without a judge provider
- **THEN** evaluation returns an error wrapping `ErrUnsupportedKind`

#### Scenario: Judge rejects output
- **WHEN** an injected judge returns a failing verdict with a reason
- **THEN** the result is not passed and carries the judge's reason

#### Scenario: Judge provider error
- **WHEN** the judge returns an error
- **THEN** evaluation returns that error instead of a pass
