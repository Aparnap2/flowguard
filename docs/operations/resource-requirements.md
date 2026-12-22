# Resource requirements

FlowGuard is designed for small self-hosted deployments: one Go binary plus
PostgreSQL.

| Resource | Default / target | Notes |
| --- | --- | --- |
| App memory | ~30–60 MB idle target | measured, not guaranteed until benchmarked |
| DB pool | 10 connections | `FLOWGUARD_DB_MAX_CONNS` |
| Concurrent HTTP | bounded by timeouts + pool | |
| Request body | 1 MiB | `FLOWGUARD_MAX_BODY_BYTES` |
| Log volume | one line per request at info | `debug` is opt-in |
| Background jobs | up to 5 River workers | `internal/jobs` |
| n8n sync | one page (default 100, max 250) per request | page cap fails loudly |

Guidance:

- CPU is mostly idle; any 1–2 vCPU host handles a single instance.
- Disk is dominated by PostgreSQL growth from stored execution metadata; add
  retention before long-running instances (see the plan).
- No Redis, no sidecar, no second runtime is required.

Benchmarks are published only with the hardware profile used. Targets are
tracked in [`../architecture/overview.md`](../architecture/overview.md) and the
delivery plan.
