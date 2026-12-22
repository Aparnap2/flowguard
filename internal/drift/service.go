// Package drift implements M11 Bounded Drift Detection: scheduled, strictly
// read-only scans that surface stuck operations and open cross-system
// discrepancies with deduplicated alerts and configurable thresholds.
package drift

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Aparnap2/flowguard/internal/domain"
)

// Default bounded scan settings.
const (
	DefaultStaleOperationAfter = 30 * time.Minute
	DefaultMaxScanLimit        = 100
)

// Config configures drift thresholds and scan bounds.
type Config struct {
	StaleOperationAfter time.Duration
	MaxScanLimit        int
	Now                 func() time.Time
}

// Store is the persistence surface required by Service.
type Store interface {
	ListOperations(ctx context.Context, state domain.OperationState, limit int) ([]domain.BusinessOperation, error)
	ListOpenDiscrepancies(ctx context.Context, limit int) ([]domain.Discrepancy, error)
	SyncDriftFindings(ctx context.Context, findings []domain.DriftFinding) ([]domain.DriftFinding, error)
	ListOpenDriftFindings(ctx context.Context, limit int) ([]domain.DriftFinding, error)
}

// Service runs bounded read-only drift scans.
type Service struct {
	store Store
	log   *slog.Logger
	cfg   Config
}

// NewService constructs a drift Service with safe defaults.
func NewService(store Store, logger *slog.Logger, cfg Config) (*Service, error) {
	if store == nil {
		return nil, errors.New("drift: store is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.StaleOperationAfter <= 0 {
		cfg.StaleOperationAfter = DefaultStaleOperationAfter
	}
	if cfg.MaxScanLimit <= 0 {
		cfg.MaxScanLimit = DefaultMaxScanLimit
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{store: store, log: logger, cfg: cfg}, nil
}

// Scan inspects a bounded slice of non-terminal operations and open
// discrepancies, deduplicates findings by stable fingerprint, and auto-resolves
// cleared findings. It never mutates operations or external systems.
func (s *Service) Scan(ctx context.Context) (domain.DriftScanSummary, []domain.DriftFinding, error) {
	now := s.cfg.Now().UTC()
	var findings []domain.DriftFinding
	scannedOps := 0

	for _, st := range []domain.OperationState{
		domain.OperationStateUnknown,
		domain.OperationStatePartiallyCompleted,
		domain.OperationStateVerifying,
		domain.OperationStateProcessing,
	} {
		ops, err := s.store.ListOperations(ctx, st, s.cfg.MaxScanLimit)
		if err != nil {
			return domain.DriftScanSummary{}, nil, err
		}
		scannedOps += len(ops)
		for _, op := range ops {
			age := now.Sub(op.UpdatedAt)
			if age < s.cfg.StaleOperationAfter {
				continue
			}
			sev := domain.SeverityWarning
			if age >= 4*s.cfg.StaleOperationAfter {
				sev = domain.SeverityError
			}
			findings = append(findings, domain.DriftFinding{
				Fingerprint:    fmt.Sprintf("stale_operation:%s", op.ID.String()),
				Kind:           domain.DriftStaleOperation,
				Severity:       sev,
				ScopeType:      "operation",
				ScopeID:        op.ID.String(),
				Summary:        fmt.Sprintf("operation %s stuck in %s for %s", op.BusinessKey, op.State, age.Round(time.Minute)),
				ThresholdValue: s.cfg.StaleOperationAfter.String(),
				ObservedValue:  age.Round(time.Second).String(),
			})
		}
	}

	discs, err := s.store.ListOpenDiscrepancies(ctx, s.cfg.MaxScanLimit)
	if err != nil {
		return domain.DriftScanSummary{}, nil, err
	}
	for _, d := range discs {
		findings = append(findings, domain.DriftFinding{
			Fingerprint:    fmt.Sprintf("open_discrepancy:%s:%s", d.OperationID.String(), d.Category),
			Kind:           domain.DriftOpenDiscrepancy,
			Severity:       d.Severity,
			ScopeType:      "provider",
			ScopeID:        d.Provider,
			Summary:        fmt.Sprintf("open %s discrepancy on %s for operation %s", d.Category, d.Provider, d.OperationID.String()),
			ThresholdValue: "0 open discrepancies",
			ObservedValue:  d.ObservedSummary,
		})
	}

	persisted, err := s.store.SyncDriftFindings(ctx, findings)
	if err != nil {
		return domain.DriftScanSummary{}, nil, err
	}
	return domain.DriftScanSummary{
		ScannedOperations:    scannedOps,
		ScannedDiscrepancies: len(discs),
		ActiveFindings:       len(persisted),
		ScannedAt:            now,
	}, persisted, nil
}

// ListOpen returns currently open drift findings.
func (s *Service) ListOpen(ctx context.Context, limit int) ([]domain.DriftFinding, error) {
	return s.store.ListOpenDriftFindings(ctx, limit)
}
