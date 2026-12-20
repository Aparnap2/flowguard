# Installation

Supported deployment: **Docker Compose** (FlowGuard + PostgreSQL 17). n8n is
external and customer-owned; it is never started by FlowGuard.

## Requirements

- Docker with Compose v2
- An existing n8n instance reachable from the FlowGuard container (optional at
  install time; required to connect workflows)
- For local development without containers: Go 1.27.5+ and optionally `make`,
  `templ`, `sqlc`, `golangci-lint`

## Docker Compose (recommended)

```bash
git clone https://github.com/Aparnap2/flowguard.git
cd flowguard
make env      # writes .env with random secrets, mode 0600
make up       # docker compose -f deploy/docker-compose.yml up -d --build
```

`make env` generates `FLOWGUARD_SESSION_SECRET`, `FLOWGUARD_ENCRYPTION_KEY` and
`POSTGRES_PASSWORD`. The bootstrap owner comes from
`FLOWGUARD_BOOTSTRAP_ADMIN_EMAIL` / `FLOWGUARD_BOOTSTRAP_ADMIN_PASSWORD` in
`.env`; change the password before exposing the instance.

Verify:

```bash
curl -sf http://localhost:8080/healthz
curl -sf http://localhost:8080/readyz
```

Open <http://localhost:8080> and sign in.

## Local development (no app container)

```bash
make env
make db-up      # disposable PostgreSQL on 127.0.0.1:55432
make migrate
make dev        # serve on :8080
```

Run the full gate sequence before pushing:

```bash
make check      # gofmt + vet + golangci-lint + unit + PostgreSQL integration
```

## Upgrading

1. Back up the database ([backup and restore](../operations/backup-restore.md)).
2. Review release notes for migrations.
3. `make up` (migrations run at startup when `FLOWGUARD_AUTO_MIGRATE=true`).
4. Verify `/readyz` and the dashboard.

The binary refuses to start against a database schema newer than itself; deploy
the matching version instead of downgrading silently.
