# Tasks — Add the Recovery Center operator UI (M7)

## 1. Service wiring and read model
- [x] 1.1 Add narrow `RecoveryService`, `ReconciliationService`, and operation
      query interfaces to `internal/web`
- [x] 1.2 Wire the existing recovery/reconciliation/operation services into
      `web.Deps` from `cmd/flowguard/serve.go`
- [x] 1.3 Add bounded read-only recovery queue query (or reuse existing list
      query) without N+1 reconstruction; regenerate sqlc if queries change

## 2. Routes, handlers, and authorization
- [x] 2.1 Register `/recovery` and `/recovery/{operationID}` read routes for all
      authenticated roles
- [x] 2.2 Register mutation routes under `RequireRole(owner, admin)` with
      existing CSRF middleware
- [x] 2.3 Implement dry-run, plan creation, approval, execution, and
      reconciliation handlers using M6 services only
- [x] 2.4 Verify plan belongs to operation; pass session-derived actor metadata
      to all service/audit calls
- [x] 2.5 Map M6 errors to safe messages and non-success responses with no
      state change on failure

## 3. Templates and presentation
- [x] 3.1 Add Recovery Center queue and operation detail templ pages
- [x] 3.2 Show classification, action, reason, evidence refs, checkpoints,
      immutable plans, attempts, reconciliation history, and transitions
- [x] 3.3 Add action forms with accessible labels, conditional idempotency key
      field, stale-version hidden field, loading/empty/error states, and
      explicit fail-closed messaging for unregistered replay actions
- [x] 3.4 Bound and escape displayed evidence/history; never render secrets or
      raw internal errors
- [x] 3.4a Show explicit verification scope/limits and deterministic next-step
      guidance; never present local evidence reconciliation as external provider
      verification or business-success proof
- [x] 3.5 Add Recovery navigation link and dashboard entry point
- [x] 3.6 Regenerate templ output and commit `*_templ.go`

## 4. Tests and verification
- [x] 4.1 Handler unit tests: role matrix, anonymous redirect/401, CSRF, invalid
      IDs, unknown records, wrong-operation plan, stale/expired/in-progress
      errors, conditional key requirement, actor propagation
- [x] 4.2 Renderer tests: populated/empty/error states, escaping, bounded
      evidence presentation, verification-scope/guidance presentation
- [x] 4.3 PostgreSQL integration: create plan → approve → reconcile/guarded
      execution via web; verify persisted plans/attempts and audit rows
- [x] 4.4 PostgreSQL integration: viewer/member mutation denied with no state
      change; replay execution fails closed when no executor is registered;
      stale version does not mutate
- [x] 4.5 Run `make fmt`, `make vet`, `make lint`, `go test ./...`,
      `make test-integration`; record evidence
- [x] 4.6 Update `docs/guides/recovery.md` and `IMPLEMENTATION_PLAN.md` with
      executed evidence only

## 5. Out of scope (explicitly deferred)
Deferred (not implemented): registering replay executors or enabling automatic
side effects; circuit breakers, alerting, compensation, drift detection, release
management, JSON API, or multi-tenant support.
