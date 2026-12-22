-- name: GetProcessTransitions :many
WITH ordered AS (
    SELECT
        t.operation_id,
        COALESCE(NULLIF(t.from_state, ''), 'start')::text AS from_state,
        t.to_state,
        t.occurred_at,
        LAG(t.occurred_at) OVER (PARTITION BY t.operation_id ORDER BY t.occurred_at, t.id) AS prev_at
    FROM operation_transitions t
    JOIN business_operations o ON o.id = t.operation_id
    WHERE ($1::text = '' OR o.operation_type = $1)
)
SELECT
    from_state,
    to_state,
    count(*)::bigint AS transition_count,
    count(DISTINCT operation_id)::bigint AS operation_count,
    COALESCE(avg(GREATEST(EXTRACT(EPOCH FROM (occurred_at - prev_at)) * 1000.0, 0)), 0)::bigint AS avg_duration_ms,
    COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY GREATEST(EXTRACT(EPOCH FROM (occurred_at - prev_at)) * 1000.0, 0)), 0)::bigint AS p95_duration_ms,
    COALESCE(max(GREATEST(EXTRACT(EPOCH FROM (occurred_at - prev_at)) * 1000.0, 0)), 0)::bigint AS max_duration_ms
FROM ordered
GROUP BY from_state, to_state
ORDER BY transition_count DESC, from_state ASC, to_state ASC;

-- name: GetProcessNodeCounts :many
SELECT
    t.to_state AS state,
    count(*)::bigint AS entry_count,
    count(DISTINCT t.operation_id)::bigint AS operation_count
FROM operation_transitions t
JOIN business_operations o ON o.id = t.operation_id
WHERE ($1::text = '' OR o.operation_type = $1)
GROUP BY t.to_state
ORDER BY entry_count DESC, t.to_state ASC;

-- name: GetProcessSummary :one
WITH op_spans AS (
    SELECT
        o.id,
        o.state,
        min(t.occurred_at) AS first_at,
        max(t.occurred_at) AS last_at
    FROM business_operations o
    JOIN operation_transitions t ON t.operation_id = o.id
    WHERE ($1::text = '' OR o.operation_type = $1)
    GROUP BY o.id, o.state
)
SELECT
    count(*)::bigint AS total_ops,
    count(*) FILTER (WHERE state = 'verified')::bigint AS verified_ops,
    COALESCE(avg(GREATEST(EXTRACT(EPOCH FROM (last_at - first_at)) * 1000.0, 0)), 0)::bigint AS avg_cycle_ms
FROM op_spans;

-- name: ListOperationTypes :many
SELECT DISTINCT operation_type
FROM business_operations
ORDER BY operation_type ASC
LIMIT 50;

-- name: ListOperationIDsByTransition :many
SELECT DISTINCT t.operation_id
FROM operation_transitions t
WHERE COALESCE(NULLIF(t.from_state, ''), 'start') = $1
  AND t.to_state = $2
LIMIT 200;
