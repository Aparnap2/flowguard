# Change: Add Milestone 1 foundation

## Why

FlowGuard needs a dependable, low-footprint foundation before any n8n
integration work: a single Go binary with PostgreSQL persistence, authentication,
a server-rendered dashboard, durable configuration and a deployable Docker
Compose stack. Without this, later reliability guarantees (durable ingestion,
idempotent processing, evidence retention) have nowhere to live.

## What Changes

- Add environment-driven configuration with fail-fast validation.
- Add PostgreSQL storage with embedded, versioned migrations and typed SQL
  queries for users, sessions and audit events.
- Add session authentication: bcrypt passwords, opaque tokens hashed at rest,
  sliding expiry, signed double-submit CSRF, login throttling, audit events,
  bootstrap owner, role-based authorization.
- Add an HTMX 2 + templ component dashboard (login, overview, users, settings,
  system status partial) with compiled components, embedded static assets and
  strict security headers. Generated `*_templ.go` files are committed.
- Add `/healthz`, `/readyz` and `/metrics`, structured request logging and
  graceful shutdown.
- Add Dockerfile/Compose deployment (non-root, read-only rootfs, PostgreSQL
  healthcheck) and Makefile targets.
- Add unit + PostgreSQL integration tests and a CI workflow mirroring local
  gates.

## Impact

- Affected specs: `foundation` (new capability).
- Affected code: `cmd/flowguard`,
  `internal/{config,observability,storage,auth,domain,web}`, `web/templates/*.templ`
  (plus committed generated `*_templ.go`), `web/static`, `deploy/`, `migrations/`.
- No external API changes yet (n8n integration is Milestone 2).

## Non-goals

- n8n connectivity, ingestion, jobs (Milestone 2).
- Contract persistence, Test Lab integration, recovery (Milestones 3–4).
- Evaluation rules. The Go-only evaluator is proposed separately in
  `add-go-evaluator`; this change includes no evaluator persistence or wiring.
- **No Python runtime or Python evaluator in any milestone.** Evaluation is
  Go-only; an optional LLM judge is behind a Go interface and is never required.
- Multi-tenant organizations, SSO, OIDC.
