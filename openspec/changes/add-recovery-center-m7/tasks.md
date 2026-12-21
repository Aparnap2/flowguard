# Tasks — Add the Recovery Center operator UI (M7)

## 1. Service wiring and read model
- [ ] 1.1 Add narrow `RecoveryService`, `ReconciliationService`, and operation
      query interfaces to `internal/web`
- [ ] 1.2 Wire the existing recovery/reconciliation/operation services into
      `web.Deps` from `cmd/flowguard/serve.go`
- [ ] 1.3 Add bounded read-only recovery queue query (or reuse existing list
      query) without N+1 reconstruction; regenerate sqlc if queries change

## 2. Routes, handlers, and authorization
- [ ] 2.1 Register `/recovery` and `/recovery/{operationID}` read routes for all
      authenticated roles
- [ ] 2.2 Register mutation routes under `RequireRole(owner, admin)` with
      existing CSRF middleware
- [ ] 2.3 Implement dry-run, plan creation, approval, execution, and
      reconciliation handlers using M6 services only
- [ ] 2.4 Verify plan belongs to operation; pass session-derived actor metadata
      to all service/audit calls
- [ ] 2.5 Map M6 errors to safe messages and non-success responses with no
      state change on failure

## 3. Templates and presentation
- [ ] 3.1 Add Recovery Center queue and operation detail templ pages
- [ ] 3.2 Show classification, action, reason, evidence refs, checkpoints,
      immutable plans, attempts, reconciliation history, and transitions
- [ ] 3.3 Add action forms with accessible labels, conditional idempotency key
      field, stale-version hidden field, loading/empty/error states, and
      explicit fail-closed messaging for unregistered replay actions
- [ ] 3.4 Bound and escape displayed evidence/history; never render secrets or
      raw internal errors
- [ ] 3.5 Add Recovery navigation link and dashboard entry point
- [ ] 3.6 Regenerate templ output and commit `*_templ.go`

## 4. Tests and verification
- [ ] 4.1 Handler unit tests: role matrix, anonymous redirect/401, CSRF, invalid
      IDs, unknown records, wrong-operation plan, stale/expired/in-progress
      errors, conditional key requirement, actor propagation
- [ ] 4.2 Renderer tests: populated/empty/error states, escaping, bounded
      evidence presentation
- [ ] 4.3 PostgreSQL integration: create plan → approve → reconcile/guarded
      execution via web; verify persisted plans/attempts and audit rows
- [ ] 4.4 PostgreSQL integration: viewer/member mutation denied with no state
      change; replay execution fails closed when no executor is registered;
      stale version does not mutate
- [ ] 4.5 Run `make fmt`, `make vet`, `make lint`, `go test ./...`,
      `make test-integration`; record evidence
- [ ] 4.6 Update `docs/guides/recovery.md` and `IMPLEMENTATION_PLAN.md` with
      executed evidence only

## 5. Out of scope (explicitly deferred)
- [ ] 5.1 Register replay executors or enable automatic side effects
- [ ] 5.2 Circuit breakers, alerting, compensation, drift detection, release
      management, JSON API, or multi-tenant support
