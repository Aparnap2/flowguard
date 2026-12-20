# ADR-0005 — n8n public API only, polling-first

- Status: Accepted
- Date: 2026-12-20

## Context

n8n's editor uses a private `/rest` API and undocumented internal events. Those
are unstable, unsupported and may change without notice. The documented public
API (`/api/v1`) exposes workflows and executions with API-key authentication,
pagination and documented error semantics.

## Decision

Integrate only through the documented public API. Use polling as the reliable
baseline, with optional webhook notifications where a supported integration
exists. Build a versioned adapter (`N8nClient` interface) so schema differences
are isolated.

## Consequences

- Stable, supportable integration; no dependency on internals.
- Polling introduces latency and API load; mitigated with incremental cursors,
  configurable intervals and reconciliation.
- Execution ordering is never assumed; missed events are reconciled.
- Credentials are never logged; least-privilege API keys are documented.
