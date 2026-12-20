# FlowGuard

**Reliability and maintenance control plane for [n8n](https://n8n.io).**

n8n tells you whether an execution finished. FlowGuard answers the question that
matters next: **did the business process actually complete correctly?**

FlowGuard connects to your existing, self-hosted n8n through its public API,
durably stores execution evidence, verifies business outcomes against
**Workflow Contracts**, and keeps an auditable record of what happened. It never
replaces n8n and never edits your workflows.

## The problem

An n8n execution can end `success` while the business result is wrong:

- an HTTP request returns `200` with an error body, and the workflow continues;
- a downstream API accepts the call but writes the wrong record;
- an execution is retried and the side effect happens twice;
- a worker crashes after a payment was made, leaving the outcome **unknown**;
- a workflow silently stops producing output and nobody notices for days.

Execution status is not business success. FlowGuard treats them as different
facts and keeps `unknown` distinct from `failed` so a lost response never
triggers a second side effect.

## 60-second demo

```bash
git clone https://github.com/Aparnap2/flowguard.git
cd flowguard
make env      # writes .env with random secrets (mode 0600)
make up       # docker compose up -d --build  (app + PostgreSQL)
open http://localhost:8080
```

Sign in with the bootstrap owner from `.env`
(`FLOWGUARD_BOOTSTRAP_ADMIN_EMAIL` / `FLOWGUARD_BOOTSTRAP_ADMIN_PASSWORD`),
open **n8n**, add your instance URL and an n8n API key, press **Test
connection**, then **Sync now**. Workflows and recent execution metadata appear
in seconds.

A narrated demo recording is tracked in the delivery plan; the screenshots
below are captured from the running application.

## Screenshots and architecture

| Screen | Status |
| --- | --- |
| [Dashboard](docs/screenshots/dashboard.png) | ✅ captured from the running app |
| [n8n instances](docs/screenshots/instances.png) | ✅ captured |
| [Instance detail: workflows + executions](docs/screenshots/instance-detail.png) | ✅ captured |
| Test Lab | ⏳ pending (Milestone 3) |
| Failure debugging view | ⏳ pending (Milestone 4) |
| Recovery review view | ⏳ pending (Milestone 4) |

See [`docs/screenshots/`](docs/screenshots/) for the asset list and capture rules
(real screenshots only, never mockups presented as product).

```mermaid
flowchart LR
    U[Browser<br/>HTMX + templ] -->|HTTP| W
    N[Customer-owned n8n<br/>public API /api/v1] -->|poll metadata| I
    subgraph FG[FlowGuard Go binary]
        W[web] --> A[auth]
        W --> D[domain services]
        A --> S[storage<br/>pgx · sqlc · goose]
        D --> S
        D --> E[evaluator<br/>Go interface · built-ins]
        I[ingestion] --> S
        J[jobs<br/>River] --> S
        D --> O[observability<br/>slog · metrics]
    end
    S --> PG[(PostgreSQL<br/>state · inbox · jobs · audit)]
    E -. optional opt-in .-> L[LLM judge provider<br/>never on the critical path]
```

One Go binary, one PostgreSQL database, no Python runtime, no Redis, no SPA.

## Quick install

Requirements: Docker with Compose v2 (the app container is the supported
deployment), or Go 1.27 + PostgreSQL 17 for local development.

```bash
make env        # .env from .env.example with generated secrets
make up         # build and start app + database
curl -sf http://localhost:8080/healthz && echo ok
```

- `FLOWGUARD_ENCRYPTION_KEY` is required once you store n8n credentials; `make env`
  generates it. Changing it makes stored API keys unreadable (re-enter them).
- The first start applies embedded migrations and creates the owner only when no
  owner exists.
- Configuration reference: [`docs/operations/runbook.md`](docs/operations/runbook.md).

Local development without the app container:

```bash
make db-up      # disposable PostgreSQL on 127.0.0.1:55432
make migrate
make dev        # run FlowGuard on :8080
make check      # fmt + vet + lint + unit + integration gates
```

## First workflow tutorial

1. In n8n, create a key under **Settings → n8n API** with read access to
   workflows and executions (`workflow:read/list`, `execution:read/list`).
2. Make sure n8n is reachable from FlowGuard (same Docker network, or a private
   address; loopback and private ranges are allowed by the SSRF policy while
   metadata/link-local ranges are blocked).
3. Sign in to FlowGuard → **n8n** → fill **Name**, **Base URL**
   (`http://your-n8n:5678`) and the **API key** → **Save instance**.
4. Press **Test connection** (status becomes `connected`) and **Sync now**.
5. Trigger a workflow in n8n, sync again, and open the execution in the instance
   detail page.
6. Attaching a Workflow Contract and running it in the Test Lab arrives in
   Milestone 3; today's evaluator package already implements the deterministic
   assertions it will use.

## Core features

**Available now**

- Register n8n instances with API keys encrypted at rest (AES-256-GCM, bound to
  the instance ID) and never displayed again.
- Workflow discovery and inventory (active state, version IDs, presence).
- Execution metadata polling with cursor pagination, overlap windows and
  idempotent storage.
- Connection health classification: `connected`, `auth_failed`, `unreachable`,
  `incompatible`.
- Durable background syncs with River (bounded retries, timeouts, circuit
  breaker in the n8n client).
- Go evaluator interface with JSON Schema, exact, regex and business-rule
  assertions plus an optional LLM-as-judge interface.
- Session auth (bcrypt, hashed opaque sessions), CSRF, login throttling,
  role-based access and an append-only audit trail.
- Hardened single-container deployment with health/readiness/metrics endpoints.

**Planned**

- Workflow Contracts, fixtures and the Test Lab (M3).
- Failure classification, incident diagnosis and reliability monitoring (M4).
- Recovery Assistant with replay-safety classification and human approval (M4).
- Maintenance backlog, cost/outcome reporting and exports (M4+).
- Optional LLM-as-judge provider (M5).

## Architecture and design decisions

- **Modular monolith** in one Go binary (`cmd/flowguard`, `internal/...`) with
  PostgreSQL as the only stateful dependency.
- **Polling-first**: n8n's public API has no push subscription for executions,
  so FlowGuard polls and stores idempotently.
- **Metadata-first evidence**: execution payloads are never fetched by default
  (`includeData=false`), limiting cost and privacy exposure.
- **Fail closed**: no pass on an unevaluable rule, no false success when a
  transaction fails.
- **At-least-once jobs, business-level idempotency**: unique constraints and
  transactions own the invariants, never the queue.

Full details: [`docs/architecture/overview.md`](docs/architecture/overview.md),
[`docs/domain-model.md`](docs/domain-model.md),
[`docs/architecture/data-model.md`](docs/architecture/data-model.md),
[`docs/architecture/fmea.md`](docs/architecture/fmea.md) and the decision records in
[`docs/decisions/`](docs/decisions/).

## Security and data handling

- n8n API keys are encrypted at rest, decrypted only for one operation, and
  never logged or rendered.
- SSRF guard checks the resolved address and the connected address, blocks
  metadata/link-local/multicast, disables environment proxies, caps response
  size and timeouts.
- Session tokens are opaque and stored only as SHA-256 hashes; CSRF uses signed
  double-submit tokens; login is rate-limited; audit rows are append-only.
- Execution data is metadata-first; no payloads are copied by default.
- Security details: [`docs/architecture/security.md`](docs/architecture/security.md),
  [`docs/architecture/threat-model.md`](docs/architecture/threat-model.md).

## Roadmap

| Milestone | Capability | Status |
| --- | --- | --- |
| 1 | Foundation: Go app, templ + HTMX UI, PostgreSQL, auth, deployment, CI | ✅ |
| 2 | n8n integration: instance registration, discovery, execution polling, durable jobs | 🔄 UI + polling + River done; fixtures/demo pending |
| 3 | Test Lab: contracts, fixtures, assertions, regression reports | ⏳ |
| 4 | Reliability: failure classification, diagnosis, recovery, reports | ⏳ |
| 5 | Optional AI evaluation (LLM-as-judge provider) | ⏳ |
| 6 | Distribution: docs, demo environment, release | ⏳ |

Detailed milestones: [`docs/roadmap.md`](docs/roadmap.md) and
[`IMPLEMENTATION_PLAN.md`](IMPLEMENTATION_PLAN.md).

## Contributing

- Go 1.27, `make check` before every push (fmt, vet, lint, unit, PostgreSQL
  integration tests).
- Conventional Commits, one logical change per commit, feature branches, squash
  merge.
- Regenerate templ/sqlc output with `make generate`; never hand-edit generated
  files.
- No secrets in code, tests, logs or commits.
- Open an issue or a draft PR with the problem, the change and the test evidence.

Licensed under Apache-2.0 (see [`LICENSE`](LICENSE)).
