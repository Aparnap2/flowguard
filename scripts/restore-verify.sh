#!/usr/bin/env bash
# Verifies a FlowGuard PostgreSQL dump by restoring it into a clean temporary
# database inside the DB container, checking goose migration version and exact
# row counts against the live source database, and measuring restore RTO.
set -euo pipefail

if [ "$#" -lt 1 ]; then
  echo "usage: $0 <path-to-dump-file>" >&2
  exit 2
fi

DUMP_FILE="$1"
DB_CONTAINER="${FLOWGUARD_DB_CONTAINER:-flowguard-db-1}"
DB_USER="${FLOWGUARD_DB_USER:-flowguard}"
SRC_DB="${FLOWGUARD_DB_NAME:-flowguard}"
VERIFY_DB="flowguard_restore_verify_$$"

if [ ! -f "$DUMP_FILE" ]; then
  echo "dump file not found: $DUMP_FILE" >&2
  exit 1
fi
if [ -f "${DUMP_FILE}.sha256" ]; then
  sha256sum -c "${DUMP_FILE}.sha256"
fi

cleanup() {
  docker exec "$DB_CONTAINER" dropdb -U "$DB_USER" --if-exists "$VERIFY_DB" >/dev/null 2>&1 || true
}
trap cleanup EXIT

docker exec "$DB_CONTAINER" createdb -U "$DB_USER" "$VERIFY_DB"

start_ns="$(date +%s%N)"
docker exec -i "$DB_CONTAINER" pg_restore -U "$DB_USER" -d "$VERIFY_DB" --no-owner --no-privileges < "$DUMP_FILE"
end_ns="$(date +%s%N)"
rto_ms=$(( (end_ns - start_ns) / 1000000 ))

# Compare goose migration version
src_ver="$(docker exec "$DB_CONTAINER" psql -U "$DB_USER" -d "$SRC_DB" -tAc "SELECT COALESCE(max(version_id), 0) FROM goose_db_version WHERE is_applied;")"
dst_ver="$(docker exec "$DB_CONTAINER" psql -U "$DB_USER" -d "$VERIFY_DB" -tAc "SELECT COALESCE(max(version_id), 0) FROM goose_db_version WHERE is_applied;")"
if [ "$src_ver" != "$dst_ver" ]; then
  echo "migration mismatch: source=$src_ver restored=$dst_ver" >&2
  exit 1
fi

# Verify core table row counts match
tables=(
  users
  n8n_instances
  n8n_workflows
  n8n_executions
  contracts
  contract_versions
  event_inbox
  business_operations
  operation_checkpoints
  operation_transitions
  external_effects
  external_verifications
  consistency_runs
  consistency_items
  consistency_discrepancies
  recovery_plans
  recovery_attempts
  reconciliation_attempts
  compensation_contracts
  compensation_plans
  compensation_attempts
  drift_findings
  audit_events
)

mismatches=0
for tbl in "${tables[@]}"; do
  s_cnt="$(docker exec "$DB_CONTAINER" psql -U "$DB_USER" -d "$SRC_DB" -tAc "SELECT count(*) FROM ${tbl};")"
  d_cnt="$(docker exec "$DB_CONTAINER" psql -U "$DB_USER" -d "$VERIFY_DB" -tAc "SELECT count(*) FROM ${tbl};")"
  echo "table=${tbl} source=${s_cnt} restored=${d_cnt}"
  if [ "$s_cnt" != "$d_cnt" ]; then
    mismatches=$((mismatches + 1))
  fi
done

if [ "$mismatches" -ne 0 ]; then
  echo "restore verification FAILED: ${mismatches} table count mismatch(es)" >&2
  exit 1
fi

echo "migration_version=${dst_ver}"
echo "restore_rto_ms=${rto_ms}"
echo "restore_verification=PASSED"
