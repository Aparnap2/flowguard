// Package events implements durable inbound event ingestion (persist-before-ack),
// deduplication, bounded worker claiming, exponential backoff with jitter, stale
// lease recovery, and dead-letter reprocessing.
package events

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage"
)

// Limits and defaults for durable event ingestion and processing.
const (
	MaxPayloadBytes       = 256 << 10 // 256 KiB
	DefaultMaxAttempts    = 5
	DefaultStaleAfter     = 2 * time.Minute
	DefaultProcessTimeout = 30 * time.Second
	DefaultBaseBackoff    = 2 * time.Second
	DefaultMaxBackoff     = 5 * time.Minute
)

// ErrInvalidEvent is returned when an inbound event envelope fails validation.
var ErrInvalidEvent = errors.New("invalid inbound event")

type permanentError struct {
	err error
}

func (e permanentError) Error() string { return e.err.Error() }
func (e permanentError) Unwrap() error { return e.err }

// Permanent marks an error as non-retryable so the event moves straight to dead_letter.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanentError{err: err}
}

// IsPermanent reports whether err was wrapped with Permanent.
func IsPermanent(err error) bool {
	var p permanentError
	return errors.As(err, &p)
}

// Store is the persistence surface required by Service.
type Store interface {
	IngestEvent(ctx context.Context, p storage.IngestEventParams) (domain.InboundEvent, bool, error)
	ClaimEvents(ctx context.Context, workerID string, staleBefore time.Time, limit int) ([]domain.InboundEvent, error)
	MarkEventProcessed(ctx context.Context, id uuid.UUID, workerID string) error
	MarkEventRetryWait(ctx context.Context, id uuid.UUID, workerID string, nextAttemptAt time.Time, lastErr string) error
	MarkEventDeadLetter(ctx context.Context, id uuid.UUID, workerID, lastErr string) error
	ReprocessDeadLetterEvent(ctx context.Context, p storage.ReprocessEventParams) (domain.InboundEvent, error)
	GetEvent(ctx context.Context, id uuid.UUID) (domain.InboundEvent, error)
	ListEvents(ctx context.Context, status domain.EventStatus, limit int) ([]domain.InboundEvent, error)
	GetEventStats(ctx context.Context) (domain.EventStats, error)
}

// Processor handles a single claimed InboundEvent. Implementations must be
// idempotent because at-least-once delivery applies after worker crashes.
type Processor interface {
	Process(ctx context.Context, evt domain.InboundEvent) error
}

// Actor identifies an operator triggering manual reprocessing.
type Actor struct {
	UserID    *uuid.UUID
	IP        string
	RequestID string
}

// Config configures retry and lease recovery behavior.
type Config struct {
	MaxAttempts    int
	StaleAfter     time.Duration
	ProcessTimeout time.Duration
	BaseBackoff    time.Duration
	MaxBackoff     time.Duration
	Now            func() time.Time
}

// IngestInput is the caller-supplied envelope for an inbound event.
type IngestInput struct {
	Source              string
	SourceInstanceID    string
	SourceEventID       string
	EventType           string
	WorkflowExternalID  string
	ExecutionExternalID string
	SchemaVersion       int
	OccurredAt          time.Time
	Payload             json.RawMessage
}

// IngestResult reports the durably stored event and whether it was a duplicate.
type IngestResult struct {
	Event     domain.InboundEvent
	Duplicate bool
}

// ProcessStats summarizes one ProcessBatch execution.
type ProcessStats struct {
	Claimed    int
	Processed  int
	Retried    int
	DeadLetter int
	LockLost   int
}

// Service manages durable event ingestion and inbox processing.
type Service struct {
	store Store
	log   *slog.Logger
	cfg   Config
}

// NewService constructs an events Service with safe defaults.
func NewService(store Store, logger *slog.Logger, cfg Config) (*Service, error) {
	if store == nil {
		return nil, errors.New("events: store is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = DefaultMaxAttempts
	}
	if cfg.StaleAfter <= 0 {
		cfg.StaleAfter = DefaultStaleAfter
	}
	if cfg.ProcessTimeout <= 0 {
		cfg.ProcessTimeout = DefaultProcessTimeout
	}
	if cfg.BaseBackoff <= 0 {
		cfg.BaseBackoff = DefaultBaseBackoff
	}
	if cfg.MaxBackoff <= 0 {
		cfg.MaxBackoff = DefaultMaxBackoff
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{store: store, log: logger, cfg: cfg}, nil
}

// Ingest validates the event envelope and persists it durably before returning.
// Callers must only acknowledge the source after Ingest returns a nil error.
func (s *Service) Ingest(ctx context.Context, in IngestInput) (IngestResult, error) {
	params, err := s.validateInput(in)
	if err != nil {
		return IngestResult{}, err
	}
	evt, dup, err := s.store.IngestEvent(ctx, params)
	if err != nil {
		return IngestResult{}, err
	}
	return IngestResult{Event: evt, Duplicate: dup}, nil
}

// ProcessBatch claims up to batchSize events (including abandoned processing
// leases older than StaleAfter) and processes each with a bounded timeout.
func (s *Service) ProcessBatch(ctx context.Context, workerID string, batchSize int, proc Processor) (ProcessStats, error) {
	if proc == nil {
		return ProcessStats{}, errors.New("events: processor is required")
	}
	if strings.TrimSpace(workerID) == "" {
		return ProcessStats{}, errors.New("events: workerID is required")
	}
	now := s.cfg.Now().UTC()
	claimed, err := s.store.ClaimEvents(ctx, workerID, now.Add(-s.cfg.StaleAfter), batchSize)
	if err != nil {
		return ProcessStats{}, err
	}
	stats := ProcessStats{Claimed: len(claimed)}
	for _, evt := range claimed {
		if ctx.Err() != nil {
			return stats, ctx.Err()
		}
		itemCtx, cancel := context.WithTimeout(ctx, s.cfg.ProcessTimeout)
		pErr := proc.Process(itemCtx, evt)
		cancel()

		if pErr == nil {
			if mErr := s.store.MarkEventProcessed(ctx, evt.ID, workerID); mErr != nil {
				if errors.Is(mErr, storage.ErrEventLockLost) {
					stats.LockLost++
					continue
				}
				return stats, mErr
			}
			stats.Processed++
			continue
		}

		if IsPermanent(pErr) || evt.Attempts >= evt.MaxAttempts {
			if mErr := s.store.MarkEventDeadLetter(ctx, evt.ID, workerID, pErr.Error()); mErr != nil {
				if errors.Is(mErr, storage.ErrEventLockLost) {
					stats.LockLost++
					continue
				}
				return stats, mErr
			}
			stats.DeadLetter++
			continue
		}

		nextAt := s.cfg.Now().UTC().Add(s.backoff(evt.Attempts))
		if mErr := s.store.MarkEventRetryWait(ctx, evt.ID, workerID, nextAt, pErr.Error()); mErr != nil {
			if errors.Is(mErr, storage.ErrEventLockLost) {
				stats.LockLost++
				continue
			}
			return stats, mErr
		}
		stats.Retried++
	}
	return stats, nil
}

// Reprocess moves a dead-letter event back to received and records an audit event.
func (s *Service) Reprocess(ctx context.Context, actor Actor, id uuid.UUID) (domain.InboundEvent, error) {
	meta, _ := json.Marshal(map[string]any{"event_id": id.String()})
	return s.store.ReprocessDeadLetterEvent(ctx, storage.ReprocessEventParams{
		ID: id,
		Audit: domain.AuditEvent{
			ActorUserID: actor.UserID,
			Action:      "event.reprocessed",
			Metadata:    meta,
			IP:          actor.IP,
			RequestID:   actor.RequestID,
		},
	})
}

// Stats returns inbox counts and lag indicators.
func (s *Service) Stats(ctx context.Context) (domain.EventStats, error) {
	return s.store.GetEventStats(ctx)
}

// List returns recent inbox events, optionally filtered by status.
func (s *Service) List(ctx context.Context, status domain.EventStatus, limit int) ([]domain.InboundEvent, error) {
	return s.store.ListEvents(ctx, status, limit)
}

func (s *Service) validateInput(in IngestInput) (storage.IngestEventParams, error) {
	source := strings.TrimSpace(in.Source)
	instanceID := strings.TrimSpace(in.SourceInstanceID)
	eventID := strings.TrimSpace(in.SourceEventID)
	eventType := strings.TrimSpace(in.EventType)
	if source == "" || len(source) > 64 {
		return storage.IngestEventParams{}, fmt.Errorf("%w: source is required (1..64 chars)", ErrInvalidEvent)
	}
	if instanceID == "" || len(instanceID) > 128 {
		return storage.IngestEventParams{}, fmt.Errorf("%w: source_instance_id is required (1..128 chars)", ErrInvalidEvent)
	}
	if eventID == "" || len(eventID) > 256 {
		return storage.IngestEventParams{}, fmt.Errorf("%w: source_event_id is required (1..256 chars)", ErrInvalidEvent)
	}
	if eventType == "" || len(eventType) > 128 {
		return storage.IngestEventParams{}, fmt.Errorf("%w: event_type is required (1..128 chars)", ErrInvalidEvent)
	}
	schemaVer := in.SchemaVersion
	if schemaVer == 0 {
		schemaVer = 1
	}
	if schemaVer < 1 {
		return storage.IngestEventParams{}, fmt.Errorf("%w: schema_version must be >= 1", ErrInvalidEvent)
	}
	payload := in.Payload
	if len(payload) == 0 {
		payload = json.RawMessage("{}")
	}
	if len(payload) > MaxPayloadBytes {
		return storage.IngestEventParams{}, fmt.Errorf("%w: payload exceeds %d bytes", ErrInvalidEvent, MaxPayloadBytes)
	}
	if !json.Valid(payload) {
		return storage.IngestEventParams{}, fmt.Errorf("%w: payload must be valid JSON", ErrInvalidEvent)
	}
	occurredAt := in.OccurredAt
	if occurredAt.IsZero() {
		occurredAt = s.cfg.Now()
	}
	return storage.IngestEventParams{
		ID:                  uuid.New(),
		Source:              source,
		SourceInstanceID:    instanceID,
		SourceEventID:       eventID,
		EventType:           eventType,
		WorkflowExternalID:  strings.TrimSpace(in.WorkflowExternalID),
		ExecutionExternalID: strings.TrimSpace(in.ExecutionExternalID),
		SchemaVersion:       schemaVer,
		OccurredAt:          occurredAt.UTC(),
		Payload:             payload,
		MaxAttempts:         s.cfg.MaxAttempts,
	}, nil
}

// backoff computes capped exponential backoff with +/- 25% cryptographic jitter.
func (s *Service) backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := s.cfg.BaseBackoff
	if delay > s.cfg.MaxBackoff {
		delay = s.cfg.MaxBackoff
	}
	for i := 1; i < attempt; i++ {
		if delay >= s.cfg.MaxBackoff/2 {
			delay = s.cfg.MaxBackoff
			break
		}
		delay *= 2
	}
	jitterRange := delay / 2
	if jitterRange <= 0 {
		return delay
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(jitterRange)))
	if err != nil {
		return delay
	}
	return delay - jitterRange/2 + time.Duration(n.Int64())
}
