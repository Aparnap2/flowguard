# FMEA — Failure Mode and Effects Analysis

_Last updated: 2026-12-20. This is a living document: scores must be revisited
when webhook ingestion, the business-operation state machine, incidents, alerts
and the Recovery Assistant are implemented. Companion checklist:
[`FAILURE_READINESS.md`](FAILURE_READINESS.md)._

## 1. Scope and method

**System boundary:** the FlowGuard Go binary (HTTP API/UI, n8n integration,
background jobs) and the PostgreSQL database it owns. n8n is customer-owned and
external; its failures are inputs to FlowGuard, not FlowGuard defects.

**Scoring (1–5 each):**

- **Severity (S):** impact on operators or business correctness. 5 = wrong or
  lost business outcome / unsafe side effect; 3 = degraded but inspectable;
  1 = cosmetic.
- **Occurrence (O):** likelihood in normal operation. 5 = expected regularly;
  1 = rare.
- **Detection (D):** difficulty of noticing before harm. 5 = silent;
  1 = immediate, loud signal.
- **RPN** = S × O × D. Priority bands: **P1** ≥ 30, **P2** 15–29, **P3** < 15,
  with a severity override: any S = 5 is at least P2 and S = 5 with D ≥ 3 is P1.

**Rule:** a mitigation that is only planned never lowers a score. Scores
describe the system as it exists today.

## 2. Failure modes

| ID | Component | Failure mode | Cause | Effect / impact | Detection | Mitigation (implemented vs planned) | Recovery | Test status | S | O | D | RPN | Pri |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| F01 | FlowGuard API | Crash / restart | Bug, OOM, host restart | In-flight requests lost; committed state intact | Container healthcheck, logs, `/healthz` | Implemented: stateless handlers, committed-before-redirect, graceful shutdown. Planned: restart tests | Restart container; PostgreSQL retains state | Compose restart smoke; kill-mid-write pending | 3 | 3 | 2 | 18 | P2 |
| F02 | PostgreSQL | Unavailable | Restart, network, disk | API returns 5xx; no false success | `/readyz` fails, logs | Implemented: readiness probe, pool error handling, fail-fast startup. Planned: retry with jitter | Restart DB; pool reconnects | Pending | 4 | 2 | 1 | 8 | P3 |
| F03 | DB pool | Exhaustion | Slow queries, traffic spike | Requests block then error | `/metrics` pool gauges, timeouts | Implemented: bounded `MaxConns`, HTTP timeouts. Planned: backpressure | Restart workers; raise pool after capacity review | Pending | 3 | 3 | 2 | 18 | P2 |
| F04 | Migrations | Failure / newer schema | Bad migration, old binary vs new DB | Startup refuses to run | Startup error message, `CheckSchemaVersion` | Implemented: advisory lock, version guard, embedded migrations | Fix migration or deploy matching binary; restore backup if needed | Integration test for newer-schema rejection | 4 | 2 | 1 | 8 | P3 |
| F05 | River workers | Crash / restart | Bug, OOM | Job retried after lease expiry; duplicates possible | River job state, logs | Implemented: MaxAttempts 3, idempotent upserts, job timeout 3m. Planned: restart test | Restart worker; River resumes | Integration start/stop test; kill test pending | 3 | 2 | 2 | 12 | P2 |
| F06 | Event ingestion | Duplicate delivery | Webhook redelivery, retries | Double-processing if not deduped | Unique-key violation, logs | Planned: inbox table with unique event keys, idempotent handlers (n8n resource upserts already keyed) | Ignore duplicate by key | Pending (webhook ingestion not built) | 3 | 3 | 3 | 27 | P2 |
| F07 | Event ingestion | Out-of-order delivery | Network reordering, retries | Stale state overwrites newer | Business-time comparisons, logs | Planned: order by business time, reject stale writes | Reconcile from n8n history | Pending | 3 | 3 | 3 | 27 | P2 |
| F08 | n8n | Unavailable | Down, network, wrong URL | Integration degraded; local data intact | Instance status `unreachable`, `last_error`, UI pill | Implemented: classification, bounded retries, per-operation breaker. Live verified | Polling resumes after recovery; breaker half-open probe | Live smoke (unreachable while n8n port was closed) | 3 | 3 | 1 | 9 | P3 |
| F09 | n8n API | Timeout | Slow n8n, large page | Sync aborted, status recorded | `last_error`, logs | Implemented: 15s per-op timeout, retry cap 3 | Next sync retries; reduce page size if persistent | httptest timeout path | 2 | 3 | 1 | 6 | P3 |
| F10 | n8n API | 429 rate limit | Large execution history | Sync delayed | `last_error` text | Implemented: `Retry-After` honoured up to 5s, then fail. Gap: status shown as `unreachable` | Wait and retry; lower sync frequency | httptest 429 tests | 2 | 3 | 2 | 12 | P3 |
| F11 | n8n credentials | Expired / revoked key | Rotation, user deletion | Sync and tests fail | Status `auth_failed`, message | Implemented: classification and UI status. Gap: no key-rotation path | Re-register the instance with a new key | httptest 401 / live classification | 3 | 2 | 1 | 6 | P3 |
| F12 | n8n API | Unsupported version | Old/new n8n, wrong URL | Discovery fails | Status `incompatible` | Implemented: 404/400 classification | Point at the correct n8n or upgrade it | httptest 404 | 2 | 2 | 1 | 4 | P3 |
| F13 | n8n API | Malformed / huge response | Proxy HTML, corruption | Decode error; no partial writes | Error message, logs | Implemented: 8 MiB read cap, JSON decode error, snapshot transaction | Retry; fix URL/proxy | httptest decode error | 2 | 2 | 1 | 4 | P3 |
| F14 | Network | DNS rebinding / SSRF | Malicious base URL | Metadata or internal service access | Dial error, logs | Implemented: resolve-then-dial check, proxy disabled, metadata/link-local/multicast blocked, loopback/private allowed. Planned: egress allowlist docs | Reject and fix URL | Unit tests for ranges and dial | 4 | 1 | 2 | 8 | P3 |
| F15 | Storage | Disk full | Logs, executions, backups | Writes fail; existing data intact | PostgreSQL errors, host alerts | Implemented: no false success on failed commit. Planned: capacity alerts, retention | Free space, restore retention job | Pending | 4 | 2 | 3 | 24 | P2 |
| F16 | Clock | Drift between containers | TZ/skew | Wrong pruning, wrong windows, duplicate polls | Timestamps in DB vs logs | Implemented: DB `now()` for storage times, n8n timestamps authoritative, 10-minute overlap window. Planned: skew check | Resync clocks; widen overlap | Observed skew in test n8n (execution soft-deleted) | 3 | 2 | 3 | 18 | P2 |
| F17 | Configuration | Invalid settings | Typo, missing secret | Startup fails with diagnostics | Aggregated config error | Implemented: `config.Load` validates and aggregates errors; tests | Fix `.env` and restart | Unit tests | 3 | 3 | 1 | 9 | P3 |
| F18 | Deployment | New version breaks migration | Schema change | Rollback needed | Startup version guard | Implemented: refuse newer schema; documented upgrade/rollback. Planned: rollback drill | Deploy previous binary; restore backup if migrated forward | Integration newer-schema test | 3 | 2 | 2 | 12 | P2 |
| F19 | Monitoring / alerts | Alert delivery fails | SMTP/webhook outage | Incidents go unseen | Alert provider errors | Planned: retain incident locally, retry delivery, show undelivered status | Resend after provider recovers | Pending (alerts not built) | 3 | 3 | 3 | 27 | P2 |
| F20 | External side effect | Partial success before replay | Timeout after destination commit | Double payment/refund on retry | Destination check, evidence | Planned: Recovery Assistant verifies destination state, human approval for Class 3, no blind replay | Reconcile with destination, then approve | Pending | 5 | 3 | 4 | 60 | P1 |
| F21 | Encryption | `FLOWGUARD_ENCRYPTION_KEY` lost | Bad secret management | Stored n8n keys unrecoverable | Decrypt error `secret.ErrAuthentication` | Implemented: AAD binding, key required docs. Planned: backup guidance | Re-enter API keys for each instance | Unit tests | 5 | 1 | 2 | 10 | P2 |
| F22 | Auth | Session secret rotation | Deliberate rotation | All sessions invalidated | Users signed out | Documented behaviour | Sign in again | Covered by auth tests | 2 | 3 | 1 | 6 | P3 |

## 3. Top risks

1. **F20 Partial external side effect (RPN 60, S=5).** The only failure that can
   cause real business harm. Recovery must verify destination state and require
   approval; never replay blindly.
2. **F06/F07 Duplicate and out-of-order events (27).** Inbox dedupe keys and
   business-time ordering must exist before webhook ingestion ships.
3. **F19 Alert delivery failure (27).** An incident nobody hears about is worse
   than no alerting; retain locally and expose delivery status.
4. **F15 Disk full (24).** Silent until writes fail; needs capacity alerts and
   retention before execution history grows.
5. **F01/F03/F16 (18).** Operational degradation: restart proof, pool
   backpressure, and clock-skew checks.

## 4. Guarantees: targeted vs proven

| Guarantee | Status | Evidence |
| --- | --- | --- |
| Acknowledged events are durably recorded | Not proven | Webhook ingestion not built; n8n snapshot writes are transactional |
| Duplicate-safe processing | Partial | n8n resource upserts keyed `(instance_id, external_id)`; business operations pending |
| Job execution recoverable after restart | Partial | River MaxAttempts 3 + idempotent workers; restart test pending |
| Business state has explicit auditable transitions | Partial | Instance status transitions + append-only audit; operation state machine pending |
| No blind replay of uncertain external actions | Not proven | Recovery Assistant pending |
| Database failure never yields false success | Proven (by design + review) | Handlers redirect only after committed store calls; no test yet |
| n8n outage degrades without corrupting local state | Proven | Live smoke: unreachable status while data intact; unit tests |
| Recovery verifies pre/postconditions | Not proven | Recovery Assistant pending |
| Failures remain inspectable after restart | Partial | Structured logs, persisted status/`last_error`, audit; OTel pending |
| Append-only audit trail | Proven | Trigger rejects UPDATE/DELETE; integration test |
| Credentials encrypted at rest | Proven | AES-256-GCM with AAD; unit + storage integration tests |

## 5. Test backlog

Each test must record: what failed, what was detected, what persisted, data
loss/duplication, automatic recovery, human intervention, and verification.

| ID | Test | Expected observable outcome |
| --- | --- | --- |
| T01 | Kill API during a sync (`SIGKILL`) | No acknowledged write lost; instance status reflects last committed state; restart resumes polling |
| T02 | Restart PostgreSQL during active sync | Sync fails cleanly, no partial snapshot (transaction rolls back), `/readyz` 503, recovery after restart |
| T03 | Disconnect n8n during sync | Status `unreachable`, local data intact, next sync succeeds after reconnect |
| T04 | Slow n8n responses | Per-op timeout; bounded retries; status recorded; no goroutine leak |
| T05 | n8n returns 429 with `Retry-After` | One retry after the delay, then success or a clear rate-limit error |
| T06 | n8n returns 500 repeatedly | Exactly 3 attempts, then circuit opens; next request fails fast |
| T07 | n8n returns malformed JSON | Decode error recorded; no rows written |
| T08 | Duplicate webhook delivery | Single business operation; duplicate ignored by unique key |
| T09 | Out-of-order events | Older event cannot overwrite newer state |
| T10 | Interrupt recovery operation | No duplicate side effect; recovery history shows the attempt |
| T11 | Exhaust DB connections | Requests fail with controlled 5xx (or queue within timeout), no panic |
| T12 | Fill test disk / impose quota | Writes fail loudly, existing data readable, no corruption |
| T13 | Restart all Docker containers | App reconnects, migrations idempotent, jobs resume |
| T14 | Migration failure (deliberate bad SQL) | Startup aborts with a clear error; DB unchanged |
| T15 | Expired/revoked n8n key | `auth_failed` status with actionable message; no retry storm |
| T16 | Unavailable notification service | Incident retained locally; delivery marked failed and retried |
| T17 | Clock skew between app and DB | Sync window still covers the overlap; no missed/duplicate executions |
| T18 | SSRF base URL (metadata IP, DNS rebinding) | Request rejected with `ErrBlockedAddress`; no outbound connection to metadata |
| T19 | Encryption key mismatch | Decrypt fails closed with a clear error; no partial operation |
| T20 | Schema newer than binary | Startup and `/migrate` refuse; message tells the operator to upgrade |
| T21 | Pool timeout under load | Controlled error response; metrics show saturation |
| T22 | Log volume flood | Retention/rotation keeps disk bounded (planned control) |
