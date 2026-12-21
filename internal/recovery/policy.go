package recovery

import (
	"errors"
	"fmt"
	"time"
)

// Policy bounds every automatic recovery decision and execution. It is
// versioned so plans pin the policy that produced them, and changing a policy
// cannot silently alter an existing plan.
type Policy struct {
	Version              string
	PlanTTL              time.Duration
	AttemptLease         time.Duration
	MaxAttempts          int
	MaxAttemptsPerAction int
}

// DefaultPolicy returns the built-in bounded policy.
func DefaultPolicy() Policy {
	return Policy{
		Version:              DefaultPolicyVersion,
		PlanTTL:              15 * time.Minute,
		AttemptLease:         2 * time.Minute,
		MaxAttempts:          5,
		MaxAttemptsPerAction: 3,
	}
}

// Validate enforces hard upper bounds so policy values cannot enable an
// unbounded recovery loop.
func (p Policy) Validate() error {
	if p.Version == "" || len(p.Version) > 64 {
		return errors.New("recovery policy: version is required (1..64 chars)")
	}
	if p.PlanTTL < time.Second || p.PlanTTL > 24*time.Hour {
		return fmt.Errorf("recovery policy: plan TTL must be within 1s..24h, got %s", p.PlanTTL)
	}
	if p.AttemptLease < time.Second || p.AttemptLease > time.Hour {
		return fmt.Errorf("recovery policy: attempt lease must be within 1s..1h, got %s", p.AttemptLease)
	}
	if p.MaxAttempts < 1 || p.MaxAttempts > 20 {
		return fmt.Errorf("recovery policy: max attempts must be within 1..20, got %d", p.MaxAttempts)
	}
	if p.MaxAttemptsPerAction < 1 || p.MaxAttemptsPerAction > p.MaxAttempts {
		return fmt.Errorf("recovery policy: max attempts per action must be within 1..%d, got %d", p.MaxAttempts, p.MaxAttemptsPerAction)
	}
	return nil
}
