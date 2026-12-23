-- name: PruneProcessedEvents :execrows
DELETE FROM event_inbox
WHERE id IN (
    SELECT e.id FROM event_inbox e
    WHERE e.status = 'processed'
      AND e.processed_at IS NOT NULL
      AND e.processed_at < $1
    ORDER BY e.processed_at ASC
    LIMIT $2
);

-- name: PruneReconciliationAttempts :execrows
DELETE FROM reconciliation_attempts
WHERE id IN (
    SELECT r.id FROM reconciliation_attempts r
    WHERE r.completed_at IS NOT NULL
      AND r.completed_at < $1
    ORDER BY r.completed_at ASC
    LIMIT $2
);
