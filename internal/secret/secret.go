// Package secret encrypts credentials at rest with AES-256-GCM.
//
// The stored format is versioned: 0x01 || 12-byte nonce || ciphertext+tag.
// Associated data binds ciphertext to its owner (for example an instance ID)
// so a ciphertext copied to a different row fails authentication.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
)

// KeySize is the required AES-256 key length in bytes.
const KeySize = 32

const (
	formatVersion byte = 1
	nonceSize     int  = 12
)

// Sentinel errors.
var (
	ErrInvalidKey     = errors.New("secret: encryption key must be 32 bytes")
	ErrMalformed      = errors.New("secret: malformed ciphertext")
	ErrUnsupported    = errors.New("secret: unsupported ciphertext version")
	ErrAuthentication = errors.New("secret: ciphertext authentication failed")
)

// Box seals and opens small secrets.
type Box struct {
	aead cipher.AEAD
}

// New creates a Box from a 32-byte key. The key is copied.
func New(key []byte) (*Box, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("%w (got %d)", ErrInvalidKey, len(key))
	}
	block, err := aes.NewCipher(append([]byte(nil), key...))
	if err != nil {
		return nil, fmt.Errorf("secret: create cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secret: create gcm: %w", err)
	}
	return &Box{aead: aead}, nil
}

// Seal encrypts plaintext. aad is authenticated but not stored.
func (b *Box) Seal(plaintext, aad []byte) ([]byte, error) {
	if b == nil || b.aead == nil {
		return nil, errors.New("secret: box is not initialised")
	}
	nonce := make([]byte, nonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("secret: generate nonce: %w", err)
	}
	out := make([]byte, 0, 1+nonceSize+len(plaintext)+b.aead.Overhead())
	out = append(out, formatVersion)
	out = append(out, nonce...)
	out = b.aead.Seal(out, nonce, plaintext, aad)
	return out, nil
}

// Open decrypts a sealed value and verifies the associated data.
func (b *Box) Open(blob, aad []byte) ([]byte, error) {
	if b == nil || b.aead == nil {
		return nil, errors.New("secret: box is not initialised")
	}
	if len(blob) < 1+nonceSize {
		return nil, ErrMalformed
	}
	if blob[0] != formatVersion {
		return nil, fmt.Errorf("%w: %d", ErrUnsupported, blob[0])
	}
	nonce := blob[1 : 1+nonceSize]
	ciphertext := blob[1+nonceSize:]
	plaintext, err := b.aead.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, ErrAuthentication
	}
	return plaintext, nil
}
