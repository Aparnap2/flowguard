-- name: InsertRecoveryPlan :one
INSERT INTO recovery_plans (
    id, operation_id, operation_version, contract_version_id, safety, action, status,
    decision_reason, evidence_refs, policy_version, last_verified_checkpoint,
    pending_checkpoints, content_hash, created_at, expires_at
)
VALUES ($1, $2, $3, $4, $5, $6, 'proposed', $7, $8, $9, $10, $11, $12, $13, $14)
ON CONFLICT DO NOTHING
RETURNING *;

-- name: GetRecoveryPlan :one
SELECT * FROM recovery_plans WHERE id = $1;

-- name: GetActiveRecoveryPlan :one
SELECT * FROM recovery_plans
WHERE operation_id = $1 AND status IN ('proposed', 'approved', 'executing')
ORDER BY created_at DESC
LIMIT 1;

-- name: ListRecoveryPlans :many
SELECT * FROM recovery_plans
WHERE operation_id = $1
ORDER BY created_at DESC, id DESC;

-- name: ApproveRecoveryPlan :one
UPDATE recovery_plans
SET status = 'approved',
    approved_by = $2,
    approved_at = now(),
    version = version + 1,
    updated_at = now()
WHERE id = $1 AND status = 'proposed' AND version = $3
RETURNING *;

-- name: SetRecoveryPlanStatus :one
UPDATE recovery_plans
SET status = $2,
    version = version + 1,
    updated_at = now()
WHERE id = $1 AND version = $3 AND status = $4
RETURNING *;

-- name: ExpireRecoveryPlans :execrows
UPDATE recovery_plans
SET status = 'expired',
    version = version + 1,
    updated_at = now()
WHERE status IN ('proposed', 'approved', 'executing')
  AND expires_at <= now();

-- name: ExpireOperationRecoveryPlans :execrows
UPDATE recovery_plans
SET status = 'expired',
    version = version + 1,
    updated_at = now()
WHERE operation_id = $1
  AND status IN ('proposed', 'approved', 'executing')
  AND expires_at <= now();

-- name: InsertRecoveryAttempt :one
INSERT INTO recovery_attempts (
    id, operation_id, plan_id, request_key, source_operation_version, policy_version,
    safety, action, status, decision_reason, evidence_refs, initiator, correlation_id,
    lease_owner, lease_expires_at, started_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'started', $9, $10, $11, $12, $13, $14, $15)
ON CONFLICT DO NOTHING
RETURNING *;

-- name: GetRecoveryAttempt :one
SELECT * FROM recovery_attempts WHERE id = $1;

-- name: GetRecoveryAttemptByRequestKey :one
SELECT * FROM recovery_attempts WHERE request_key = $1 AND request_key <> '';

-- name: ListRecoveryAttempts :many
SELECT * FROM recovery_attempts
WHERE operation_id = $1
ORDER BY started_at DESC, id DESC;

-- name: CountRecoveryAttempts :one
SELECT count(*)::bigint FROM recovery_attempts
WHERE operation_id = $1;

-- name: CountRecoveryAttemptsByAction :one
SELECT count(*)::bigint FROM recovery_attempts
WHERE operation_id = $1 AND action = $2;

-- name: CompleteRecoveryAttempt :one
UPDATE recovery_attempts
SET status = $2,
    error_class = $3,
    completed_at = now()
WHERE id = $1 AND lease_owner = $4 AND status = 'started'
RETURNING *;

-- name: AbandonExpiredRecoveryAttempts :execrows
UPDATE recovery_attempts
SET status = 'abandoned',
    error_class = 'lease_expired',
    completed_at = now()
WHERE status = 'started' AND lease_expires_at IS NOT NULL AND lease_expires_at <= now();

-- name: InsertReconciliationAttempt :one
INSERT INTO reconciliation_attempts (
    id, operation_id, strategy, status, attempt, lease_owner, lease_expires_at, started_at
)
VALUES ($1, $2, $3, 'started', $4, $5, $6, $7)
ON CONFLICT DO NOTHING
RETURNING *;

-- name: CompleteReconciliationAttempt :one
UPDATE reconciliation_attempts
SET status = 'completed',
    outcome = $2,
    expected = $3,
    observed = $4,
    detail = $5,
    completed_at = now()
WHERE id = $1 AND lease_owner = $6 AND status = 'started'
RETURNING *;

-- name: FailReconciliationAttempt :one
UPDATE reconciliation_attempts
SET status = 'failed',
    detail = $2,
    completed_at = now()
WHERE id = $1 AND lease_owner = $3 AND status = 'started'
RETURNING *;

-- name: AbandonExpiredReconciliationAttempts :execrows
UPDATE reconciliation_attempts
SET status = 'failed',
    detail = 'lease_expired',
    completed_at = now()
WHERE status = 'started' AND lease_expires_at IS NOT NULL AND lease_expires_at <= now();

-- name: CountReconciliationAttempts :one
SELECT count(*)::bigint FROM reconciliation_attempts
WHERE operation_id = $1 AND strategy = $2;

-- name: ListReconciliationAttempts :many
SELECT * FROM reconciliation_attempts
WHERE operation_id = $1
ORDER BY started_at DESC, id DESC;

-- name: GetLatestReconciliationAttempt :one
SELECT * FROM reconciliation_attempts
WHERE operation_id = $1
ORDER BY started_at DESC, id DESC
LIMIT 1;

-- name: ListOperationsForReconciliation :many
SELECT b.* FROM business_operations b
WHERE (b.state IN ('unknown', 'partially_completed')
       OR (b.state IN ('processing', 'verifying') AND b.updated_at <= sqlc.arg(stale_before)))
  AND (
      SELECT count(*) FROM reconciliation_attempts ra WHERE ra.operation_id = b.id
  ) < sqlc.arg(attempt_limit)::bigint
  AND NOT EXISTS (
      SELECT 1 FROM reconciliation_attempts ra
      WHERE ra.operation_id = b.id AND ra.status = 'started'
  )
ORDER BY COALESCE(
    (SELECT max(ra.started_at) FROM reconciliation_attempts ra WHERE ra.operation_id = b.id),
    'epoch'::timestamptz
) ASC, b.updated_at ASC, b.id ASC
LIMIT sqlc.arg(row_limit);

-- name: LockOperationForRecovery :one
SELECT * FROM business_operations WHERE id = $1 FOR UPDATE;
