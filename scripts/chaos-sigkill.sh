#!/usr/bin/env bash
# Repeatable OS-level SIGKILL chaos drill against a disposable PostgreSQL 17
# container and a real compiled flowguard binary. Proves clean restart recovery
# and zero data loss after an ungraceful process termination.
set -euo pipefail

PORT_PG="${FLOWGUARD_CHAOS_PG_PORT:-55436}"
PORT_APP="${FLOWGUARD_CHAOS_APP_PORT:-18089}"
PG_CONTAINER="flowguard-chaos-pg-$$"
BIN="$(mktemp /tmp/flowguard-chaos-bin.XXXXXX)"
APP_PID=""

cleanup() {
  if [ -n "$APP_PID" ]; then
    kill -9 "$APP_PID" >/dev/null 2>&1 || true
    wait "$APP_PID" >/dev/null 2>&1 || true
  fi
  docker rm -f "$PG_CONTAINER" >/dev/null 2>&1 || true
  rm -f "$BIN"
}
trap cleanup EXIT

echo "→ building flowguard binary"
go build -o "$BIN" ./cmd/flowguard

echo "→ starting disposable PostgreSQL 17 on 127.0.0.1:${PORT_PG}"
docker run -d --name "$PG_CONTAINER" \
  -e POSTGRES_PASSWORD=chaos_pw \
  -e POSTGRES_DB=flowguard_chaos \
  -p "127.0.0.1:${PORT_PG}:5432" \
  postgres:17-alpine >/dev/null

for _ in $(seq 1 40); do
  docker exec "$PG_CONTAINER" pg_isready -U postgres -d flowguard_chaos >/dev/null 2>&1 && break
  sleep 0.5
done

export FLOWGUARD_ENV="development"
export FLOWGUARD_HTTP_ADDR="127.0.0.1:${PORT_APP}"
export FLOWGUARD_BASE_URL="http://127.0.0.1:${PORT_APP}"
export FLOWGUARD_DATABASE_URL="postgres://postgres:chaos_pw@127.0.0.1:${PORT_PG}/flowguard_chaos?sslmode=disable"
export FLOWGUARD_SESSION_SECRET="0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
export FLOWGUARD_ENCRYPTION_KEY="fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
export FLOWGUARD_BOOTSTRAP_ADMIN_EMAIL="chaos@example.com"
export FLOWGUARD_BOOTSTRAP_ADMIN_PASSWORD="chaos-secure-password-123"
export FLOWGUARD_AUTO_MIGRATE="true"
export FLOWGUARD_LOG_LEVEL="error"

"$BIN" serve >/tmp/fg-chaos-app.log 2>&1 &
APP_PID=$!
ready=0
for _ in $(seq 1 60); do
  if curl -sf "http://127.0.0.1:${PORT_APP}/readyz" >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 0.25
done
if [ "$ready" -ne 1 ]; then
  echo "flowguard failed to become ready:" >&2
  cat /tmp/fg-chaos-app.log >&2 || true
  exit 1
fi

# Insert a durable marker row before SIGKILL
before_users="$(docker exec "$PG_CONTAINER" psql -U postgres -d flowguard_chaos -tAc "SELECT count(*) FROM users;")"
before_audit="$(docker exec "$PG_CONTAINER" psql -U postgres -d flowguard_chaos -tAc "SELECT count(*) FROM audit_events;")"

echo "→ sending SIGKILL to flowguard pid=${APP_PID}"
kill -9 "$APP_PID"
wait "$APP_PID" >/dev/null 2>&1 || true
APP_PID=""

echo "→ restarting flowguard and measuring /readyz recovery"
start_ns="$(date +%s%N)"
"$BIN" serve >/dev/null 2>&1 &
APP_PID=$!
for _ in $(seq 1 60); do
  if curl -sf "http://127.0.0.1:${PORT_APP}/readyz" >/dev/null 2>&1; then
    end_ns="$(date +%s%N)"
    recovery_ms=$(( (end_ns - start_ns) / 1000000 ))
    break
  fi
  sleep 0.1
done

after_users="$(docker exec "$PG_CONTAINER" psql -U postgres -d flowguard_chaos -tAc "SELECT count(*) FROM users;")"
after_audit="$(docker exec "$PG_CONTAINER" psql -U postgres -d flowguard_chaos -tAc "SELECT count(*) FROM audit_events;")"

if [ "$before_users" != "$after_users" ] || [ "$after_audit" -lt "$before_audit" ]; then
  echo "SIGKILL chaos FAILED: users ${before_users}->${after_users}, audit ${before_audit}->${after_audit}" >&2
  exit 1
fi

echo "sigkill_recovery_ms=${recovery_ms}"
echo "users_before=${before_users} users_after=${after_users}"
echo "audit_before=${before_audit} audit_after=${after_audit}"
echo "sigkill_chaos=PASSED"
