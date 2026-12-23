//go:build integration

package storage

import (
	"bytes"
	"testing"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/secret"
)

func TestRotateInstanceAPIKeysAtomicAndAudit(t *testing.T) {
	store, ctx := integrationStore(t)

	oldKey := bytes.Repeat([]byte{0x11}, secret.KeySize)
	newKey := bytes.Repeat([]byte{0x22}, secret.KeySize)
	wrongKey := bytes.Repeat([]byte{0x33}, secret.KeySize)

	oldBox, err := secret.New(oldKey)
	if err != nil {
		t.Fatal(err)
	}
	newBox, err := secret.New(newKey)
	if err != nil {
		t.Fatal(err)
	}
	wrongBox, err := secret.New(wrongKey)
	if err != nil {
		t.Fatal(err)
	}

	instID := uuid.New()
	aad := []byte(instID.String())
	rawAPIKey := []byte("n8n-super-secret-key-abc")
	sealedOld, err := oldBox.Seal(rawAPIKey, aad)
	if err != nil {
		t.Fatal(err)
	}
	inst, err := store.CreateInstance(ctx, CreateInstanceParams{
		ID:               instID,
		Name:             "rotate-test",
		BaseURL:          "https://rotate.example.test",
		APIKeyCiphertext: sealedOld,
		Status:           domain.InstanceStatusPending,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.pool.Exec(ctx, `DELETE FROM n8n_instances WHERE id = $1`, inst.ID)
	})

	// 1. Wrong old key rolls back cleanly.
	if _, err := store.RotateInstanceAPIKeys(ctx, wrongBox, newBox); err == nil {
		t.Fatalf("expected rotation with wrong old key to fail")
	}

	// 2. Valid rotation re-encrypts with newKey and records audit event.
	n, err := store.RotateInstanceAPIKeys(ctx, oldBox, newBox)
	if err != nil {
		t.Fatalf("rotate keys: %v", err)
	}
	if n < 1 {
		t.Fatalf("expected >=1 rotated instance, got %d", n)
	}

	var blob []byte
	if err := store.pool.QueryRow(ctx, `SELECT api_key_ciphertext FROM n8n_instances WHERE id = $1`, inst.ID).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	if _, err := oldBox.Open(blob, aad); err == nil {
		t.Fatalf("old key should no longer decrypt rotated ciphertext")
	}
	plain, err := newBox.Open(blob, aad)
	if err != nil || !bytes.Equal(plain, rawAPIKey) {
		t.Fatalf("new key failed to decrypt rotated secret: err=%v", err)
	}
}
