# FlowGuard — Engineering Architecture

## 1. Shape

**One Go binary, one PostgreSQL database. No Python runtime, no sidecar
evaluator.** A modular monolith deployed with Docker Compose.

```mermaid
flowchart LR
    U[Browser<br/>HTMX + templ components] -->|HTTP| W
    N[Customer-owned n8n<br/>public API /api/v1] ---|poll & optional webhooks| I
    subgraph FG[FlowGuard Go binary]
        W[web<br/>chi · templ · static] --> A[auth]
        W --> D[domain services]
        A --> S[storage<br/>pgx pool · sqlc]
        D --> S
        D --> E[evaluator<br/>Go interface · built-ins]
        I[ingestion] --> S
        J[jobs<br/>River · M2] --> S
        D --> O[observability<br/>slog · OpenTelemetry · M4]
    end
    S --> PG[(PostgreSQL<br/>state · inbox · jobs · audit)]
    E -. optional opt-in outbound HTTP .-> L[Optional LLM judge provider<br/>never on critical path]
```

Deployment footprint: **FlowGuard (1 container) + PostgreSQL (1 container)**;
n8n is external/existing. There is no Python runtime and no mandatory external
AI provider. Deterministic evaluation runs in-process in Go; an optional
LLM-as-judge provider sits behind an interface and never sits on the critical
path.

## 2. Why this shape (and what we rejected)

| Rejected | Reason |
| --- | --- |
| Kafka | No need for a distributed event-streaming platform at this stage. |
| Temporal | We observe n8n; we do not replace its execution engine. |
| Redis (for FlowGuard) | PostgreSQL-backed jobs suffice; fewer moving parts. |
| Kubernetes | Operational overhead unjustified for early self-hosted installs. |
| React SPA | HTMX + server-rendered templ components cover the dashboard without a browser build pipeline. |
| Microservices | Network and deployment complexity without a demonstrated need. |
| Python evaluator sidecar | Evaluation is a Go interface with in-process deterministic evaluators (JSON Schema, exact, regex, business rules); no second runtime to ship or secure. |
| Mandatory LLM provider | Optional LLM-as-judge sits behind an interface and is off by default. |
| SQLite mode | Extra persistence mode, concurrency limits, extra test path. |

## 3. Package boundaries

```
cmd/flowguard/            process entrypoint, subcommands (serve, migrate, admin, healthcheck)
internal/
├── config/               env-only configuration, validation (fail fast)
├── observability/        slog setup, request logging, metrics, (M4) OpenTelemetry
├── storage/              pgxpool, goose migrations (embed), sqlc queries, repositories
│   ├── queries/          sqlc source
│   └── sqlcgen/          generated typed queries (do not edit)
├── auth/                 password hashing, sessions, CSRF, middleware, rate limiting
├── domain/               entities, value types, state machines, invariants (pure Go)
├── secret/               AES-256-GCM credential encryption at rest
├── n8n/                  public API client, SSRF guard, instance/sync service (M2)
├── ingestion/            durable event inbox & deduplication (planned)
├── execution/            execution records & reconciliation (planned)
├── testing/              contracts, fixtures, orchestration, assertions (planned M3)
├── jobs/                 River workers & periodic scheduler (M2)
├── recovery/             deterministic classification, planning, guarded execution (M6)
├── reconciliation/       read-only evidence strategies & bounded scan (M6)
├── validation/           input/contract schema validation (planned)
├── evaluator/            Go Evaluator interface + schema/exact/regex/business-rule
│                         evaluators + optional LLM judge interface
└── web/                  chi routes, handlers, middleware, templ rendering, static assets
web/
├── templates/            templ components and generated *_templ.go (embedded)
└── static/               hand-written CSS, vendored htmx.min.js (embedded)
migrations/               embedded goose migrations (go:embed)
deploy/                   Dockerfile, docker-compose.yml
docs/                     engineering & product documentation
```

Dependency rule: `web → {auth, n8n, jobs} → storage → domain`; `domain` is pure
and imports neither transport nor storage implementations. `cmd` wires concrete
adapters.

Package boundaries represent **business capabilities**, not technical layers.

## 4. Request lifecycle

```mermaid
sequenceDiagram
    participant B as Browser/HTMX
    participant M as Middleware
    participant H as Handler
    participant D as Domain
    participant DB as PostgreSQL
    B->>M: request (cookie + CSRF on writes)
    M->>M: request ID, recover, timeout, slog
    M->>DB: resolve session (hash lookup)
    alt no/invalid session
        M-->>B: 303 /login (or 401 for HX-Request)
    else authenticated
        H->>D: command/query
        D->>DB: transaction (invariants in DB)
        DB-->>D: rows
        D-->>H: result
        H-->>B: HTML / partial / redirect
    end
```

Write requests (non-GET/HEAD/OPTIONS) require a valid double-submit CSRF token
validated in constant time. Authentication failures and authorization denials
fail closed.

## 5. Domain invariants (the parts that must never bend)

1. **Never acknowledge before durable persistence.** Ingestion persists the raw
   event inside a transaction and only then returns 2xx. If the DB is
   unavailable, acknowledge nothing.
2. **Idempotent ingestion.** Unique constraint on event identity
   `(source_instance_id, external_execution_id, event_type, dedupe_key)`;
   duplicates are accepted and ignored. Identity is documented when the source
   has no stable event ID.
3. **Business outcomes, not execution statuses.** Outcomes are `verified`,
   `partially_completed`, `failed`, `unknown`. `unknown` is never downgraded to
   `failed`.
4. **Bounded retries.** Explicit classification; max attempts and max elapsed
   time; terminal failure state; manual reprocessing. Never retry forever.
5. **Replay is a policy decision.** Production replay is never default;
   irreversible actions require human approval. Recovery has precondition,
   authorization, audit event and postcondition.
6. **Evidence by reference.** Metadata by default; sensitive payloads only when
   explicitly configured, encrypted, and bounded.
7. **One task per transaction.** State transitions and their audit entries
   commit together.

## 6. Reliability and failure handling

| Failure | Behaviour |
| --- | --- |
| Network timeout | Retry with exponential backoff + jitter (bounded) |
| HTTP 429 | Respect `Retry-After` |
| HTTP 5xx | Retry within bounded limits |
| HTTP 401/403 | Pause integration and alert (no retry loop) |
| Invalid schema | Quarantine event |
| Unknown workflow | Mark unresolved, investigate |
| Database unavailable | Do not acknowledge ingestion; readiness fails |

Database reconnection is automatic (`pgxpool` health + retryable operations).
Process shutdown drains in-flight HTTP requests and workers within a graceful
timeout.

## 7. Observability

- Structured `log/slog` JSON logs to stdout in production; text in development.
- Request ID propagated (`X-Request-Id`, generated if absent) into logs.
- Metrics endpoint `/metrics` (Prometheus text format) with request counters,
  latency histogram summary and pool gauges.
- OpenTelemetry traces/metrics are wired across FlowGuard and the n8n adapter
  in Milestone 4 (vendor-neutral OTLP export, no mandatory collector in M1).
- Testcontainers-style disposable PostgreSQL (or CI service container) is used
  for integration tests; tests never start the app server inside test code.

## 8. Resource controls

Hard limits exist for concurrency, payload size, request duration, retry
attempts/time, evaluation duration and memory. Defaults in `docs/operations/runbook.md`;
all configurable via `FLOWGUARD_*` env vars.

## 9. Portability & deployment

- Single static-ish binary; all templates and assets embedded (`embed.FS`).
- Dockerfile: multi-stage build, minimal runtime, non-root user.
- Compose: app + PostgreSQL 17, healthchecks, named volume, read-only rootfs for
  the app, `no-new-privileges`, dropped capabilities.
- Configuration solely via environment variables; `.env.example` documents every
  variable.
