package n8n

import (
	"testing"
	"time"
)

func TestParseRetryAfterOverflowClamped(t *testing.T) {
	if got := parseRetryAfter("999999999999999"); got != 24*time.Hour {
		t.Fatalf("expected huge Retry-After clamped to 24h, got %s", got)
	}
	if got := parseRetryAfter("-5"); got != 0 {
		t.Fatalf("expected negative Retry-After -> 0, got %s", got)
	}
	if got := parseRetryAfter("12"); got != 12*time.Second {
		t.Fatalf("expected 12s, got %s", got)
	}
}
