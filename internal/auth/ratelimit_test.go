package auth

import (
	"testing"
	"time"
)

func TestRateLimiterAllowsUpToLimit(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	l := NewRateLimiter(3, time.Minute)
	l.now = func() time.Time { return now }

	for i := 0; i < 3; i++ {
		if !l.Allow("ip:1.2.3.4") {
			t.Fatalf("attempt %d unexpectedly blocked", i+1)
		}
	}
	if l.Allow("ip:1.2.3.4") {
		t.Fatal("attempt over limit allowed")
	}
	if !l.Allow("ip:5.6.7.8") {
		t.Fatal("independent key blocked")
	}
	if l.RetryAfter("ip:1.2.3.4") != time.Minute {
		t.Fatalf("retry after = %s", l.RetryAfter("ip:1.2.3.4"))
	}

	now = now.Add(time.Minute + time.Second)
	if !l.Allow("ip:1.2.3.4") {
		t.Fatal("window did not reset")
	}
}

func TestRateLimiterReset(t *testing.T) {
	l := NewRateLimiter(1, time.Minute)
	if !l.Allow("k") {
		t.Fatal("first attempt blocked")
	}
	if l.Allow("k") {
		t.Fatal("second attempt allowed")
	}
	l.Reset("k")
	if !l.Allow("k") {
		t.Fatal("reset did not clear the counter")
	}
}
