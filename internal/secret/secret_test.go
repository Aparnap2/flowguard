package secret

import (
	"bytes"
	"errors"
	"testing"
)

func testKey() []byte {
	key := make([]byte, KeySize)
	for i := range key {
		key[i] = byte(i + 1)
	}
	return key
}

func TestBoxRoundTrip(t *testing.T) {
	t.Parallel()
	box, err := New(testKey())
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	secret := []byte("n8n_api_key_value")
	blob, err := box.Seal(secret, []byte("instance:1"))
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	if bytes.Contains(blob, secret) {
		t.Fatal("ciphertext contains plaintext")
	}
	got, err := box.Open(blob, []byte("instance:1"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if !bytes.Equal(got, secret) {
		t.Fatalf("plaintext = %q", got)
	}
}

func TestBoxNonceIsRandom(t *testing.T) {
	t.Parallel()
	box, _ := New(testKey())
	a, _ := box.Seal([]byte("same"), nil)
	b, _ := box.Seal([]byte("same"), nil)
	if bytes.Equal(a, b) {
		t.Fatal("two seals of the same plaintext are identical")
	}
}

func TestBoxRejectsWrongKeyAADAndTamper(t *testing.T) {
	t.Parallel()
	box, _ := New(testKey())
	blob, err := box.Seal([]byte("secret"), []byte("instance:a"))
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	if _, err := box.Open(blob, []byte("instance:b")); !errors.Is(err, ErrAuthentication) {
		t.Fatalf("wrong aad error = %v", err)
	}
	otherKey := testKey()
	otherKey[0] ^= 0xff
	other, _ := New(otherKey)
	if _, err := other.Open(blob, []byte("instance:a")); !errors.Is(err, ErrAuthentication) {
		t.Fatalf("wrong key error = %v", err)
	}
	tampered := append([]byte(nil), blob...)
	tampered[len(tampered)-1] ^= 0x01
	if _, err := box.Open(tampered, []byte("instance:a")); !errors.Is(err, ErrAuthentication) {
		t.Fatalf("tampered error = %v", err)
	}
	if _, err := box.Open([]byte{1, 2}, nil); !errors.Is(err, ErrMalformed) {
		t.Fatalf("short blob error = %v", err)
	}
	badVersion := append([]byte(nil), blob...)
	badVersion[0] = 9
	if _, err := box.Open(badVersion, []byte("instance:a")); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("bad version error = %v", err)
	}
}

func TestNewRejectsWrongKeyLength(t *testing.T) {
	t.Parallel()
	for _, n := range []int{0, 16, 31, 33} {
		if _, err := New(make([]byte, n)); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("key length %d error = %v", n, err)
		}
	}
	var nilBox *Box
	if _, err := nilBox.Seal([]byte("x"), nil); err == nil {
		t.Error("nil box seal should fail")
	}
	if _, err := nilBox.Open([]byte("x"), nil); err == nil {
		t.Error("nil box open should fail")
	}
}
