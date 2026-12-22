# First workflow

Goal: connect FlowGuard to your n8n instance, discover its workflows and see a
real execution. Contract testing follows in Milestone 3.

## 1. Start FlowGuard

Follow [installation](installation.md). You need the app at
<http://localhost:8080> and the owner credentials from `.env`.

## 2. Create an n8n API key

In n8n open **Settings → n8n API → Create API key**. Give it at least:

- `workflow:read`, `workflow:list`
- `execution:read`, `execution:list`
- optional `tag:read`/`tag:list` if you want tag names

Copy the key once; n8n never shows it again.

## 3. Make n8n reachable

FlowGuard runs in a container, so `127.0.0.1:5678` means FlowGuard itself, not
your host. Use the same Docker network (e.g. `http://n8n-main:5678`), a private
LAN address, or `host.docker.internal` on Docker Desktop. Details and the SSRF
policy: [connect n8n](../guides/connect-n8n.md).

## 4. Add the instance

Sign in → **n8n** → fill **Name**, **Base URL**, **API key** → **Save instance**.
The key is encrypted with AES-256-GCM bound to the instance ID and is never
shown again.

## 5. Test and sync

Press **Test connection**: the status becomes `connected` (or explains
`auth_failed`, `unreachable`, `incompatible`). Press **Sync now**: the workflow
inventory and recent execution metadata appear on the instance page. A
background River job repeats the sync every minute.

## 6. Produce an execution

Trigger any workflow in n8n (webhook, schedule or manual run), then open the
instance page after the next sync. The execution row shows n8n's status, mode
and timestamps. FlowGuard stores metadata only (`includeData=false`); payloads
are not copied by default.

> Note: if n8n is configured with `EXECUTIONS_DATA_SAVE_ON_SUCCESS=none`,
> successful executions are soft-deleted and invisible to the public API. Use an
> n8n setting that saves executions for the demo.

## 7. Next

- [Create a contract](../guides/create-contract.md) — the evaluator package is
  ready; the contract editor arrives with the Test Lab.
- [Connect n8n](../guides/connect-n8n.md)
