package consistency

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage"
)

type fakeConsistencyStore struct {
	ops     map[uuid.UUID]domain.BusinessOperation
	effects map[uuid.UUID][]domain.ExternalEffect
	vers    map[uuid.UUID][]domain.ExternalVerification
	runs    map[uuid.UUID]domain.ConsistencyDetail
	discs   map[string]domain.Discrepancy
}

func newFakeConsistencyStore() *fakeConsistencyStore {
	return &fakeConsistencyStore{
		ops:     map[uuid.UUID]domain.BusinessOperation{},
		effects: map[uuid.UUID][]domain.ExternalEffect{},
		vers:    map[uuid.UUID][]domain.ExternalVerification{},
		runs:    map[uuid.UUID]domain.ConsistencyDetail{},
		discs:   map[string]domain.Discrepancy{},
	}
}

func (f *fakeConsistencyStore) GetOperation(_ context.Context, id uuid.UUID) (domain.BusinessOperation, error) {
	op, ok := f.ops[id]
	if !ok {
		return domain.BusinessOperation{}, storage.ErrNotFound
	}
	return op, nil
}

func (f *fakeConsistencyStore) ListExternalEffectsByOperation(_ context.Context, opID uuid.UUID) ([]domain.ExternalEffect, error) {
	return f.effects[opID], nil
}

func (f *fakeConsistencyStore) ListExternalVerificationsByEffect(_ context.Context, effID uuid.UUID, limit int) ([]domain.ExternalVerification, error) {
	vs := f.vers[effID]
	if limit > 0 && len(vs) > limit {
		return vs[:limit], nil
	}
	return vs, nil
}

func (f *fakeConsistencyStore) SaveConsistencyEvaluation(_ context.Context, p storage.SaveConsistencyParams) (domain.ConsistencyDetail, error) {
	active := map[string]bool{}
	discs := make([]domain.Discrepancy, 0, len(p.Discrepancies))
	for _, d := range p.Discrepancies {
		k := p.Run.OperationID.String() + "\x00" + d.Fingerprint
		active[k] = true
		d.ResolutionStatus = "open"
		f.discs[k] = d
		discs = append(discs, d)
	}
	for k, d := range f.discs {
		if d.OperationID == p.Run.OperationID && !active[k] {
			d.ResolutionStatus = "resolved"
			f.discs[k] = d
		}
	}
	detail := domain.ConsistencyDetail{Run: p.Run, Items: p.Items, Discrepancies: discs}
	f.runs[p.Run.ID] = detail
	return detail, nil
}

func (f *fakeConsistencyStore) GetConsistencyRun(_ context.Context, id uuid.UUID) (domain.ConsistencyDetail, error) {
	return f.runs[id], nil
}

func (f *fakeConsistencyStore) ListConsistencyRunsByOperation(_ context.Context, _ uuid.UUID, _ int) ([]domain.ConsistencyRun, error) {
	return nil, nil
}

func (f *fakeConsistencyStore) ListOpenDiscrepancies(_ context.Context, _ int) ([]domain.Discrepancy, error) {
	return nil, nil
}

func (f *fakeConsistencyStore) ListDiscrepanciesByOperation(_ context.Context, _ uuid.UUID) ([]domain.Discrepancy, error) {
	return nil, nil
}

func (f *fakeConsistencyStore) GetDiscrepancy(_ context.Context, _ uuid.UUID) (domain.Discrepancy, error) {
	return domain.Discrepancy{}, storage.ErrNotFound
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestEvaluateOperationScenarios(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	store := newFakeConsistencyStore()
	svc, err := NewService(store, discardLogger(), Config{
		DefaultMaxEvidenceAge: 10 * time.Minute,
		Now:                   func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// 1. Zero effects -> unknown (never consistent!).
	opEmpty := uuid.New()
	store.ops[opEmpty] = domain.BusinessOperation{ID: opEmpty}
	res, err := svc.EvaluateOperation(ctx, opEmpty)
	if err != nil || res.Run.Status != domain.ConsistencyUnknown {
		t.Fatalf("empty op should be unknown: %+v err=%v", res.Run, err)
	}

	// 2. Confirmed fresh + confirmed fresh -> consistent, 0 discrepancies.
	opOK := uuid.New()
	e1 := domain.ExternalEffect{ID: uuid.New(), OperationID: opOK, Provider: "crm", EffectType: "contact.upsert", IdempotencyKey: "k1"}
	store.ops[opOK] = domain.BusinessOperation{ID: opOK}
	store.effects[opOK] = []domain.ExternalEffect{e1}
	store.vers[e1.ID] = []domain.ExternalVerification{{ID: 1, EffectID: e1.ID, Status: domain.VerificationConfirmed, VerifiedAt: now.Add(-time.Minute)}}
	res, err = svc.EvaluateOperation(ctx, opOK)
	if err != nil || res.Run.Status != domain.ConsistencyConsistent || len(res.Discrepancies) != 0 {
		t.Fatalf("expected consistent: %+v err=%v", res, err)
	}

	// 3. Stale confirmed evidence -> unknown + stale_verification discrepancy.
	store.vers[e1.ID] = []domain.ExternalVerification{{ID: 2, EffectID: e1.ID, Status: domain.VerificationConfirmed, VerifiedAt: now.Add(-30 * time.Minute)}}
	res, err = svc.EvaluateOperation(ctx, opOK)
	if err != nil || res.Run.Status != domain.ConsistencyUnknown || len(res.Discrepancies) != 1 || res.Discrepancies[0].Category != domain.DiscrepancyStaleVerification {
		t.Fatalf("stale evidence should yield unknown + stale_verification: %+v err=%v", res, err)
	}

	// 4. Customer onboarding: CRM confirmed + storage timeout -> partially_consistent + provider_unavailable.
	opMixed := uuid.New()
	crm := domain.ExternalEffect{ID: uuid.New(), OperationID: opMixed, Provider: "crm", EffectType: "customer.create", IdempotencyKey: "c1"}
	docs := domain.ExternalEffect{ID: uuid.New(), OperationID: opMixed, Provider: "docs", EffectType: "file.upload", IdempotencyKey: "d1"}
	store.ops[opMixed] = domain.BusinessOperation{ID: opMixed}
	store.effects[opMixed] = []domain.ExternalEffect{crm, docs}
	store.vers[crm.ID] = []domain.ExternalVerification{{ID: 3, EffectID: crm.ID, Status: domain.VerificationConfirmed, VerifiedAt: now}}
	store.vers[docs.ID] = []domain.ExternalVerification{{ID: 4, EffectID: docs.ID, Status: domain.VerificationUnknown, ErrorMessage: "timeout", VerifiedAt: now}}
	res, err = svc.EvaluateOperation(ctx, opMixed)
	if err != nil || res.Run.Status != domain.ConsistencyPartiallyConsistent {
		t.Fatalf("expected partially_consistent: %+v err=%v", res.Run, err)
	}
	if len(res.Discrepancies) != 1 || res.Discrepancies[0].Category != domain.DiscrepancyProviderUnavailable {
		t.Fatalf("expected provider_unavailable discrepancy: %+v", res.Discrepancies)
	}

	// 5. Missing evidence -> pending + missing_evidence.
	opPend := uuid.New()
	ePend := domain.ExternalEffect{ID: uuid.New(), OperationID: opPend, Provider: "billing", EffectType: "invoice.create", IdempotencyKey: "b1"}
	store.ops[opPend] = domain.BusinessOperation{ID: opPend}
	store.effects[opPend] = []domain.ExternalEffect{ePend}
	res, err = svc.EvaluateOperation(ctx, opPend)
	if err != nil || res.Run.Status != domain.ConsistencyPending || res.Discrepancies[0].Category != domain.DiscrepancyMissingEvidence {
		t.Fatalf("expected pending + missing_evidence: %+v err=%v", res, err)
	}
}
