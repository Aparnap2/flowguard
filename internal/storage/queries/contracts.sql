-- name: CreateContract :one
INSERT INTO contracts (id, name, description, workflow_external_id, latest_version, created_by)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetContract :one
SELECT * FROM contracts WHERE id = $1;

-- name: GetContractForUpdate :one
SELECT * FROM contracts WHERE id = $1 FOR UPDATE;

-- name: ListContracts :many
SELECT * FROM contracts ORDER BY updated_at DESC, created_at DESC;

-- name: UpdateContract :one
UPDATE contracts
SET name = $2,
    description = $3,
    workflow_external_id = $4,
    latest_version = $5,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: DeleteContract :exec
DELETE FROM contracts WHERE id = $1;

-- name: CreateContractVersion :one
INSERT INTO contract_versions (id, contract_id, version, rules, content_hash, created_by)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetContractVersion :one
SELECT * FROM contract_versions WHERE id = $1;

-- name: GetLatestContractVersion :one
SELECT * FROM contract_versions
WHERE contract_id = $1
ORDER BY version DESC
LIMIT 1;

-- name: ListContractVersions :many
SELECT * FROM contract_versions
WHERE contract_id = $1
ORDER BY version DESC;

-- name: CreateContractRun :one
INSERT INTO contract_runs (
    id, contract_id, contract_version_id, passed, regression,
    regressed_from_run_id, input_sample, output_sample, summary, triggered_by
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING *;

-- name: CreateContractRunResult :one
INSERT INTO contract_run_results (
    id, run_id, rule_id, rule_kind, evaluator, passed, message, details, position
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING *;

-- name: GetContractRun :one
SELECT r.*, v.version AS contract_version
FROM contract_runs r
JOIN contract_versions v ON v.id = r.contract_version_id
WHERE r.id = $1;

-- name: ListContractRunsByContract :many
SELECT r.*, v.version AS contract_version
FROM contract_runs r
JOIN contract_versions v ON v.id = r.contract_version_id
WHERE r.contract_id = $1
ORDER BY r.created_at DESC, r.id DESC
LIMIT $2;

-- name: GetLastPassingContractRun :one
SELECT r.*, v.version AS contract_version
FROM contract_runs r
JOIN contract_versions v ON v.id = r.contract_version_id
WHERE r.contract_id = $1 AND r.contract_version_id = $2 AND r.passed = true
ORDER BY r.created_at DESC, r.id DESC
LIMIT 1;

-- name: ListContractRunResults :many
SELECT * FROM contract_run_results
WHERE run_id = $1
ORDER BY position ASC;
