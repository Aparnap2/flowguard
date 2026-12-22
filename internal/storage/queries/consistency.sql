-- name: InsertConsistencyRun :one
INSERT INTO consistency_runs (
    id, operation_id, status, evaluator_version,
    total_effects, confirmed_count, discrepancy_count, unknown_count, summary
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING *;

-- name: InsertConsistencyItem :one
INSERT INTO consistency_items (
    id, run_id, effect_id, provider, effect_type,
    status, verification_id, provenance, reason
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING *;

-- name: UpsertConsistencyDiscrepancy :one
INSERT INTO consistency_discrepancies (
    id, operation_id, effect_id, fingerprint, provider, category,
    severity, expected_summary, observed_summary, evidence_refs, resolution_status
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'open')
ON CONFLICT (operation_id, fingerprint) DO UPDATE
SET severity = EXCLUDED.severity,
    expected_summary = EXCLUDED.expected_summary,
    observed_summary = EXCLUDED.observed_summary,
    evidence_refs = EXCLUDED.evidence_refs,
    resolution_status = 'open',
    last_detected_at = now(),
    resolved_at = NULL
RETURNING *;

-- name: ResolveMissingDiscrepancies :exec
UPDATE consistency_discrepancies
SET resolution_status = 'resolved',
    resolved_at = now()
WHERE operation_id = $1
  AND resolution_status = 'open'
  AND NOT (fingerprint = ANY($2::text[]));

-- name: GetConsistencyRun :one
SELECT * FROM consistency_runs WHERE id = $1;

-- name: ListConsistencyRunsByOperation :many
SELECT * FROM consistency_runs
WHERE operation_id = $1
ORDER BY evaluated_at DESC, id DESC
LIMIT $2;

-- name: ListConsistencyItemsByRun :many
SELECT * FROM consistency_items
WHERE run_id = $1
ORDER BY evaluated_at ASC, id ASC;

-- name: ListOpenDiscrepancies :many
SELECT * FROM consistency_discrepancies
WHERE resolution_status = 'open'
ORDER BY last_detected_at DESC, id DESC
LIMIT $1;

-- name: ListDiscrepanciesByOperation :many
SELECT * FROM consistency_discrepancies
WHERE operation_id = $1
ORDER BY last_detected_at DESC, id DESC;

-- name: GetDiscrepancy :one
SELECT * FROM consistency_discrepancies WHERE id = $1;
