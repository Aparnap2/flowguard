# FlowGuard — Mandatory Engineering Instructions

These rules apply to every implementation milestone, refactor, bug fix, and release.
They take precedence over feature velocity.

## 1. Repository Awareness — No Blind Coding

- Read the existing architecture before modifying anything.
- Inspect domain models, migrations, services, interfaces, tests and dependency graph.
- Understand existing invariants before introducing new behaviour.
- Reuse existing abstractions instead of creating parallel implementations.
- Search for existing functionality before adding new packages.
- Preserve compatibility with completed milestones.
- Never assume a file, interface, database schema or feature exists without verifying it.
- Do not rewrite working subsystems merely to match personal architectural preferences.

## 2. Engineering Quality Over Feature Count

- Prefer simple, explicit, deterministic implementations.
- Avoid premature abstractions and unnecessary frameworks.
- Minimize dependencies; prefer the Go standard library when sufficient.
- Avoid reflection-heavy designs and unnecessary runtime magic.
- No speculative microservices.
- No mandatory infrastructure beyond the existing PostgreSQL-based architecture and n8n
  integration unless explicitly justified.
- Keep business logic independent of transport, UI and infrastructure layers.
- Use interfaces where they provide meaningful substitution or testability, not everywhere.

## 3. Reliability and Fault Tolerance

Assume every external dependency can fail: network timeouts, connection resets, rate
limits, partial responses, duplicate/out-of-order events, worker crashes, process
restarts, database outages, stale leases, concurrent requests, malformed payloads, and
external side effects succeeding despite a local timeout.

Requirements: explicit timeout/cancellation propagation; bounded retries with
exponential backoff and jitter; idempotency and deduplication; durable state
transitions; lease ownership checks and fencing where necessary; dead-letter handling;
graceful degradation; recovery after restart; explicit unknown states.

Never assume a timeout means an operation failed. Never claim exactly-once external
execution.

## 4. Resource Efficiency

Avoid unnecessary goroutines; bound worker concurrency, queue and batch sizes; avoid
unbounded in-memory buffering and unnecessary database polling; index intentionally;
avoid N+1 queries; use context-aware DB operations; close rows/response bodies; keep
logging efficient; avoid loading entire datasets when pagination/streaming suffices;
establish sensible defaults and configurable limits. Measure before optimizing.

## 5. Database and Migration Safety

Never modify an already-applied migration. Prefer additive migrations. Define
constraints, indexes and foreign keys deliberately. Use explicit transactions, handle
rollback failures, prevent lost updates (optimistic or row-level locking), preserve
append-only audit history, never silently delete business evidence. Regenerate and
commit sqlc output. Test migrations against the supported PostgreSQL version.

## 6. Security

Treat input and external systems as untrusted. Validate at boundaries; enforce
server-side authorization and least privilege; protect secrets; never log secrets or
sensitive payloads; prevent SQL injection, SSRF and path traversal; enforce payload and
request limits; protect state-changing endpoints with CSRF; avoid exposing internal
errors; ensure audit records cannot be altered by ordinary application operations. No
decorative security controls.

## 7. Testing Is Part of Implementation

Include unit tests (normal, boundary, invalid, failure, state transitions), integration
tests (real PostgreSQL, transactions/rollback, concurrency, restart persistence), and
adversarial tests (duplicates, concurrent workers, stale ownership, partial failures,
crashes between side effect and persistence, malformed data, timeout/cancellation,
resource exhaustion). Test failure boundaries, not just the happy path.

## 8. Observability

Use structured logs, correlation/operation/execution/recovery IDs, meaningful error
classification and bounded-cardinality metrics. Logs are not a substitute for durable
business evidence.

## 9. API and UX Quality

Explicit error states, predictable status codes, server-side validation, accessible
interfaces, clear empty/loading/failure states, no fake success, no dead buttons, no
internal stack traces. Prefer server-rendered HTML and HTMX over a separate SPA.

## 10. AI Boundaries

AI is optional and never a critical dependency for deterministic correctness. AI may
classify, explain or suggest; it must not bypass authorization or execute irreversible
operations; output must be validated against deterministic rules with deterministic
fallbacks; decisions must be traceable; human approval remains available. Never use an
LLM where a deterministic rule is sufficient.

## 11. Implementation Discipline

Inspect the codebase, identify affected components and invariants, write a concise
plan, identify failure modes, implement in small coherent changes, add tests alongside
implementation, run formatting/vet/lint/unit/integration tests, review the diff, update
documentation, commit with descriptive messages, and report exact verification results.

Do not silently skip failing tests, weaken tests to make builds green, suppress lint
warnings without justification, modify unrelated functionality, or claim verification
that did not happen.

## 12. Documentation Requirements

Every significant feature documents what it does, why it exists, component
responsibilities, data flow, state transitions, configuration, failure modes, recovery
procedures, security implications, operational limitations, examples and diagrams.
Update documentation when implementation changes invalidate existing descriptions.

## 13. Dependency Discipline

Before adding a dependency, check whether existing dependencies suffice and evaluate
maintenance, license, security history, transitive count, resource overhead and
self-hosting cost. Explain why it is worth the cost.

## 14. Definition of Done

A milestone is complete only when implementation matches requirements, existing
functionality remains compatible, tests cover normal and adversarial scenarios,
migrations are tested, formatting/vet/lint/unit/integration all pass, there is no
unexplained test suppression, no secrets are leaked, documentation is updated, the diff
is reviewed, changes are committed, and exact limitations are disclosed.

## Final Engineering Principle

Correctness > Reliability > Security > Simplicity > Resource efficiency > Feature velocity.

When uncertain, fail safely, preserve evidence, expose uncertainty and require human
intervention rather than inventing certainty. Optimize for systems that survive real
failures, recover predictably, remain affordable to operate and are understandable by
the next engineer.

## Consequential decisions

Record every consequential architecture decision as an ADR in
`docs/engineering-decisions/` so future agents cannot unknowingly undo it.
