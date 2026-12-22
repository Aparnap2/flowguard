package verification

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage"
)

type fakeEffectStore struct {
	effects map[uuid.UUID]domain.ExternalEffect
	byKey   map[string]uuid.UUID
	history map[uuid.UUID][]domain.ExternalVerification
	nextID  int64
}

func newFakeEffectStore() *fakeEffectStore {
	return &fakeEffectStore{
		effects: map[uuid.UUID]domain.ExternalEffect{},
		byKey:   map[string]uuid.UUID{},
		history: map[uuid.UUID][]domain.ExternalVerification{},
	}
}

func (f *fakeEffectStore) RegisterExternalEffect(_ context.Context, p storage.RegisterEffectParams) (domain.ExternalEffect, bool, error) {
	k := p.Provider + "\x00" + p.IdempotencyKey
	if id, ok := f.byKey[k]; ok {
		return f.effects[id], false, nil
	}
	eff := domain.ExternalEffect{
		ID: p.ID, OperationID: p.OperationID, CheckpointName: p.CheckpointName,
		Provider: p.Provider, EffectType: p.EffectType, IdempotencyKey: p.IdempotencyKey,
		ExternalRef: p.ExternalRef, ExpectedState: p.ExpectedState,
		VerificationStatus: domain.VerificationUnknown,
	}
	f.effects[eff.ID] = eff
	f.byKey[k] = eff.ID
	return eff, true, nil
}

func (f *fakeEffectStore) GetExternalEffect(_ context.Context, id uuid.UUID) (domain.ExternalEffect, error) {
	eff, ok := f.effects[id]
	if !ok {
		return domain.ExternalEffect{}, storage.ErrNotFound
	}
	return eff, nil
}

func (f *fakeEffectStore) ListExternalEffectsByOperation(_ context.Context, opID uuid.UUID) ([]domain.ExternalEffect, error) {
	var out []domain.ExternalEffect
	for _, e := range f.effects {
		if e.OperationID == opID {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *fakeEffectStore) RecordVerification(_ context.Context, p storage.RecordVerificationParams) (domain.ExternalVerification, domain.ExternalEffect, error) {
	f.nextID++
	now := time.Now().UTC()
	v := domain.ExternalVerification{
		ID: f.nextID, EffectID: p.EffectID, OperationID: p.OperationID, Provider: p.Provider,
		Status: p.Status, ObservedRef: p.ObservedRef, ObservedState: p.ObservedState,
		Discrepancy: p.Discrepancy, Reason: p.Reason, ErrorMessage: p.ErrorMessage, VerifiedAt: now,
	}
	eff := f.effects[p.EffectID]
	eff.VerificationStatus = p.Status
	if p.ObservedRef != "" {
		eff.ExternalRef = p.ObservedRef
	}
	eff.LastVerifiedAt = &now
	f.effects[p.EffectID] = eff
	f.history[p.EffectID] = append([]domain.ExternalVerification{v}, f.history[p.EffectID]...)
	return v, eff, nil
}

func (f *fakeEffectStore) ListExternalVerificationsByEffect(_ context.Context, id uuid.UUID, _ int) ([]domain.ExternalVerification, error) {
	return f.history[id], nil
}

type stubVerifier struct {
	provider string
	readOnly bool
	fn       func(ctx context.Context, eff domain.ExternalEffect) (Observation, error)
}

func (s stubVerifier) Provider() string { return s.provider }
func (s stubVerifier) Capabilities() ProviderCapabilities {
	return ProviderCapabilities{SupportsIdempotencyKeyLookup: true, ReadOnly: s.readOnly}
}
func (s stubVerifier) VerifyEffect(ctx context.Context, eff domain.ExternalEffect) (Observation, error) {
	return s.fn(ctx, eff)
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestVerificationOutcomesAndInvariants(t *testing.T) {
	store := newFakeEffectStore()
	svc, err := NewService(store, testLogger(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	opID := uuid.New()

	// Reject non-read-only verifier.
	if err := svc.RegisterVerifier(stubVerifier{provider: "unsafe", readOnly: false}); !errors.Is(err, ErrInvalidVerifier) {
		t.Fatalf("expected ErrInvalidVerifier for non-read-only adapter, got %v", err)
	}

	eff, created, err := svc.RegisterEffect(ctx, RegisterInput{
		OperationID: opID, CheckpointName: "charge_card", Provider: "stripe",
		EffectType: "charge.create", IdempotencyKey: "idem-1",
		ExpectedState: json.RawMessage(`{"status":"paid","amount":100}`),
	})
	if err != nil || !created {
		t.Fatalf("register effect = %+v created=%v err=%v", eff, created, err)
	}

	// Duplicate registration returns same effect.
	dup, created, err := svc.RegisterEffect(ctx, RegisterInput{
		OperationID: opID, CheckpointName: "charge_card", Provider: "stripe",
		EffectType: "charge.create", IdempotencyKey: "idem-1",
	})
	if err != nil || created || dup.ID != eff.ID {
		t.Fatalf("expected duplicate to return existing effect: %+v err=%v", dup, err)
	}

	// 1. No verifier registered -> unknown (fail-closed).
	ver, _, err := svc.VerifyEffect(ctx, eff.ID)
	if err != nil || ver.Status != domain.VerificationUnknown {
		t.Fatalf("missing verifier should yield unknown: %+v err=%v", ver, err)
	}

	// 2. Provider timeout / error -> unknown (NEVER absent!).
	_ = svc.RegisterVerifier(stubVerifier{
		provider: "stripe", readOnly: true,
		fn: func(context.Context, domain.ExternalEffect) (Observation, error) {
			return Observation{}, context.DeadlineExceeded
		},
	})
	ver, _, err = svc.VerifyEffect(ctx, eff.ID)
	if err != nil || ver.Status != domain.VerificationUnknown {
		t.Fatalf("timeout should yield unknown, not absent: %+v err=%v", ver, err)
	}

	// 3. Non-authoritative miss -> unknown.
	_ = svc.RegisterVerifier(stubVerifier{
		provider: "stripe", readOnly: true,
		fn: func(context.Context, domain.ExternalEffect) (Observation, error) {
			return Observation{Found: false, Authoritative: false}, nil
		},
	})
	ver, _, err = svc.VerifyEffect(ctx, eff.ID)
	if err != nil || ver.Status != domain.VerificationUnknown {
		t.Fatalf("non-authoritative miss should yield unknown: %+v err=%v", ver, err)
	}

	// 4. Authoritative miss -> absent.
	_ = svc.RegisterVerifier(stubVerifier{
		provider: "stripe", readOnly: true,
		fn: func(context.Context, domain.ExternalEffect) (Observation, error) {
			return Observation{Found: false, Authoritative: true}, nil
		},
	})
	ver, _, err = svc.VerifyEffect(ctx, eff.ID)
	if err != nil || ver.Status != domain.VerificationAbsent {
		t.Fatalf("authoritative miss should yield absent: %+v err=%v", ver, err)
	}

	// 5. Found with conflicting field -> conflicting + discrepancy text.
	_ = svc.RegisterVerifier(stubVerifier{
		provider: "stripe", readOnly: true,
		fn: func(context.Context, domain.ExternalEffect) (Observation, error) {
			return Observation{
				Found: true, ExternalRef: "ch_99",
				ObservedState: json.RawMessage(`{"status":"paid","amount":50}`),
			}, nil
		},
	})
	ver, updated, err := svc.VerifyEffect(ctx, eff.ID)
	if err != nil || ver.Status != domain.VerificationConflicting || !strings.Contains(ver.Discrepancy, "amount") {
		t.Fatalf("mismatch should yield conflicting: %+v err=%v", ver, err)
	}
	if updated.ExternalRef != "ch_99" {
		t.Fatalf("expected external_ref updated to ch_99, got %q", updated.ExternalRef)
	}

	// 6. Found matching expected fields (with extra provider fields) -> confirmed.
	_ = svc.RegisterVerifier(stubVerifier{
		provider: "stripe", readOnly: true,
		fn: func(context.Context, domain.ExternalEffect) (Observation, error) {
			return Observation{
				Found: true, ExternalRef: "ch_99",
				ObservedState: json.RawMessage(`{"status":"paid","amount":100,"currency":"USD"}`),
			}, nil
		},
	})
	ver, updated, err = svc.VerifyEffect(ctx, eff.ID)
	if err != nil || ver.Status != domain.VerificationConfirmed || updated.VerificationStatus != domain.VerificationConfirmed {
		t.Fatalf("matching state should yield confirmed: %+v err=%v", ver, err)
	}
}
