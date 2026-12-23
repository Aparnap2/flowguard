# M13 — Reliability Validation Suite Report

**Date:** 2026-12-22
**Branch:** `feat/m2-n8n-integration`
**Environment:** Go 1.27.5 · PostgreSQL 17 (`postgres:17-alpine` & `flowguard-db-1`) · Docker

All numbers below are from commands executed in this repository on 2026-12-22.
No fabricated metrics or untested claims.

---

## 1. Process Explorer Testing

| Suite | File | Result |
| --- | --- | --- |
| Web unit tests (`TestProcessExplorer*`) | [`internal/web/process_test.go`](../../internal/web/process_test.go) | **PASS** (`0.243s`) |
| PostgreSQL integration test (`TestProcessGraphPersistedEdgeCasesAndCounts`) | [`internal/storage/store_process_integration_test.go`](../../internal/storage/store_process_integration_test.go) | **PASS** (`-race`) |

Edge cases verified:
- Unauthenticated redirect (`303`), store error (`500`), unconfigured store (`503`).
- Empty dataset renders `0 stages` / `0 paths` cleanly.
- Duplicate transitions (`processing → verifying` twice for same op counted as `2 hits · 1 op`).
- Out-of-order `occurred_at` timestamps do not corrupt aggregation counts.
- Empty `from_state` mapped consistently to `start`.
- Skip-column routing (`processing → unknown`) arcs cleanly beneath `verifying` (`M 542 217 C`).
- Unmapped / custom state names render without panicking.
- `operation_type` filter prevents cross-type edge leakage.
- Total edge sum matches direct `SELECT count(*) FROM operation_transitions`.

---

## 2. Failure-Injection & PostgreSQL Integration Verification (`-race`)

### Deterministic failure-injection lab (`internal/failurelab`)
```text
go test -race -v ./internal/failurelab/... -count=1
PASS  TestFailureLabTimeoutAfterCommitAndZeroDuplicates (0.00s)
PASS  TestFailureLabRetailFulfillmentReferenceScenario (0.00s)
ok    github.com/Aparnap2/flowguard/internal/failurelab  1.014s
```

### Full disposable PostgreSQL 17 integration suite (`./scripts/test-integration.sh`)
```text
ok  github.com/Aparnap2/flowguard/internal/storage         4.169s
ok  github.com/Aparnap2/flowguard/internal/web            51.516s
ok  github.com/Aparnap2/flowguard/internal/jobs           28.038s
ok  github.com/Aparnap2/flowguard/internal/recovery        1.464s
ok  github.com/Aparnap2/flowguard/internal/reconciliation  1.474s
```

Covers concurrent contract updates, transaction rollback, duplicate/concurrent
event delivery, stale lease recovery, idempotent operation transitions,
optimistic locking, fail-closed recovery replay, read-only reconciliation,
and Process Explorer graph parity.

### Live PostgreSQL restart recovery drill
- Executed `docker restart flowguard-db-1` while `flowguard-app-1` stayed running.
- Time until `GET /readyz` returned `{"status":"ready"}`: **`537 ms`**.
- Post-restart row counts verified intact: `business_operations=3`, `operation_transitions=14`, `event_inbox=4`, `audit_events=35`.

### Live OS-level `SIGKILL` chaos drill (`scripts/chaos-sigkill.sh`)
- Built real `flowguard` binary, started against disposable PostgreSQL 17, sent `kill -9` (`SIGKILL`), restarted, and measured `/readyz` recovery.
- **`sigkill_recovery_ms=545`** · `users_before=1 users_after=1` · `audit_before=1 audit_after=1` · **`sigkill_chaos=PASSED`**.
- Read-only storage failure path verified via `TestChaosReadOnlyStorageFailsClosed` (`internal/storage/store_chaos_integration_test.go`).

---

## 3. Backup & Disaster Recovery Drill

Scripts added:
- [`scripts/backup-db.sh`](../../scripts/backup-db.sh) — `pg_dump -Fc` + SHA-256 checksum
- [`scripts/restore-verify.sh`](../../scripts/restore-verify.sh) — checksum check, clean temporary DB restore, `goose_db_version` check, and exact row-count parity across 23 core tables

Measured results against live `flowguard-db-1`:
- **Backup file size:** `128,831` bytes
- **Backup duration:** `202 ms`
- **SHA-256 check:** `OK`
- **Schema migration version:** `10` (matched)
- **Table row-count parity:** `23 / 23` exact match
- **Measured clean restore RTO:** `396 ms` (`restore_verification=PASSED`)

See [`backup-restore.md`](backup-restore.md) for the updated runbook and honest local-dataset scope note.

---

## 4. Updated E2E Walkthrough Recording

Re-recorded against the live app including `/process` (Process Explorer):
- [`docs/demo/flowguard-e2e-walkthrough.webm`](../demo/flowguard-e2e-walkthrough.webm) (`2,561,305` bytes)
- [`docs/demo/flowguard-e2e-walkthrough.gif`](../demo/flowguard-e2e-walkthrough.gif) (`4,331,517` bytes)

---

## 5. Honest Remaining Gaps

- Automated disk-pressure and OS-level `SIGKILL` chaos orchestration across multiple worker replicas is not yet automated in CI.
- Production off-host encrypted backup scheduling is deployment-specific.
- Interactive ECharts time-series analytics are intentionally deferred until after this reliability validation baseline.
