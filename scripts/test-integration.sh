#!/usr/bin/env bash
# Runs PostgreSQL-backed integration tests against a disposable container.
# No host PostgreSQL installation is required; the container is always removed.
set -euo pipefail

PORT="${FLOWGUARD_IT_PORT:-55433}"
CONTAINER="flowguard-it-postgres-$$"
IMAGE="${FLOWGUARD_IT_PG_IMAGE:-postgres:17-alpine}"

cleanup() {
  docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "→ starting disposable PostgreSQL (${IMAGE}) on 127.0.0.1:${PORT}"
docker run -d --name "$CONTAINER" \
  -e POSTGRES_PASSWORD=flowguard_it \
  -e POSTGRES_DB=flowguard_test \
  -p "127.0.0.1:${PORT}:5432" \
  "$IMAGE" >/dev/null

ready=0
for _ in $(seq 1 60); do
  if docker exec "$CONTAINER" pg_isready -U postgres -d flowguard_test >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 0.5
done
if [ "$ready" -ne 1 ]; then
  echo "PostgreSQL did not become ready" >&2
  docker logs --tail 50 "$CONTAINER" >&2 || true
  exit 1
fi

export FLOWGUARD_TEST_DATABASE_URL="postgres://postgres:flowguard_it@127.0.0.1:${PORT}/flowguard_test?sslmode=disable"
echo "→ running integration tests"
# Packages run sequentially because each package resets the disposable test
# database; parallel package execution would make integration tests interfere.
go test -tags=integration -race -count=1 -p 1 ./internal/storage ./internal/web ./internal/jobs ./internal/recovery ./internal/reconciliation
