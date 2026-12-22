# Project Context — FlowGuard

## Purpose

FlowGuard is an open-source **reliability and maintenance control plane for n8n**.
It does not replace n8n and it is not another workflow builder. It answers one
question that n8n's execution status cannot:

> Did the business process actually complete correctly?

FlowGuard connects to an existing (customer-owned) n8n instance, durably ingests
execution evidence, verifies business outcomes against **Workflow Contracts**,
classifies failures, assesses replay safety, and produces an auditable record of
what happened and what was (or was not) recovered.

Product thesis: **don't monitor workflows, monitor whether business processes are
working correctly.** Execution success is not business success.

## Tech Stack

| Layer        | Choice                                                     |
| ------------ | ---------------------------------------------------------- |
| Backend      | Go 1.27 (modular monolith, single binary)                  |
| Router       | `github.com/go-chi/chi/v5`                                 |
| UI           | HTMX 2 + `github.com/a-h/templ` v0.3.1118 components (server-rendered; generated `*_templ.go` committed; static assets embedded; ADR-0010) |
| Database     | PostgreSQL 17                                              |
| DB driver    | `github.com/jackc/pgx/v5` (`pgxpool`)                      |
| SQL          | `sqlc` (typed queries, no ORM)                             |
| Migrations   | `goose` (embedded SQL, versioned)                          |
| Jobs         | River (PostgreSQL-backed; implemented in Milestone 2 under `internal/jobs`) |
| Logging      | `log/slog` (JSON in production)                            |
| Telemetry    | OpenTelemetry (planned for Milestone 4)                    |
| Evaluator    | Go `internal/evaluator`: deterministic in-process `schema`, `exact`, `regex` and `business_rule` evaluators (JSON Schema via `santhosh-tekuri/jsonschema/v6`); optional LLM-as-judge behind a `Judge` interface, off by default and never required |
| Deployment   | Docker Compose (app + PostgreSQL)                          |
| Testing      | `go test`, `httptest`, Docker-gated disposable PostgreSQL integration tests |
| CI           | GitHub Actions                                             |

## Project Conventions

### Code Style

- Standard Go formatting (`gofmt`/`goimports`), `golangci-lint` clean.
- `golangci-lint` config in `.golangci.yml`; no `//nolint` without a reason comment.
- Every exported symbol has a doc comment; packages have a package comment.
- Errors: wrap with `%w` and context; never `panic` in request paths; no ignored errors.
- No `any` unless unavoidable. Arbitrary JSON values at the evaluator contract
  boundary (`Rule.Expected`, `Request.Input`/`Output`, condition operands) are
  the documented exception.
- Structured logging only (`slog`); never `fmt.Print*` in application code.
- No hardcoded secrets; all configuration through `internal/config`.
- SQL lives in `internal/storage/queries/*.sql`; generated code in
  `internal/storage/sqlcgen/` is never edited by hand.
- UI markup is written as templ components in `web/templates/*.templ` with typed
  props in `web/templates/types.go`. Regenerate with `make generate`
  (`templ generate` + `sqlc generate`); commit the generated `*_templ.go` files
  so `go build` needs only the Go toolchain. Never hand-edit generated files.
- Static assets live in `web/static` and are embedded into the binary with
  `embed.FS`; compiled templ components are part of the binary.
- Evaluation code lives in `internal/evaluator`. Deterministic evaluators are
  pure Go and perform no network I/O. An LLM judge is only reachable through the
  `Judge` interface and is never required for core operation.

### Architecture Patterns

- **Modular monolith.** One Go binary, one PostgreSQL database. Package
  boundaries are business capabilities (`ingestion`, `execution`, `testing`,
  `recovery`, `audit`), not technical layers.
- **Dependency direction:** `cmd` → `internal/web` → `internal/{auth,domain,evaluator,...}`
  → `internal/storage`. Domain packages never import `web`.
- **Repository interfaces at seams.** Handlers depend on narrow interfaces
  (`UserStore`, `SessionStore`, …) implemented by `internal/storage`, so unit
  tests use fakes and integration tests use PostgreSQL.
- **Evaluation is an in-process capability.** `internal/evaluator` exposes an
  `Evaluator` interface and a registry that dispatches rules by kind. Built-in
  deterministic evaluators are always available; an optional judge provider is
  injected at the boundary and cannot change deterministic results.
- **Transactions own invariants.** Idempotency, deduplication and state
  transitions are enforced by database constraints inside a transaction, not by
  application-level check-then-write.
- **Fail closed.** If authentication, authorization, persistence or the database
  is unavailable, the request is rejected — never silently allowed. An
  unsupported or unevaluable rule is an error, never an implicit pass.
- **No distributed exactly-once claims.** Transport and jobs may be
  at-least-once; business state transitions are idempotent and deduplicated.

### Testing Strategy

See `docs/test-strategy.md`. Summary:

- Unit tests: no network, no containers, < 60 s; external HTTP mocked at the
  boundary. Includes evaluator rule tests and templ render smoke tests.
- Integration tests: real PostgreSQL, gated by `FLOWGUARD_TEST_DATABASE_URL`
  (provided by `make test-integration`, which starts a disposable container).
- Contract tests: n8n public API schemas pinned as fixtures (Milestone 2+).
- Fault injection: outage, 429/5xx, restart-after-persist, duplicate delivery.
- The canonical durability test: kill the process after an event is persisted but
  before processing completes; restart; verify the event is processed exactly
  once at the business-state level.

### Git Workflow

- One branch per task: `feat/...`, `fix/...`, `refactor/...`, `docs/...`, `chore/...`.
- Conventional Commits; one logical change per commit; every commit is green.
- Never commit directly to `main`.
- Local gates before every push: `make check` (fmt → vet → lint → unit → integration).
- Squash merge into `main`.

## Domain Context

Core entities (see `docs/domain-model.md` and `docs/architecture/data-model.md`):

`Instance` (connected n8n installation) · `Workflow` · `WorkflowVersion` ·
`Contract` / `ContractVersion` · `Execution` · `BusinessOperation` ·
`Checkpoint` · `Assertion` · `Evidence` · `Incident` · `RecoveryPlan` /
`RecoveryAttempt` · `IntegrationHealth` · `CostRecord` · `TestSuite` / `TestRun` ·
`Deployment`.

Critical distinctions:

- **Execution ≠ BusinessOperation.** One invoice may trigger several executions,
  one execution may process many invoices. Economics and completion rates are
  computed per business operation, never per execution.
- **Outcome states:** `verified`, `partially_completed`, `failed`, `unknown`.
  `unknown` must never be silently treated as `failed` (a lost payment response
  must not trigger a second charge).
- **Replay safety classes:** `safe` (read-only/idempotent), `conditional`
  (verified deduplication), `unsafe` (irreversible side effects), `unknown`
  (insufficient evidence → block automated replay).
- **Two reliability domains:** workflow reliability (did it do the right thing)
  and platform reliability (did n8n execute/persist/recover correctly). FlowGuard
  observes both but never assumes unsupported n8n internals.

## Important Constraints

- Integration uses n8n's **documented public API** (`/api/v1`) only — never the
  private `/rest` editor API or undocumented internal events.
- Low footprint: idle app memory < 60 MB, light workload < 150 MB (target,
  benchmarked on documented hardware before publication).
- PostgreSQL is the default even for single-user installs (no SQLite mode).
- **No Python runtime or Python worker is part of the stack.** Evaluation is
  Go-only. An optional LLM judge provider is never required for the application
  to start, for deterministic evaluation, or for the core product to operate.
- No Kafka, Temporal, Redis, Kubernetes or SPA in the initial release.
- Every acknowledged ingestion is durably persisted first.
- Bounded retries (max attempts + max elapsed time) with a terminal failure state;
  never retry forever.
- Production replay is never automatic; irreversible actions require explicit
  human approval.
- Metadata-first evidence retention: do not copy full execution payloads by
  default (storage cost + privacy).

## External Dependencies

- **n8n instance** (customer-owned): public REST API, API-key auth, pagination,
  optional supported webhooks. Polling is the reliable baseline.
- **PostgreSQL 17**: application state, job queue, inbox, audit records.
- **Docker / Docker Compose**: the only supported deployment mechanism initially.
- **Optional LLM provider** (operator-supplied only): reachable only through a
  `Judge` implementation registered on the evaluator. Bounded, off by default,
  and never required for deterministic evaluation or core operation.

## Sources of Truth

- Product/domain requirements: `docs/product.md`, `docs/domain-model.md`,
  `docs/research.md`.
- Engineering decisions: `docs/architecture/overview.md`, `docs/decisions/`
  (UI decision: `docs/decisions/0010-templ.md`, superseding ADR-0006).
- Operational guarantees: `docs/guides/recovery.md`, `docs/operations/runbook.md`,
  `docs/architecture/security.md`, `docs/architecture/threat-model.md`.
- Delivery plan: `IMPLEMENTATION_PLAN.md` (no external tracker configured).
- Capability specs and change proposals: `openspec/specs/`,
  `openspec/changes/`.
