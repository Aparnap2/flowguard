# FlowGuard — Engineering & OSS Release Acceptance Audit

_Audit date: 2026-12-21 · Branch: `feat/m2-n8n-integration` · Baseline commit: `972ff8f`_

This document is an **evidence-backed audit** against the 12-part Final Engineering & OSS Release Checklist. It distinguishes what is **Implemented & Verified**, **Partially Implemented**, and **Not Implemented / Planned (M8–M12)**.

No production-readiness, SOC 2, or unverified reliability claims are made here.

---

## Executive Summary

- **Baseline static checks (executed on `972ff8f`):**
  - `make fmt-check`: **PASS**
  - `make vet`: **PASS**
  - `make lint` (`golangci-lint v2.16.0`): **PASS — 0 issues**
  - `go test ./...`: **PASS — all 14 tested packages green**
  - `make test-integration`: **PASS** against disposable PostgreSQL 17 (`internal/storage` 3.077s, `internal/web` 51.713s, `internal/jobs` 27.855s, `internal/recovery` 1.401s, `internal/reconciliation` 1.403s)
- **Overall posture:** Core architecture, durable event ingestion, contract Test Lab, business operation state machine, n8n execution correlation, deterministic fail-closed recovery planner/executor, read-only local-evidence reconciliation, and the honest M7 Recovery Center UI are implemented and verified. External provider state verification (**M8**), cross-system consistency (**M9**), compensation (**M10**), drift detection (**M11**), and full end-to-end provider-simulator failure-injection lab (**M12**) remain open.

---

## Section-by-Section Audit

### 1. Core architecture and correctness
- **PostgreSQL migrations (0001–0006):** Verified (`migrations/*.sql`, embedded goose with advisory lock, `-- +goose Up/Down` blocks).
- **Atomic transactions:** Verified (`s.inTx` across users/audit, contracts/versions/runs/audit, events/reprocess/audit, operations/transitions, recovery/attempts).
- **Persist-before-ack event ingestion:** Verified (`internal/events/service.go`, `internal/storage/store_events.go`).
- **Duplicate deduplication (`UNIQUE (source, source_instance_id, source_event_id)`):** Verified by concurrent integration tests (`store_events_integration_test.go`).
- **Bounded retries + exponential backoff with jitter:** Verified (`internal/events/service.go`).
- **Dead-letter inspection/reprocessing:** Storage & service implemented and tested (`ReprocessDeadLetterEvent`); dedicated Event Inbox UI page **Not Implemented**.
- **Concurrent claiming (`FOR UPDATE SKIP LOCKED`) & stale lease recovery:** Verified (`store_events_integration_test.go`).
- **Optimistic locking on operations:** Verified (`ErrOperationConflict` in `store_operations_integration_test.go`).
- **Immutable contract versions:** Verified (`FOR UPDATE` serialization + rollback tests in `store_contracts_integration_test.go`).
- **Append-only audit history:** Verified (PostgreSQL trigger in `0001_init.sql`).
- **Centralized state transition validation:** Verified (`domain.CanTransition` in `internal/domain/operation.go`).
- **Unknown outcomes never auto-become success:** Verified (`internal/operation`, `internal/correlation`, `internal/recovery`).

### 2. Business operation integrity
- **Implemented & Verified:** Stable `(operation_type, business_key)` + `correlation_id`; event/execution/checkpoint/evidence links; technical execution success moves to `verifying` (never `verified`); explicit `partially_completed` and `unknown` non-terminal states; append-only `operation_transitions`; independent `recovery_attempts` audit records.
- **Gap:** Dedicated Business Operations Explorer UI page (beyond `/recovery`) is **Not Implemented**.

### 3. Recovery and self-healing (L0–L3)
- **Implemented & Verified:** Deterministic `safe` / `conditional` / `unsafe` / `unknown` classification; checkpoint-aware planning; immutable plans; idempotency-key requirement for `conditional`; budgets, backoff, leases; read-only `checkpoint-evidence/v1` reconciliation; human approval with expected version; fail-closed `ErrActionNotRegistered` when no executor is registered; honest M7 scope panel (`docs/engineering-decisions/0004-verification-scope-and-external-ambiguity.md`).
- **Gap:** Provider-specific external state verification adapters (**M8**), cross-system consistency (**M9**), explicit compensation (**M10**), and drift detection (**M11**).

### 4. n8n integration
- **Implemented & Verified:** Public API client (`X-N8N-API-KEY`), AES-256-GCM credential storage, SSRF resolve-then-dial guard, bounded retries (cap 3), `Retry-After`, circuit breaker, River periodic sync (`internal/jobs`), live sync verified against n8n 3.4.3 (`docs/guides/connect-n8n.md`).
- **Gap:** Inbound n8n webhook authentication/HMAC signature endpoint is **Not Implemented** (polling-first by design today). Redis-queue-loss detection for n8n queue mode is **Not Implemented**.

### 5. Security
- **Implemented & Verified:** bcrypt auth, SHA-256 hashed opaque sessions, signed double-submit CSRF, login rate limit, RBAC (`owner`/`admin`/`member`/`viewer`), AES-256-GCM encryption at rest, SSRF guard, parameterized SQL (`pgx`/`sqlc`), `templ` contextual escaping, CSP/security headers, request/payload size limits, append-only audit log.
- **Gap:** Automated API-key rotation workflow and payload redaction pipeline for future full-execution-body ingestion remain open.

### 6. Resource efficiency
- **Implemented & Verified:** Bounded `pgxpool`, River worker concurrency & job timeouts, HTTP client/server timeouts, bounded query limits/pagination (`ListRecoveryQueue` default 50 / max 100), bounded payload/rules/evidence sizes, graceful shutdown.
- **Gap:** Automated retention/cleanup jobs for historical executions/events and load/benchmark measurements on small-resource hardware remain open (**M8/M12**).

### 7. Observability
- **Implemented & Verified:** Structured `slog` logging, request IDs, `/healthz`, `/readyz`, Prometheus-text `/metrics` (HTTP + pool stats).
- **Gap:** Dedicated inbox/recovery/stuck-operation Prometheus metrics and alerting rules are **Not Implemented**.

### 8. Failure-injection testing
- **Implemented & Verified:** Unit + PostgreSQL 17 integration tests covering concurrent duplicates, `SKIP LOCKED` disjoint claims, stale lease reclaim, concurrent version updates (`FOR UPDATE`), optimistic transition conflicts, FK-failure transaction rollback, fail-closed replay, unauthorized/CSRF/stale-plan rejections.
- **Gap:** Multi-process chaos/fault-injection suite (kill `-9` mid-flight, PostgreSQL restart during live traffic, disk pressure, provider timeout-after-commit simulator with durable side-effect ledger) is **Not Implemented** (planned **M12**).

### 9. User experience
- **Implemented & Verified:** Clean Docker Compose stack, `/login`, `/`, `/instances`, `/instances/{id}`, `/contracts`, `/contracts/{id}`, `/contracts/{id}/runs/{runID}`, `/recovery`, `/recovery/{operationID}`, `/users`, `/settings`; templ + HTMX 2, no SPA, empty/error states, honest verification-scope disclosures.
- **Gap:** Dedicated Event Inbox UI (with dead-letter reprocess button) and Business Operations Explorer UI are pending.

### 10. OSS documentation and presentation
- **Implemented:** `README.md`, `LICENSE` (Apache-2.0), `CONTRIBUTING.md`, `SECURITY.md`, `CODE_OF_CONDUCT.md`, `CHANGELOG.md`, `docs/README.md`, `docs/roadmap.md`, `docs/guides/*`, `docs/architecture/*`, `docs/engineering-decisions/0001–0004`, `docs/diagrams/README.md`, real screenshots (`dashboard.png`, `instances.png`, `instance-detail.png`).
- **Gap:** Screenshots for `/contracts` and `/recovery`, plus recorded end-to-end demo video with captions.

### 11. Release engineering
- **Implemented:** Multi-stage distroless non-root `deploy/Dockerfile`, `deploy/docker-compose.yml`, health/readiness checks, startup config validation, `.github/workflows/ci.yml` (`lint`, `codegen` drift check, `build` + Docker build, `unit` with `-race`, `integration` with PostgreSQL 17).
- **Gap:** Tagged release workflow, published container images, automated backup/restore drill evidence, and full clean-machine install verification by a third party.

---

## Prioritized Release-Blocking Gaps

| Severity | Gap | Area |
| --- | --- | --- |
| High | External state verification contracts & read-only provider adapters (timeout-after-commit ambiguity) | M8 |
| High | Automated end-to-end failure-injection lab with durable provider side-effect ledger | M12 |
| Medium | Dedicated Event Inbox UI (dead-letter inspection + manual reprocess) and Operations Explorer UI | M7 follow-up |
| Medium | Automated retention/cleanup jobs and inbox/recovery Prometheus metrics | Observability / Ops |
| Medium | Backup/restore drill evidence and API-key rotation workflow | Operations / Security |
| Low | Screenshots for Test Lab & Recovery Center + demo recording | OSS presentation |
