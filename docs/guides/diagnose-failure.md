# Diagnose a failure

Status: **partial.** Execution-level signals are available now; incident
classification and the diagnosis UI arrive in Milestone 4.

## What FlowGuard records today

- Instance health: `connected`, `auth_failed`, `unreachable`, `incompatible`,
  with `last_error` and `last_synced_at`.
- Per-execution metadata from n8n: status (`success`, `error`, `crashed`,
  `canceled`, `unknown`, `new`, `running`, `waiting`), mode, start/stop times,
  retry links (`retryOf`, `retrySuccessId`) and workflow version.
- Workflow inventory with `present`/`active` state and version IDs.
- Structured logs with request IDs and an append-only audit trail.

## How to diagnose today

1. Open the instance page; check the connection status and `last_error`.
2. Filter executions by status in the table (e.g. `crashed`, `error`).
3. Correlate with n8n's execution ID (same numeric ID) and n8n's own logs.
4. Check whether the workflow is still `present` and active; a renamed or
   archived workflow can look like a failure.
5. Check retries: an execution with `retryOf` is a retry of an earlier one.

## What FlowGuard deliberately does not claim

- A failed execution is not necessarily a failed business operation.
- A successful execution is not a verified business outcome.
- `unknown` (lost response, crashed worker) is never reported as `failed`.

## Planned (Milestone 4)

Failure classification, root-cause hints, dependency error grouping, incident
deduplication, and an incident detail view with evidence and suggested next
actions. See [`../domain-model.md`](../domain-model.md) and
[`../architecture/reliability.md`](../architecture/reliability.md).
