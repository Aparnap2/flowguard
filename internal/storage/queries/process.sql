-- name: GetProcessTransitions :many
SELECT
    COALESCE(NULLIF(t.from_state, ''), 'start')::text AS from_state,
    t.to_state,
    count(*)::bigint AS transition_count,
    count(DISTINCT t.operation_id)::bigint AS operation_count
FROM operation_transitions t
JOIN business_operations o ON o.id = t.operation_id
WHERE ($1::text = '' OR o.operation_type = $1)
GROUP BY 1, t.to_state
ORDER BY transition_count DESC, from_state ASC, t.to_state ASC;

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

-- name: ListOperationTypes :many
SELECT DISTINCT operation_type
FROM business_operations
ORDER BY operation_type ASC
LIMIT 50;
