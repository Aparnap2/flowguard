-- name: InsertExternalEffect :one
INSERT INTO external_effects (
    id, operation_id, checkpoint_name, provider, effect_type,
    idempotency_key, external_ref, expected_state, verification_status
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'unknown')
ON CONFLICT (provider, idempotency_key) DO NOTHING
RETURNING *;

-- name: GetExternalEffect :one
SELECT * FROM external_effects WHERE id = $1;

-- name: GetExternalEffectByKey :one
SELECT * FROM external_effects
WHERE provider = $1 AND idempotency_key = $2;

-- name: ListExternalEffectsByOperation :many
SELECT * FROM external_effects
WHERE operation_id = $1
ORDER BY created_at ASC, id ASC;

-- name: UpdateExternalEffectVerification :one
UPDATE external_effects
SET verification_status = $2,
    external_ref = CASE WHEN $3::text <> '' THEN $3 ELSE external_ref END,
    last_verified_at = now(),
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: InsertExternalVerification :one
INSERT INTO external_verifications (
    effect_id, operation_id, provider, status,
    observed_ref, observed_state, discrepancy, reason, error_message
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING *;

-- name: ListExternalVerificationsByEffect :many
SELECT * FROM external_verifications
WHERE effect_id = $1
ORDER BY verified_at DESC, id DESC
LIMIT $2;
