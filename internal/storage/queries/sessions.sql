-- name: CreateSession :one
INSERT INTO sessions (user_id, token_hash, expires_at, user_agent, ip)
VALUES ($1, $2, $3, $4, NULLIF($5::text, '')::inet)
RETURNING id, user_id, token_hash, created_at, expires_at, last_seen_at, user_agent,
          coalesce(host(ip), '')::text AS ip;

-- name: GetSessionByTokenHash :one
SELECT s.id, s.user_id, s.token_hash, s.created_at, s.expires_at, s.last_seen_at,
       s.user_agent, coalesce(host(s.ip), '')::text AS ip,
       u.email, u.display_name, u.role, u.is_active
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.token_hash = $1 AND s.expires_at > now();

-- name: TouchSession :exec
UPDATE sessions SET last_seen_at = now(), expires_at = $2 WHERE id = $1;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE id = $1;

-- name: DeleteSessionsForUser :exec
DELETE FROM sessions WHERE user_id = $1;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expires_at < now();
