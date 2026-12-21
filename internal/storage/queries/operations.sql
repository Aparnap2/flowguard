-- name: InsertBusinessOperation :one
INSERT INTO business_operations (
    id, contract_id, operation_type, business_key, state, correlation_id
)
VALUES ($1, $2, $3, $4, 'received', $5)
ON CONFLICT (operation_type, business_key) DO NOTHING
RETURNING *;

-- name: GetBusinessOperation :one
SELECT * FROM business_operations WHERE id = $1;

-- name: GetBusinessOperationByKey :one
SELECT * FROM business_operations
WHERE operation_type = $1 AND business_key = $2;

-- name: ListBusinessOperations :many
SELECT * FROM business_operations
WHERE ($1::text = '' OR state = $1)
ORDER BY updated_at DESC, id DESC
LIMIT $2;

-- name: TransitionBusinessOperation :one
UPDATE business_operations
SET state = $3,
    outcome_summary = $4,
    closed_at = $5,
    version = version + 1,
    updated_at = now()
WHERE id = $1 AND state = $2 AND version = $6
RETURNING *;

-- name: InsertOperationTransition :one
INSERT INTO operation_transitions (operation_id, from_state, to_state, reason, actor)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: ListOperationTransitions :many
SELECT * FROM operation_transitions
WHERE operation_id = $1
ORDER BY occurred_at ASC, id ASC;

-- name: LinkOperationEvent :one
INSERT INTO operation_events (
    id, operation_id, event_inbox_id, workflow_external_id, execution_external_id
)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (operation_id, event_inbox_id) DO NOTHING
RETURNING *;

-- name: ListOperationEvents :many
SELECT * FROM operation_events
WHERE operation_id = $1
ORDER BY linked_at ASC, id ASC;

-- name: UpsertOperationCheckpoint :one
INSERT INTO operation_checkpoints (
    id, operation_id, name, status, external_ref, replay_safety, evidence, verified_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (operation_id, name) DO UPDATE
SET status = EXCLUDED.status,
    external_ref = CASE WHEN EXCLUDED.external_ref <> '' THEN EXCLUDED.external_ref ELSE operation_checkpoints.external_ref END,
    replay_safety = EXCLUDED.replay_safety,
    evidence = EXCLUDED.evidence,
    verified_at = COALESCE(EXCLUDED.verified_at, operation_checkpoints.verified_at),
    updated_at = now()
RETURNING *;

-- name: CountOperationCheckpoints :one
SELECT count(*)::bigint FROM operation_checkpoints WHERE operation_id = $1;

-- name: GetOperationCheckpointByName :one
SELECT * FROM operation_checkpoints WHERE operation_id = $1 AND name = $2;

-- name: ListOperationCheckpoints :many
SELECT * FROM operation_checkpoints
WHERE operation_id = $1
ORDER BY created_at ASC, id ASC;
