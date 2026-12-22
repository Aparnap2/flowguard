// Package failurelab implements M12 Deterministic Failure-Injection Lab: an
// in-memory provider simulator backed by a durable side-effect ledger so
// FlowGuard's verification, consistency, and compensation invariants can be
// measured by actual provider side effects (duplicate rate & false-success rate).
package failurelab

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/verification"
)

// LedgerEntry records one committed side effect inside a simulated provider.
type LedgerEntry struct {
	IdempotencyKey string
	ExternalRef    string
	State          json.RawMessage
	WriteCount     int
}

// Mode controls fault injection behavior on Apply and VerifyEffect.
type Mode int

const (
	// ModeNormal commits and returns success.
	ModeNormal Mode = iota
	// ModeTimeoutAfterCommit commits to the ledger and then returns DeadlineExceeded.
	ModeTimeoutAfterCommit
	// ModeUnavailable returns an error without committing on Apply, or during VerifyEffect.
	ModeUnavailable
	// ModeConflict commits a mutated payload that disagrees with expected state.
	ModeConflict
)

// ProviderSimulator simulates an external system with a durable ledger.
type ProviderSimulator struct {
	mu           sync.Mutex
	provider     string
	applyMode    Mode
	verifyMode   Mode
	ledger       map[string]*LedgerEntry
	conflictBody json.RawMessage
}

// NewProviderSimulator creates a simulator for provider.
func NewProviderSimulator(provider string) *ProviderSimulator {
	return &ProviderSimulator{
		provider: provider,
		ledger:   map[string]*LedgerEntry{},
	}
}

// Provider implements verification.Verifier.
func (p *ProviderSimulator) Provider() string { return p.provider }

// Capabilities implements verification.Verifier (strictly read-only lookup).
func (p *ProviderSimulator) Capabilities() verification.ProviderCapabilities {
	return verification.ProviderCapabilities{
		SupportsIdempotencyKeyLookup: true,
		SupportsExternalRefLookup:    true,
		ReadOnly:                     true,
	}
}

// SetApplyMode configures the fault injected during simulated writes.
func (p *ProviderSimulator) SetApplyMode(m Mode, conflictBody json.RawMessage) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.applyMode = m
	p.conflictBody = conflictBody
}

// SetVerifyMode configures the fault injected during read-only verification.
func (p *ProviderSimulator) SetVerifyMode(m Mode) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.verifyMode = m
}

// Apply simulates an external write against the provider ledger.
func (p *ProviderSimulator) Apply(idemKey, externalRef string, state json.RawMessage) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch p.applyMode {
	case ModeUnavailable:
		return errors.New("simulated provider unavailable")
	case ModeTimeoutAfterCommit:
		p.recordLocked(idemKey, externalRef, state)
		return context.DeadlineExceeded
	case ModeConflict:
		body := p.conflictBody
		if len(body) == 0 {
			body = json.RawMessage(`{"status":"corrupted"}`)
		}
		p.recordLocked(idemKey, externalRef, body)
		return nil
	default:
		p.recordLocked(idemKey, externalRef, state)
		return nil
	}
}

func (p *ProviderSimulator) recordLocked(idemKey, externalRef string, state json.RawMessage) {
	if existing, ok := p.ledger[idemKey]; ok {
		existing.WriteCount++
		existing.State = state
		return
	}
	p.ledger[idemKey] = &LedgerEntry{
		IdempotencyKey: idemKey,
		ExternalRef:    externalRef,
		State:          state,
		WriteCount:     1,
	}
}

// VerifyEffect implements verification.Verifier as a read-only ledger lookup.
func (p *ProviderSimulator) VerifyEffect(_ context.Context, eff domain.ExternalEffect) (verification.Observation, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.verifyMode == ModeUnavailable {
		return verification.Observation{}, context.DeadlineExceeded
	}
	entry, ok := p.ledger[eff.IdempotencyKey]
	if !ok {
		return verification.Observation{Found: false, Authoritative: true}, nil
	}
	return verification.Observation{
		Found:         true,
		Authoritative: true,
		ExternalRef:   entry.ExternalRef,
		ObservedState: entry.State,
	}, nil
}

// DuplicateWrites returns the total number of redundant writes recorded in the ledger.
func (p *ProviderSimulator) DuplicateWrites() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	dups := 0
	for _, e := range p.ledger {
		if e.WriteCount > 1 {
			dups += e.WriteCount - 1
		}
	}
	return dups
}

// TotalEntries returns the number of distinct logical side effects committed.
func (p *ProviderSimulator) TotalEntries() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.ledger)
}
