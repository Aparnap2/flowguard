# FlowGuard — Operations

## 1. Deployment

Supported deployment: **Docker Compose** (app + PostgreSQL 17).

```bash
make env     # .env from .env.example with a generated session secret
make up      # docker compose -f deploy/docker-compose.yml up -d --build
```

The app container runs as a non-root user with a read-only root filesystem, no
Linux capabilities and `no-new-privileges`. All state lives in PostgreSQL (named
volume). Templates and static assets are embedded in the binary.

## 2. Configuration reference

All configuration is environment-only. Unknown or invalid values fail startup
with a clear error (fail fast, never run with a half-valid config).

| Variable | Default | Notes |
| --- | --- | --- |
| `FLOWGUARD_ENV` | `development` | `development` \| `production` |
| `FLOWGUARD_HTTP_ADDR` | `:8080` | Listen address |
| `FLOWGUARD_BASE_URL` | `http://localhost:8080` | Used for absolute links and cookie policy |
| `FLOWGUARD_DATABASE_URL` | — | **Required.** `postgres://…` |
| `FLOWGUARD_SESSION_SECRET` | — | **Required in production**, ≥ 32 bytes, base64/hex or raw |
| `FLOWGUARD_ENCRYPTION_KEY` | — | Required in production; 32-byte key for AES-256-GCM (M2 credentials) |
| `FLOWGUARD_SESSION_TTL` | `12h` | Absolute session lifetime |
| `FLOWGUARD_SESSION_IDLE_TIMEOUT` | `30m` | Sliding idle timeout |
| `FLOWGUARD_AUTO_MIGRATE` | `true` | Apply migrations at startup |
| `FLOWGUARD_LOG_LEVEL` | `info` | `debug` \| `info` \| `warn` \| `error` |
| `FLOWGUARD_LOG_FORMAT` | `json` in prod, `text` in dev | `json` \| `text` |
| `FLOWGUARD_HTTP_READ_TIMEOUT` | `10s` | |
| `FLOWGUARD_HTTP_WRITE_TIMEOUT` | `30s` | |
| `FLOWGUARD_HTTP_IDLE_TIMEOUT` | `120s` | |
| `FLOWGUARD_SHUTDOWN_TIMEOUT` | `20s` | Graceful drain |
| `FLOWGUARD_MAX_BODY_BYTES` | `1048576` | 1 MiB request body limit |
| `FLOWGUARD_LOGIN_RATE_LIMIT` | `10` | Attempts per window per IP |
| `FLOWGUARD_LOGIN_RATE_WINDOW` | `15m` | |
| `FLOWGUARD_BOOTSTRAP_ADMIN_EMAIL` | — | Creates initial owner if none exists |
| `FLOWGUARD_BOOTSTRAP_ADMIN_PASSWORD` | — | Min 12 chars; ignored once an owner exists |
| `FLOWGUARD_DB_MAX_CONNS` | `10` | pgx pool size |
| `FLOWGUARD_DB_MIN_CONNS` | `1` | |
| `FLOWGUARD_DB_MAX_CONN_LIFETIME` | `1h` | |
| `FLOWGUARD_TRUSTED_PROXY_CIDRS` | — | Comma-separated; enables `X-Forwarded-For` parsing |

Milestone 2 adds: `FLOWGUARD_N8N_POLL_INTERVAL`, `FLOWGUARD_N8N_TIMEOUT`,
`FLOWGUARD_N8N_MAX_PAGES`, `FLOWGUARD_INGEST_MAX_BYTES`,
`FLOWGUARD_JOB_MAX_ATTEMPTS`, `FLOWGUARD_JOB_MAX_ELAPSED`.

## 3. Health & readiness

| Endpoint | Meaning |
| --- | --- |
| `GET /healthz` | Process liveness; no dependencies. 200 while the process runs. |
| `GET /readyz` | Readiness; pings the database with a short timeout. 503 when the DB is unavailable. |
| `GET /metrics` | Prometheus text metrics (requests, status classes, latency, pool stats, build info). |

Compose healthcheck uses the binary itself (`flowguard healthcheck`) so the
runtime image needs no shell or curl.

## 4. Upgrades

1. Back up the database (`docs/guides/recovery.md`).
2. Pull the new image; review `CHANGELOG`/release notes for migrations.
3. `docker compose up -d` — migrations run at startup (or explicitly with
   `flowguard migrate up`).
4. Verify `/readyz` and the dashboard.
5. The binary refuses to start against a **newer** schema than it knows.

Rollback: restore the backup, or deploy the previous image if no destructive
migration ran. Destructive changes follow expand → backfill → contract across
releases.

## 5. Capacity & resource limits

| Resource | Default | Notes |
| --- | --- | --- |
| App memory | ~30–60 MB idle target | measured, not guaranteed until benchmarked |
| DB pool | 10 connections | single-node installs |
| Concurrent HTTP | bounded by timeouts + pool | |
| Request body | 1 MiB | configurable |
| Log volume | one line per request at info | `debug` is opt-in |

Benchmarks are published only with the hardware profile used.

## 6. Backups (operator checklist)

- [ ] Daily encrypted `pg_dump` configured
- [ ] Restore drill executed and recorded
- [ ] `.env` secrets stored in a secret manager, not in the repository
- [ ] TLS terminated by reverse proxy; HSTS enabled
- [ ] PostgreSQL port not exposed publicly
- [ ] Container runs non-root with read-only rootfs

## 7. Troubleshooting

| Symptom | Check |
| --- | --- |
| 503 on `/readyz` | Database reachable? credentials? pool exhausted? |
| Login always fails | User exists? password policy? rate limited? (audit log) |
| Migrations fail at startup | Schema newer than binary? migration checksum mismatch? |
| High memory | Check `/metrics` pool stats and request rates; look for large payloads |
| Session lost | Cookie `Secure` on plain HTTP? clock skew? idle timeout? |

## 8. Log fields

`time`, `level`, `msg`, `request_id`, `method`, `path`, `status`, `duration_ms`,
`bytes`, `user_id`, `remote_ip`, `error`. Never credentials or payload bodies.
