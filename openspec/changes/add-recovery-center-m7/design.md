# Design — Recovery Center UI (M7)

## Boundaries

`cmd/flowguard/serve.go` retains the single recovery service and reconciliation
service instances and injects them, plus the operation query surface, into
`internal/web.Deps`. Handlers depend on narrow interfaces matching the existing
M6 methods (`DryRun`, `Plan`, `Approve`, `Execute`, `GetDetail`, `GetPlan`,
`ListPlans`, `ListAttempts`, and `Reconcile`). The web layer never issues
mutating SQL for recovery tables.

M6 invariants remain authoritative: plans are immutable/expiring snapshots;
one active plan/attempt/reconciliation per operation; approvals are role-gated
and optimistic-locked; execution requires an approved, unexpired plan with
matching operation version/content hash, budgets, leases, and idempotency key
where applicable; success requires postcondition verification; replay executors
remain unregistered and fail closed.

## Routes and authorization

| Route | Method | Roles | Behaviour |
| --- | --- | --- | --- |
| `/recovery` | GET | authenticated | Bounded queue with optional state filter and explicit empty/error states |
| `/recovery/{operationID}` | GET | authenticated | Operation recovery detail and action forms |
| `/recovery/{operationID}/dry-run` | POST | authenticated | Read-only classification/plan preview, no persistence |
| `/recovery/{operationID}/plans` | POST | owner, admin | Create one immutable plan |
| `/recovery/{operationID}/plans/{planID}/approve` | POST | owner, admin | Approve with expected plan version |
| `/recovery/{operationID}/plans/{planID}/execute` | POST | owner, admin | Execute guarded plan with request key; conditional plans require explicit key |
| `/recovery/{operationID}/reconcile` | POST | owner, admin | Trigger bounded read-only reconciliation |

All POST routes require the existing CSRF middleware. Every request derives the
actor from the authenticated session (`UserID`, IP, request ID) and passes it
into M6 audit events. Plan IDs are verified to belong to the route operation.

## Error handling and presentation

- Unknown operation/plan → safe 404 page.
- Stale plan version/expired plan/policy mismatch/lease conflict/backoff/budget
  exhaustion → user-safe error banner with actionable next step and no internal
  details; no state mutation on failed requests.
- `action not registered` (e.g. replay with no executor) → explicit failure
  explanation; never reported as success.
- Evidence JSON is escaped by templ, bounded/truncated for display, and never
  includes secrets. No raw `template.HTML` for stored data.
- Mutations use POST/redirect/flash; HTMX may be used for bounded status
  refreshes without introducing an SPA or new JS framework.

## Verification scope and explicit unknowns

The Recovery Center SHALL NOT present local evidence as external truth. The
detail page and queue include scope text that distinguishes:

1. **Execution/checkpoint evidence** recorded in FlowGuard (including checkpoint
   status, replay-safety metadata, and bounded evidence).
2. **Local evidence reconciliation** (`checkpoint-evidence/v1`), which verifies
   recorded checkpoints only and performs no external calls.
3. **External provider state verification**, cross-system consistency
   assessment, drift detection, and compensation — all explicitly not
   implemented in M7.

Each classification renders deterministic next-step guidance derived from the
planner action. `unknown` / `reconcile_external_state` guidance tells the
operator to verify the external provider directly and never suggests that a
timeout means failure or that local reconciliation proves provider state.

These are design requirements for later milestones: M8 external state
verification must begin with an explicit external-effect verification contract
(provider/system identity, idempotency key, lookup/verification operation,
expected observed state) before provider adapters are added; M9 cross-system
consistency reuses those contracts; no generic automatic compensation or
rollback is permitted.

## Data access

Reuse `operation.Service.ListOperations` and recovery detail reads where
sufficient. If the queue needs latest-plan/latest-attempt summaries, add a
single bounded read-only sqlc query (no N+1 per-operation queries) with limit
clamping; no schema migration unless proven necessary and separately justified.

## Test seams

Handlers are unit-tested with fakes for authorization, CSRF, validation, error
mapping, actor propagation, and fail-closed rendering. PostgreSQL integration
tests wire the real storage-backed services through the web `Deps` and verify
end-to-end persistence, audit rows, stale-version rejection, and role denial
without state changes. Renderer tests cover empty, error, and populated states
and escaping.
