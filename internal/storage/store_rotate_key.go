package storage

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/secret"
)

// RotateInstanceAPIKeys atomically re-encrypts every n8n instance API key from
// oldBox to newBox, preserving each row's instance-ID AAD binding and writing
// an append-only audit event. If any row fails authentication with oldBox, the
// entire transaction rolls back cleanly.
func (s *Store) RotateInstanceAPIKeys(ctx context.Context, oldBox, newBox *secret.Box) (int, error) {
	if oldBox == nil || newBox == nil {
		return 0, fmt.Errorf("storage: both old and new secret boxes are required")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `SELECT id, api_key_ciphertext FROM n8n_instances ORDER BY id FOR UPDATE`)
	if err != nil {
		return 0, err
	}
	type item struct {
		id   uuid.UUID
		blob []byte
	}
	var items []item
	for rows.Next() {
		var it item
		if scanErr := rows.Scan(&it.id, &it.blob); scanErr != nil {
			rows.Close()
			return 0, scanErr
		}
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	rotated := 0
	for _, it := range items {
		aad := []byte(it.id.String())
		plaintext, openErr := oldBox.Open(it.blob, aad)
		if openErr != nil {
			return 0, fmt.Errorf("storage: decrypt instance %s: %w", it.id, openErr)
		}
		resealed, sealErr := newBox.Seal(plaintext, aad)
		if sealErr != nil {
			return 0, fmt.Errorf("storage: re-encrypt instance %s: %w", it.id, sealErr)
		}
		if _, execErr := tx.Exec(ctx,
			`UPDATE n8n_instances SET api_key_ciphertext = $2, updated_at = now() WHERE id = $1`,
			it.id, resealed,
		); execErr != nil {
			return 0, execErr
		}
		rotated++
	}

	if err := insertAudit(ctx, s.q.WithTx(tx), domain.AuditEvent{
		Action:     "secrets.key_rotated",
		TargetType: "n8n_instances",
		Metadata:   MarshalMetadata(map[string]any{"rotated_instances": rotated}),
	}); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return rotated, nil
}
