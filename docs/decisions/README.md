# Architecture decisions

One record per consequential decision. New records get the next number; a
superseded record keeps its file and is marked superseded.

| ADR | Decision | Status |
| --- | --- | --- |
| [0001](0001-modular-monolith.md) | Modular monolith, one binary | Accepted |
| [0002](0002-postgres-only.md) | PostgreSQL only (no SQLite mode) | Accepted |
| [0003](0003-river-jobs.md) | River for background jobs | Accepted |
| [0004](0004-sqlc.md) | sqlc instead of an ORM | Accepted |
| [0005](0005-n8n-public-api.md) | n8n public API only | Accepted |
| [0006](0006-html-template.md) | `html/template` for M1 | Superseded by 0010 |
| [0007](0007-htmx.md) | HTMX over a SPA | Accepted |
| [0008](0008-metadata-first-evidence.md) | Metadata-first evidence retention | Accepted |
| [0009](0009-rejected-infrastructure.md) | Rejected infrastructure (Kafka, Temporal, Redis, K8s) | Accepted |
| [0010](0010-templ.md) | templ components for the UI | Accepted |

Related: [`../architecture/overview.md`](../architecture/overview.md),
[`../research.md`](../research.md).
