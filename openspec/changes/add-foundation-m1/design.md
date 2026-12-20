# Design — Milestone 1 foundation

## Context

Milestone 1 must deliver a self-hosted application that is safe to expose to an
operator, durable in its own state, and simple to deploy. It establishes the
seams later milestones depend on: configuration, storage, auth, web rendering,
observability and deployment.

## Goals / Non-goals

**Goals:** fail-fast config; durable PostgreSQL schema; session auth with CSRF;
server-rendered HTMX UI; health/readiness/metrics; one-command deployment; tests
and CI that prove the above.

**Non-goals:** n8n integration, jobs, contracts, recovery, multi-tenancy, SSO.

## Decisions

### D1 — templ components over `html/template`
Use `github.com/a-h/templ` v0.3.1118 with HTMX 2 for the server-rendered UI
(ADR-0010, superseding ADR-0006). Components live as `.templ` sources in
`web/templates` with typed props in `web/templates/types.go`. Generated
`*_templ.go` files are committed so `go build` requires only the Go toolchain;
`make generate` runs `templ generate` and `sqlc generate`. Handlers render a
component through a buffer-backed renderer, so a render error cannot emit a
half-written response or corrupt headers. templ applies contextual escaping; no
raw HTML from user input is emitted.

### D2 — Sessions hashed at rest
Opaque 256-bit token in an `HttpOnly` cookie; SHA-256 stored. A database leak
does not yield usable sessions. New token on login prevents fixation.

### D3 — Signed double-submit CSRF
`nonce.HMAC(secret, nonce)` in a readable cookie plus a hidden form field,
compared in constant time and bound to the session. Stateless, no server storage.

### D4 — Constraints enforce integrity
Email uniqueness, session token uniqueness, role/email check constraints. Audit
rows are written in the same transaction as the action they describe.

### D5 — Migrations embedded and versioned
goose migrations embedded in the binary; advisory lock during apply; a schema
newer than the binary aborts startup (no silent downgrade).

### D6 — Authorization server-side per request
Role checks in middleware/handlers, never only in templates.

### D7 — Bounded resource use
HTTP timeouts, `MaxBytesReader`, pool limits, graceful shutdown. No background
workers in M1.

### D8 — Observability without external services
`slog` JSON logs + request IDs; hand-rolled Prometheus text metrics (request
counts, latency buckets, pool gauges, build info). OpenTelemetry arrives in M4.

## Risks / Trade-offs

- In-memory login throttle is per-process; documented limitation until a shared
  limiter is justified.
- Hand-rolled metrics are less rich than the Prometheus client; sufficient for
  M1 and dependency-free.
- templ catches markup and prop mistakes at build time; render errors are still
  possible and are contained by the buffer-backed renderer plus render smoke
  tests (`internal/web/renderer_test.go`).
- Contributors need the templ CLI to edit `.templ` files, but not to build or run
  FlowGuard because generated files are committed. Generated `*_templ.go` files
  can drift from their sources if regeneration is skipped; CI currently checks
  sqlc drift only, so a templ generation drift check is tracked as a pending
  verification task in `tasks.md`.
- Bootstrap credentials via env are a one-time convenience; they are ignored
  once an owner exists and rejected when weak in production.

## Migration Plan

Greenfield: apply migrations at startup (`FLOWGUARD_AUTO_MIGRATE=true`) or with
`flowguard migrate up`. Rollback = restore backup (forward-only migrations).

## Open Questions

- Whether to add OIDC/SSO before Milestone 4 (deferred; local accounts suffice).
- Whether a shared rate limiter is needed before multi-replica support (deferred).
