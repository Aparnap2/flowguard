# FlowGuard — Domain Model

_Domain entities and invariants derived from the business-logic research
dossier. Implementation arrives per milestone (see `docs/roadmap.md`)._

## 1. Core entities

| Entity | Responsibility | M1 | M2 | M3 | M4 | M5 |
| --- | --- | --- | --- | --- | --- | --- |
| User | Human operator of FlowGuard | ✅ | | | | |
| AuditEvent | Append-only record of security/business actions | ✅ | | | | |
| Instance | Connected n8n installation | | ✅ | | | |
| Workflow | Discovered automation | | ✅ | | | |
| WorkflowVersion | Specific published definition | | ✅ | | | |
| Execution | Observed n8n execution | | ✅ | | | |
| EventInbox | Durable ingested events + dedupe | | ✅ | | | |
| Contract / ContractVersion | Expected business behaviour (immutable versions) | | | ✅ | | |
| TestSuite / TestRun / Fixture | Reusable regression cases | | | ✅ | | |
| BusinessOperation | A real-world unit of work | | | ✅ | ✅ | |
| Checkpoint | Verified intermediate result | | | | ✅ | |
| Assertion | Testable business invariant | | | ✅ | | |
| Evidence | Proof supporting a conclusion | | ✅ | ✅ | ✅ | ✅ |
| Incident | Unresolved operational problem | | | | ✅ | |
| RecoveryPlan / RecoveryAttempt | Permitted remediation + recorded attempt | | | | ✅ | |
| IntegrationHealth | External dependency status | | | | ✅ | |
| CostRecord | Estimated/measured expenditure | | | | ✅ | ✅ |
| Deployment | Workflow version promotion record | | | ✅ | | |
| Evaluation | Optional LLM-as-judge result (Go interface) | | | | | ✅ |

## 2. Execution vs BusinessOperation

An execution and a business operation are **not the same thing**:

- one invoice can trigger three workflow executions;
- one execution can process 100 invoices;
- one invoice might be retried twice;
- one invoice might be split across sub-workflows.

Therefore economics and completion rates are always per business operation.

## 3. Business operation state machine

```mermaid
stateDiagram-v2
    [*] --> Received
    Received --> Validating
    Validating --> Rejected
    Validating --> Processing
    Processing --> Verifying
    Processing --> Failed
    Verifying --> Verified
    Verifying --> PartiallyCompleted
    Verifying --> Failed
    Verifying --> Unknown
    Unknown --> Verified
    Unknown --> Failed
    Unknown --> HumanReview
    PartiallyCompleted --> HumanReview
    PartiallyCompleted --> Recoverable
    Failed --> Recoverable
    Failed --> Closed
    Recoverable --> Processing: approved recovery
    HumanReview --> Verified
    HumanReview --> Closed
    Verified --> Closed
    Closed --> [*]
```

Rules:

- `Unknown` is a legitimate, stable state. It must **never** auto-convert to
  `Failed` or `Verified`.
- `Recoverable` transitions back to `Processing` only with an authorized
  `RecoveryPlan` (precondition + authorization + audit + postcondition).
- Every state change writes an audit/evidence record in the same transaction.

## 4. Delivery outcome (reported per operation)

| Outcome | Meaning |
| --- | --- |
| `verified` | Destination evidence confirms the expected result and invariants |
| `partially_completed` | Some checkpoints verified, at least one failed/missing |
| `failed` | Confirmed not completed; safe to consider recovery policy |
| `unknown` | Ambiguous; response lost or destination unqueryable |

## 5. Workflow Contract

An immutable, versioned expectation set, independent of n8n workflow JSON where
possible:

| Component | Meaning |
| --- | --- |
| `identity` | Named business process |
| `trigger` | What starts it |
| `input_contract` | JSON Schema / required fields for inputs |
| `preconditions` | Prerequisites that must hold before processing |
| `expected_outputs` | Intended result schema |
| `invariants` | Conditions that must never be violated (e.g. no duplicate invoice) |
| `dependencies` | External services involved |
| `slo` | Completion-rate/latency target |
| `recovery_policy` | Permitted remediation for classified failures |
| `human_approval` | Conditions requiring escalation |
| `evidence` | What proves completion (destination record reference) |

## 6. Failure classification

| Failure type | Automatic action | Human involvement |
| --- | --- | --- |
| Temporary network failure | Bounded retry | Only after exhaustion |
| HTTP 429 | Back off per `Retry-After` | If prolonged |
| Expired credential | Alert and pause | Required |
| Invalid input | Quarantine | Required if business-critical |
| Missing destination record | Investigate, conditional retry | Depending on operation |
| Duplicate operation | Stop further writes | Usually required |
| AI output schema failure | Retry with constrained fallback | If still invalid |
| Unknown execution status | Reconcile destination state | If ambiguous |
| External service outage | Pause affected work | Escalate if SLO breached |
| Business-rule violation | Stop processing | Required |

## 7. Recovery classes

| Class | Scope | Authorization |
| --- | --- | --- |
| 1 — Safe automation | Read-only checks, safe retries, verified idempotent ops | Automatic |
| 2 — Conditional automation | Reconciliation, destination verification, bounded retries, policy checks | Guarded / policy-checked |
| 3 — Irreversible actions | Payments, refunds, customer comms, destructive updates without proven idempotency | Explicit human approval |

Every remediation requires: **precondition → authorization → audit event →
execution → postcondition verification.** A recovery action that executes but
does not verify its result is not a successful recovery.

## 8. Replay safety assessment

| Classification | Meaning | Recommendation |
| --- | --- | --- |
| `safe` | Read-only or demonstrably idempotent | Replay allowed |
| `conditional` | Side effects with verified deduplication | Require checks |
| `unsafe` | Non-idempotent side effects | Human approval |
| `unknown` | Insufficient execution evidence | Block automated replay |

Requires a business-operation key and destination evidence — not merely an
execution ID.

## 9. Economics

```
cost_per_verified_outcome    = total_attributable_operating_cost / verified_business_outcomes
business_completion_rate     = verified_completed_operations / eligible_business_operations × 100
```

Costs are attributed at operation level. Execution counts are never used as the
denominator for ROI.
