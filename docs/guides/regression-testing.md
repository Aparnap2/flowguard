# Regression testing

Status: **planned** (Milestone 3). This page records the intended workflow so
the docs and the product stay honest about what exists.

## Intended flow

1. Pick a discovered n8n workflow.
2. Attach a contract (schemas, invariants, SLO, replay-safety class).
3. Save fixtures: representative inputs and expected outputs, including edge
   cases (empty result, partial completion, duplicate delivery).
4. Run the contract against fixtures or a captured execution.
5. Compare with the last passing run; a previously passing assertion that now
   fails is a regression.
6. Keep the evidence: rule, target, expected vs actual (redacted), duration.

## What exists today

- Deterministic assertion engine (`internal/evaluator`) with unit tests.
- Execution metadata ingestion for a connected n8n instance.
- Nothing that stores contracts, fixtures or runs yet.

## Design constraints

- No contract is ever an implicit pass: unevaluable rules error.
- Regression comparison uses stored versions, not "latest".
- Real side effects are never triggered by the test runner; replay of a
  workflow is a separate, approved recovery action.
- Test data is metadata-first; payload samples are opt-in and redacted.

Track progress in [`../../IMPLEMENTATION_PLAN.md`](../../IMPLEMENTATION_PLAN.md)
and [`../roadmap.md`](../roadmap.md).
