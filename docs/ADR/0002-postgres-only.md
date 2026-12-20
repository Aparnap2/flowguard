# ADR-0002 — PostgreSQL as the only persistence mode

- Status: Accepted
- Date: 2026-12-20

## Context

SQLite could reduce setup friction for single-user installs. It permits
concurrent readers in WAL mode but still has a single writer, requires same-host
storage, and would create a second persistence mode with its own concurrency
semantics, migration path and test matrix.

## Decision

PostgreSQL 17 is the default and only supported database, including single-user
installations.

## Consequences

- One persistence model, one set of concurrency semantics, one migration path.
- Native `JSONB`, unique constraints, `SELECT … FOR UPDATE`, advisory locks and
  a Postgres-backed job queue.
- Operators must run one extra container; Docker Compose makes this a single
  command.
- Revisit only if onboarding data shows SQLite is a decisive adoption blocker.
