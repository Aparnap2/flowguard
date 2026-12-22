# Tasks — Add the Go evaluator capability

## 1. Core contract
- [x] 1.1 `Evaluator` interface (`Name`, `Evaluate`) and `Request`/`Result` types
- [x] 1.2 `Kind` and `Target` value types (`output` default, `input` opt-in)
- [x] 1.3 Registry dispatching by rule kind with registration override support
- [x] 1.4 Sentinel errors (`ErrUnsupportedKind`, `ErrInvalidRule`) and context cancellation handling

## 2. Deterministic evaluators
- [x] 2.1 JSON Schema evaluator (`santhosh-tekuri/jsonschema/v6`) with input/output targets
- [x] 2.2 Exact-value evaluator using JSON-normalized deep equality
- [x] 2.3 Regex evaluator (non-string targets fail, invalid pattern is a rule error)
- [x] 2.4 Business-rule evaluator with exists/not_exists/eq/ne/gt/gte/lt/lte/contains/in/matches
- [x] 2.5 Invalid rule validation (missing schema/pattern/conditions, unknown operator)

## 3. Optional LLM judge
- [x] 3.1 `Judge`/`JudgeRequest`/`JudgeVerdict` interfaces
- [x] 3.2 `WithJudge` option; judge rules are unsupported unless injected
- [x] 3.3 Judge failures surface as errors, never as passes

## 4. Verification
- [x] 4.1 Unit tests for every evaluator, invalid rules, targets and optional judge
- [x] 4.2 `golangci-lint` clean and `go test ./...` green

## 5. Follow-ups (not done)
- [ ] 5.1 Contract persistence and Test Lab orchestration (Milestone 3)
- [ ] 5.2 Concrete LLM judge provider with redaction, budgets and timeouts (Milestone 5)
- [ ] 5.3 Embedding similarity / statistical scoring
