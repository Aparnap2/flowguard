# Failure Readiness & Resilience

_Status: engineering requirement (2026-12-20). Items marked ✅ have code and
tests in the repository; everything else is a target, not a claim._

FlowGuard is a reliability product, so its own failure behaviour is part of the
product. The guiding principle:

> **FlowGuard must remain safe, observable, recoverable and predictable when
> its own components fail.** A reliability product that becomes unreliable
> during an incident is a liability.

Separate responsibilities so one failure cannot erase another's result:

```
n8n instance ──► event ingestion ──► PostgreSQL (durable) ──► River jobs ──► workers ──► analysis
                                             │
                                             └──► FlowGuard UI (reads committed state)
```

A worker crash must not erase an acknowledged event. An n8n outage must not
prevent operators from inspecting already-stored incidents.

## 1. Failure scenarios to design for

| Component | Possible failure | Required behaviour |
| --- | --- | --- |
| FlowGuard API | Crash or restart | Recover without losing committed state |
| PostgreSQL | Unavailable | Fail safely; no false success |
| DB connection pool | Exhaustion | Bound requests, return controlled errors |
| River workers | Crash or restart | Recover pending jobs |
| n8n | Unavailable | Mark integration degraded; retry safely |
| n8n API | Timeout or 429 | Backoff and bounded retries |
| Network | Intermittent | Avoid duplicate processing |
| Webhooks | Duplicate delivery | Deduplicate events |
| Webhooks | Out-of-order delivery | Handle ordering explicitly |
| Storage | Disk full | Alert and protect existing data |
| Credentials | Expired or revoked | Surface actionable integration errors |
| Configuration | Invalid settings | Fail fast with clear diagnostics |
| Deployment | New version breaks migration | Support safe rollback |
| Monitoring | Alert delivery fails | Retain incident locally and retry |
| Clock | Drift | Do not rely on local timestamps alone |
| External API | Partial success | Verify destination state before replay |

## 2. Application resilience

- ✅ Graceful shutdown on SIGTERM/SIGINT (`cmd/flowguard/serve.go`).
- ✅ Stop accepting new requests on shutdown; drain within a deadline.
- ⏳ Background jobs stop cleanly and unfinished jobs recover after restart
  (arrives with River).
- ✅ Bounded concurrency and request timeouts (HTTP server timeouts, per-op
  n8n timeouts).
- ✅ Connection pool limits and request body limits (`FLOWGUARD_DB_MAX_CONNS`,
  `FLOWGUARD_MAX_BODY_BYTES`).
- ⏳ Bounded queues and backpressure (with River).
- ✅ Panic recovery at the HTTP boundary (`observability.Recoverer`).
- ⏳ Panic recovery at worker boundaries.
- ✅ Liveness vs readiness separated (`/healthz` vs `/readyz`).
- ⏳ Degraded-service status surface beyond instance status rows.

## 3. Database resilience

- ✅ Connection failure handling (startup fails fast; readiness reports it).
- ⏳ Connection retry with exponential backoff and jitter at startup.
- ✅ Pool monitoring (`/metrics` pool gauges; `PoolStats`).
- ✅ Explicit transaction boundaries (`storage.Store.inTx`).
- ✅ Idempotent writes (upserts keyed by `(instance_id, external_id)`).
- ✅ Unique constraints for deduplication (sessions, users, n8n resources).
- ✅ Schema-version guard rejects a database newer than the binary.
- ⏳ Deadlock/serialization retry policy.
- ⏳ Migration-failure runbook (partially in `docs/operations/runbook.md`).
- ⏳ Tests: restart during writes, database restart with active workers,
  disk-full behaviour.
- ⏳ Backup/restore drill and documented RPO/RTO.
- ✅ Never report an operation as persisted when its transaction failed
  (handlers only redirect after a committed store call).

## 4. Job and event processing resilience

At-least-once delivery is assumed; business-level exactly-once is a domain
responsibility, never a queue guarantee.

- ✅ Idempotent persistence (unique keys + upsert).
- ✅ Event deduplication keys in PostgreSQL.
- ⏳ Retry policy per job type, max attempts, exponential backoff with jitter.
- ⏳ Retry classification (transient vs permanent).
- ⏳ Dead-letter / terminal-failure handling and manual reprocessing.
- ⏳ Job timeouts, heartbeat/stale-job detection.
- ⏳ Prevent concurrent processing of the same business operation.
- ✅ Preserve original event identity across retries (`external_id`).
- ⏳ Record every processing attempt.

## 5. n8n integration resilience

- ✅ Detect connectivity loss and classify as `unreachable`.
- ✅ Detect authentication failure (`auth_failed`) and API incompatibility
  (`incompatible`).
- ✅ Detect rate limiting (429 retried honouring `Retry-After` up to a cap).
- ✅ Detect timeouts (per-operation timeout) and malformed responses (decode
  error, bounded body size).
- ✅ Bounded retries (hard cap 3) and a circuit breaker.
- ⏳ Exponential backoff **with jitter** (current backoff is deterministic).
- ✅ Avoid retry storms (breaker opens after repeated failures).
- ✅ Resume polling after recovery (half-open probe).
- ✅ Track last successful synchronization (`last_synced_at`).
- ⏳ Detect synchronization gaps and reconcile missed events.
- ✅ Never assume webhook delivery is complete (polling-first design).
- ✅ Distinguish integration unavailable from workflow failure.

## 6. Data integrity and recovery

- ✅ Important state transitions persisted (instance status, sync snapshots).
- ✅ Transactions for related state changes (audit + business row).
- ✅ Audit events for security-relevant actions (append-only trigger).
- ⏳ Preserve incident evidence across restarts (incidents arrive later).
- ✅ Avoid overwriting newer state with stale events (snapshot upsert writes
  authoritative fields; event-level ordering arrives with business operations).
- ✅ Duplicate detection via unique constraints.
- ⏳ Missing event-sequence detection.
- ⏳ Reconcile business operation and execution states.
- ⏳ Make recovery operations idempotent and verify destination state.
- ⏳ Recovery history and interrupted-recovery tests.

## 7. Resource exhaustion

- ✅ Request body size limits.
- ✅ Bounded response reads (8 MiB cap) and page caps.
- ✅ Worker concurrency limits (HTTP server; River pending).
- ⏳ Per-integration request limits.
- ⏳ Retention and cleanup policies (session cleanup exists; executions pending).
- ⏳ Disk and database capacity monitoring.
- ✅ No unbounded in-memory event buffering (one snapshot at a time, capped).
- ⏳ CPU/memory saturation and log-volume controls.

## 8. Failure injection testing

Deliberately break dependencies and record: what failed, what FlowGuard
detected, what state persisted, whether data was lost or duplicated, whether
recovery was automatic, and how recovery was verified.

- ⏳ Kill FlowGuard during event processing.
- ⏳ Restart PostgreSQL during job processing.
- ⏳ Disconnect n8n during synchronization.
- ✅ Simulate slow n8n responses and timeouts (httptest in `internal/n8n`).
- ✅ Return HTTP 429 / 500 / malformed JSON / bad auth (httptest suites).
- ⏳ Send duplicate and out-of-order webhooks.
- ⏳ Interrupt a recovery operation.
- ⏳ Exhaust database connections.
- ⏳ Impose storage limits.
- ✅ Restart Docker containers (compose smoke test).
- ⏳ Test migration failure.
- ✅ Test expired/revoked credentials (401 classification).
- ⏳ Test an unavailable notification service.

## 9. Operational visibility

- ✅ Structured diagnostic logs with request IDs (`slog`, `X-Request-Id`).
- ✅ PostgreSQL health and pool gauges (`/readyz`, `/metrics`).
- ✅ n8n integration health (instance status, last error, last sync).
- ⏳ Worker health, queue depth, oldest pending job, failed job count.
- ⏳ Event ingestion lag and last successful synchronization age.
- ⏳ Disk/memory utilisation and incident/recovery history dashboards.
- ⏳ Correlation IDs across events, operations, executions and jobs.

## 10. Failure guarantees (targets until tests prove them)

| Area | Guarantee to target |
| --- | --- |
| Event ingestion | Acknowledged events are durably recorded |
| Event processing | Duplicate-safe processing |
| Job execution | Recoverable after process restart |
| Business state | Explicit, auditable transitions |
| External side effects | No blind replay of uncertain actions |
| Database failure | No false success acknowledgement |
| n8n outage | Integration degrades without corrupting local state |
| Recovery | Precondition and postcondition verification |
| Observability | Failures remain inspectable after restart |

## 11. Architectural patterns

**P0 — required from the beginning**

- Idempotency keys ✅ (n8n resources)
- Database transactions ✅
- Durable event ingestion ✅ (PostgreSQL inbox tables)
- Bounded retries ✅ (n8n client)
- Exponential backoff with jitter ⏳ (backoff exists; jitter pending)
- Explicit operation state machine ⏳ (business operations arrive M3)
- Structured audit history ✅
- Graceful shutdown ✅
- Failure injection tests ⏳ (partial: httptest error paths)

**P1 — as integration complexity grows**

- Circuit breakers ✅ (n8n client)
- Backpressure, reconciliation jobs, dead-letter handling, dependency health
  monitoring, operational recovery tooling ⏳

**P2 — when deployment scale justifies it**

- HA PostgreSQL, distributed workers, advanced tracing, automated capacity
  management, disaster-recovery automation ⏳

## 12. Prove recovery, not just failure detection

For each critical failure scenario: the failure can be reproduced; it is
detected; the user sees an accurate status; committed data remains intact; no
duplicate business action occurs; the recovery path is documented and can be
executed safely; the result is verified; the audit trail is complete; and the
test is automated in CI where practical.

See [`fmea.md`](fmea.md) for the per-component failure mode analysis.
