package events

import (
	"math"
	"testing"
	"time"
)

func TestBackoffNeverOverflowsInt64(t *testing.T) {
	svc, err := NewService(struct{ Store }{}, nil, Config{
		BaseBackoff: time.Duration(math.MaxInt64 / 2),
		MaxBackoff:  time.Duration(math.MaxInt64 / 2),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, attempt := range []int{1, 2, 5, 100} {
		d := svc.backoff(attempt)
		if d <= 0 {
			t.Fatalf("attempt %d produced non-positive backoff %s (overflow!)", attempt, d)
		}
	}
}
