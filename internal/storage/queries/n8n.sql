-- name: ListInstances :many
SELECT id, name, base_url, api_key_ciphertext, status, last_checked_at,
       last_error, last_synced_at, created_by, created_at, updated_at
FROM n8n_instances
ORDER BY created_at, id;

-- name: GetInstance :one
SELECT id, name, base_url, api_key_ciphertext, status, last_checked_at,
       last_error, last_synced_at, created_by, created_at, updated_at
FROM n8n_instances
WHERE id = $1;

-- name: GetInstanceByBaseURL :one
SELECT id, name, base_url, api_key_ciphertext, status, last_checked_at,
       last_error, last_synced_at, created_by, created_at, updated_at
FROM n8n_instances
WHERE base_url = $1;

-- name: CreateInstance :one
INSERT INTO n8n_instances (id, name, base_url, api_key_ciphertext, status, created_by)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id, name, base_url, api_key_ciphertext, status, last_checked_at,
       last_error, last_synced_at, created_by, created_at, updated_at;

-- name: UpdateInstanceStatus :exec
UPDATE n8n_instances
SET status = $2, last_checked_at = now(), last_error = $3, updated_at = now()
WHERE id = $1;

-- name: TouchInstanceSync :exec
UPDATE n8n_instances SET last_synced_at = now(), updated_at = now() WHERE id = $1;

-- name: DeleteInstance :exec
DELETE FROM n8n_instances WHERE id = $1;

-- name: UpsertWorkflow :exec
INSERT INTO n8n_workflows
    (instance_id, external_id, name, active, active_version_id, version_id,
     trigger_count, is_archived, is_present, external_created_at, external_updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (instance_id, external_id) DO UPDATE SET
    name = EXCLUDED.name,
    active = EXCLUDED.active,
    active_version_id = EXCLUDED.active_version_id,
    version_id = EXCLUDED.version_id,
    trigger_count = EXCLUDED.trigger_count,
    is_archived = EXCLUDED.is_archived,
    is_present = EXCLUDED.is_present,
    external_created_at = EXCLUDED.external_created_at,
    external_updated_at = EXCLUDED.external_updated_at,
    last_seen_at = now();

-- name: UpsertExecution :exec
INSERT INTO n8n_executions
    (instance_id, external_id, workflow_external_id, status, mode, started_at,
     stopped_at, finished, retry_of, retry_success_id, workflow_version_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (instance_id, external_id) DO UPDATE SET
    workflow_external_id = EXCLUDED.workflow_external_id,
    status = EXCLUDED.status,
    mode = EXCLUDED.mode,
    started_at = EXCLUDED.started_at,
    stopped_at = EXCLUDED.stopped_at,
    finished = EXCLUDED.finished,
    retry_of = EXCLUDED.retry_of,
    retry_success_id = EXCLUDED.retry_success_id,
    workflow_version_id = EXCLUDED.workflow_version_id,
    last_seen_at = now();

-- name: MarkWorkflowsAbsent :exec
UPDATE n8n_workflows SET is_present = false WHERE instance_id = $1;

-- name: ListWorkflowsByInstance :many
SELECT id, instance_id, external_id, name, active, active_version_id,
       version_id, trigger_count, is_archived, is_present,
       external_created_at, external_updated_at, first_seen_at, last_seen_at
FROM n8n_workflows
WHERE instance_id = $1
ORDER BY external_id;

-- name: ListExecutionsByInstance :many
SELECT id, instance_id, external_id, workflow_external_id, status, mode,
       started_at, stopped_at, finished, retry_of, retry_success_id,
       workflow_version_id, first_seen_at, last_seen_at
FROM n8n_executions
WHERE instance_id = $1
ORDER BY started_at DESC NULLS LAST, external_id DESC;

-- name: ListExecutionsByStatus :many
SELECT id, instance_id, external_id, workflow_external_id, status, mode,
       started_at, stopped_at, finished, retry_of, retry_success_id,
       workflow_version_id, first_seen_at, last_seen_at
FROM n8n_executions
WHERE instance_id = $1 AND status = $2
ORDER BY id;

-- name: ListNonTerminalExecutions :many
SELECT id, instance_id, external_id, workflow_external_id, status, mode,
       started_at, stopped_at, finished, retry_of, retry_success_id,
       workflow_version_id, first_seen_at, last_seen_at
FROM n8n_executions
WHERE instance_id = $1 AND status IN ('new', 'running', 'waiting')
ORDER BY id;
