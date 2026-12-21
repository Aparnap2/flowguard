// Package verification implements M8 External State Verification: typed
// external-effect contracts, read-only provider verifier registration,
// expected-vs-observed state comparison, and fail-closed classification into
// confirmed, absent, conflicting, or unknown.
package verification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage"
)

// Bounds and defaults for external verification.
const (
	MaxStateBytes        = 64 << 10 // 64 KiB
	DefaultVerifyTimeout = 10 * time.Second
)

// Sentinel errors returned by the verification package.
var (
	ErrInvalidEffect   = errors.New("invalid external effect")
	ErrInvalidVerifier = errors.New("invalid external verifier")
)

// ProviderCapabilities declares what a read-only verification adapter supports.
type ProviderCapabilities struct {
	SupportsIdempotencyKeyLookup bool
	SupportsExternalRefLookup    bool
	ReadOnly                     bool
}

// Observation is the raw read-only result returned by a provider Verifier.
type Observation struct {
	Found         bool
	Authoritative bool
	ExternalRef   string
	ObservedState json.RawMessage
}

// Verifier is a read-only adapter that inspects an external provider for an
// ExternalEffect without mutating external state.
type Verifier interface {
	Provider() string
	Capabilities() ProviderCapabilities
	VerifyEffect(ctx context.Context, effect domain.ExternalEffect) (Observation, error)
}

// Store is the persistence surface required by Service.
type Store interface {
	RegisterExternalEffect(ctx context.Context, p storage.RegisterEffectParams) (domain.ExternalEffect, bool, error)
	GetExternalEffect(ctx context.Context, id uuid.UUID) (domain.ExternalEffect, error)
	ListExternalEffectsByOperation(ctx context.Context, operationID uuid.UUID) ([]domain.ExternalEffect, error)
	RecordVerification(ctx context.Context, p storage.RecordVerificationParams) (domain.ExternalVerification, domain.ExternalEffect, error)
	ListExternalVerificationsByEffect(ctx context.Context, effectID uuid.UUID, limit int) ([]domain.ExternalVerification, error)
}

// RegisterInput describes a typed external-effect contract.
type RegisterInput struct {
	OperationID    uuid.UUID
	CheckpointName string
	Provider       string
	EffectType     string
	IdempotencyKey string
	ExternalRef    string
	ExpectedState  json.RawMessage
}

// Service manages external-effect contracts and read-only provider verification.
type Service struct {
	store     Store
	log       *slog.Logger
	timeout   time.Duration
	mu        sync.RWMutex
	verifiers map[string]Verifier
}

// NewService constructs a verification Service.
func NewService(store Store, logger *slog.Logger, timeout time.Duration) (*Service, error) {
	if store == nil {
		return nil, errors.New("verification: store is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	if timeout <= 0 {
		timeout = DefaultVerifyTimeout
	}
	return &Service{
		store:     store,
		log:       logger,
		timeout:   timeout,
		verifiers: map[string]Verifier{},
	}, nil
}

// RegisterVerifier registers a read-only adapter for a provider. Adapters that
// do not declare ReadOnly=true are rejected.
func (s *Service) RegisterVerifier(v Verifier) error {
	if v == nil {
		return fmt.Errorf("%w: verifier is nil", ErrInvalidVerifier)
	}
	provider := strings.ToLower(strings.TrimSpace(v.Provider()))
	if provider == "" {
		return fmt.Errorf("%w: provider name is required", ErrInvalidVerifier)
	}
	if !v.Capabilities().ReadOnly {
		return fmt.Errorf("%w: provider %q verifier must be read-only", ErrInvalidVerifier, provider)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.verifiers[provider] = v
	return nil
}

// RegisterEffect validates and idempotently registers an ExternalEffect contract.
func (s *Service) RegisterEffect(ctx context.Context, in RegisterInput) (domain.ExternalEffect, bool, error) {
	if in.OperationID == uuid.Nil {
		return domain.ExternalEffect{}, false, fmt.Errorf("%w: operation_id is required", ErrInvalidEffect)
	}
	cp := strings.TrimSpace(in.CheckpointName)
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	effType := strings.TrimSpace(in.EffectType)
	idemKey := strings.TrimSpace(in.IdempotencyKey)
	if cp == "" || len(cp) > 128 {
		return domain.ExternalEffect{}, false, fmt.Errorf("%w: checkpoint_name is required (1..128 chars)", ErrInvalidEffect)
	}
	if provider == "" || len(provider) > 64 {
		return domain.ExternalEffect{}, false, fmt.Errorf("%w: provider is required (1..64 chars)", ErrInvalidEffect)
	}
	if effType == "" || len(effType) > 128 {
		return domain.ExternalEffect{}, false, fmt.Errorf("%w: effect_type is required (1..128 chars)", ErrInvalidEffect)
	}
	if idemKey == "" || len(idemKey) > 256 {
		return domain.ExternalEffect{}, false, fmt.Errorf("%w: idempotency_key is required (1..256 chars)", ErrInvalidEffect)
	}
	expected := in.ExpectedState
	if len(expected) == 0 {
		expected = json.RawMessage("{}")
	}
	if len(expected) > MaxStateBytes {
		return domain.ExternalEffect{}, false, fmt.Errorf("%w: expected_state exceeds %d bytes", ErrInvalidEffect, MaxStateBytes)
	}
	if !json.Valid(expected) {
		return domain.ExternalEffect{}, false, fmt.Errorf("%w: expected_state must be valid JSON", ErrInvalidEffect)
	}
	return s.store.RegisterExternalEffect(ctx, storage.RegisterEffectParams{
		ID:             uuid.New(),
		OperationID:    in.OperationID,
		CheckpointName: cp,
		Provider:       provider,
		EffectType:     effType,
		IdempotencyKey: idemKey,
		ExternalRef:    strings.TrimSpace(in.ExternalRef),
		ExpectedState:  expected,
	})
}

// VerifyEffect runs a read-only verification check against the registered
// provider adapter and persists the outcome atomically.
//
// Invariant: provider errors, timeouts, missing verifiers, and
// non-authoritative misses ALWAYS produce VerificationUnknown — never Absent.
func (s *Service) VerifyEffect(ctx context.Context, effectID uuid.UUID) (domain.ExternalVerification, domain.ExternalEffect, error) {
	eff, err := s.store.GetExternalEffect(ctx, effectID)
	if err != nil {
		return domain.ExternalVerification{}, domain.ExternalEffect{}, err
	}

	s.mu.RLock()
	verifier, ok := s.verifiers[strings.ToLower(eff.Provider)]
	s.mu.RUnlock()
	if !ok {
		return s.store.RecordVerification(ctx, storage.RecordVerificationParams{
			EffectID:    eff.ID,
			OperationID: eff.OperationID,
			Provider:    eff.Provider,
			Status:      domain.VerificationUnknown,
			Reason:      "no read-only verifier registered for provider " + eff.Provider,
		})
	}

	vCtx, cancel := context.WithTimeout(ctx, s.timeout)
	obs, vErr := verifier.VerifyEffect(vCtx, eff)
	cancel()
	if vErr != nil {
		// Unavailable or timed-out provider never proves absence.
		return s.store.RecordVerification(ctx, storage.RecordVerificationParams{
			EffectID:     eff.ID,
			OperationID:  eff.OperationID,
			Provider:     eff.Provider,
			Status:       domain.VerificationUnknown,
			Reason:       "provider lookup failed or timed out; external state unconfirmed",
			ErrorMessage: vErr.Error(),
		})
	}

	if !obs.Found {
		if obs.Authoritative {
			return s.store.RecordVerification(ctx, storage.RecordVerificationParams{
				EffectID:    eff.ID,
				OperationID: eff.OperationID,
				Provider:    eff.Provider,
				Status:      domain.VerificationAbsent,
				Reason:      "provider authoritatively confirmed effect is absent",
			})
		}
		return s.store.RecordVerification(ctx, storage.RecordVerificationParams{
			EffectID:    eff.ID,
			OperationID: eff.OperationID,
			Provider:    eff.Provider,
			Status:      domain.VerificationUnknown,
			Reason:      "provider did not return an authoritative absence confirmation",
		})
	}

	observed := obs.ObservedState
	if len(observed) == 0 {
		observed = json.RawMessage("{}")
	}
	if !json.Valid(observed) || len(observed) > MaxStateBytes {
		return s.store.RecordVerification(ctx, storage.RecordVerificationParams{
			EffectID:     eff.ID,
			OperationID:  eff.OperationID,
			Provider:     eff.Provider,
			Status:       domain.VerificationUnknown,
			ObservedRef:  obs.ExternalRef,
			Reason:       "provider returned invalid or oversized state payload",
			ErrorMessage: "observed_state failed validation",
		})
	}

	status, discrepancy, reason := compareExpectedObserved(eff.ExpectedState, observed)
	return s.store.RecordVerification(ctx, storage.RecordVerificationParams{
		EffectID:      eff.ID,
		OperationID:   eff.OperationID,
		Provider:      eff.Provider,
		Status:        status,
		ObservedRef:   strings.TrimSpace(obs.ExternalRef),
		ObservedState: observed,
		Discrepancy:   discrepancy,
		Reason:        reason,
	})
}

// ListByOperation returns all external effects registered for an operation.
func (s *Service) ListByOperation(ctx context.Context, opID uuid.UUID) ([]domain.ExternalEffect, error) {
	return s.store.ListExternalEffectsByOperation(ctx, opID)
}

// History returns verification history for an effect, newest first.
func (s *Service) History(ctx context.Context, effectID uuid.UUID, limit int) ([]domain.ExternalVerification, error) {
	return s.store.ListExternalVerificationsByEffect(ctx, effectID, limit)
}

// compareExpectedObserved performs a deterministic subset comparison: every key
// in expected must exist and match in observed; extra keys in observed are allowed.
func compareExpectedObserved(expectedRaw, observedRaw json.RawMessage) (domain.VerificationStatus, string, string) {
	var expMap map[string]any
	if err := json.Unmarshal(expectedRaw, &expMap); err != nil {
		return domain.VerificationUnknown, "", "expected_state is not a JSON object"
	}
	if len(expMap) == 0 {
		return domain.VerificationConfirmed, "", "effect observed; no expected field assertions defined"
	}
	var obsMap map[string]any
	if err := json.Unmarshal(observedRaw, &obsMap); err != nil {
		return domain.VerificationConflicting, "observed_state is not a JSON object", "observed state shape differs from expected object"
	}

	keys := make([]string, 0, len(expMap))
	for k := range expMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var diffs []string
	for _, k := range keys {
		ev := expMap[k]
		ov, exists := obsMap[k]
		if !exists {
			diffs = append(diffs, fmt.Sprintf("%s: missing (expected %v)", k, ev))
			continue
		}
		if !reflect.DeepEqual(ev, ov) {
			diffs = append(diffs, fmt.Sprintf("%s: expected %v, observed %v", k, ev, ov))
		}
	}
	if len(diffs) > 0 {
		return domain.VerificationConflicting, strings.Join(diffs, "; "), "observed state conflicts with expected contract"
	}
	return domain.VerificationConfirmed, "", "observed state matches expected contract"
}
