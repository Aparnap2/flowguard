# FlowGuard

**A reliability and maintenance control plane for n8n.**

n8n tells you whether a workflow *executed*. FlowGuard tells you whether the
*business process actually completed correctly* — and what to do when it did not.

FlowGuard is a small, self-hosted Go application that sits next to an existing
n8n installation. It ingests execution evidence durably, verifies outcomes
against business-level **Workflow Contracts**, classifies failures, assesses
replay safety, and keeps an auditable record of every verified outcome.

> Status: **Milestone 1 (Foundation) implemented.** n8n integration lands in
> Milestone 2. See [`docs/ROADMAP.md`](docs/ROADMAP.md).

## Why

An invoice workflow can return HTTP 200 from every node and still write the
invoice to the wrong vendor account. n8n's execution history cannot see that.
The gap between *"the workflow ran"* and *"the business result is correct"* is
where FlowGuard lives.

Two reliability domains matter, and they are not the same:

1. **Workflow reliability** — did the automation perform the correct actions?
2. **Platform reliability** — did n8n execute, persist and recover correctly?

FlowGuard observes both, using only n8n's documented public API, and never
assumes more telemetry than n8n actually exposes.

## What it does (roadmap)

| Milestone | Capability | Status |
| --------- | ---------- | ------ |
| 1 | Foundation: Go app, HTMX dashboard, PostgreSQL, migrations, auth, Docker Compose, health checks | ✅ |
| 2 | n8n integration: public API client, instance registration, workflow discovery, execution polling, durable ingestion | ⏳ |
| 3 | Test Lab: contracts, fixtures, orchestration, assertions, regression reports | ⏳ |
| 4 | Reliability: failure classification, recovery, reconciliation, operational dashboard | ⏳ |
| 5 | AI evaluation (optional Python worker) | ⏳ |
| 6 | Distribution: docs, samples, one-command install, security review, OSS release | ⏳ |

## Stack

Go 1.27 · chi · `html/template` + HTMX · PostgreSQL 17 · pgx · sqlc · goose ·
River (M2) · `log/slog` · Docker Compose · GitHub Actions.

No Kafka. No Temporal. No Redis. No Kubernetes. No SPA. One binary, one database,
one optional Python evaluator.

## Quick start

```bash
git clone https://github.com/Aparnap2/flowguard.git
cd flowguard

# Generate a session secret and local configuration
make env            # writes .env from .env.example with a random secret
# Edit .env if you want a different bootstrap admin password

make up             # docker compose up -d --build
open http://localhost:8080
```

The first start applies migrations and, if `FLOWGUARD_BOOTSTRAP_ADMIN_EMAIL` and
`FLOWGUARD_BOOTSTRAP_ADMIN_PASSWORD` are set, creates the initial owner account.

Local development (no container for the app):

```bash
make db-up          # disposable PostgreSQL on :55432
make migrate        # apply migrations
make dev            # run the app with live templates
make check          # fmt + vet + lint + unit + integration gates
```

## Documentation

| Document | Contents |
| -------- | -------- |
| [`docs/PRODUCT.md`](docs/PRODUCT.md) | Product thesis, personas, prioritized problems, MVP scope, non-goals |
| [`docs/RESEARCH.md`](docs/RESEARCH.md) | Evidence base: n8n native capabilities vs gaps, issue evidence, open questions |
| [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) | Modular monolith, package boundaries, request flow, invariants |
| [`docs/DOMAIN_MODEL.md`](docs/DOMAIN_MODEL.md) | Entities, business-operation state machine, recovery classes |
| [`docs/DATA_MODEL.md`](docs/DATA_MODEL.md) | Tables, constraints, idempotency, retention, evidence policy |
| [`docs/SECURITY.md`](docs/SECURITY.md) | Authentication, authorization, secrets, hardening |
| [`docs/THREAT_MODEL.md`](docs/THREAT_MODEL.md) | STRIDE analysis, attack surface, residual risk |
| [`docs/RECOVERY.md`](docs/RECOVERY.md) | Failure classification, replay safety, backup/restore, drills |
| [`docs/OPERATIONS.md`](docs/OPERATIONS.md) | Configuration reference, deployment, upgrades, runbooks |
| [`docs/TEST_STRATEGY.md`](docs/TEST_STRATEGY.md) | Test pyramid, fault injection, durability proof |
| [`docs/ROADMAP.md`](docs/ROADMAP.md) | Milestones, deliverables, acceptance criteria |
| [`docs/ADR/`](docs/ADR/) | Architecture decision records |
| [`IMPLEMENTATION_PLAN.md`](IMPLEMENTATION_PLAN.md) | Task-level delivery plan and status |
| [`openspec/`](openspec/) | Capability specs and change proposals |

## Design principles

Low resource consumption · fault tolerance · data integrity · maintainability ·
least-privilege security · observability · recoverability · simplicity ·
portability.

Low footprint does not mean fewer safeguards — it means choosing infrastructure
that provides the safeguards without unnecessary operational overhead.

## License

Apache-2.0 (see `LICENSE`).
