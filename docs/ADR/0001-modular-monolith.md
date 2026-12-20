# ADR-0001 — Modular monolith, single Go binary

- Status: Accepted
- Date: 2026-12-20
- Deciders: FlowGuard engineering

## Context

FlowGuard is an early self-hosted product that must be operable by a single
engineer or small agency, on a small footprint, next to an existing n8n install.
The domain (monitoring, verification, recovery) has strong transactional
invariants but no demonstrated need for independent scaling of components.

## Decision

Build one Go binary containing the web layer, domain services, n8n adapter,
ingestion, job workers and scheduler, backed by one PostgreSQL database.
Package boundaries represent business capabilities.

## Consequences

- Simple deployment: one container + PostgreSQL; one thing to back up, upgrade
  and observe.
- Invariants are enforced in one process and one database (transactions,
  unique constraints).
- Scaling is vertical first; workers can be split into a second process later
  (same binary, different subcommand) without changing the domain model.
- Risk: a single process couples failure domains — mitigated by bounded
  concurrency, timeouts, graceful shutdown and fail-closed readiness.
