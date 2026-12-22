package storage

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage/sqlcgen"
)

// SyncDriftFindings atomically upserts all active drift findings from a scan
// and resolves any previously open findings whose fingerprints cleared.
func (s *Store) SyncDriftFindings(ctx context.Context, findings []domain.DriftFinding) ([]domain.DriftFinding, error) {
	out := make([]domain.DriftFinding, 0, len(findings))
	fingerprints := make([]string, 0, len(findings))
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		for _, f := range findings {
			id := f.ID
			if id == uuid.Nil {
				id = uuid.New()
			}
			row, err := q.UpsertDriftFinding(ctx, sqlcgen.UpsertDriftFindingParams{
				ID:             id,
				Fingerprint:    f.Fingerprint,
				Kind:           string(f.Kind),
				Severity:       string(f.Severity),
				ScopeType:      f.ScopeType,
				ScopeID:        f.ScopeID,
				Summary:        f.Summary,
				ThresholdValue: f.ThresholdValue,
				ObservedValue:  f.ObservedValue,
			})
			if err != nil {
				return err
			}
			fingerprints = append(fingerprints, f.Fingerprint)
			out = append(out, driftFromRow(row))
		}
		return q.ResolveClearedDriftFindings(ctx, fingerprints)
	})
	return out, err
}

// ListOpenDriftFindings returns currently open drift findings.
func (s *Store) ListOpenDriftFindings(ctx context.Context, limit int) ([]domain.DriftFinding, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.q.ListOpenDriftFindings(ctx, int32(limit))
	if err != nil {
		return nil, err
	}
	out := make([]domain.DriftFinding, 0, len(rows))
	for _, r := range rows {
		out = append(out, driftFromRow(r))
	}
	return out, nil
}

// ListDriftFindingsByScope returns drift findings for a specific scope.
func (s *Store) ListDriftFindingsByScope(ctx context.Context, scopeType, scopeID string) ([]domain.DriftFinding, error) {
	rows, err := s.q.ListDriftFindingsByScope(ctx, sqlcgen.ListDriftFindingsByScopeParams{
		ScopeType: scopeType,
		ScopeID:   scopeID,
	})
	if err != nil {
		return nil, err
	}
	out := make([]domain.DriftFinding, 0, len(rows))
	for _, r := range rows {
		out = append(out, driftFromRow(r))
	}
	return out, nil
}

func driftFromRow(r sqlcgen.DriftFinding) domain.DriftFinding {
	var resolvedAt *time.Time
	if r.ResolvedAt.Valid {
		t := r.ResolvedAt.Time.UTC()
		resolvedAt = &t
	}
	return domain.DriftFinding{
		ID:              r.ID,
		Fingerprint:     r.Fingerprint,
		Kind:            domain.DriftKind(r.Kind),
		Severity:        domain.DiscrepancySeverity(r.Severity),
		ScopeType:       r.ScopeType,
		ScopeID:         r.ScopeID,
		Summary:         r.Summary,
		ThresholdValue:  r.ThresholdValue,
		ObservedValue:   r.ObservedValue,
		Status:          r.Status,
		FirstDetectedAt: r.FirstDetectedAt.Time.UTC(),
		LastDetectedAt:  r.LastDetectedAt.Time.UTC(),
		ResolvedAt:      resolvedAt,
	}
}
