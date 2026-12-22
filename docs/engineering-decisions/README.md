# Engineering Decision Records

Concise, append-only records of consequential architecture decisions made during
FlowGuard implementation. Future agents must read this index before changing
architecture, domain semantics, persistence, or recovery behaviour.

These records complement the product/architecture ADRs in `../decisions/`:
`../decisions/` captures the original stack and product decisions, while this
directory captures implementation-level constraints that later milestones rely on.

## Records

| ID | Title | Status |
| --- | --- | --- |
| [0001](0001-recovery-planner-executor-separation.md) | Separate deterministic recovery planning from bounded execution | Accepted |
| [0002](0002-fail-closed-recovery-safety.md) | Recovery safety classification is fail-closed | Accepted |
| [0003](0003-read-only-reconciliation.md) | Reconciliation is read-only and bounded | Accepted |
| [0004](0004-verification-scope-and-external-ambiguity.md) | Separate verification scope from external reality | Accepted |

## Adding a record

Use `NNNN-kebab-title.md` with sections: Context, Decision, Consequences,
Invariants, Alternatives. Keep it concise and never rewrite accepted history; supersede
with a new record instead.
