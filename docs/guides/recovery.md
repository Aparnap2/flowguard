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
