# FlowGuard

[![CI](https://github.com/Aparnap2/flowguard/actions/workflows/ci.yml/badge.svg)](https://github.com/Aparnap2/flowguard/actions/workflows/ci.yml)
[![License: Apache 2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.27+-00ADD8?logo=go&logoColor=white)](go.mod)
[![Status: Early Access](https://img.shields.io/badge/status-early--access-amber.svg)](docs/operations/acceptance-audit.md)
[![Docker](https://img.shields.io/badge/Docker-Compose_v2-2496ED?logo=docker&logoColor=white)](deploy/docker-compose.yml)

**Reliability, verification, and safe recovery control plane for [n8n](https://n8n.io).**

n8n tells you whether an execution finished. FlowGuard answers the question that
matters next: **did the business process actually complete correctly?**

FlowGuard connects to your existing, self-hosted n8n through its public API,
persists inbound events durably before acknowledging delivery, correlates
executions into **Business Operations**, verifies outcomes with **Workflow
Contracts** and read-only **External State Verification**, detects cross-system
discrepancies, and provides fail-closed **Recovery** and **Opt-In Compensation**
with an append-only audit trail. It never replaces n8n and never edits your
workflows.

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

## 60-second quick start (Linux · macOS · Windows)

**Linux & macOS (Docker Compose v2):**

```bash
git clone https://github.com/Aparnap2/flowguard.git
cd flowguard
make env      # writes .env with random secrets (mode 0600)
make up       # docker compose --env-file .env -f deploy/docker-compose.yml up -d --build
open http://localhost:8080   # or xdg-open on Linux
```

**Windows (WSL2 recommended, or native PowerShell without `make`):**

```powershell
git clone https://github.com/Aparnap2/flowguard.git
cd flowguard
Copy-Item .env.example .env
# Populate FLOWGUARD_SESSION_SECRET, FLOWGUARD_ENCRYPTION_KEY (64 hex chars), and POSTGRES_PASSWORD
# Full copy-paste PowerShell secret generator: docs/getting-started/installation.md
docker compose --env-file .env -f deploy/docker-compose.yml up -d --build
Start-Process http://localhost:8080
```

> **macOS / Windows Docker note:** When connecting FlowGuard to a local n8n running on your host machine, use `http://host.docker.internal:5678` (not `localhost:5678`). Full platform instructions, upgrades, and production boundaries: [`docs/getting-started/installation.md`](docs/getting-started/installation.md).

Sign in with the bootstrap owner from `.env`
(`FLOWGUARD_BOOTSTRAP_ADMIN_EMAIL` / `FLOWGUARD_BOOTSTRAP_ADMIN_PASSWORD`),
open **n8n**, add your instance URL and an n8n API key, press **Test
connection**, then **Sync now**.

## Screenshots & E2E recording (captured from the running app)

Real screenshots and Playwright screen recording only — never mockups presented
as product. See [`docs/screenshots/`](docs/screenshots/) for capture rules.

- **E2E walkthrough recording (auto-playing preview):**
  ![FlowGuard E2E Walkthrough](docs/demo/flowguard-e2e-walkthrough.gif)
  - Full-resolution video: [`docs/demo/flowguard-e2e-walkthrough.webm`](docs/demo/flowguard-e2e-walkthrough.webm) (recorded via Playwright against live FlowGuard + PostgreSQL 17 + n8n 3.4.3).

### Overview Dashboard (`/`)
![FlowGuard Dashboard](docs/screenshots/dashboard.png)

### Process Explorer — Frequency & Stage Bands (`/process`)
![FlowGuard Process Explorer](docs/screenshots/process-explorer.png)

### Process Explorer — Latency & p95 Bottleneck Bands (`/process?mode=latency`)
![FlowGuard Process Explorer Latency](docs/screenshots/process-explorer-latency.png)

### n8n Instances (`/instances`)
![FlowGuard n8n Instances](docs/screenshots/instances.png)

### Instance Detail — Workflows + Executions (`/instances/{id}`)
![FlowGuard Instance Detail](docs/screenshots/instance-detail.png)

### Event Inbox (`/events`)
![FlowGuard Event Inbox](docs/screenshots/events.png)

### Business Operations Explorer (`/operations`)
![FlowGuard Business Operations](docs/screenshots/operations.png)

### Operation Detail — Waterfall & Evidence Inspector (`/operations/{id}`)
![FlowGuard Operation Detail](docs/screenshots/operation-detail.png)

### Consistency Center (`/consistency`)
![FlowGuard Consistency Center](docs/screenshots/consistency.png)

### Workflow Contracts & Test Lab (`/contracts`)
![FlowGuard Contracts and Test Lab](docs/screenshots/contracts.png)

### Recovery Center (`/recovery`)
![FlowGuard Recovery Center](docs/screenshots/recovery.png)

### Connected self-hosted n8n instance (`:5678`)
![Connected n8n Instance](docs/screenshots/n8n-instance.png)

### n8n Executions (success + error correlated with FlowGuard)
![n8n Executions](docs/screenshots/n8n-executions.png)

### n8n Workflow — Silent Business Failure (`fg-demo-c-silent-business-failure`)
![n8n Silent Business Failure Workflow](docs/screenshots/n8n-workflow-silent-failure.png)

### n8n Workflow — Failure & Recovery (`fg-demo-b-failure-recovery`)
![n8n Failure Recovery Workflow](docs/screenshots/n8n-workflow-failure-recovery.png)

### Complex n8n + Mockoon E2E (`fg-demo-d-retail-fulfillment-mockoon`, 10 nodes)
See full live execution matrix in [`docs/operations/mockoon-n8n-e2e-report.md`](docs/operations/mockoon-n8n-e2e-report.md) and the **4-workflow / 15-scenario failure matrix** (silent empty batch, partial HTTP 429, LLM markdown/empty/invalid/schema-drift, duplicate payment webhook) in [`docs/operations/n8n-multi-workflow-failure-matrix.md`](docs/operations/n8n-multi-workflow-failure-matrix.md).

![n8n Retail Fulfillment Mockoon Workflow](docs/screenshots/n8n-workflow-retail-mockoon.png)
![n8n Mockoon Executions Trace](docs/screenshots/n8n-executions-mockoon.png)
![FlowGuard Synced Mockoon Executions](docs/screenshots/instance-detail-failure-suite.png)

## Architecture

One Go binary, one PostgreSQL 17 database, no Python runtime, no Redis for
FlowGuard, no SPA, and no AI on the recovery or compensation execution path.

```mermaid
flowchart LR
    U[Browser<br/>templ + HTMX 2] -->|HTTP + CSRF| W[web / Operator Console]
    N[Customer-owned n8n<br/>public API /api/v1] -->|poll metadata| N8N[n8n client + SSRF guard]
    E[Inbound Events] -->|persist-before-ack| EV[event_inbox<br/>M3]
    EV -->|FOR UPDATE SKIP LOCKED| CO[correlation adapter<br/>M5]
    CO --> OP[business_operations<br/>M4]
    OP --> CT[contracts + evaluator<br/>Test Lab]
    OP --> VR[external_effects + verifier<br/>M8 read-only]
    VR --> CS[consistency + discrepancies<br/>M9 read-only]
    OP --> RC[recovery + reconciliation<br/>M6 / M7]
    VR --> CP[opt-in compensation<br/>M10]
    W --> AU[auth + RBAC + audit]
    W --> EV
    W --> OP
    W --> CS
    W --> CT
    W --> RC
    N8N --> PG[(PostgreSQL 17<br/>state · inbox · jobs · audit)]
    EV --> PG
    OP --> PG
    CT --> PG
    VR --> PG
    CS --> PG
    RC --> PG
    CP --> PG
```

### Operator traceability flow

```mermaid
flowchart LR
    A[Event Inbox<br/>/events] --> B[Business Operation<br/>/operations/id]
    B --> C[Checkpoints &<br/>n8n Executions]
    C --> D[External Effects<br/>M8 read-only verify]
    D --> E[Consistency Center<br/>/consistency · M9]
    B --> F[Recovery Center<br/>/recovery/id · M7]
    D --> G[Opt-In Compensation<br/>M10]
```

## Available capabilities (M1–M10)

| Milestone | Capability | Status |
| --- | --- | --- |
| **M1** | Foundation: Go 1.27.5, `chi`, `templ` + HTMX 2, PostgreSQL 17 (`pgx`/`sqlc`/`goose`), bcrypt auth, hashed opaque sessions, signed double-submit CSRF, RBAC (`owner`/`admin`/`member`/`viewer`), append-only `audit_events`, `/healthz`, `/readyz`, `/metrics`, Docker Compose, CI | ✅ Verified |
| **M2** | n8n integration: AES-256-GCM secret box, SSRF resolve-then-dial guard, bounded retries + circuit breaker, River periodic sync, `/instances` UI | ✅ Verified (live n8n 3.4.3) |
| **Contracts** | Versioned immutable contracts (`FOR UPDATE` locking), atomic run/result/audit persistence, version-scoped regression baseline, Go `internal/evaluator`, `/contracts` Test Lab UI | ✅ Verified |
| **M3** | Durable Event Ingestion: `event_inbox`, persist-before-ack, `UNIQUE(source, source_instance_id, source_event_id)`, `FOR UPDATE SKIP LOCKED`, exponential backoff + jitter, stale lease recovery, dead-letter reprocess | ✅ Verified |
| **M4** | Business Operation Model: `business_operations`, `operation_events`, `operation_checkpoints`, append-only `operation_transitions`, optimistic locking, honest `EvaluateCompletion` | ✅ Verified |
| **M5** | n8n Execution Integration: `internal/correlation` adapter (`execution.succeeded` → `verifying`, never `verified`; `timeout`/`unknown` → `unknown`) | ✅ Verified |
| **M6** | Recovery & Reconciliation Engine: deterministic fail-closed planner, immutable plans, lease-guarded executor, read-only `checkpoint-evidence/v1` reconciliation scheduler | ✅ Verified |
| **M7** | Recovery Center UI (`/recovery`, `/recovery/{operationID}`) with explicit verification-scope disclosures (ADR 0004) | ✅ Verified |
| **Console** | Operator Console UI: upgraded `/` Overview, `/events` Event Inbox, `/operations` Explorer & timeline, `/consistency` Consistency Center | ✅ Verified |
| **M8** | External State Verification: typed `external_effects`, read-only `Verifier` adapters, `confirmed`/`absent`/`conflicting`/`unknown` (timeout never treated as `absent`) | ✅ Verified |
| **M9** | Cross-System Consistency: immutable `consistency_runs`, `consistency_items` with provenance, configurable freshness, deduplicated fingerprinted discrepancies | ✅ Verified |
| **M10** | Explicit Opt-In Compensation: versioned `compensation_contracts`, irreversible refusal, hash-bound expiring approvals, fail-closed executor, independent post-verification | ✅ Verified |
| **M11** | Bounded Drift Detection: configurable thresholds, deduplicated `drift_findings`, auto-resolution when cleared (`migrations/0010_drift.sql`, `internal/drift`) | ✅ Verified |
| **M12** | Deterministic Failure-Injection Lab: provider simulators with durable side-effect ledgers proving 0 duplicate writes on timeout-after-commit and conflicts (`internal/failurelab`) | ✅ Verified |
| **M13** | Reliability Validation Suite: Process Explorer unit + PostgreSQL integration tests, automated backup & clean restore verification scripts (`scripts/backup-db.sh`, `scripts/restore-verify.sh`), live DB restart recovery drill (`537 ms`), updated E2E recording ([report](docs/operations/m13-reliability-validation.md)) | ✅ Verified |

### Reference demos
- [Retail Fulfillment Demo](testdata/demos/retail-fulfillment/README.md) — models order intake, courier booking, packing video evidence (timeout-after-commit), and accounting reconciliation (conflict).
- n8n fixtures A/B/C/D/E/F/G in `testdata/n8n/` + Mockoon APIs in `testdata/demos/`.

### Honest status & remaining follow-ups
- FlowGuard is ready for **technical showcase and controlled early-access feedback** with non-critical workflows — **not** yet proven as a production-SLA platform.
- Still open: independent external security audit, automated `FLOWGUARD_ENCRYPTION_KEY` rotation, off-host encrypted backup automation, and automated multi-process `SIGKILL` / disk-pressure chaos in CI. See [`docs/operations/acceptance-audit.md`](docs/operations/acceptance-audit.md).

## Local development

```bash
make db-up      # disposable PostgreSQL on 127.0.0.1:55432
make migrate
make dev        # run FlowGuard on :8080
make generate   # regenerate templ + sqlc outputs
make check      # fmt + vet + lint + unit + PostgreSQL integration gates
```

## Documentation

- [Documentation index](docs/README.md)
- [Engineering & OSS acceptance audit](docs/operations/acceptance-audit.md)
- [Recovery & verification scope guide](docs/guides/recovery.md)
- [Verification scope ADR (0004)](docs/engineering-decisions/0004-verification-scope-and-external-ambiguity.md)
- [Roadmap](docs/roadmap.md)
- [Contributing](CONTRIBUTING.md) · [Support](SUPPORT.md) · [Security](SECURITY.md) · [Code of Conduct](CODE_OF_CONDUCT.md) · [Changelog](CHANGELOG.md)
- [Report a bug / request a feature](https://github.com/Aparnap2/flowguard/issues/new/choose)

## License

Apache-2.0 — see [`LICENSE`](LICENSE).
