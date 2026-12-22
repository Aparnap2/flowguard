-- name: UpsertDriftFinding :one
INSERT INTO drift_findings (
    id, fingerprint, kind, severity, scope_type, scope_id,
    summary, threshold_value, observed_value, status
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'open')
ON CONFLICT (fingerprint) DO UPDATE
SET severity = EXCLUDED.severity,
    summary = EXCLUDED.summary,
    threshold_value = EXCLUDED.threshold_value,
    observed_value = EXCLUDED.observed_value,
    status = 'open',
    last_detected_at = now(),
    resolved_at = NULL
RETURNING *;

-- name: ResolveClearedDriftFindings :exec
UPDATE drift_findings
SET status = 'resolved',
    resolved_at = now()
WHERE status = 'open'
  AND NOT (fingerprint = ANY($1::text[]));

-- name: ListOpenDriftFindings :many
SELECT * FROM drift_findings
WHERE status = 'open'
ORDER BY last_detected_at DESC, id DESC
LIMIT $1;

-- name: ListDriftFindingsByScope :many
SELECT * FROM drift_findings
WHERE scope_type = $1 AND scope_id = $2
ORDER BY last_detected_at DESC, id DESC;
