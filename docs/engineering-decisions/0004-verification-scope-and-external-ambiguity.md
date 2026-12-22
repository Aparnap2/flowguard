# 0004 — Separate verification scope from external reality

## Context

M4–M6 introduced durable business operations, checkpoints, fail-closed recovery
classification, immutable plans, guarded execution, and read-only
reconciliation. These mechanisms can look stronger than they are if presented
without scope:

- A checkpoint's replay-safety and evidence fields are recorded metadata reported
  by the integration; FlowGuard does not automatically verify the external
  provider's transaction history.
- The built-in `checkpoint-evidence/v1` reconciliation strategy checks that all
  recorded checkpoints are completed with evidence. It performs no external
  calls. Its `verified` outcome therefore verifies local evidence, not the
  external system's current state.
- A network timeout after a provider may have committed leaves an ambiguous
  external outcome. It must never be treated as a definite failure or blindly
  replayed.
- Execution verification, local evidence reconciliation, external-provider state
  verification, cross-system consistency, and ongoing drift detection are
  distinct assurance levels.

## Decision

1. FlowGuard keeps four distinct assurance concepts explicit in docs, UI, and
   future APIs:
   - **Execution/checkpoint evidence:** what the integration recorded.
   - **Local evidence reconciliation:** deterministic checks over stored
     evidence (`checkpoint-evidence/v1`), with no external calls.
   - **External state verification (M8):** provider-specific read-only checks
     using provider idempotency keys / transaction identifiers.
   - **Cross-system consistency and drift (M9/M11):** expected-vs-observed
     state across systems over time.
2. The Recovery Center (M7) must state that external provider state is not
   queried, that local `verified` reconciliation is not independent proof of
   business success, and list unimplemented capabilities. It renders
   deterministic next-step guidance from the planner action, including direct
   provider verification for unknown external outcomes.
3. External state verification (M8) must begin with an explicit
   external-effect/verification contract (system/provider identity, idempotency
   key, lookup operation, expected observed state, bounded timeout) before
   provider adapters are added. Unknown or contradictory observations remain
   `inconclusive`/`unknown`, never success.
4. Cross-system consistency (M9) builds on those contracts to compare expected
   and observed effects across systems, detect missing/duplicate effects, and
   represent explicit partial completion/dependency constraints.
5. Compensation (M10) is opt-in, explicit, authorized, idempotent, audited and
   postcondition-verified. Generic automatic rollback is rejected because
   external side effects are not necessarily reversible.
6. Drift detection (M11) is optional, configurable and resource-bounded;
   execution verification is not ongoing consistency monitoring.
7. Failure-injection tests use deterministic provider simulators with durable
   side-effect ledgers so duplicate-side-effect and false-success rates can be
   measured. The target false-success rate is zero within the tested failure
   model; no claim is made for untested providers.
8. AI may explain or suggest later, but deterministic safety rules remain
   authoritative and AI is never on the recovery execution path.

## Consequences

- The M7 UI shows scope disclosures and guidance rather than implying external
  verification it cannot perform.
- `verified` operation/reconciliation labels remain stored as M6 values (no
  invariant change), but their displayed meaning is explicitly scoped.
- M8 cannot ship as ad hoc provider calls; it needs typed verification contracts
  and tests for timeout-after-commit ambiguity.
- Missing capabilities are tracked as roadmap items and known limitations rather
  than hidden behind green UI pills.

## Invariants

- No timeout is treated as proof of failure.
- Local evidence reconciliation never claims to have queried an external
  provider.
- Unknown external outcomes are never auto-replayed.
- Provider adapters are read-only for verification; compensation is separate and
  explicitly authorized.
- No generic automatic rollback or AI-driven side effects.

## Alternatives considered

- Treat `checkpoint-evidence/v1` `verified` as business-outcome verification:
  rejected because checkpoints are local metadata and an external system can
  still diverge or have committed during a timeout.
- Hide the limits until M8/M9 are implemented: rejected because operators could
  over-trust the Recovery Center and replay unsafe operations.
- Build a generic workflow engine or automatic rollback: rejected; FlowGuard is
  a reliability layer around existing automation, not a replacement or generic
  saga runtime.
