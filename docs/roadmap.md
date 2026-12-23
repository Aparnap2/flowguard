# FlowGuard — Roadmap

FlowGuard is a reliability layer around existing automation, not a workflow
builder or a second orchestration engine. n8n is the first integration; the core
(business operations, checkpoints, evidence, recovery planning, reconciliation,
and audit) is provider-agnostic.

Milestones are sequential. A milestone is not complete without executable
evidence (tests, logs, or a recorded experiment). Passing tests alone is not
proof of real-world behavior: the release-acceptance exercise and failure-
injection laboratory are prerequisites before expanding feature scope.

## Delivered baseline (M1–M13)

| Milestone | Capability | Status |
| --- | --- | --- |
| M1 | Foundation: Go binary, PostgreSQL, auth/CSRF/roles, audit, templ + HTMX shell, Docker Compose, CI | ✅ |
| M2 | n8n integration: encrypted instances, public-API client, SSRF guard, workflow/execution sync, River jobs | ✅ (live n8n 3.4.3) |
| M3 | Workflow contracts & deterministic evaluator (JSON Schema, exact, regex, business rules) + durable `event_inbox` | ✅ |
| M4 | Business operations, checkpoints, central state machine, evidence, correlation IDs | ✅ |
| M5 | n8n execution → business-operation lifecycle correlation adapter | ✅ |
| M6 | Recovery & reconciliation engine: fail-closed classification, immutable expiring plans, guarded execution, leases/budgets, read-only bounded reconciliation | ✅ |
| M7 | Recovery Center operator UI + Operator Console (`/`, `/events`, `/operations`, `/consistency`, `/process`) | ✅ |
| M8 | External State Verification (`migrations/0007_external_effects.sql`, `internal/verification`) | ✅ (core) |
| M9 | Cross-System Consistency (`migrations/0008_consistency.sql`, `internal/consistency`, `/consistency` UI) | ✅ |
| M10 | Explicit Opt-In Compensation (`migrations/0009_compensations.sql`, `internal/compensation`) | ✅ (core; no dedicated web UI yet) |
| M11 | Bounded Drift Detection (`migrations/0010_drift.sql`, `internal/drift`) | ✅ (core; no dedicated web UI yet) |
| M12 | Deterministic Failure-Injection Lab (`internal/failurelab`) + live 4-workflow / 15-scenario n8n + Mockoon E2E | ✅ (deterministic + Mockoon) |
| M13 | Reliability Validation Suite (Process Explorer tests, pool-exhaustion & stale-lease chaos tests, backup/restore scripts, DB restart drill) | ✅ |

M7 explicitly exposes verification scope: classification and the built-in
`checkpoint-evidence/v1` reconciliation use local recorded evidence and do not
query external providers. See
[`docs/engineering-decisions/0004-verification-scope-and-external-ambiguity.md`](engineering-decisions/0004-verification-scope-and-external-ambiguity.md).

## Post-alpha open items (not yet built)

- **PRD Module 5 — Maintenance & Economics:** `cost_per_verified_outcome`, rework cost estimates, maintenance backlog, and weekly report export.
- **Dedicated web UIs** for M10 Compensation (`/compensations`) and M11 Drift Detection (`/drift`) — domain/storage/service layers are implemented and tested today.
- **Reliability Monitor extras:** missing-error-handler detection across n8n workflows and automated retry-storm trend alerting.
- **Document-processing integrity** (PRD §4.6: binary size/MIME/checksum verification).
- **Operations & Security:** independent external security audit, automated `FLOWGUARD_ENCRYPTION_KEY` rotation, off-host encrypted backup automation, automated retention/cleanup jobs, and multi-process `SIGKILL`/disk-pressure chaos in CI.

## Earlier design specifications (historical reference)

These milestone scopes informed the implemented M8–M13 layers above. Each
keeps deterministic safety rules authoritative and preserves the M6/M7
fail-closed invariants.

### M8 — External State Verification

**Problem:** a provider call can time out after committing. The local timeout
does not prove failure, and local checkpoint evidence does not prove provider
state.

**Scope (start with contracts, not ad hoc adapters):**

- Typed external-effect/verification contract: provider/system identity,
  external transaction identifier, idempotency key, read-only lookup/verify
  operation, expected observed state, bounded timeout and result.
- Provider adapters that perform read-only state verification; no side effects
  in verification.
- Explicit handling for providers without reliable idempotency/lookup; such
  outcomes remain `unknown`/`inconclusive` with human intervention.
- Read-after-write verification and ambiguous transaction handling integrated
  with reconciliation strategies (without weakening M6 semantics).
- Failure-lab simulators proving timeout-after-commit and contradictory
  provider evidence never become false success.

### M9 — Cross-System Consistency

**Problem:** a business operation spans CRM, payment, ERP, email, etc. Knowing
one system or one checkpoint is not enough.

**Scope:**

- Cross-system checkpoints and expected side effects per system/dependency.
- Expected-vs-observed state comparison across systems.
- Missing-side-effect and duplicate-side-effect detection.
- Dependency-aware recovery and explicit partial completion.
- Consistency assessment driven by M8 verification contracts; bounded reads.

### M10 — Compensation Engine

**Problem:** retrying is sometimes wrong; releasing a reservation or issuing a
credit may be the correct recovery.

**Scope:**

- Explicit compensation definitions and preconditions (never generic automatic
  rollback).
- Compensation idempotency, execution history, and post-compensation
  verification.
- Human approval for irreversible or high-risk actions.
- Preserve partial state and history when compensation fails halfway.

### M11 — Drift Detection

**Problem:** an operation verified at T0 may drift when a downstream system is
changed later.

**Scope:**

- Separate execution verification, business-outcome verification, and ongoing
  state consistency.
- Optional, configurable, resource-bounded periodic snapshots/checks; no
  mandatory continuous polling.
- Bounded reconciliation and explicit drift findings; no silent state
  overwrites.

### M12 — Resilience and Compatibility

**Scope:**

- Failure-injection/chaos suite across dependencies, crashes, restarts, disk
  pressure, duplicate/out-of-order events, and provider ambiguity.
- Measured duplicate-side-effect rate, false-success rate (target zero in the
  tested failure model), recovery success rate, MTTR, and resource overhead.
- n8n version compatibility matrix and upgrade safety.
- Resource profiling, retention, and operational documentation.

## Explicit non-goals

- Autonomous AI agents that fix arbitrary workflows or bypass deterministic
  safety checks.
- A workflow builder or second orchestration engine.
- A plugin ecosystem before the core is proven.
- Automatic retries for unknown side effects or generic automatic rollback.
- Distributed microservices or Kubernetes as a prerequisite for self-hosting.
- Continuous polling everywhere.
