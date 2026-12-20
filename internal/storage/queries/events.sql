-- name: InsertEventInbox :one
INSERT INTO event_inbox (
    id, source, source_instance_id, source_event_id, event_type,
    workflow_external_id, execution_external_id, schema_version,
    occurred_at, payload, max_attempts
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (source, source_instance_id, source_event_id) DO NOTHING
RETURNING *;

-- name: GetEventByDedupeKey :one
SELECT * FROM event_inbox
WHERE source = $1 AND source_instance_id = $2 AND source_event_id = $3;

-- name: GetEvent :one
SELECT * FROM event_inbox WHERE id = $1;

-- name: ListEvents :many
SELECT * FROM event_inbox
WHERE ($1::text = '' OR status = $1)
ORDER BY received_at DESC, id DESC
LIMIT $2;

-- name: ClaimEvents :many
UPDATE event_inbox
SET status = 'processing',
    attempts = attempts + 1,
    locked_at = now(),
    locked_by = $3,
    updated_at = now()
WHERE event_inbox.id IN (
    SELECT e.id FROM event_inbox e
    WHERE (e.status IN ('received', 'retry_wait') AND e.next_attempt_at <= now())
       OR (e.status = 'processing' AND e.locked_at <= $1)
    ORDER BY e.received_at ASC, e.id ASC
    FOR UPDATE SKIP LOCKED
    LIMIT $2
)
RETURNING *;

-- name: MarkEventProcessed :execrows
UPDATE event_inbox
SET status = 'processed',
    processed_at = now(),
    locked_at = NULL,
    locked_by = '',
    last_error = '',
    updated_at = now()
WHERE id = $1 AND status = 'processing' AND locked_by = $2;

-- name: MarkEventRetryWait :execrows
UPDATE event_inbox
SET status = 'retry_wait',
    next_attempt_at = $3,
    locked_at = NULL,
    locked_by = '',
    last_error = $4,
    updated_at = now()
WHERE id = $1 AND status = 'processing' AND locked_by = $2;

-- name: MarkEventDeadLetter :execrows
UPDATE event_inbox
SET status = 'dead_letter',
    locked_at = NULL,
    locked_by = '',
    last_error = $3,
    updated_at = now()
WHERE id = $1 AND status = 'processing' AND locked_by = $2;

-- name: ReprocessDeadLetterEvent :one
UPDATE event_inbox
SET status = 'received',
    attempts = 0,
    next_attempt_at = now(),
    locked_at = NULL,
    locked_by = '',
    last_error = '',
    updated_at = now()
WHERE id = $1 AND status = 'dead_letter'
RETURNING *;

-- name: GetEventStats :one
SELECT
    count(*) FILTER (WHERE status = 'received')::bigint    AS received_count,
    count(*) FILTER (WHERE status = 'processing')::bigint  AS processing_count,
    count(*) FILTER (WHERE status = 'retry_wait')::bigint  AS retry_wait_count,
    count(*) FILTER (WHERE status = 'processed')::bigint   AS processed_count,
    count(*) FILTER (WHERE status = 'dead_letter')::bigint AS dead_letter_count,
    min(received_at) FILTER (WHERE status IN ('received', 'retry_wait', 'processing')) AS oldest_pending,
    max(processed_at) FILTER (WHERE status = 'processed') AS last_processed
FROM event_inbox;
