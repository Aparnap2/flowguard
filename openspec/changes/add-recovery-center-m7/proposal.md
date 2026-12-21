# Change: Add the Recovery Center operator UI

## Why

M6 delivered a deterministic, fail-closed recovery engine and bounded read-only
reconciliation service, but operators have no server-rendered interface to see
which business operations need attention, understand why a recovery action was
chosen, approve a plan, execute a guarded action, or inspect durable recovery
history. Without this UI, operators would need direct database access to use
the engine safely.

## What Changes

- Add a Recovery Center area to the existing chi/HTMX/templ web application:
  - A bounded queue of business operations requiring review or recovery, with
    state, checkpoint summary, active plan, and latest attempt/reconciliation
    outcome.
  - An operation recovery detail page showing identity, state/version,
    checkpoints, safety classification/planned action/reason, immutable plans,
    recovery attempts, reconciliation history, and transition history.
  - Forms for dry-run planning, creating a plan, approving a plan, executing an
    approved plan, and triggering read-only reconciliation.
- Gate all recovery mutations to `owner` and `admin` server-side. `member` and
  `viewer` retain read-only access. UI hiding is not an authorization control.
- Reuse the existing M6 services (`internal/recovery`,
  `internal/reconciliation`, `internal/operation`) through narrow web
  interfaces. The web layer SHALL NOT write recovery tables directly or bypass
  plan validation, approval, leases, budgets, idempotency checks, or
  postcondition verification.
- Add bounded, escaped presentation of checkpoint and reconciliation evidence;
  never render secrets or unbounded payloads.
- Make verification scope and external ambiguity explicit in the UI:
  classification and `checkpoint-evidence/v1` reconciliation use recorded local
  evidence and do not query external providers. Display deterministic next-step
  guidance and state that external state verification, cross-system consistency
  assessment, drift detection, and compensation are not implemented yet.
- Add templates, navigation, handler tests, renderer tests, and PostgreSQL
  integration tests covering authorization, CSRF, stale versions, expired
  plans, conditional idempotency keys, fail-closed replay registration, and
  audit attribution.
- Document the Recovery Center workflow and its operational limits.

## Impact

- Affected specs: `recovery-console` (new capability).
- Affected code: `internal/web`, `web/templates`, `internal/storage` (read-only
  bounded queue query if needed), `cmd/flowguard/serve.go`, tests, and
  `docs/guides/recovery.md`.
- No new database migration is expected; existing M6 tables and indexes are
  reused. Any additive read-only query MUST be sqlc-generated and committed.
- No new external dependencies; UI remains HTMX 2 + templ with compiled
  `*_templ.go` committed.

## Non-goals

- Registering new replay executors or enabling automatic/irreversible recovery
  side effects. Replay actions remain fail-closed until explicitly registered in
  a later milestone.
- Weakening or changing M6 classification, planning, persistence, lease, budget,
  postcondition, or reconciliation semantics.
- Circuit breakers/dependency health, worker heartbeat/fencing, compensation,
  drift detection, release management, alerting email/webhooks, or a JSON API.
- Multi-tenant authorization or external identity providers.
- Independent external-provider state verification, cross-system consistency
  assessment, drift detection, and compensation (design dependencies for later
  milestones M8–M11, not implemented here).
