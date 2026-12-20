# FlowGuard — Roadmap

Milestones are sequential. Each has a deliverable and acceptance criteria; a
milestone is not "done" until its criteria have evidence (tests, logs, recorded
experiment).

## Milestone 1 — Foundation ✅

Go application, HTMX dashboard, PostgreSQL, migrations, configuration,
authentication, Docker Compose, health checks.

**Deliverable:** a clean, self-hosted application.

Acceptance criteria:

- [x] Single Go binary serving dashboard, login, health and metrics.
- [x] PostgreSQL via pgx with embedded goose migrations.
- [x] Session auth with bcrypt, CSRF, rate limiting, audit log.
- [x] Bootstrap owner from environment on first start.
- [x] Docker Compose (app + PostgreSQL) with healthchecks, non-root, read-only
      rootfs, named volume.
- [x] `/healthz`, `/readyz`, `/metrics`.
- [x] Unit + PostgreSQL integration tests; CI workflow.
- [x] Engineering documentation set and ADRs.

## Milestone 2 — n8n integration ⏳

Public API client, instance registration, workflow discovery, execution polling,
durable ingestion.

**Deliverable:** reliably observe an existing n8n instance.

Acceptance criteria:

- [ ] Technical spike against a real n8n instance recorded in `docs/research.md`
      (available fields, pagination, statuses, rate limits, error codes).
- [ ] Versioned n8n adapter using only the documented public API.
- [ ] Instance registration with encrypted API keys (AES-256-GCM), SSRF guards.
- [ ] Workflow/version discovery with content hashing.
- [ ] Execution polling with incremental cursors and reconciliation.
- [ ] Durable inbox with dedupe constraint; commit-before-ack.
- [ ] River jobs with bounded retries and terminal failure table.
- [ ] Durability test (crash after persist, process exactly once).
- [ ] Fault-injection tests (outage, 429, 5xx, malformed payload).

## Milestone 3 — Test Lab ⏳

Test-case management, input fixtures, execution orchestration, schema validation,
assertions, regression reports.

**Deliverable:** users can test a real workflow against stored test cases.

Acceptance criteria:

- [ ] Contract CRUD with immutable versions.
- [ ] JSON Schema input/output validation.
- [ ] Fixtures and test suites.
- [ ] Orchestrated test runs with timeouts and bounded concurrency.
- [ ] Assertions (schema, invariants, downstream effects).
- [ ] Regression reports and comparison against previous run.
- [ ] Deployment records tying a test run to a workflow version.

## Milestone 4 — Reliability ⏳

Failure classification, recovery, alerting, reconciliation, execution
comparisons, operational dashboard.

**Deliverable:** useful production visibility.

Acceptance criteria:

- [ ] Failure taxonomy and classification from execution evidence.
- [ ] Stuck/slow execution detection; retry amplification detection.
- [ ] Integration health tracking.
- [ ] Business operations and checkpoints (partial completion).
- [ ] Replay safety assessment.
- [ ] Recovery plans with precondition/authorization/audit/postcondition.
- [ ] Alerts (email/webhook) and weekly report.
- [ ] OpenTelemetry traces/metrics across FlowGuard and the n8n adapter.

## Milestone 5 — AI evaluation ⏳

Optional LLM-as-judge provider, semantic assertions, quality reports.

**Deliverable:** agent-specific quality testing that never becomes a runtime requirement.

Acceptance criteria:

- [ ] Go `Judge` interface with a bounded request/verdict payload.
- [ ] Bounded payloads/timeouts/budgets; redaction before any outbound call.
- [ ] LLM-as-judge, embedding similarity, statistical scoring.
- [ ] Graceful degradation when the judge provider is unavailable.
- [ ] Core functionality proven to work without any external AI provider.

## Milestone 6 — Distribution ⏳

Documentation, sample workflows, one-command installation, demo environment,
security review, public OSS release.

Acceptance criteria:

- [ ] One-command install verified on a clean machine.
- [ ] Demo environment and sample workflows.
- [ ] Backup/restore drill script and recorded drill.
- [ ] Security review against `docs/architecture/threat-model.md`.
- [ ] Published benchmarks with hardware profile.
- [ ] Release notes and versioned image.

## Sequencing rule

Do not build all modules simultaneously. Validate the n8n integration
experimentally **before** building the test engine: the biggest risk is assuming
n8n exposes more execution telemetry than its supported interfaces do.
