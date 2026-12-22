#!/usr/bin/env bash
# Creates a consistent logical PostgreSQL backup (-Fc) plus SHA-256 checksum.
set -euo pipefail

DB_CONTAINER="${FLOWGUARD_DB_CONTAINER:-flowguard-db-1}"
DB_USER="${FLOWGUARD_DB_USER:-flowguard}"
DB_NAME="${FLOWGUARD_DB_NAME:-flowguard}"
OUT_DIR="${1:-./backups}"
TS="$(date -u +%Y%m%dT%H%M%SZ)"
DUMP_FILE="${OUT_DIR}/flowguard-${TS}.dump"

mkdir -p "$OUT_DIR"

start_ns="$(date +%s%N)"
docker exec -i "$DB_CONTAINER" pg_dump -U "$DB_USER" -d "$DB_NAME" -Fc > "$DUMP_FILE"
end_ns="$(date +%s%N)"
elapsed_ms=$(( (end_ns - start_ns) / 1000000 ))

sha256sum "$DUMP_FILE" > "${DUMP_FILE}.sha256"
size_bytes="$(wc -c < "$DUMP_FILE" | tr -d ' ')"

echo "backup_file=${DUMP_FILE}"
echo "size_bytes=${size_bytes}"
echo "backup_duration_ms=${elapsed_ms}"
echo "checksum_file=${DUMP_FILE}.sha256"
