-- name: CreateCompensationContract :one
INSERT INTO compensation_contracts (
    id, provider, effect_type, version, action_name,
    reversible, requires_approval, precondition_state, postcondition_state
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING *;

-- name: GetLatestCompensationContract :one
SELECT * FROM compensation_contracts
WHERE provider = $1 AND effect_type = $2
ORDER BY version DESC
LIMIT 1;

-- name: GetCompensationContractByID :one
SELECT * FROM compensation_contracts WHERE id = $1;

-- name: CreateCompensationPlan :one
INSERT INTO compensation_plans (
    id, operation_id, effect_id, contract_id, contract_version,
    idempotency_key, parameters, parameters_hash, status,
    proposed_by, expires_at, reason
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'proposed', $9, $10, $11)
RETURNING *;

-- name: GetCompensationPlan :one
SELECT * FROM compensation_plans WHERE id = $1;

-- name: ListCompensationPlansByOperation :many
SELECT * FROM compensation_plans
WHERE operation_id = $1
ORDER BY created_at DESC, id DESC;

-- name: ApproveCompensationPlan :one
UPDATE compensation_plans
SET status = 'approved',
    approved_by = $4,
    approved_at = now(),
    version = version + 1,
    updated_at = now()
WHERE id = $1
  AND status = 'proposed'
  AND version = $2
  AND parameters_hash = $3
  AND expires_at > now()
RETURNING *;

-- name: ClaimCompensationExecution :one
UPDATE compensation_plans
SET status = 'executing',
    version = version + 1,
    updated_at = now()
WHERE id = $1
  AND status = 'approved'
  AND version = $2
  AND expires_at > now()
RETURNING *;

-- name: UpdateCompensationPlanOutcome :one
UPDATE compensation_plans
SET status = $2,
    error_message = $3,
    version = version + 1,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: InsertCompensationAttempt :one
INSERT INTO compensation_attempts (
    plan_id, operation_id, effect_id, idempotency_key,
    status, external_ref, verification_status, error_message, executed_by
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING *;

-- name: ListCompensationAttemptsByPlan :many
SELECT * FROM compensation_attempts
WHERE plan_id = $1
ORDER BY executed_at DESC, id DESC;

-- name: ListCompensationContracts :many
SELECT * FROM compensation_contracts
ORDER BY provider ASC, effect_type ASC, version DESC
LIMIT $1;

-- name: ListRecentCompensationPlans :many
SELECT * FROM compensation_plans
ORDER BY created_at DESC, id DESC
LIMIT $1;
