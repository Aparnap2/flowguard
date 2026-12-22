# 0001 — Separate deterministic recovery planning from bounded execution

## Context

Milestone M6 introduces Recovery & Reconciliation. Recovery decisions affect
real business side effects, and the system must not become an opaque service
that both decides and acts. FlowGuard must remain explainable to operators and
testable in isolation from the web and infrastructure layers.

## Decision

Split recovery into distinct responsibilities:

- `internal/recovery/classifier.go` and `safety.go` classify replay safety from
  durable operation metadata only.
- `internal/recovery/planner.go` produces deterministic, pure recovery plans
  (`PlanDecision`). Planning never mutates state.
- Plans are persisted as immutable snapshots (`recovery_plans`) pinned by a
  content hash, with status transitions under optimistic locking.
- `internal/recovery/service.go` performs only approved, revalidated actions via
  a registry of explicitly registered executors.
- `internal/reconciliation/` is a separate read-only service with its own
  strategies, leases, attempt history, and bounded scan.
- Recovery decisions are linked to the policy version that produced them; a
  policy version change invalidates execution of older plans.

## Consequences

- A plan cannot silently change after creation; execution rejects stale content
  hashes, changed operation versions, expired plans, and changed policy versions.
- Replay actions fail closed when no executor is registered
  (`ErrActionNotRegistered`). FlowGuard never invents a recovery action.
- Reconciliation cannot issue side effects; it only records evidence and may
  transition an operation to `verified` when a strategy independently verifies
  the business outcome.
- The original operation history is never overwritten. Recovery attempts live in
  their own append-only table and reference the operation.

## Invariants

- Planning is deterministic for identical inputs and policy version.
- The executor performs only registered, authorized actions.
- No recovery path turns an uncertain external side effect into an automatic
  duplicate side effect.
- No compensation or replay action is executed without explicit registration.

## Alternatives considered

- **Single recovery service** that plans and executes in one call: rejected
  because it couples decision auditability to side effects and makes dry-run and
  approval impossible to verify independently.
- **Modify `business_operations.state` directly from recovery:** rejected because
  it bypasses the centralized lifecycle (`domain.CanTransition`) and append-only
  transition history.
