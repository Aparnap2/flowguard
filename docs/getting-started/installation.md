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

### Linux & macOS

Requires **Docker Engine / Docker Desktop** with Compose v2 (`docker compose version`).
On macOS, ensure Docker Desktop is running with at least 2 GB RAM allocated.

```bash
git clone https://github.com/Aparnap2/flowguard.git
cd flowguard
make env      # writes .env with random secrets, mode 0600
make up       # docker compose --env-file .env -f deploy/docker-compose.yml up -d --build
```

No `make` installed? Use bash + `openssl` directly:

```bash
cp .env.example .env
# Generate random values for FLOWGUARD_SESSION_SECRET, FLOWGUARD_ENCRYPTION_KEY (64 hex chars), and POSTGRES_PASSWORD
docker compose --env-file .env -f deploy/docker-compose.yml up -d --build
```

### Windows (WSL2 — recommended)

Use **Docker Desktop with the WSL2 backend** and run the exact Linux commands
inside your WSL2 Ubuntu terminal (`make env && make up`).

### Windows (native PowerShell — no `make` required)

```powershell
git clone https://github.com/Aparnap2/flowguard.git
cd flowguard
Copy-Item .env.example .env

# Generate cryptographically random secrets in PowerShell
$rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
function New-Hex([int]$bytes) {
  $b = New-Object byte[] $bytes; $rng.GetBytes($b)
  ($b | ForEach-Object { $_.ToString("x2") }) -join ""
}
(Get-Content .env) `
  -replace '^FLOWGUARD_SESSION_SECRET=.*$', ("FLOWGUARD_SESSION_SECRET=" + (New-Hex 32)) `
  -replace '^FLOWGUARD_ENCRYPTION_KEY=.*$', ("FLOWGUARD_ENCRYPTION_KEY=" + (New-Hex 32)) `
  -replace '^POSTGRES_PASSWORD=.*$', ("POSTGRES_PASSWORD=" + (New-Hex 16)) |
  Set-Content .env

docker compose --env-file .env -f deploy/docker-compose.yml up -d --build
```

> **Connecting to a local n8n instance from Docker:**
> - **macOS / Windows Docker Desktop:** use `http://host.docker.internal:5678` (not `localhost:5678`, which points inside the FlowGuard container).
> - **Linux:** attach both containers to the same Docker network (`docker network connect <n8n-network> flowguard-app-1`) and use the n8n container name (e.g. `http://n8n:5678`), or add `extra_hosts: ["host.docker.internal:host-gateway"]`.
> - Note that FlowGuard's SSRF guard blocks link-local/metadata IPs and redirects by default; see [`connect-n8n.md`](../guides/connect-n8n.md).

`make env` (or the PowerShell snippet above) populates
`FLOWGUARD_SESSION_SECRET`, `FLOWGUARD_ENCRYPTION_KEY`, and `POSTGRES_PASSWORD`.
The bootstrap owner comes from `FLOWGUARD_BOOTSTRAP_ADMIN_EMAIL` /
`FLOWGUARD_BOOTSTRAP_ADMIN_PASSWORD` in `.env`; change the password before
exposing the instance.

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

## Production boundaries & known limitations

Before running FlowGuard outside a local showcase or non-critical early-access
environment, note these explicit boundaries:

- **Backups & RPO/RTO:** Off-host encrypted backups, scheduled restores, and
  production RPO/RTO targets are operator responsibilities. The local drill in
  [`backup-restore.md`](../operations/backup-restore.md) (`396 ms` restore) was
  measured on a ~129 KB dev dataset, not a production database.
- **Secret rotation:** Automated `FLOWGUARD_ENCRYPTION_KEY` rotation is not yet
  implemented; back up the key securely in a secret manager.
- **TLS & ingress:** FlowGuard serves plain HTTP; terminate TLS at a reverse
  proxy (Caddy, nginx, Traefik, or cloud LB).
- **External audit:** FlowGuard has not undergone an independent third-party
  security audit and carries no compliance certifications.
- **Chaos testing scope:** Automated multi-process `SIGKILL` and disk-pressure
  orchestration are not yet automated in CI. See
  [`acceptance-audit.md`](../operations/acceptance-audit.md).
