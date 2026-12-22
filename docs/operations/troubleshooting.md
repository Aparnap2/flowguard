# Troubleshooting

## Startup

| Symptom | Check |
| --- | --- |
| Invalid configuration | The error lists every offending variable; compare with [configuration](../getting-started/configuration.md) |
| `database schema version N is newer than this binary` | Deploy the matching FlowGuard version; never downgrade silently |
| Migrations fail | Database reachable? Enough privileges? See logs with the advisory-lock error |
| `FLOWGUARD_ENCRYPTION_KEY` warning | Set a 32-byte key; instance registration is unavailable without it |

## Runtime

| Symptom | Check |
| --- | --- |
| 503 on `/readyz` | PostgreSQL reachable? credentials? pool exhausted? |
| Login always fails | User exists? rate-limited (429 + `Retry-After`)? audit log shows attempts |
| Session lost | `Secure` cookie on plain HTTP? clock skew? idle timeout? |
| High memory | `/metrics` pool stats and request rate; large payloads are capped at 1 MiB |

## n8n integration

| Symptom | Check |
| --- | --- |
| Status `unreachable` | Base URL from inside the FlowGuard container (`curl` from another container is the proof); DNS name; n8n port binding |
| `last_error` mentions `server misbehaving` / lookup failure | FlowGuard is not on the n8n Docker network, or the container was recreated; reattach or use a reachable host |
| Status `auth_failed` | API key revoked/expired or missing scopes; create a new key |
| Status `incompatible` | Wrong base URL (404 on `/api/v1`) or unsupported n8n version |
| No executions after a successful run | n8n may prune them: `EXECUTIONS_DATA_SAVE_ON_SUCCESS=none` soft-deletes successful executions so the public API hides them |
| Fewer executions than expected | Sync window is the last 24 h on first sync, then `last_sync − 10 min`; older rows need reconciliation |
| Tags missing | The key lacks `tag:list`/`tag:read` |
| Sync job keeps retrying | River job errors are in the app logs with `job_id`/`job_kind`; 3 attempts max |

## Logs

Structured JSON in production (`FLOWGUARD_LOG_FORMAT=json`), text in
development. Fields: `time`, `level`, `msg`, `request_id`, `method`, `path`,
`status`, `duration_ms`, `bytes`, `user_id`, `remote_ip`, `error`. FlowGuard
never logs credentials or execution payloads.

```bash
docker compose -f deploy/docker-compose.yml logs -f --tail=100 app
```

## Related

- [Runbook](runbook.md)
- [Failure readiness](../architecture/reliability.md)
- [FMEA](../architecture/fmea.md)
