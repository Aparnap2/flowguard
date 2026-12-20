package auth

import (
	"sync"
	"time"
)

type rateEntry struct {
	count   int
	resetAt time.Time
}

// RateLimiter is a fixed-window limiter keyed by arbitrary strings (IP, email).
// It is per-process; multi-replica deployments need a shared limiter.
type RateLimiter struct {
	limit  int
	window time.Duration
	now    func() time.Time

	mu        sync.Mutex
	entries   map[string]rateEntry
	lastSweep time.Time
}

// NewRateLimiter creates a limiter allowing limit attempts per window.
func NewRateLimiter(limit int, window time.Duration) *RateLimiter {
	if limit < 1 {
		limit = 1
	}
	if window <= 0 {
		window = 15 * time.Minute
	}
	return &RateLimiter{
		limit:   limit,
		window:  window,
		now:     time.Now,
		entries: make(map[string]rateEntry),
	}
}

// Allow consumes one attempt for key, reporting whether it is permitted.
func (l *RateLimiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweepLocked(now)

	e, ok := l.entries[key]
	if !ok || now.After(e.resetAt) {
		l.entries[key] = rateEntry{count: 1, resetAt: now.Add(l.window)}
		return true
	}
	if e.count >= l.limit {
		return false
	}
	e.count++
	l.entries[key] = e
	return true
}

// Reset clears the counter for key (used after a successful login).
func (l *RateLimiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

// RetryAfter reports how long until key's window resets.
func (l *RateLimiter) RetryAfter(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[key]
	if !ok {
		return 0
	}
	d := e.resetAt.Sub(l.now())
	if d < 0 {
		return 0
	}
	return d
}

func (l *RateLimiter) sweepLocked(now time.Time) {
	if len(l.entries) < 1024 || now.Sub(l.lastSweep) < l.window {
		return
	}
	for k, e := range l.entries {
		if now.After(e.resetAt) {
			delete(l.entries, k)
		}
	}
	l.lastSweep = now
}
