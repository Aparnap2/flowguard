# Connect n8n

Status: **available now** (Milestone 2).

## What FlowGuard uses

Only n8n's documented public API under `/api/v1` with the `X-N8N-API-KEY` header.
FlowGuard never calls the private `/rest` editor API, never reads n8n's database,
and never needs your n8n login.

Verified against `n8nio/n8n:3.4.3`:

| Concern | Behaviour |
| --- | --- |
| Auth header | `X-N8N-API-KEY: <key>`; `Authorization: Bearer` does not work for API keys |
| List envelope | `{"data": [...], "nextCursor": string \| null}` |
| Workflows cursor | offset-based (opaque) |
| Executions cursor | keyset on execution ID (opaque), newest first |
| Execution statuses | `new`, `running`, `waiting`, `success`, `error`, `crashed`, `canceled`, `unknown` |
| Rate limiting | `429` possible; `Retry-After` is honoured when present |
| Errors | `{"message": "..."}` only; `403` does not name the missing scope |
| Push/webhooks | none for executions in the public API; FlowGuard polls |

## Required key scopes

Minimum for FlowGuard: `workflow:read`, `workflow:list`, `execution:read`,
`execution:list`. Add `tag:read`/`tag:list` if tag names are needed.
`execution:reveal` is never requested: FlowGuard polls metadata with
`includeData=false`.

## Networking

FlowGuard connects outbound to the base URL you configure.

- **Same Docker Compose network:** use the service/container name, e.g.
  `http://n8n-main:5678`.
- **n8n on the Docker host:** `http://host.docker.internal:5678` (Docker Desktop,
  or `extra_hosts: ["host.docker.internal:host-gateway"]` on Linux).
- **Another machine:** `http://10.x.x.x:5678` or an HTTPS hostname.

The SSRF guard allows loopback and private ranges (self-hosted n8n commonly lives
there) but blocks metadata/link-local/multicast addresses, checks the address at
resolve *and* dial time, disables environment proxies, and never follows
redirects. A base URL with embedded credentials, a query or a fragment is
rejected.

## Verify

1. **Test connection** in the UI → `connected`.
2. **Sync now** → workflow inventory appears.
3. `GET /api/v1/workflows` with curl and the same key should return the same IDs.

## Troubleshooting

| Status | Meaning | Fix |
| --- | --- | --- |
| `auth_failed` | 401/403 from n8n | Key revoked/expired or missing scopes; create a new key |
| `unreachable` | Connection/DNS/timeout/5xx | Check URL, network, n8n health; check `last_error` |
| `incompatible` | 404/400 on `/api/v1` | Wrong base URL or n8n version without the public API |
| `pending` | Never tested | Press **Test connection** |

Rotating a key currently means removing and re-adding the instance; a rotation
path is tracked in [`architecture/fmea.md`](../architecture/fmea.md).
