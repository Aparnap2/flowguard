#!/usr/bin/env bash
# Generates a local .env from .env.example with fresh random secrets.
# Refuses to overwrite an existing .env.
set -euo pipefail

cd "$(dirname "$0")/.."

if [ -f .env ]; then
  echo ".env already exists; remove it first to regenerate" >&2
  exit 1
fi

if ! command -v openssl >/dev/null 2>&1; then
  echo "openssl is required to generate secrets" >&2
  exit 1
fi

session_secret="$(openssl rand -hex 32)"
encryption_key="$(openssl rand -hex 32)"
db_password="$(openssl rand -hex 16)"

umask 077
sed \
  -e "s|__GENERATE_SESSION_SECRET__|${session_secret}|g" \
  -e "s|__GENERATE_ENCRYPTION_KEY__|${encryption_key}|g" \
  -e "s|__GENERATE_DB_PASSWORD__|${db_password}|g" \
  .env.example > .env

echo "Wrote .env with generated secrets (mode 0600)."
echo "Review FLOWGUARD_BOOTSTRAP_ADMIN_PASSWORD before exposing the app."
