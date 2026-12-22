# Tasks — Add Milestone 1 foundation

## 1. Configuration and process lifecycle
- [x] 1.1 Environment-only config with validation and safe defaults
- [x] 1.2 Structured logging (`slog`) with level/format selection
- [x] 1.3 Subcommands: `serve`, `migrate`, `admin`, `healthcheck`, `version`
- [x] 1.4 Graceful shutdown with configurable timeout
- [x] 1.5 Unit tests for config parsing/validation

## 2. Storage
- [x] 2.1 pgx pool with bounded connections and lifetimes
- [x] 2.2 Embedded goose migrations: users, sessions, audit_events
- [x] 2.3 Constraints: unique email, unique token hash, role/email checks
- [x] 2.4 sqlc queries and repository implementations
- [x] 2.5 Schema-newer-than-binary startup guard
- [x] 2.6 Integration tests: migrate from empty, idempotent re-run, constraints

## 3. Authentication and authorization
- [x] 3.1 bcrypt password hashing (cost 12) with policy validation
- [x] 3.2 Session create/resolve/rotate/revoke, sliding expiry, cleanup
- [x] 3.3 Signed double-submit CSRF with constant-time comparison
- [x] 3.4 Login throttling per IP and per email
- [x] 3.5 Audit events for login/logout/user changes
- [x] 3.6 Bootstrap owner from environment (only when none exists)
- [x] 3.7 Role-based authorization middleware and matrix tests

## 4. Web
- [x] 4.1 chi router, middleware chain, security headers
- [x] 4.2 templ components in `web/templates/*.templ` with typed props and committed generated `*_templ.go` (ADR-0010)
- [x] 4.3 `make generate` regenerates templ components and sqlc queries; generated files are never hand-edited
- [x] 4.4 Embedded static assets (CSS, vendored HTMX 2) and buffer-backed component renderer
- [x] 4.5 Login/logout pages and handlers
- [x] 4.6 Dashboard with system status partial (HTMX polling)
- [x] 4.7 Users page (owner/admin) with create/disable
- [x] 4.8 Settings page and error pages with render smoke tests

## 5. Observability
- [x] 5.1 `/healthz` (liveness) and `/readyz` (DB readiness)
- [x] 5.2 `/metrics` (Prometheus text) with request and pool metrics
- [x] 5.3 Request ID propagation and structured request logs
- [x] 5.4 Panic recovery without leaking internals

## 6. Deployment
- [x] 6.1 Multi-stage Dockerfile, non-root runtime
- [x] 6.2 Compose: app + PostgreSQL 17, healthchecks, named volume, hardening
- [x] 6.3 Makefile targets (`env`, `db-up`, `migrate`, `dev`, `test`, `check`, `up`)
- [x] 6.4 `.env.example`, `.gitignore`, `LICENSE`

## 7. Verification
- [x] 7.1 Unit suite green, `-race` clean
- [x] 7.2 PostgreSQL integration suite green
- [x] 7.3 Compose smoke test (build, start, `/readyz`, login)
- [x] 7.4 CI workflow runs gofmt, vet, golangci-lint, codegen drift (templ + sqlc), build, unit (race), PostgreSQL integration (race) and govulncheck
- [x] 7.5 CI verifies generated `*_templ.go` files match `.templ` sources (templ generation drift check) — added to the `codegen` job in `.github/workflows/ci.yml`
