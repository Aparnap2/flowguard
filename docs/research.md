# FlowGuard — Research Dossier (Evidence Base)

_This document records the research grounding for FlowGuard's decisions. It is
kept current as integration evidence accumulates. Product implications live in
`docs/product.md`; engineering decisions live in `docs/decisions/`._

## 1. Problem evidence from the n8n ecosystem

Public issue reports illustrate failure modes (not statistical frequency):

| Public issue | Observed problem | FlowGuard implication |
| --- | --- | --- |
| [n8n#38083](https://github.com/n8n-io/n8n/issues/38083) | One reported request produced duplicate executions | Event deduplication keyed on source identity |
| [n8n#36886](https://github.com/n8n-io/n8n/issues/36886) | Execution stuck in `running` without useful run data | Stale-execution detection and classification |
| [n8n#45828](https://github.com/n8n-io/n8n/issues/45828) | Transient database failure left execution `running` | Reconciliation after restart; durable event inbox |
| [n8n#25066](https://github.com/n8n-io/n8n/issues/25066) | Concurrent binary-file race caused missing data | Document integrity checks (existence, checksum) |
| [n8n#41418](https://github.com/n8n-io/n8n/issues/41418) | Completed executions stayed referenced in worker memory | Queue/worker resource health monitoring |

**Key insight:** two separate reliability domains — workflow reliability (did
the automation do the right thing?) and automation-platform reliability (did n8n
execute, persist and recover correctly?). FlowGuard monitors both without
assuming unsupported n8n internals.

## 2. Native n8n capabilities (verified from official docs)

- Error workflows, node-level retries, execution retry semantics — retrying a
  failed node reprocesses **all** its input items, including items already
  handled before failure; retrying an execution differs from retrying a node.
- Queue mode (main + workers + Redis) with documented lock/lease and recovery
  intervals; execution pruning (defaults include 14-day age retention and a
  10,000-execution cap, configurable).
- Concurrency controls: documented self-hosted concurrency has scope
  limitations (e.g. production executions only, not every execution category).
- Binary data storage modes (filesystem, database) with queue-mode shared
  storage considerations.
- Public REST API (`/api/v1`) with API-key auth, workflow/execution resources,
  pagination. The editor's `/rest` API is private and not a supported
  integration surface.
- AI evaluation capabilities and data tables exist and are evolving rapidly.

**Constraint:** validate integration capability experimentally against a real
n8n instance before building on assumptions. FlowGuard does not duplicate n8n's
execution infrastructure (queue, worker, retries); it observes and verifies.

## 3. Technology research summary

| Area | Findings driving decisions |
| --- | --- |
| Go | Strong stdlib concurrency, request cancellation via `context`, small static binaries; low idle memory. |
| HTMX | HTML-driven requests, SSE/WebSocket extensions; no SPA build pipeline required. |
| PostgreSQL | Durable relational invariants, `JSONB`, unique constraints, `SELECT … FOR UPDATE`; also hosts jobs and inbox. |
| SQLite | WAL permits concurrent readers but still a single writer, same-host storage, and adds a second persistence mode/test matrix → not introduced. |
| River | PostgreSQL-backed job queue, transactional job insertion, retries, uniqueness. Some advanced features (including its documented dead-letter queue) are Pro; FlowGuard implements its own explicit failure-state table. |
| Kafka / Temporal / Redis | Not needed initially for a monitoring control plane. Redis is a hard dependency for n8n queue mode, but FlowGuard's own queue is Postgres-backed. |
| Kubernetes | Operational overhead unjustified for early self-hosted single-tenant deployments. |
| OpenTelemetry | Go has official traces/metrics instrumentation; vendor-neutral. |
| templ vs html/template | templ gives component templating + compile-time checks; `html/template` has zero codegen and fewer dependencies. Decision: templ adopted (ADR-0010), superseding ADR-0006. |
| sqlc | Typed SQL from explicit queries; keeps relational invariants inspectable and testable without an ORM. |
| Goose | Versioned SQL migrations, embeddable in the binary. |

## 4. Engineering benchmark / acceptance targets (to measure)

Proposed targets, not measured claims. Hardware profile must be documented with
any published figure.

| Metric | Initial target |
| --- | --- |
| Application memory at idle | < 60 MB (excludes PostgreSQL and n8n) |
| Application memory under light workload | < 150 MB |
| API p95 latency for local reads | < 100 ms |
| Duplicate event processing | Zero duplicate business state transitions |
| Event durability | No acknowledged event lost after process restart |
| Recovery after transient DB outage | Automatic reconnection, retries |
| Test execution timeout | Configurable |
| Security-sensitive actions | Explicit authorization |
| Installation | One Docker Compose command |
| Core functionality without Python | Fully operational |

## 5. Experiments to run (evidence gaps)

1. **n8n API spike:** connect to a real n8n instance, discover workflows, poll
   execution records, handle simulated outage, reconcile missed executions after
   restart. This validates the most important architectural assumption before
   building the test engine. Record: fields actually returned by
   `GET /api/v1/executions` (does it include workflow version? start/stop time?
   status values?), pagination/cursor behaviour, rate limits, error codes.
2. **User complaint mining:** community forum, GitHub issues, r/n8n,
   r/automation — record actual incidents, severity, workarounds, whether n8n
   itself solved them.
3. **Operator interviews (≥ 30 incidents / target segments):** ask about last
   actual incident; do not ask "would you use FlowGuard?".
4. **Evidence-based benchmark:** same workflows with native n8n vs n8n +
   FlowGuard across duplicate webhooks, API timeouts, 429s, DB outage, invalid
   AI output, schema change, partial completion, missing credentials; report
   FlowGuard's resource overhead too.

## 6. Deliverables before freezing further scope

1. Competitor and substitute analysis (n8n native, OSS alternatives, commercial
   monitoring/testing).
2. Problem-evidence database of ≥ 30 real incidents categorized by severity and
   frequency.
3. Feature-to-evidence matrix showing which problems FlowGuard can solve
   through supported n8n interfaces.

## 7. Engineering references

- HTMX — https://htmx.org/docs/
- Chi — https://github.com/go-chi/chi
- pgx — https://pkg.go.dev/github.com/jackc/pgx/v5
- River — https://github.com/riverqueue/river/blob/master/docs/README.md
- OpenTelemetry Go — https://opentelemetry.io/docs/languages/go/getting-started/
- n8n public API — https://github.com/n8n-io/n8n-docs/blob/main/docs/connect/n8n-api/api-reference.md
- n8n queue mode — https://github.com/n8n-io/n8n-docs/blob/main/docs/deploy/host-n8n/configure-n8n/scaling/enable-queue-mode.md
- SQLite WAL — https://www.sqlite.org/wal.html
