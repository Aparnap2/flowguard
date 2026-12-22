package events

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage"
)

type fakeEventStore struct {
	mu       sync.Mutex
	byID     map[uuid.UUID]domain.InboundEvent
	byDedupe map[string]uuid.UUID
	audits   []domain.AuditEvent
	now      time.Time
}

func newFakeEventStore(now time.Time) *fakeEventStore {
	return &fakeEventStore{
		byID:     map[uuid.UUID]domain.InboundEvent{},
		byDedupe: map[string]uuid.UUID{},
		now:      now,
	}
}

func dedupeKey(source, instanceID, eventID string) string {
	return source + "\x00" + instanceID + "\x00" + eventID
}

func (f *fakeEventStore) IngestEvent(_ context.Context, p storage.IngestEventParams) (domain.InboundEvent, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := dedupeKey(p.Source, p.SourceInstanceID, p.SourceEventID)
	if id, exists := f.byDedupe[k]; exists {
		return f.byID[id], true, nil
	}
	evt := domain.InboundEvent{
		ID:                  p.ID,
		Source:              p.Source,
		SourceInstanceID:    p.SourceInstanceID,
		SourceEventID:       p.SourceEventID,
		EventType:           p.EventType,
		WorkflowExternalID:  p.WorkflowExternalID,
		ExecutionExternalID: p.ExecutionExternalID,
		SchemaVersion:       p.SchemaVersion,
		OccurredAt:          p.OccurredAt,
		ReceivedAt:          f.now,
		Payload:             p.Payload,
		Status:              domain.EventStatusReceived,
		MaxAttempts:         p.MaxAttempts,
		NextAttemptAt:       f.now,
	}
	f.byID[evt.ID] = evt
	f.byDedupe[k] = evt.ID
	return evt, false, nil
}

func (f *fakeEventStore) ClaimEvents(_ context.Context, workerID string, staleBefore time.Time, limit int) ([]domain.InboundEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.InboundEvent
	for id, evt := range f.byID {
		ready := (evt.Status == domain.EventStatusReceived || evt.Status == domain.EventStatusRetryWait) && !evt.NextAttemptAt.After(f.now)
		stale := evt.Status == domain.EventStatusProcessing && evt.LockedAt != nil && !evt.LockedAt.After(staleBefore)
		if !ready && !stale {
			continue
		}
		lockedAt := f.now
		evt.Status = domain.EventStatusProcessing
		evt.Attempts++
		evt.LockedAt = &lockedAt
		evt.LockedBy = workerID
		f.byID[id] = evt
		out = append(out, evt)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (f *fakeEventStore) MarkEventProcessed(_ context.Context, id uuid.UUID, workerID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	evt, ok := f.byID[id]
	if !ok || evt.Status != domain.EventStatusProcessing || evt.LockedBy != workerID {
		return storage.ErrEventLockLost
	}
	t := f.now
	evt.Status = domain.EventStatusProcessed
	evt.ProcessedAt = &t
	evt.LockedAt = nil
	evt.LockedBy = ""
	evt.LastError = ""
	f.byID[id] = evt
	return nil
}

func (f *fakeEventStore) MarkEventRetryWait(_ context.Context, id uuid.UUID, workerID string, nextAttemptAt time.Time, lastErr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	evt, ok := f.byID[id]
	if !ok || evt.Status != domain.EventStatusProcessing || evt.LockedBy != workerID {
		return storage.ErrEventLockLost
	}
	evt.Status = domain.EventStatusRetryWait
	evt.NextAttemptAt = nextAttemptAt
	evt.LockedAt = nil
	evt.LockedBy = ""
	evt.LastError = lastErr
	f.byID[id] = evt
	return nil
}

func (f *fakeEventStore) MarkEventDeadLetter(_ context.Context, id uuid.UUID, workerID, lastErr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	evt, ok := f.byID[id]
	if !ok || evt.Status != domain.EventStatusProcessing || evt.LockedBy != workerID {
		return storage.ErrEventLockLost
	}
	evt.Status = domain.EventStatusDeadLetter
	evt.LockedAt = nil
	evt.LockedBy = ""
	evt.LastError = lastErr
	f.byID[id] = evt
	return nil
}

func (f *fakeEventStore) ReprocessDeadLetterEvent(_ context.Context, p storage.ReprocessEventParams) (domain.InboundEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	evt, ok := f.byID[p.ID]
	if !ok || evt.Status != domain.EventStatusDeadLetter {
		return domain.InboundEvent{}, storage.ErrNotFound
	}
	evt.Status = domain.EventStatusReceived
	evt.Attempts = 0
	evt.NextAttemptAt = f.now
	evt.LastError = ""
	f.byID[p.ID] = evt
	f.audits = append(f.audits, p.Audit)
	return evt, nil
}

func (f *fakeEventStore) GetEvent(_ context.Context, id uuid.UUID) (domain.InboundEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	evt, ok := f.byID[id]
	if !ok {
		return domain.InboundEvent{}, storage.ErrNotFound
	}
	return evt, nil
}

func (f *fakeEventStore) ListEvents(_ context.Context, _ domain.EventStatus, _ int) ([]domain.InboundEvent, error) {
	return nil, nil
}

func (f *fakeEventStore) GetEventStats(_ context.Context) (domain.EventStats, error) {
	return domain.EventStats{}, nil
}

type processorFunc func(ctx context.Context, evt domain.InboundEvent) error

func (fn processorFunc) Process(ctx context.Context, evt domain.InboundEvent) error {
	return fn(ctx, evt)
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestIngestValidationAndDeduplication(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	store := newFakeEventStore(now)
	svc, err := NewService(store, discardLogger(), Config{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}

	// Reject malformed envelopes.
	bad := []IngestInput{
		{Source: "", SourceInstanceID: "i1", SourceEventID: "e1", EventType: "exec"},
		{Source: "n8n", SourceInstanceID: "", SourceEventID: "e1", EventType: "exec"},
		{Source: "n8n", SourceInstanceID: "i1", SourceEventID: "", EventType: "exec"},
		{Source: "n8n", SourceInstanceID: "i1", SourceEventID: "e1", EventType: ""},
		{Source: "n8n", SourceInstanceID: "i1", SourceEventID: "e1", EventType: "exec", Payload: json.RawMessage("{bad")},
		{Source: "n8n", SourceInstanceID: "i1", SourceEventID: "e1", EventType: "exec", Payload: json.RawMessage(`{"x":"` + strings.Repeat("a", MaxPayloadBytes) + `"}`)},
	}
	for _, in := range bad {
		if _, err := svc.Ingest(context.Background(), in); !errors.Is(err, ErrInvalidEvent) {
			t.Fatalf("expected ErrInvalidEvent for %+v, got %v", in, err)
		}
	}

	// First delivery persists; duplicate returns same ID with Duplicate=true.
	r1, err := svc.Ingest(context.Background(), IngestInput{
		Source: "n8n", SourceInstanceID: "inst-1", SourceEventID: "evt-1",
		EventType: "execution.finished", Payload: json.RawMessage(`{"ok":true}`),
	})
	if err != nil || r1.Duplicate {
		t.Fatalf("r1 = %+v err=%v", r1, err)
	}
	r2, err := svc.Ingest(context.Background(), IngestInput{
		Source: "n8n", SourceInstanceID: "inst-1", SourceEventID: "evt-1",
		EventType: "execution.finished", Payload: json.RawMessage(`{"ok":true}`),
	})
	if err != nil || !r2.Duplicate || r2.Event.ID != r1.Event.ID {
		t.Fatalf("r2 should be duplicate of r1: %+v err=%v", r2, err)
	}

	// Different source_event_id with IDENTICAL payload must NOT be deduplicated.
	r3, err := svc.Ingest(context.Background(), IngestInput{
		Source: "n8n", SourceInstanceID: "inst-1", SourceEventID: "evt-2",
		EventType: "execution.finished", Payload: json.RawMessage(`{"ok":true}`),
	})
	if err != nil || r3.Duplicate || r3.Event.ID == r1.Event.ID {
		t.Fatalf("r3 with identical payload but new ID should persist separately: %+v err=%v", r3, err)
	}
}

func TestProcessBatchRetryDeadLetterAndReprocess(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	store := newFakeEventStore(now)
	svc, err := NewService(store, discardLogger(), Config{
		MaxAttempts: 2,
		BaseBackoff: 10 * time.Second,
		MaxBackoff:  time.Minute,
		Now:         func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Transient failure -> retry_wait -> dead_letter after max attempts -> manual reprocess -> processed.
	res, err := svc.Ingest(context.Background(), IngestInput{
		Source: "n8n", SourceInstanceID: "i1", SourceEventID: "transient-1", EventType: "exec.finished",
	})
	if err != nil {
		t.Fatal(err)
	}
	stats, err := svc.ProcessBatch(context.Background(), "w1", 10, processorFunc(func(context.Context, domain.InboundEvent) error {
		return errors.New("temporary timeout")
	}))
	if err != nil || stats.Retried != 1 {
		t.Fatalf("attempt 1 stats = %+v err=%v", stats, err)
	}
	got, _ := store.GetEvent(context.Background(), res.Event.ID)
	if got.Status != domain.EventStatusRetryWait || got.Attempts != 1 || !got.NextAttemptAt.After(now) {
		t.Fatalf("expected retry_wait after attempt 1, got %+v", got)
	}

	// Advance clock past backoff so attempt 2 runs and exhausts MaxAttempts=2.
	store.now = now.Add(time.Minute)
	now = store.now
	stats, err = svc.ProcessBatch(context.Background(), "w1", 10, processorFunc(func(context.Context, domain.InboundEvent) error {
		return errors.New("still failing")
	}))
	if err != nil || stats.DeadLetter != 1 {
		t.Fatalf("attempt 2 stats = %+v err=%v", stats, err)
	}
	got, _ = store.GetEvent(context.Background(), res.Event.ID)
	if got.Status != domain.EventStatusDeadLetter {
		t.Fatalf("expected dead_letter, got %+v", got)
	}

	// Manual reprocess moves dead_letter back to received and records audit.
	uid := uuid.New()
	if _, err := svc.Reprocess(context.Background(), Actor{UserID: &uid}, res.Event.ID); err != nil {
		t.Fatalf("reprocess: %v", err)
	}
	stats, err = svc.ProcessBatch(context.Background(), "w1", 10, processorFunc(func(context.Context, domain.InboundEvent) error {
		return nil
	}))
	if err != nil || stats.Processed != 1 {
		t.Fatalf("reprocessed stats = %+v err=%v", stats, err)
	}

	// 2. Permanent error skips retries and goes straight to dead_letter.
	permRes, _ := svc.Ingest(context.Background(), IngestInput{
		Source: "n8n", SourceInstanceID: "i1", SourceEventID: "perm-1", EventType: "exec.bad",
	})
	stats, err = svc.ProcessBatch(context.Background(), "w1", 10, processorFunc(func(context.Context, domain.InboundEvent) error {
		return Permanent(errors.New("unrecoverable schema mismatch"))
	}))
	if err != nil || stats.DeadLetter != 1 {
		t.Fatalf("permanent error stats = %+v err=%v", stats, err)
	}
	got, _ = store.GetEvent(context.Background(), permRes.Event.ID)
	if got.Status != domain.EventStatusDeadLetter || got.Attempts != 1 {
		t.Fatalf("expected immediate dead_letter on attempt 1, got %+v", got)
	}
}
