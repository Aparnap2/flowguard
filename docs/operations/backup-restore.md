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

## Automated scripts

- Backup with SHA-256 checksum: [`scripts/backup-db.sh`](../../scripts/backup-db.sh)
- Clean restore + migration & 23-table row-count verification: [`scripts/restore-verify.sh`](../../scripts/restore-verify.sh)

```bash
./scripts/backup-db.sh ./backups
./scripts/restore-verify.sh ./backups/flowguard-YYYYMMDDTHHMMSSZ.dump
```

## Targets & latest verified drill (2026-12-22)

Latest clean restore drill against `flowguard-db-1` (PostgreSQL 17, schema version `10`):

- **Backup size:** `128,831` bytes (compressed `-Fc`)
- **Backup duration:** `202 ms`
- **SHA-256 verification:** `OK`
- **Clean restore duration (measured RTO on local dev dataset):** `396 ms`
- **Table row-count parity:** `23 / 23` core tables matched exactly (including `audit_events=35`, `operation_transitions=14`, `event_inbox=4`, `business_operations=3`, `n8n_workflows=9`, `n8n_executions=4`)
- **PostgreSQL restart recovery (`docker restart flowguard-db-1` → `/readyz`):** `537 ms`, zero lost rows

> **Honest scope note:** these numbers reflect the local single-host dev dataset (~129 KB dump). Production RPO/RTO depend on backup schedule frequency, off-host storage latency, and database size.

- [x] Restore into a clean database from a real dump
- [x] Schema migration version matches (`10`)
- [x] Exact row-count parity across 23 core tables
- [x] Recorded backup/restore and DB restart recovery timings
- [ ] Off-host encrypted backup automation (deployment-specific)

## Off-host encrypted backup examples

Always encrypt dumps before leaving the host, and keep `FLOWGUARD_ENCRYPTION_KEY`
in a separate secret manager:

```bash
# 1. Create a verified local dump
./scripts/backup-db.sh ./backups

# 2. Encrypt with age (https://age-encryption.org)
age -r "$AGE_RECIPIENT_PUBLIC_KEY" -o ./backups/latest.dump.age ./backups/flowguard-*.dump

# 3. Upload to any S3-compatible bucket (AWS S3, Cloudflare R2, MinIO, Backblaze B2)
aws s3 cp ./backups/latest.dump.age "s3://${BACKUP_BUCKET}/flowguard/flowguard-$(date -u +%Y%m%d).dump.age"

# Or snapshot with restic (encrypted + deduplicated)
restic -r "s3:${RESTIC_ENDPOINT}/${BACKUP_BUCKET}" backup ./backups
```

### Bounded retention cleanup
FlowGuard provides `Store.RunRetentionCleanup(ctx, RetentionPolicy{...})` to
prune expired `processed` `event_inbox` rows and finished
`reconciliation_attempts` in bounded batches while **never** touching
`audit_events`, `dead_letter`, or in-flight events.

## Related

- Recovery design and failure classes: [`../guides/recovery.md`](../guides/recovery.md)
- Failure scenarios: [`../architecture/fmea.md`](../architecture/fmea.md)
