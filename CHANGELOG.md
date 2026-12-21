# Changelog

All notable changes to FlowGuard are documented in this file.
This project is pre-1.0 and tracks progress by milestone on `feat/m2-n8n-integration`.

## [Unreleased] — Milestones M1–M7

### Added
- **M1 — Foundation**: Go 1.27.5 + `chi` + `templ`/HTMX 2 + PostgreSQL 17 (`pgx`/`sqlc`/`goose`), bcrypt auth, opaque hashed sessions, signed double-submit CSRF, login rate limiting, append-only `audit_events` trigger, RBAC (`owner`/`admin`/`member`/`viewer`), `/healthz`, `/readyz`, `/metrics`, graceful shutdown, hardened multi-stage Dockerfile/Compose, GitHub Actions CI.
- **M2 — n8n Integration**: AES-256-GCM secret box (`internal/secret`), SSRF-guarded n8n public API client with bounded retries and circuit breaker (`internal/n8n`), River periodic sync jobs (`internal/jobs`), `/instances` and `/instances/{id}` UI (`migrations/0002_n8n_instances.sql`).
- **Contract & Test Lab (hardened)**: versioned immutable contracts (`migrations/0003_contracts.sql`), `FOR UPDATE` version locking, atomic run/result/audit persistence, version-scoped deterministic regression baseline, Go `internal/evaluator` (`schema`, `exact`, `regex`, `business_rule`, optional `llm_judge`), size/JSON bounds, `/contracts` Test Lab UI with role/CSRF/ID-manipulation tests.
- **M3 — Durable Event Ingestion**: `event_inbox` (`migrations/0004_event_inbox.sql`), persist-before-ack, `UNIQUE(source, source_instance_id, source_event_id)` deduplication, `FOR UPDATE SKIP LOCKED` claiming, lease-checked transitions, exponential backoff with jitter, stale lease recovery, dead-letter reprocessing with audit.
- **M4 — Business Operation Model**: `business_operations`, `operation_events`, `operation_checkpoints`, append-only `operation_transitions` (`migrations/0005_business_operations.sql`), centralized `CanTransition` state machine, optimistic locking (`ErrOperationConflict`), honest `EvaluateCompletion` classification.
- **M5 — n8n Execution Integration**: `internal/correlation` adapter mapping `execution.{started,succeeded,failed,cancelled,timeout,unknown}` to business operations without conflating technical execution success with verified business outcomes.
- **M6 — Recovery & Reconciliation Engine**: `migrations/0006_recovery_attempts.sql`, deterministic fail-closed planner/classifier, immutable plans, lease-guarded executor, postcondition checks, read-only `checkpoint-evidence/v1` reconciliation scheduler (`internal/recovery`, `internal/reconciliation`, `internal/jobs`).
- **M7 — Recovery Center Operator UI**: `/recovery` bounded queue, `/recovery/{operationID}` detail, dry-run preview, plan creation, optimistic-locked approval, guarded execution, read-only reconciliation, explicit verification-scope disclosures and next-step guidance (`docs/engineering-decisions/0004-verification-scope-and-external-ambiguity.md`).
- **OSS Community Files**: `CONTRIBUTING.md`, `SECURITY.md`, `CODE_OF_CONDUCT.md`, `CHANGELOG.md`, and evidence-backed acceptance audit.

### Known Limitations (Planned M8–M12)
- External provider state verification (read-only adapters, idempotency lookup, timeout-after-commit resolution) is not yet implemented (**M8**).
- Cross-system expected-vs-observed consistency checks are not yet implemented (**M9**).
- Compensation workflows (**M10**), ongoing drift detection (**M11**), and full end-to-end provider-simulator failure-injection lab (**M12**) are not yet implemented.
- Dedicated UI pages for the event inbox and business operation explorer beyond the Recovery Center are pending.
