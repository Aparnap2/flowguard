#!/usr/bin/env bash
# Imports the permanent demo workflows (A healthy, B failure, C silent business
# failure) into an n8n instance through the public API and activates them.
#
# Requires an n8n API key with workflow create/read/list/update/activate scopes:
#   N8N_BASE_URL=http://127.0.0.1:5678 N8N_API_KEY=... scripts/import-demo-workflows.sh
# The key is read from the environment and never printed.
set -euo pipefail

: "${N8N_BASE_URL:?set N8N_BASE_URL (e.g. http://127.0.0.1:5678)}"
: "${N8N_API_KEY:?set N8N_API_KEY (n8n API key with workflow write scopes)}"

cd "$(dirname "$0")/.."
api() { curl -sS -H "X-N8N-API-KEY: ${N8N_API_KEY}" -H 'Content-Type: application/json' "$@"; }

# Remove previous demo workflows so the import is repeatable.
api "${N8N_BASE_URL}/api/v1/workflows?limit=250" |
  jq -r '.data[] | select(.name | startswith("fg-demo-")) | .id' |
  while read -r id; do
    [ -n "$id" ] || continue
    api -X DELETE "${N8N_BASE_URL}/api/v1/workflows/${id}" >/dev/null || true
    echo "removed previous demo workflow ${id}"
  done

for file in testdata/n8n/workflow-*.json; do
  created=$(api -X POST "${N8N_BASE_URL}/api/v1/workflows" --data @"$file")
  id=$(printf '%s' "$created" | jq -r '.id // empty')
  name=$(printf '%s' "$created" | jq -r '.name // empty')
  if [ -z "$id" ]; then
    echo "failed to create ${file}: $(printf '%s' "$created" | jq -c '{message,error}' 2>/dev/null || echo 'invalid response')" >&2
    exit 1
  fi
  activated=$(api -X POST "${N8N_BASE_URL}/api/v1/workflows/${id}/activate")
  active=$(printf '%s' "$activated" | jq -r '.active // false')
  echo "created ${name} (${id}) active=${active}"
done
