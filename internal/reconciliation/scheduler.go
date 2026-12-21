package reconciliation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/recovery"
	"github.com/Aparnap2/flowguard/internal/storage"
)

// Config bounds reconciliation work. Every value has a hard upper limit so a
// misconfiguration cannot create an unbounded inspection loop.
type Config struct {
	LeaseTTL    time.Duration
	MaxAttempts int
	MaxDuration time.Duration
	Backoff     time.Duration
	StaleAfter  time.Duration
	MaxBatch    int
	LeaseOwner  string
}

// DefaultConfig returns the bounded default reconciliation settings.
func DefaultConfig() Config {
	return Config{
		LeaseTTL:    time.Minute,
		MaxAttempts: 3,
		MaxDuration: 30 * time.Minute,
		Backoff:     time.Minute,
		StaleAfter:  5 * time.Minute,
		MaxBatch:    25,
	}
}

// Validate enforces bounded configuration.
func (c Config) Validate() error {
	if c.LeaseTTL < time.Second || c.LeaseTTL > time.Hour {
		return fmt.Errorf("%w: lease TTL must be within 1s..1h", ErrInvalidConfig)
	}
	if c.MaxAttempts < 1 || c.MaxAttempts > 20 {
		return fmt.Errorf("%w: max attempts must be within 1..20", ErrInvalidConfig)
	}
	if c.MaxDuration < time.Second || c.MaxDuration > 24*time.Hour {
		return fmt.Errorf("%w: max duration must be within 1s..24h", ErrInvalidConfig)
	}
	if c.Backoff < 0 || c.Backoff > time.Hour {
		return fmt.Errorf("%w: backoff must be within 0..1h", ErrInvalidConfig)
	}
	if c.StaleAfter < 0 || c.StaleAfter > 24*time.Hour {
		return fmt.Errorf("%w: stale-after must be within 0..24h", ErrInvalidConfig)
	}
	if c.MaxBatch < 1 || c.MaxBatch > 100 {
		return fmt.Errorf("%w: max batch must be within 1..100", ErrInvalidConfig)
	}
	return nil
}

// ScanResult summarises one bounded reconciliation scan.
type ScanResult struct {
	Scanned      int
	Verified     int
	Mismatch     int
	Inconclusive int
	Unavailable  int
	Skipped      int
	Failed       int
}

// Scan lists eligible operations and reconciles each one sequentially. Work is
// bounded by maxBatch and skips operations in backoff, already leased, over
// their attempt limit, or past their reconciliation deadline.
func (s *Service) Scan(ctx context.Context, maxBatch int) (ScanResult, error) {
	if maxBatch <= 0 || maxBatch > s.cfg.MaxBatch {
		maxBatch = s.cfg.MaxBatch
	}
	now := s.now().UTC()
	ops, err := s.store.ListOperationsForReconciliation(ctx, now.Add(-s.cfg.StaleAfter), s.cfg.MaxAttempts, maxBatch)
	if err != nil {
		return ScanResult{}, err
	}
	var res ScanResult
	var errs []error
	for _, op := range ops {
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
		res.Scanned++
		attempt, rErr := s.Reconcile(ctx, op.ID, recovery.Actor{Name: "reconciliation-scanner", RequestID: "scan"})
		if rErr != nil {
			switch {
			case errors.Is(rErr, ErrReconciliationBackoff),
				errors.Is(rErr, ErrMaxAttemptsExceeded),
				errors.Is(rErr, ErrReconciliationDeadlineExceeded),
				errors.Is(rErr, ErrNotReconcilable),
				errors.Is(rErr, storage.ErrReconciliationInProgress),
				errors.Is(rErr, storage.ErrReconciliationLimit):
				res.Skipped++
			default:
				res.Failed++
				errs = append(errs, fmt.Errorf("operation %s: %w", op.ID, rErr))
			}
			continue
		}
		switch attempt.Outcome {
		case domain.ReconciliationVerified:
			res.Verified++
		case domain.ReconciliationMismatch:
			res.Mismatch++
		case domain.ReconciliationUnavailable:
			res.Unavailable++
		default:
			res.Inconclusive++
		}
	}
	return res, errors.Join(errs...)
}
