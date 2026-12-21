# FlowGuard — Recovery & Reliability Engineering

> A trustworthy monitoring tool that loses its own events is worse than no
> monitoring tool.

## 1. Guarantees we make (and do not make)

**We do not promise exactly-once execution across distributed systems.**
Transport and job processing are at-least-once. What we do guarantee:

1. No acknowledged ingestion is lost across a process restart (durable inbox,
   commit-before-ack).
2. Duplicate deliveries never produce duplicate business state transitions
   (unique constraints + conditional updates).
3. Retries are bounded (attempts + elapsed time) and end in an explicit terminal
   state with manual reprocessing available.
4. `unknown` outcomes are never auto-converted into `failed`.
5. Every recovery attempt has a precondition, authorization, audit event and
   postcondition verification.

## 2. Ingestion protocol (M2)

```
1. Authenticate the source (API key → instance).
2. Validate the event schema and bound its size.
3. Assign a stable deduplication key
   (source_instance_id, external_execution_id, event_type, dedupe_key).
4. INSERT ... ON CONFLICT DO NOTHING inside a transaction.
5. COMMIT.
6. Return 2xx.
7. Process asynchronously (River job).
```

If step 4/5 fails (database unavailable), respond `503` and **do not
acknowledge**. The source must retry. Duplicates are harmless by construction.

## 3. Failure classification and behaviour

| Failure | Behaviour | Terminal? |
| --- | --- | --- |
| Network timeout | Exponential backoff + jitter | After max attempts |
| HTTP 429 | Respect `Retry-After`, then backoff | After max elapsed |
| HTTP 5xx | Bounded retry | After max attempts |
| HTTP 401/403 | Pause integration, alert; no retry loop | Yes (until credential fixed) |
| Invalid schema | Quarantine event | Yes (manual review) |
| Unknown workflow | Mark unresolved, reconcile later | No (reconciliation) |
| Database unavailable | Refuse ingestion / readiness fails | No (automatic recovery) |
| Poison message (repeated panic) | Move to `job_failures`, alert | Yes (manual) |

Defaults: max 5 attempts, max elapsed 15 minutes, jitter 0–20%, per-integration
concurrency limit. All configurable; see `docs/operations/runbook.md`.

## 4. Crash recovery

**Scenario:** the process is killed after an event is persisted but before
processing completes.

- The inbox row survives (committed).
- On restart, the job scheduler claims unprocessed rows.
- Processing is idempotent: state transitions are conditional
  (`UPDATE … WHERE state = expected`) and destination effects are deduplicated
  by business key.
- Result: the event is processed exactly once **at the business-state level**.

This is proven by an automated test (see `docs/test-strategy.md` §4).

## 5. Replay safety

Production replay is never automatic. Before any replay:

1. Classify: `safe` / `conditional` / `unsafe` / `unknown`.
2. Require a business-operation key and destination evidence.
3. For `unsafe` and `unknown`, block automated replay; require human approval.
4. Record the decision and the approver in the audit log.
5. Verify the postcondition; a replay that executes but is not verified is not a
   successful recovery.

## 6. Backup & restore

| Item | Policy |
| --- | --- |
| Backup method | `pg_dump -Fc` (or physical base backup + WAL for larger installs) |
| Schedule | Daily full; retention 14 days (configurable) |
| Encryption | Age/GPG or storage-level encryption; key held outside the backup |
| Verification | Automated restore into a scratch database; row-count + schema checksum |
| RPO | ≤ 24 h default (documented; operator can lower with WAL archiving) |
| RTO | ≤ 1 h for a single-node Compose deployment |
| Drill cadence | Monthly; result recorded in the ops log |

A backup is **not** considered valid until a restore has succeeded. The drill
script (`scripts/restore-drill.sh`, M6) restores the latest backup, runs
migrations idempotently, and verifies core tables.

## 7. Migration safety

- Migrations are forward-only in production; each migration runs in a
  transaction and takes an advisory lock.
- Destructive changes are split: expand → backfill → contract across releases.
- Rollback procedure: restore from backup or apply a compensating forward
  migration. Down migrations are provided where safe but are not the production
  rollback strategy.
- The app refuses to start if the database schema is newer than the binary
  (prevents silent downgrade corruption).

## 8. Graceful degradation

| Dependency down | Effect |
| --- | --- |
| n8n unreachable | Polling pauses, integration marked degraded, dashboard still works |
| Optional LLM judge unavailable (M5) | AI-assisted judgement skipped; deterministic contracts still enforced |
| Database down | Readiness fails, ingestion refuses (fail closed), process retries connection |
| Disk full | Writes fail closed; health degraded; alert |

## 9. Recovery runbook (operator)

1. Confirm scope: is it FlowGuard, PostgreSQL, n8n, or a dependency?
2. Check `/healthz` (process) and `/readyz` (database).
3. Check logs by `request_id` and integration status page.
4. If database is down: restore service; FlowGuard reconnects automatically.
5. If ingestion is paused: verify credentials, resume integration, reconcile
   missed executions.
6. If a job is terminally failed: inspect `job_failures`, fix the cause, then
   reprocess explicitly (never automatically).
7. Record the incident and the actions taken in the audit log.

## 10. Recovery and reconciliation engine (M6)

M6 adds deterministic, fail-closed recovery planning and bounded read-only
reconciliation. No AI/LLM is on the recovery path, and the planner is strictly
separated from execution. See the ADRs in `docs/engineering-decisions/` for the
rationale behind these boundaries.

### Safety classification and planning

`internal/recovery` classifies an operation from its durable state, checkpoint
status/replay-safety/evidence, and contract validity. Missing, unrecognised or
contradictory evidence resolves to `unknown`; it never resolves to `safe`.

| Safety | Meaning | Planned action |
| --- | --- | --- |
| `safe` | replay has no unverified external side effect (or none started) | `resume_from_checkpoint`, `retry_idempotent_step`, or `wait_for_dependency` |
| `conditional` | replay needs a verified idempotency key and approval | `require_human_approval` |
| `unsafe` | an irreversible/verified effect is already confirmed | `manual_intervention` |
| `unknown` | state or evidence is ambiguous/insufficient | `reconcile_external_state` |
| terminal operation | already verified/failed/rejected | `reject_recovery` |

Plans are immutable snapshots pinned to operation version, contract version,
policy version, and content hash. A plan has a bounded TTL (default 15 min) and
expires rather than executing late. Only one live plan may exist per operation.

### Guarded execution

`internal/recovery/service.go` executes only approved, unexpired plans whose
operation version and re-classified decision still match the pinned hash.

- Replay actions require a registered executor; the default registry is empty,
  so replay fails closed (`action not registered`) until an executor is
  explicitly wired.
- `conditional` plans additionally require a caller-supplied idempotency key.
- `reconcile_external_state` delegates to the read-only reconciler.
- Each attempt has its own durable identity, request key, lease owner/expiry,
  and bounded retry budget (default 5 total, 3 per action). Expired leases are
  abandoned, remain in history, and still consume budget.
- Success is recorded only after an independent postcondition check; executor
  errors, timeouts, and failed verifications are recorded as failed attempts.
- Attempt history, terminal rows, and plan content are protected by PostgreSQL
  triggers; deletion is rejected. Original operation history is never
  overwritten.

Operator meaning for failures: `plan is stale` means state or evidence changed
after planning; re-run dry-run and create a new plan. `plan is not approved`
requires approval; an expired plan requires a fresh plan. A failed plan is
terminal; create a replacement plan if the budget allows. `recovery attempt
already in progress` means another worker owns the lease.

### Reconciliation

`internal/reconciliation` is read-only by default and reports one of
`verified`, `mismatch`, `inconclusive`, or `unavailable`. Inconclusive,
unavailable, mismatch, and unknown outcomes never transition an operation to
success or failure; only an independently verified strategy outcome may apply a
guarded transition to `verified`.

The built-in `checkpoint-evidence/v1` strategy supports `n8n.*` operation types
and requires every checkpoint to be completed with evidence before returning
`verified`. It performs no external calls; missing checkpoints or errors yield
inconclusive/unavailable. Evidence documents are bounded to 64 KiB, attempts
default to max 3 with backoff, max duration 30 min, and total batch size 25.
The River periodic job `reconciliation.scan` runs every 2 minutes by default
(disable by constructing the client without a scanner via `jobs.New`).

### Persistence and operational limits

Migration `0006_recovery_attempts.sql` adds `recovery_plans`,
`recovery_attempts`, and `reconciliation_attempts` with partial unique indexes
for one active plan/attempt/reconciliation per operation, unique request keys,
and append-only/immutability triggers. Audit events are written in the same
transaction as plan/attempt changes.

Out of scope for M6 (later milestones): Recovery Center UI, circuit breakers,
compensation/drift detection/release workflows, and any automatic replay
executor. Nor is reconciliation a guarantee that external systems are reachable
or that unregistered operation types can be verified.

## 11. Recovery Center UI (M7)

The Recovery Center is a server-rendered operator interface backed only by the
M6 services (no direct writes to recovery tables).

### Routes and permissions

| Route | Method | Role | Behaviour |
| --- | --- | --- | --- |
| `/recovery` | GET | authenticated | Bounded queue (default 50, max 100, deterministic order by latest update), optional exact state filter; default hides `verified` operations |
| `/recovery/{operationID}` | GET | authenticated | Operation identity/state/version, classification, checkpoints, plans, attempts, reconciliation history, transitions, and verification scope |
| `/recovery/{operationID}/dry-run` | POST | authenticated | Read-only classification preview; persists nothing |
| `/recovery/{operationID}/plans` | POST | owner, admin | Create one immutable plan through M6 planning; enforces one-active-plan |
| `/recovery/{operationID}/plans/{planID}/approve` | POST | owner, admin | Approve with hidden `expected_version`; optimistic-locked |
| `/recovery/{operationID}/plans/{planID}/execute` | POST | owner, admin | Execute an approved, unexpired plan with request key; conditional plans require a non-empty caller idempotency key |
| `/recovery/{operationID}/reconcile` | POST | owner, admin | Trigger bounded read-only reconciliation |

All POSTs require the existing CSRF protection. `member` and `viewer` have
read-only access; hiding controls in HTML is not an authorization control.
Every handler verifies that a referenced plan belongs to the route operation and
derives actor metadata (`UserID`, name, IP, request ID) from the authenticated
session for M6 audit events.

### Error presentation

Safe, actionable messages are shown for stale plan/version, expired plan,
policy mismatch, in-progress/lease conflict, request-key conflict, backoff,
budget exhaustion, deadline exceeded, not-reconcilable, conditional key
required, action not registered, postcondition failure, and unknown
operation/plan. Internal errors are logged without recovery secrets and render a
generic message. Mutations use POST/redirect/flash. Evidence and history are
bounded and escaped; the UI redacts common secret keys before display.

### Verification scope and operational limits

The UI deliberately distinguishes recorded local evidence from external truth:

- Classification and planning use durable checkpoints/evidence stored by
  FlowGuard and do not query external providers.
- The built-in `checkpoint-evidence/v1` reconciliation strategy verifies that
  recorded checkpoints are completed with evidence. Its `verified` outcome is
  local evidence verification, not independent proof that an external provider
  completed the business action.
- A timeout or ambiguous external outcome is never treated as a definite
  failure. The UI instructs operators to verify the provider directly using its
  idempotency key/transaction lookup before manual action.
- Replay execution remains fail-closed: production wiring registers no replay
  executor by default. Attempting to execute a replay plan without an executor
  returns a safe `422` and never claims success.
- External state verification adapters (M8), cross-system consistency (M9),
  compensation (M10), and drift detection (M11) are not implemented in M7. The
  detail page states this explicitly.

Known M7 limits: no external provider calls, no cross-system expected/observed
comparison, no drift monitoring, no compensation, no JSON API, single-tenant
authorization only, and no alerting/email/webhooks.
