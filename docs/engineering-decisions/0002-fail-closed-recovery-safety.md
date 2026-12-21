# 0002 — Recovery safety classification is fail-closed

## Context

Ambiguous external outcomes are common in distributed automation: a payment may
have succeeded while the local process timed out, or a checkpoint may be
missing evidence. Treating these as safe to replay would create duplicate side
effects.

## Decision

`recovery.Classify` deterministically maps operation state, checkpoint status,
checkpoint replay-safety, checkpoint evidence presence, and contract validity to
one of `safe`, `conditional`, `unsafe`, `unknown`.

Ordering is fail-closed:

1. Missing/unrecognised operation state or invalid contract → `unknown`.
2. `verified` operation → `unsafe` (replay would duplicate a confirmed effect).
3. Any checkpoint with `unknown` status, missing replay-safety, or missing
   evidence → `unknown`.
4. Any confirmed irreversible (`unsafe`) side effect → `unsafe`.
5. Any conditional side effect → `conditional`.
6. No started side effects or all recorded effects safely replayable → `safe`.

Default/missing/contradictory evidence never resolves to `safe`.

## Consequences

- `unknown` operations are planned as read-only reconciliation, never replay.
- `unsafe` operations are planned as manual intervention.
- `conditional` operations require human approval and a caller-supplied
  idempotency key before any replay executor is invoked.
- Existing M4/M5 operations whose checkpoints lack evidence classify as
  `unknown` until evidence is recorded; this is intentional.

## Invariants

- Identical inputs always produce identical classifications.
- `unknown` never becomes assumed success or assumed failure.
- Evidence reference lists are sorted and stable for hashing and replay.

## Alternatives considered

- Trusting a checkpoint's `replay_safety` column alone: rejected because a
  checkpoint may claim `safe` without supporting evidence or while another
  checkpoint records an irreversible effect.
