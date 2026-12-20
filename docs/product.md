# FlowGuard — Product Requirements & Positioning

_Grounded in the business-logic research dossier (see `docs/research.md`)._

## 1. Thesis

**Don't monitor workflows. Monitor whether business processes are working
correctly.**

The opportunity is the gap between *a workflow executing successfully* and *a
business process actually completing correctly*.

FlowGuard owns the operational lifecycle around an automation:

1. Understand what the workflow is supposed to do.
2. Verify that it does what it is supposed to do.
3. Detect when it stops behaving correctly.
4. Help diagnose the failure.
5. Recover safely where possible.
6. Preserve evidence of what happened.
7. Make ongoing maintenance easier.

FlowGuard is **not** a workflow editor, not an automation platform, and not a
replacement for n8n.

## 2. What n8n already does (do not rebuild)

| Capability | Native n8n | FlowGuard value |
| --- | --- | --- |
| Execution history | Yes | Cross-workflow operational overview, durable evidence |
| Error workflows | Yes | Failure classification and actionable diagnosis |
| Node-level retries | Yes | Safer, verified recovery policies |
| Workflow concurrency | Yes | Capacity and saturation visibility |
| Queue mode | Yes | Operational health monitoring |
| Execution pruning | Yes | Evidence preservation beyond n8n retention |
| Workflow version history | Yes | Regression and deployment attribution |
| Correctness testing | Partial evaluation features | Independent regression and contract testing |
| **Business outcome verification** | **Not guaranteed by execution status** | **Verified outcomes (core differentiator)** |
| **Cost per successful business outcome** | **Not a standard metric** | **Unit economics** |
| **Cross-workflow dependency health** | **Requires operational modelling** | **Dependency and impact analysis** |
| **Recovery safety** | **Depends on workflow design** | **Replay eligibility, duplicate-effect prevention** |

## 3. Target users

- Freelance n8n developers and small automation agencies maintaining many
  customer workflows.
- Internal automation engineers and SaaS operations teams.
- Small businesses running business-critical automations.

Primary buyer pain: **maintenance is invisible and unbillable**. A user with 35
production workflows cannot easily answer which are failing business outcomes,
which lack regression coverage, which credentials are expiring, or which
consume excessive API budget.

## 4. Prioritized problems (P0 → P2)

| Problem | Pain | Buildability | Priority |
| --- | --- | --- | --- |
| Duplicate side effects (non-idempotent retries) | Very high | Medium | P0 |
| Partial completion (business process half-done) | Very high | Medium | P0 |
| Silent business-output failures | Very high | Medium | P0 |
| Missing regression coverage | High | High | P0 |
| Stale / stuck executions | High | High | P1 |
| External API degradation / retry storms | High | High | P1 |
| Cost per business outcome | Medium-high | Medium | P1 |
| Document-processing integrity | High | Medium | P2 |
| Automated workflow repair | Uncertain | Low | P3 (out of scope) |

These are product hypotheses grounded in public issue evidence, not measured
market rankings.

### 4.1 Duplicate events and non-idempotent side effects

n8n documents that retrying a failed node reprocesses all its input items, and
that retrying an execution can behave differently from retrying a node. FlowGuard
never recommends replay blindly: before any replay it classifies the execution:

| Classification | Meaning | Recommendation |
| --- | --- | --- |
| `safe` | Read-only or demonstrably idempotent | Replay allowed |
| `conditional` | Side effects with verified deduplication | Require checks |
| `unsafe` | Non-idempotent side effects | Human approval |
| `unknown` | Insufficient execution evidence | Block automated replay |

FlowGuard cannot infer idempotency from an execution ID. It requires a
business-operation key and evidence from the destination system.

### 4.2 Partial completion

First actions succeed, a later one fails; the business process is partially
complete. Retrying may repeat earlier effects; rollback may be impossible.
FlowGuard models each meaningful action as a **Checkpoint**, reports
`partially_completed`, and resumes from a verified checkpoint instead of
restarting the whole process.

### 4.3 Silent behaviour changes (regression contracts)

APIs change response shapes, fields become optional, PDFs change layout, models
change output format, a node is edited. Executions stay green while the business
output becomes wrong. FlowGuard lets users pin **Workflow Contracts** —
required inputs, expected output schema, business invariants, allowed state
transitions, downstream effects, latency and cost ceilings — and runs them
against representative fixtures before deployment and periodically after.

### 4.4 Retry storms and external API instability

Track error rates by external service, detect 429s and retry amplification,
recommend reduced concurrency, pause automatic recovery where appropriate, and
alert. FlowGuard does not claim to throttle n8n executions externally — some
controls belong in the workflow or n8n deployment.

### 4.5 Execution history disappears

n8n prunes executions by default (age and count limits, configurable). FlowGuard
keeps a compact **operational evidence record** beyond n8n retention: workflow
identity/version, execution ID, timings, outcome class, failure category,
business correlation ID, test results, cost estimates, recovery history.
Metadata by default; no full payload copies (storage cost + privacy).

### 4.6 Binary files and document processing

Verify input file existence, record size/MIME/checksum, verify extraction
completion, validate extracted fields, verify the destination record, keep a
reference to original evidence, route low-confidence documents to human review.

## 5. The central abstraction: Workflow Contract

Contracts describe **business expectations**, independent of the n8n workflow
JSON wherever possible, because workflow definitions change while business
expectations remain stable.

| Contract component | Purpose | Example |
| --- | --- | --- |
| Identity | Named business process | Invoice processing |
| Trigger | What starts it | New invoice received |
| Input contract | Validate incoming data | PDF, supplier ID |
| Preconditions | Verify prerequisites | Supplier exists |
| Expected outputs | Intended result | Accounting record created |
| Invariants | What must never happen | No duplicate invoice |
| Dependencies | External services | OCR, accounting API |
| SLO | Acceptable service | 99% completed within 5 minutes |
| Recovery policy | Safe recovery | Retry transient OCR errors |
| Human approval | Escalation rules | Amount mismatch |
| Evidence | Proof of completion | Destination record ID |

## 6. Outcome model and economics

Four outcome states are reported for a business operation:

`verified` · `partially_completed` · `failed` · `unknown`

`unknown` is never silently converted into `failed`, because retrying an
ambiguous payment can charge twice.

Economics are computed per **business operation**, never per execution:

```
cost_per_verified_outcome = total_attributable_operating_cost / verified_business_outcomes
business_completion_rate   = verified_completed_operations / eligible_business_operations * 100
```

One invoice may trigger several executions; one execution may process many
invoices; one invoice may be retried. Execution-count ROI is misleading.

## 7. Value propositions & KPIs

| Capability | User benefit | Measurable KPI |
| --- | --- | --- |
| Reliability monitoring | Know when automations stop working | Detection time |
| Workflow contracts | Catch incorrect outputs | Defect detection rate |
| Safe recovery | Reduce manual intervention | Recovery success rate |
| Regression testing | Prevent changes breaking workflows | Regression escape rate |
| Unit economics | Understand automation profitability | Cost per verified outcome |
| Maintenance intelligence | Prioritized maintenance backlog with evidence, severity, impact, fix estimate | Backlog closure rate |

## 8. Competitive positioning

| Category | Owns |
| --- | --- |
| n8n | Builds and runs automations |
| Generic observability | Logs, traces, metrics, alerts |
| Testing frameworks | Code/API/schema/behaviour verification |
| **FlowGuard** | **Verify, monitor, diagnose and safely maintain business automations** |

Positioning statement:

> FlowGuard is an open-source reliability and maintenance layer for n8n. Test
> what your automations promise, monitor what they actually do, detect failures
> before they become business problems, and recover safely.

Defensible differentiation: business-level workflow contracts + regression
testing + partial-completion awareness + replay safety + verified outcomes +
maintenance intelligence.

## 9. MVP scope (Modules 1–5)

1. **Workflow Discovery** — connect n8n, discover workflows/executions/versions,
   execution health, dependencies where evidence exists.
2. **Contract & Test Lab** — contracts, JSON schemas, assertions, fixtures,
   regression runs, reports.
3. **Reliability Monitor** — stuck/slow executions, repeated failures, retry
   amplification, integration health, workflows lacking failure handling.
4. **Recovery Assistant** — failure classification, partial completion,
   remediation recommendation, replay safety, human-approved recovery, verified
   result.
5. **Maintenance & Economics** — cost per execution/verified outcome, rework
   estimates, maintenance backlog, weekly report.

**Explicit non-goals:** universal automatic repair engine, LLM autonomously
editing/retrying workflows, new workflow editor, replacing n8n execution
infrastructure, Kafka/Temporal/Redis/Kubernetes, SPA dashboard.

## 10. Business model

OSS tool free; commercial services around it: custom workflow contracts,
integration-specific verification, complex recovery policies, production
deployment, workflow modernization, ongoing reliability engineering.

## 11. Open questions to validate (before further scope)

See `docs/research.md` §Evidence gaps. Key unknowns: completeness of data
available through the public n8n API; reliable workflow-version identification;
correlation of executions to business operations; downstream verification
without storing sensitive payloads; which n8n features are Community vs paid;
schema-drift detection without intrusive proxies; willingness to run a second
service; actual resource overhead; overlap with n8n's fast-moving native
features.
