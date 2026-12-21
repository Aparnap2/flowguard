# Contributing to FlowGuard

Thank you for your interest in contributing to FlowGuard.

## Stack and Constraints

FlowGuard is intentionally minimal and self-hostable:

- **Go 1.27.5** · `chi` + `net/http` · `templ` + HTMX 2
- **PostgreSQL 17** · `pgx` v5 · `sqlc` · `goose` (embedded migrations) · **River**
- **No Python runtime, no Redis for FlowGuard, no SPA framework, no AI on the recovery execution path.**

## Local Setup

1. Ensure Go 1.27.5, Docker, and the codegen/lint tools (`templ`, `sqlc`, `golangci-lint`) are available.
2. Generate local environment config: `make env`.
3. Run unit tests: `go test ./...`.
4. Run PostgreSQL integration tests: `make test-integration`.

## Code Generation

Always regenerate and commit generated files when changing `.templ` templates or SQL queries:

```bash
make generate
```

CI checks for codegen drift against `web/templates/` and `internal/storage/sqlcgen/`.

## Migrations

Never edit an already-applied migration under `migrations/`. Always add a new numbered migration (`0007_*.sql`, etc.) with both `-- +goose Up` and `-- +goose Down` blocks.

## Before Opening a Pull Request

Run the full local gate sequence:

```bash
make fmt-check
make vet
make lint
go test -race ./...
make test-integration
```

## Core Invariants

Contributions must preserve these invariants:

- Do not conflate n8n execution success with verified business outcome.
- Never deduplicate events by payload hash alone; scope identity to `(source, source_instance_id, source_event_id)`.
- Persist events durably before acknowledging delivery.
- Never automatically replay operations with unknown or unsafe external side effects.
- Keep audit history append-only and all mutations role-gated with CSRF protection.
