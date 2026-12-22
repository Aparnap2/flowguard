# Configuration

All configuration is environment-only (`internal/config`). Invalid values fail
startup with an aggregated error naming the variable; a half-valid config never
runs.

| Variable | Default | Notes |
| --- | --- | --- |
| `FLOWGUARD_ENV` | `development` | `development` \| `production` |
| `FLOWGUARD_HTTP_ADDR` | `:8080` | Listen address |
| `FLOWGUARD_BASE_URL` | `http://localhost:8080` | Absolute links and cookie policy |
| `FLOWGUARD_DATABASE_URL` | — | **Required.** `postgres://…` |
| `FLOWGUARD_SESSION_SECRET` | — | **Required in production**, ≥ 32 bytes |
| `FLOWGUARD_ENCRYPTION_KEY` | — | 32-byte key (raw/hex/base64) for n8n API-key encryption. Required in production; instance registration is unavailable without it |
| `FLOWGUARD_SESSION_TTL` | `12h` | Absolute session lifetime |
| `FLOWGUARD_SESSION_IDLE_TIMEOUT` | `30m` | Sliding idle timeout (≤ TTL) |
| `FLOWGUARD_AUTO_MIGRATE` | `true` | Apply embedded migrations at startup; when off, the schema version is still checked |
| `FLOWGUARD_LOG_LEVEL` | `info` | `debug` \| `info` \| `warn` \| `error` |
| `FLOWGUARD_LOG_FORMAT` | `json` in prod, `text` in dev | `json` \| `text` |
| `FLOWGUARD_HTTP_READ_TIMEOUT` | `10s` | |
| `FLOWGUARD_HTTP_WRITE_TIMEOUT` | `30s` | |
| `FLOWGUARD_HTTP_IDLE_TIMEOUT` | `120s` | |
| `FLOWGUARD_SHUTDOWN_TIMEOUT` | `20s` | Graceful drain |
| `FLOWGUARD_MAX_BODY_BYTES` | `1048576` | Request body limit (1 KiB–64 MiB) |
| `FLOWGUARD_LOGIN_RATE_LIMIT` | `10` | Attempts per window per IP |
| `FLOWGUARD_LOGIN_RATE_WINDOW` | `15m` | |
| `FLOWGUARD_BOOTSTRAP_ADMIN_EMAIL` | — | Creates the initial owner only if none exists |
| `FLOWGUARD_BOOTSTRAP_ADMIN_PASSWORD` | — | Required with the email; ≥ 12 chars |
| `FLOWGUARD_DB_MAX_CONNS` | `10` | pgx pool size (1–1000) |
| `FLOWGUARD_DB_MIN_CONNS` | `1` | |
| `FLOWGUARD_DB_MAX_CONN_LIFETIME` | `1h` | |
| `FLOWGUARD_DB_MAX_CONN_IDLE_TIME` | `30m` | |
| `FLOWGUARD_TRUSTED_PROXY_CIDRS` | — | Comma-separated CIDRs; enables `X-Forwarded-For` |

Notes:

- Changing `FLOWGUARD_ENCRYPTION_KEY` makes stored n8n API keys unreadable; re-enter them from n8n.
- The n8n sync cadence is currently a code constant in `internal/jobs`
  (one minute); a configuration knob is planned with the polling settings.
- Compose overrides `FLOWGUARD_DATABASE_URL` to point at the `db` service.

See the [runbook](../operations/runbook.md) for health endpoints, upgrades and log fields.
