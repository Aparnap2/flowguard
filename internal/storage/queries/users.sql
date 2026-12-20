-- name: GetUserByEmail :one
SELECT id, email, password_hash, display_name, role, is_active, created_at, updated_at, last_login_at
FROM users
WHERE email = $1;

-- name: GetUserByID :one
SELECT id, email, password_hash, display_name, role, is_active, created_at, updated_at, last_login_at
FROM users
WHERE id = $1;

-- name: CreateUser :one
INSERT INTO users (email, password_hash, display_name, role)
VALUES ($1, $2, $3, $4)
RETURNING id, email, password_hash, display_name, role, is_active, created_at, updated_at, last_login_at;

-- name: CountOwners :one
SELECT count(*) FROM users WHERE role = 'owner' AND is_active;

-- name: ListUsers :many
SELECT id, email, password_hash, display_name, role, is_active, created_at, updated_at, last_login_at
FROM users
ORDER BY created_at, email;

-- name: SetUserActive :execrows
UPDATE users
SET is_active = $2, updated_at = now()
WHERE id = $1;

-- name: TouchLastLogin :exec
UPDATE users SET last_login_at = now() WHERE id = $1;
