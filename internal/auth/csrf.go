package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// CSRF implements a signed double-submit cookie: the token in the cookie must
// equal the token in the form, and its HMAC (bound to the session) must verify.
type CSRF struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time
}

// NewCSRF builds a CSRF helper.
func NewCSRF(secret []byte, ttl time.Duration) *CSRF {
	if ttl <= 0 {
		ttl = 12 * time.Hour
	}
	return &CSRF{secret: secret, ttl: ttl, now: time.Now}
}

// Token mints a token bound to the session ID (empty for anonymous requests).
func (c *CSRF) Token(sessionID string) (string, error) {
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("generate csrf nonce: %w", err)
	}
	payload := strconv.FormatInt(c.now().Unix(), 10) + "." + hex.EncodeToString(nonce)
	return payload + "." + hex.EncodeToString(c.sign(sessionID, payload)), nil
}

// Validate checks the signature, session binding and age of a token.
func (c *CSRF) Validate(sessionID, token string) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	issued, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return false
	}
	age := c.now().Sub(time.Unix(issued, 0))
	if age > c.ttl || age < -5*time.Minute {
		return false
	}
	payload := parts[0] + "." + parts[1]
	sig, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	expected := c.sign(sessionID, payload)
	return hmac.Equal(sig, expected)
}

// Equal compares two token strings in constant time.
func Equal(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (c *CSRF) sign(sessionID, payload string) []byte {
	scope := "anon"
	if sessionID != "" {
		scope = "sess:" + sessionID
	}
	mac := hmac.New(sha256.New, c.secret)
	mac.Write([]byte(scope))
	mac.Write([]byte("|"))
	mac.Write([]byte(payload))
	return mac.Sum(nil)
}
