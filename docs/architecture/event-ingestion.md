# Event ingestion

_Status: n8n polling is implemented (M2); a durable webhook inbox is planned._

## Principles

- **Durable before acknowledged.** An event is written to PostgreSQL before any
  acknowledgement is returned. A worker crash must never erase an accepted event.
- **Idempotent by identity.** Every ingested n8n resource has a stable external
  ID and a uniqueness constraint `(instance_id, external_id)`; redelivery is an
  upsert, never a duplicate row.
- **At-least-once, never exactly-once claims.** Transport and jobs may deliver
  twice; the database constraints own deduplication.
- **Metadata first.** Execution payloads are not copied by default.

## Current flow: polling the n8n public API

```mermaid
sequenceDiagram
    participant R as River scheduler
    participant W as Sync worker
    participant N as n8n /api/v1
    participant P as PostgreSQL
    R->>W: n8n.sync_all (every minute)
    W->>P: list instances
    loop each instance
        W->>N: GET /workflows?limit=100&cursor=…
        N-->>W: data + nextCursor
        W->>N: GET /executions?includeData=false&startedAfter=…
        N-->>W: data + nextCursor
        W->>P: BEGIN upsert snapshot + touch last_synced_at COMMIT
    end
```

Properties:

- Cursor is opaque and per resource; pages are capped and an overrun fails the
  job instead of silently truncating.
- The execution window is `last_sync − 10 min` (overlap) or the last 24 h on the
  first sync; there is no push subscription in n8n's public API.
- A page or API failure marks the instance status and retries the River job
  (max 3 attempts, 3-minute timeout, backoff).
- Workflows missing from a snapshot are marked `is_present = false`, not deleted.

## Planned: webhook inbox

n8n can call FlowGuard on workflow events, but webhooks are unreliable inputs:
delivered twice, out of order, or not at all. The inbox design is:

1. Authenticate (shared secret / signed request) and limit the body size.
2. Insert the raw event with a unique dedupe key in one transaction (`received`
   state); return `202` only after commit.
3. A River worker processes the row (`processing` → `processed`/`failed`) with
   bounded retries; terminal failures stay inspectable.
4. Business state is updated by business time (event timestamp), never arrival
   order; stale events are rejected, not applied.
5. Polling remains the reconciliation source of truth: a missed webhook is
   recovered from n8n execution history.

## Related

- [Architecture overview](overview.md)
- [Reliability](reliability.md)
- [Data model](data-model.md)
- [FMEA](fmea.md)
