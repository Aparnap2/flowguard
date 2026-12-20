package auth

import (
	"testing"
	"time"
)

func TestCSRFTokenRoundTrip(t *testing.T) {
	c := NewCSRF([]byte("01234567890123456789012345678901"), time.Hour)
	now := time.Unix(1_800_000_000, 0)
	c.now = func() time.Time { return now }

	token, err := c.Token("session-1")
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	if !c.Validate("session-1", token) {
		t.Fatal("valid token rejected")
	}
	if c.Validate("session-2", token) {
		t.Fatal("token accepted for a different session")
	}
	if c.Validate("", token) {
		t.Fatal("session-bound token accepted as anonymous")
	}
	if c.Validate("session-1", token+"x") {
		t.Fatal("tampered token accepted")
	}
	if c.Validate("session-1", "garbage") {
		t.Fatal("garbage token accepted")
	}
}

func TestCSRFTokenExpires(t *testing.T) {
	c := NewCSRF([]byte("01234567890123456789012345678901"), time.Minute)
	now := time.Unix(1_800_000_000, 0)
	c.now = func() time.Time { return now }

	token, err := c.Token("")
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	now = now.Add(2 * time.Minute)
	if c.Validate("", token) {
		t.Fatal("expired token accepted")
	}
}

func TestTokenizerBindings(t *testing.T) {
	c := NewCSRF([]byte("secret"), time.Hour)
	a, _ := c.Token("a")
	b, _ := c.Token("b")
	if a == b {
		t.Fatal("tokens should be unique")
	}
	if !Equal("same", "same") || Equal("same", "diff") {
		t.Fatal("constant time equality broken")
	}
}
