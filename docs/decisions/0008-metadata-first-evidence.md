# ADR-0008 — Metadata-first evidence, no payload hoarding

- Status: Accepted
- Date: 2026-12-20

## Context

n8n prunes executions by default (age and count limits). FlowGuard must preserve
evidence beyond that retention, but copying every execution payload duplicates
customer business data, increases storage cost and creates a privacy/security
liability.

## Decision

Store compact operational evidence by default: workflow identity/version,
execution ID, timings, outcome classification, failure category, business
correlation ID, test results, cost estimates and recovery history. Full payloads
and blobs are opt-in, encrypted, size-bounded and retention-limited.

## Consequences

- Evidence survives n8n pruning without becoming a data lake.
- Some investigations need the operator to fetch details from n8n directly;
  documented.
- Encryption key management becomes a requirement when blobs are enabled.
