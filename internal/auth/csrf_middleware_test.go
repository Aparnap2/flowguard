package auth

import (
	"testing"
	"time"
)

func TestCSRFMiddlewareValidation(t *testing.T) {
	svc := NewService(&fakeStore{}, []byte("01234567890123456789012345678901"), SessionConfig{
		SessionTTL: time.Hour, SessionIdleTimeout: 30 * time.Minute,
		LoginRateLimit: 5, LoginRateWindow: time.Minute,
	})
	c := svc.csrf
	now := time.Unix(1_800_000_000, 0)
	c.now = func() time.Time { return now }

	token, err := c.Token("")
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	if !svc.ValidateCSRF("", token, token) {
		t.Fatal("matching token and cookie should validate")
	}
	if svc.ValidateCSRF("", "", token) || svc.ValidateCSRF("", token, "") {
		t.Fatal("missing cookie or submission accepted")
	}
	if svc.ValidateCSRF("", token, token+"x") {
		t.Fatal("mismatched cookie and submission accepted")
	}
	other, _ := c.Token("other-session")
	if svc.ValidateCSRF("my-session", other, other) {
		t.Fatal("token bound to another session accepted")
	}
}
