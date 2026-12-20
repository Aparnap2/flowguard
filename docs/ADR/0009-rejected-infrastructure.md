# ADR-0009 — Rejected infrastructure for the initial release

- Status: Accepted
- Date: 2026-12-20

## Context

Kafka, Temporal, Redis, Kubernetes and a React frontend are common defaults for
"serious" platforms. Each adds operational surface that a single-operator,
self-hosted reliability tool cannot justify before demand is proven.

## Decision

Do not adopt for the initial release:

| Technology | Why not (now) |
| --- | --- |
| Kafka | No need for distributed event streaming; PostgreSQL inbox suffices. |
| Temporal | We observe n8n; we do not replace its execution engine. |
| Redis | PostgreSQL-backed jobs cover FlowGuard's workload. |
| Kubernetes | Operational overhead unjustified for early self-hosted installs. |
| React | HTMX + server-rendered HTML covers the dashboard. |
| Microservices | Deployment/network complexity without a demonstrated need. |

## Consequences

- Smaller footprint, fewer failure modes, easier onboarding.
- Revisit only with measured evidence (throughput, multi-tenant scale,
  team-size constraints), recorded as a superseding ADR.
