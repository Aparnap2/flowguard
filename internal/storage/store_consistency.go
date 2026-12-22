package storage

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage/sqlcgen"
)

// SaveConsistencyParams describes one complete, immutable consistency evaluation
// and its fingerprinted discrepancy delta.
type SaveConsistencyParams struct {
	Run           domain.ConsistencyRun
	Items         []domain.ConsistencyItem
	Discrepancies []domain.Discrepancy
}

// SaveConsistencyEvaluation persists a consistency run, all per-effect items,
// upserted fingerprinted discrepancies, and auto-resolutions in one transaction.
func (s *Store) SaveConsistencyEvaluation(ctx context.Context, p SaveConsistencyParams) (domain.ConsistencyDetail, error) {
	var detail domain.ConsistencyDetail
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		runID := p.Run.ID
		if runID == uuid.Nil {
			runID = uuid.New()
		}
		evVer := p.Run.EvaluatorVersion
		if evVer == "" {
			evVer = "consistency-v1"
		}
		rRow, err := q.InsertConsistencyRun(ctx, sqlcgen.InsertConsistencyRunParams{
			ID:               runID,
			OperationID:      p.Run.OperationID,
			Status:           string(p.Run.Status),
			EvaluatorVersion: evVer,
			TotalEffects:     int32(p.Run.TotalEffects),     //nolint:gosec // bounded by MaxEffectsPerRun
			ConfirmedCount:   int32(p.Run.ConfirmedCount),   //nolint:gosec // bounded by MaxEffectsPerRun
			DiscrepancyCount: int32(p.Run.DiscrepancyCount), //nolint:gosec // bounded by MaxEffectsPerRun
			UnknownCount:     int32(p.Run.UnknownCount),     //nolint:gosec // bounded by MaxEffectsPerRun
			Summary:          p.Run.Summary,
		})
		if err != nil {
			return err
		}
		detail.Run = consistencyRunFromRow(rRow)

		detail.Items = make([]domain.ConsistencyItem, 0, len(p.Items))
		for _, item := range p.Items {
			itemID := item.ID
			if itemID == uuid.Nil {
				itemID = uuid.New()
			}
			prov := item.Provenance
			if len(prov) == 0 {
				prov = json.RawMessage("{}")
			}
			iRow, err := q.InsertConsistencyItem(ctx, sqlcgen.InsertConsistencyItemParams{
				ID:             itemID,
				RunID:          detail.Run.ID,
				EffectID:       item.EffectID,
				Provider:       item.Provider,
				EffectType:     item.EffectType,
				Status:         string(item.Status),
				VerificationID: item.VerificationID,
				Provenance:     prov,
				Reason:         item.Reason,
			})
			if err != nil {
				return err
			}
			detail.Items = append(detail.Items, consistencyItemFromRow(iRow))
		}

		activeFingerprints := make([]string, 0, len(p.Discrepancies))
		detail.Discrepancies = make([]domain.Discrepancy, 0, len(p.Discrepancies))
		for _, d := range p.Discrepancies {
			dID := d.ID
			if dID == uuid.Nil {
				dID = uuid.New()
			}
			refs := d.EvidenceRefs
			if len(refs) == 0 {
				refs = json.RawMessage("[]")
			}
			dRow, err := q.UpsertConsistencyDiscrepancy(ctx, sqlcgen.UpsertConsistencyDiscrepancyParams{
				ID:              dID,
				OperationID:     p.Run.OperationID,
				EffectID:        d.EffectID,
				Fingerprint:     d.Fingerprint,
				Provider:        d.Provider,
				Category:        string(d.Category),
				Severity:        string(d.Severity),
				ExpectedSummary: d.ExpectedSummary,
				ObservedSummary: d.ObservedSummary,
				EvidenceRefs:    refs,
			})
			if err != nil {
				return err
			}
			activeFingerprints = append(activeFingerprints, d.Fingerprint)
			detail.Discrepancies = append(detail.Discrepancies, discrepancyFromRow(dRow))
		}

		if err := q.ResolveMissingDiscrepancies(ctx, sqlcgen.ResolveMissingDiscrepanciesParams{
			OperationID: p.Run.OperationID,
			Column2:     activeFingerprints,
		}); err != nil {
			return err
		}
		return nil
	})
	return detail, err
}

// GetConsistencyRun loads a run with its per-effect items and current operation discrepancies.
func (s *Store) GetConsistencyRun(ctx context.Context, id uuid.UUID) (domain.ConsistencyDetail, error) {
	rRow, err := s.q.GetConsistencyRun(ctx, id)
	if err != nil {
		return domain.ConsistencyDetail{}, mapErr(err)
	}
	iRows, err := s.q.ListConsistencyItemsByRun(ctx, id)
	if err != nil {
		return domain.ConsistencyDetail{}, err
	}
	dRows, err := s.q.ListDiscrepanciesByOperation(ctx, rRow.OperationID)
	if err != nil {
		return domain.ConsistencyDetail{}, err
	}
	items := make([]domain.ConsistencyItem, 0, len(iRows))
	for _, r := range iRows {
		items = append(items, consistencyItemFromRow(r))
	}
	discs := make([]domain.Discrepancy, 0, len(dRows))
	for _, r := range dRows {
		discs = append(discs, discrepancyFromRow(r))
	}
	return domain.ConsistencyDetail{
		Run:           consistencyRunFromRow(rRow),
		Items:         items,
		Discrepancies: discs,
	}, nil
}

// ListConsistencyRunsByOperation lists historical consistency runs for an operation.
func (s *Store) ListConsistencyRunsByOperation(ctx context.Context, opID uuid.UUID, limit int) ([]domain.ConsistencyRun, error) {
	if limit <= 0 {
		limit = 25
	}
	rows, err := s.q.ListConsistencyRunsByOperation(ctx, sqlcgen.ListConsistencyRunsByOperationParams{
		OperationID: opID,
		Limit:       int32(limit),
	})
	if err != nil {
		return nil, err
	}
	out := make([]domain.ConsistencyRun, 0, len(rows))
	for _, r := range rows {
		out = append(out, consistencyRunFromRow(r))
	}
	return out, nil
}

// ListOpenDiscrepancies lists currently open discrepancies across operations.
func (s *Store) ListOpenDiscrepancies(ctx context.Context, limit int) ([]domain.Discrepancy, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.q.ListOpenDiscrepancies(ctx, int32(limit))
	if err != nil {
		return nil, err
	}
	out := make([]domain.Discrepancy, 0, len(rows))
	for _, r := range rows {
		out = append(out, discrepancyFromRow(r))
	}
	return out, nil
}

// ListDiscrepanciesByOperation lists open and resolved discrepancies for an operation.
func (s *Store) ListDiscrepanciesByOperation(ctx context.Context, opID uuid.UUID) ([]domain.Discrepancy, error) {
	rows, err := s.q.ListDiscrepanciesByOperation(ctx, opID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Discrepancy, 0, len(rows))
	for _, r := range rows {
		out = append(out, discrepancyFromRow(r))
	}
	return out, nil
}

// GetDiscrepancy loads one discrepancy by ID.
func (s *Store) GetDiscrepancy(ctx context.Context, id uuid.UUID) (domain.Discrepancy, error) {
	row, err := s.q.GetDiscrepancy(ctx, id)
	if err != nil {
		return domain.Discrepancy{}, mapErr(err)
	}
	return discrepancyFromRow(row), nil
}

func consistencyRunFromRow(r sqlcgen.ConsistencyRun) domain.ConsistencyRun {
	return domain.ConsistencyRun{
		ID:               r.ID,
		OperationID:      r.OperationID,
		Status:           domain.ConsistencyStatus(r.Status),
		EvaluatorVersion: r.EvaluatorVersion,
		TotalEffects:     int(r.TotalEffects),
		ConfirmedCount:   int(r.ConfirmedCount),
		DiscrepancyCount: int(r.DiscrepancyCount),
		UnknownCount:     int(r.UnknownCount),
		Summary:          r.Summary,
		EvaluatedAt:      r.EvaluatedAt.Time.UTC(),
	}
}

func consistencyItemFromRow(r sqlcgen.ConsistencyItem) domain.ConsistencyItem {
	return domain.ConsistencyItem{
		ID:             r.ID,
		RunID:          r.RunID,
		EffectID:       r.EffectID,
		Provider:       r.Provider,
		EffectType:     r.EffectType,
		Status:         domain.ConsistencyStatus(r.Status),
		VerificationID: r.VerificationID,
		Provenance:     json.RawMessage(r.Provenance),
		Reason:         r.Reason,
		EvaluatedAt:    r.EvaluatedAt.Time.UTC(),
	}
}

func discrepancyFromRow(r sqlcgen.ConsistencyDiscrepancy) domain.Discrepancy {
	var resolvedAt *time.Time
	if r.ResolvedAt.Valid {
		t := r.ResolvedAt.Time.UTC()
		resolvedAt = &t
	}
	return domain.Discrepancy{
		ID:               r.ID,
		OperationID:      r.OperationID,
		EffectID:         r.EffectID,
		Fingerprint:      r.Fingerprint,
		Provider:         r.Provider,
		Category:         domain.DiscrepancyCategory(r.Category),
		Severity:         domain.DiscrepancySeverity(r.Severity),
		ExpectedSummary:  r.ExpectedSummary,
		ObservedSummary:  r.ObservedSummary,
		EvidenceRefs:     json.RawMessage(r.EvidenceRefs),
		ResolutionStatus: r.ResolutionStatus,
		FirstDetectedAt:  r.FirstDetectedAt.Time.UTC(),
		LastDetectedAt:   r.LastDetectedAt.Time.UTC(),
		ResolvedAt:       resolvedAt,
	}
}
