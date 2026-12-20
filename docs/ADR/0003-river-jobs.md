# ADR-0003 — River (PostgreSQL-backed jobs), no Redis for FlowGuard

- Status: Accepted
- Date: 2026-12-20

## Context

Ingestion processing, polling and maintenance need asynchronous jobs with
retries and concurrency limits. n8n queue mode already uses Redis, but that is
n8n's execution infrastructure; duplicating it inside FlowGuard adds an
operational dependency without a demonstrated need.

## Decision

Use River, which stores jobs in PostgreSQL and supports transactional job
insertion (enqueue in the same transaction as the business write). Implement an
explicit `job_failures` table for terminal failures instead of relying on River's
Pro dead-letter feature.

## Consequences

- One fewer service to operate and back up; jobs commit atomically with state.
- At-least-once job delivery; handlers must be idempotent (required anyway).
- River's advanced features are Pro; we own the terminal-failure and
  reprocessing path explicitly.
- If measured throughput later exceeds a single PostgreSQL's capacity, revisit.
