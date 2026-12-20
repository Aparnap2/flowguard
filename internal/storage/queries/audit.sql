-- name: InsertAuditEvent :one
INSERT INTO audit_events (actor_user_id, action, target_type, target_id, metadata, ip, request_id)
VALUES ($1, $2, $3, $4, $5, NULLIF($6::text, '')::inet, $7)
RETURNING id, occurred_at, actor_user_id, action, target_type, target_id, metadata,
          coalesce(host(ip), '')::text AS ip, request_id;

-- name: ListRecentAuditEvents :many
SELECT id, occurred_at, actor_user_id, action, target_type, target_id, metadata,
       coalesce(host(ip), '')::text AS ip, request_id
FROM audit_events
ORDER BY occurred_at DESC, id DESC
LIMIT $1;
