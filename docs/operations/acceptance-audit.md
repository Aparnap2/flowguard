# FlowGuard — Engineering & OSS Release Acceptance Audit

_Audit date: 2026-12-23 · Branch: `main` · Baseline commit: `857f6f3`_

This document is an **evidence-backed audit** distinguishing what is
**Implemented & Verified**, **Partially Implemented**, and **Not Implemented /
Not Proven**. No production-readiness, SOC 2, or universal reliability claims
are made here.

---

## Executive Summary

- **Latest verification gates (executed across M13 + PR #1 merge `eb4e967` + Mockoon E2E `857f6f3`):**
  - `make fmt`, `make vet`, `golangci-lint`: **PASS — 0 issues**
  - `go test ./... -count=1`: **PASS**
  - `./scripts/test-integration.sh` (`-race`, disposable PostgreSQL 17): **PASS** (`internal/storage` 4.554s, `internal/web` 53.715s, `internal/jobs` 27.876s, `internal/recovery` 1.478s, `internal/reconciliation` 1.478s)
  - Live 10-node n8n 3.4.3 + Mockoon E2E (`docs/operations/mockoon-n8n-e2e-report.md`): **PASS** (5/5 webhook scenarios executed and synced into FlowGuard: `190`–`194`)
  - Live backup/restore drill (`scripts/backup-db.sh` + `scripts/restore-verify.sh`): **PASS** (23/23 core tables matched, `396 ms` local RTO)
  - Live PostgreSQL restart drill (`docker restart flowguard-db-1` → `/readyz`): **PASS** (`537 ms`, zero lost rows)
- **Overall posture:** Ready for **public technical showcase and controlled early-access feedback** with non-critical workflows. **Not yet proven as a production-SLA reliability platform.**

---

## Status Matrix (M1–M13)

| Area | Status | Evidence / Remaining Gap |
| --- | --- | --- |
| M1 Foundation (auth, CSRF, RBAC, audit, health, Compose, CI) | **Implemented & Verified** | `migrations/0001_init.sql`, `internal/auth`, `internal/web`, `.github/workflows/ci.yml` |
| M2 n8n integration (AES-256-GCM, SSRF guard, retries, breaker, River sync) | **Implemented & Verified** | Verified live against n8n 3.4.3 (`docs/operations/mockoon-n8n-e2e-report.md`); inbound HMAC webhook auth not implemented |
| Contracts & Test Lab | **Implemented & Verified** | `migrations/0003_contracts.sql`, `FOR UPDATE` locking, version-scoped regression baseline, `/contracts` UI |
| M3 Durable Event Ingestion | **Implemented & Verified** | `event_inbox`, persist-before-ack, `SKIP LOCKED`, backoff/jitter, stale lease reclaim, `/events` UI |
| M4 Business Operation Model | **Implemented & Verified** | `business_operations`, `operation_transitions`, optimistic locking, `/operations` & `/operations/{id}` UI |
| M5 n8n Execution Correlation | **Implemented & Verified** | `internal/correlation` (`execution.succeeded` → `verifying`, never `verified`) |
| M6 Recovery & Reconciliation Engine | **Implemented & Verified** | Deterministic fail-closed planner, lease-guarded executor, read-only reconciliation |
| M7 Recovery Center UI | **Implemented & Verified** | `/recovery`, `/recovery/{operationID}`, honest scope panel (ADR 0004) |
| M8 External State Verification | **Implemented & Verified (core)** | `migrations/0007_external_effects.sql`, `internal/verification` (`confirmed`/`absent`/`conflicting`/`unknown`); production provider-specific adapters remain deployment/roadmap work |
| M9 Cross-System Consistency | **Implemented & Verified** | `migrations/0008_consistency.sql`, `internal/consistency`, `/consistency` UI |
| M10 Explicit Opt-In Compensation | **Implemented & Verified (core)** | `migrations/0009_compensations.sql`, `internal/compensation` (hash-bound approvals, irreversible refusal, independent post-verification) |
| M11 Bounded Drift Detection | **Implemented & Verified (core)** | `migrations/0010_drift.sql`, `internal/drift` |
| M12 Failure-Injection Lab | **Implemented & Verified (deterministic)** | `internal/failurelab` durable side-effect ledger (`-race`); automated multi-process `SIGKILL` & disk-pressure chaos in CI **not implemented** |
| M13 Reliability Validation Suite | **Implemented & Verified** | `docs/operations/m13-reliability-validation.md`, Process Explorer unit + integration tests, pool-exhaustion & stale-lease chaos tests, backup/restore scripts |
| Process Explorer (`/process`) | **Implemented & Verified** | Jaeger/Langfuse/Temporal linear-band UI with real SQL `LAG()` & `percentile_cont(0.95)`, rework loops, and exact `?from=...&to=...` edge drill-down |
| Live 10-node n8n + Mockoon E2E | **Implemented & Verified** | `testdata/n8n/workflow-d-retail-fulfillment-mockoon.json`, `testdata/demos/retail-fulfillment/mockoon-retail-api.json` |

---

## Still Open / Not Claimed

| Severity | Open Item |
| --- | --- |
| High | Independent external security audit (auth, SSRF, crypto, recovery authorization, tenant/data exposure) |
| High | Branch protection rules + required CI checks on `main` (repository setting) |
| High | Automated multi-process `SIGKILL`, disk-pressure, and sustained load chaos suite in CI |
| Medium | Automated encryption-key rotation workflow (`FLOWGUARD_ENCRYPTION_KEY`) |
| Medium | Production off-host encrypted backup automation & real production-size RPO/RTO measurements |
| Medium | Automated retention/cleanup jobs and dedicated inbox/recovery Prometheus alerting rules |
| Medium | Clean-machine installation test by an external early-access user + tagged `v0.1.0-alpha.1` release |
