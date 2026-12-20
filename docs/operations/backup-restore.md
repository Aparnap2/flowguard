# Backup and restore

FlowGuard keeps all durable state in one PostgreSQL database. Losing it means
losing the audit trail, stored n8n credentials (they are encrypted with
`FLOWGUARD_ENCRYPTION_KEY`) and discovered history.

## What to back up

1. **PostgreSQL** — the only application state.
2. **`.env` / secrets** — `FLOWGUARD_ENCRYPTION_KEY` is required to decrypt stored
   n8n API keys; store it in a secret manager, never in the repository.
   Losing it means re-entering every n8n key.

## Backup

```bash
# Consistent logical dump (adjust the service name/user/db)
docker compose -f deploy/docker-compose.yml exec -T db \
  pg_dump -U flowguard -d flowguard -Fc > flowguard-$(date -u +%Y%m%dT%H%MZ).dump
```

- Encrypt the dump at rest and copy it off the host.
- Daily backups are the minimum; keep enough history to cover a bad migration.
- Test restores on a schedule, not only when needed.

## Restore

```bash
# Stop the app so nothing writes during the restore
docker compose -f deploy/docker-compose.yml stop app

# Recreate an empty database, then restore
docker compose -f deploy/docker-compose.yml exec -T db \
  dropdb -U flowguard --if-exists flowguard
docker compose -f deploy/docker-compose.yml exec -T db \
  createdb -U flowguard flowguard
docker compose -f deploy/docker-compose.yml exec -T db \
  pg_restore -U flowguard -d flowguard --clean --if-exists < flowguard-20261220T0000Z.dump

docker compose -f deploy/docker-compose.yml start app
curl -sf http://localhost:8080/readyz
```

Restore the matching `.env` (same `FLOWGUARD_ENCRYPTION_KEY`) or stored n8n keys
will fail to decrypt and must be re-entered.

## Targets

RPO/RTO are not yet published: a restore drill must be executed and recorded
before claiming any number. The drill checklist:

- [ ] Restore into a clean database from a real dump
- [ ] `/readyz` green and login works
- [ ] Existing sessions/instances/executions visible
- [ ] n8n connection test succeeds (encryption key matches)
- [ ] Recorded duration and any data loss window

## Related

- Recovery design and failure classes: [`../guides/recovery.md`](../guides/recovery.md)
- Failure scenarios: [`../architecture/fmea.md`](../architecture/fmea.md)
