# 0003 — Reconciliation is read-only and bounded

## Context

Operations with `unknown`, `partially_completed`, or stuck `processing` /
`verifying` states need to be inspected without risking another side effect.
External systems can be slow, unavailable, or return ambiguous information.

## Decision

- Reconciliation is a separate `internal/reconciliation` service.
- Strategies are registered per operation type via a `Registry`. Strategies are
  observation-only by contract and cannot issue side effects.
- The built-in `EvidenceStrategy` (`checkpoint-evidence/v1`) inspects durable
  checkpoint evidence for `n8n.*` operation types. Unsupported operation types
  yield `unavailable`, never a guess.
- Every inspection is a durable `reconciliation_attempts` row with a lease.
  A partial unique index allows at most one started attempt per operation.
- Attempts are bounded by `MaxAttempts`, `MaxDuration`, and `Backoff`; the scan
  uses a bounded `MaxBatch`.
- Outcomes are `verified`, `mismatch`, `inconclusive`, or `unavailable`.
  Missing/invalid strategy outcomes normalize to `inconclusive`.
- Only a `verified` outcome may transition the operation to `verified`, and only
  when the centralized state machine permits it.
- Evidence is bounded (64 KiB) and replaced by a summary if oversized.

## Consequences

- The periodic River scan never performs external side effects.
- A mismatch or inconclusive result leaves the operation state unchanged and
  preserves evidence for a human.
- Reconciliation attempts cannot overlap for the same operation; expired leases
  are abandoned explicitly and recorded.

## Invariants

- Inconclusive/unavailable evidence never becomes success or failure.
- No reconciliation strategy may issue external side effects.
- Original operation history is preserved; reconciliation adds evidence only.

## Alternatives considered

- Reusing the recovery executor for inspection with a "dry-run" flag: rejected
  because a flag can be misused and makes the read-only guarantee harder to
  audit than a separate service with observation-only strategies.
