package storage

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage/sqlcgen"
)

// ErrEventLockLost is returned when a worker attempts to finalize an event
// whose processing lease has already been reclaimed by another worker.
var ErrEventLockLost = errors.New("event processing lock lost")

// IngestEventParams describes a validated inbound event ready for durable storage.
type IngestEventParams struct {
	ID                  uuid.UUID
	Source              string
	SourceInstanceID    string
	SourceEventID       string
	EventType           string
	WorkflowExternalID  string
	ExecutionExternalID string
	SchemaVersion       int
	OccurredAt          time.Time
	Payload             json.RawMessage
	MaxAttempts         int
}

// IngestEvent persists an inbound event durably before the caller acknowledges
// delivery. When an event with the same (source, source_instance_id,
// source_event_id) already exists, it returns the existing row and duplicate=true.
func (s *Store) IngestEvent(ctx context.Context, p IngestEventParams) (domain.InboundEvent, bool, error) {
	id := p.ID
	if id == uuid.Nil {
		id = uuid.New()
	}
	payload := p.Payload
	if len(payload) == 0 {
		payload = json.RawMessage("{}")
	}
	schemaVer := p.SchemaVersion
	if schemaVer <= 0 {
		schemaVer = 1
	}
	maxAttempts := p.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	row, err := s.q.InsertEventInbox(ctx, sqlcgen.InsertEventInboxParams{
		ID:                  id,
		Source:              p.Source,
		SourceInstanceID:    p.SourceInstanceID,
		SourceEventID:       p.SourceEventID,
		EventType:           p.EventType,
		WorkflowExternalID:  p.WorkflowExternalID,
		ExecutionExternalID: p.ExecutionExternalID,
		SchemaVersion:       int32(schemaVer),
		OccurredAt:          pgtype.Timestamptz{Time: p.OccurredAt.UTC(), Valid: true},
		Payload:             payload,
		MaxAttempts:         int32(maxAttempts),
	})
	if err == nil {
		return eventFromRow(row), false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.InboundEvent{}, false, err
	}
	existing, gErr := s.q.GetEventByDedupeKey(ctx, sqlcgen.GetEventByDedupeKeyParams{
		Source:           p.Source,
		SourceInstanceID: p.SourceInstanceID,
		SourceEventID:    p.SourceEventID,
	})
	if gErr != nil {
		return domain.InboundEvent{}, false, gErr
	}
	return eventFromRow(existing), true, nil
}

// ClaimEvents atomically claims up to limit events that are ready to process or
// abandoned in processing before staleBefore.
func (s *Store) ClaimEvents(ctx context.Context, workerID string, staleBefore time.Time, limit int) ([]domain.InboundEvent, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.q.ClaimEvents(ctx, sqlcgen.ClaimEventsParams{
		LockedAt: pgtype.Timestamptz{Time: staleBefore.UTC(), Valid: true},
		Limit:    int32(limit),
		LockedBy: workerID,
	})
	if err != nil {
		return nil, err
	}
	out := make([]domain.InboundEvent, 0, len(rows))
	for _, r := range rows {
		out = append(out, eventFromRow(r))
	}
	return out, nil
}

// MarkEventProcessed transitions a claimed event to processed if still owned by workerID.
func (s *Store) MarkEventProcessed(ctx context.Context, id uuid.UUID, workerID string) error {
	n, err := s.q.MarkEventProcessed(ctx, sqlcgen.MarkEventProcessedParams{
		ID:       id,
		LockedBy: workerID,
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrEventLockLost
	}
	return nil
}

// MarkEventRetryWait transitions a claimed event to retry_wait with nextAttemptAt.
func (s *Store) MarkEventRetryWait(ctx context.Context, id uuid.UUID, workerID string, nextAttemptAt time.Time, lastErr string) error {
	if len(lastErr) > 1000 {
		lastErr = lastErr[:1000]
	}
	n, err := s.q.MarkEventRetryWait(ctx, sqlcgen.MarkEventRetryWaitParams{
		ID:            id,
		LockedBy:      workerID,
		NextAttemptAt: pgtype.Timestamptz{Time: nextAttemptAt.UTC(), Valid: true},
		LastError:     lastErr,
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrEventLockLost
	}
	return nil
}

// MarkEventDeadLetter transitions a claimed event to dead_letter.
func (s *Store) MarkEventDeadLetter(ctx context.Context, id uuid.UUID, workerID, lastErr string) error {
	if len(lastErr) > 1000 {
		lastErr = lastErr[:1000]
	}
	n, err := s.q.MarkEventDeadLetter(ctx, sqlcgen.MarkEventDeadLetterParams{
		ID:        id,
		LockedBy:  workerID,
		LastError: lastErr,
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrEventLockLost
	}
	return nil
}

// ReprocessEventParams describes a manual dead-letter reprocessing action.
type ReprocessEventParams struct {
	ID    uuid.UUID
	Audit domain.AuditEvent
}

// ReprocessDeadLetterEvent moves a dead-letter event back to received and
// records an audit event in the same transaction.
func (s *Store) ReprocessDeadLetterEvent(ctx context.Context, p ReprocessEventParams) (domain.InboundEvent, error) {
	var out domain.InboundEvent
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		row, err := q.ReprocessDeadLetterEvent(ctx, p.ID)
		if err != nil {
			return mapErr(err)
		}
		out = eventFromRow(row)
		audit := p.Audit
		audit.TargetType = "event_inbox"
		audit.TargetID = out.ID.String()
		return insertAudit(ctx, q, audit)
	})
	return out, err
}

// GetEvent loads one inbox event by ID.
func (s *Store) GetEvent(ctx context.Context, id uuid.UUID) (domain.InboundEvent, error) {
	row, err := s.q.GetEvent(ctx, id)
	if err != nil {
		return domain.InboundEvent{}, mapErr(err)
	}
	return eventFromRow(row), nil
}

// ListEvents returns recent inbox events, optionally filtered by status.
func (s *Store) ListEvents(ctx context.Context, status domain.EventStatus, limit int) ([]domain.InboundEvent, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.q.ListEvents(ctx, sqlcgen.ListEventsParams{
		Column1: string(status),
		Limit:   int32(limit),
	})
	if err != nil {
		return nil, err
	}
	out := make([]domain.InboundEvent, 0, len(rows))
	for _, r := range rows {
		out = append(out, eventFromRow(r))
	}
	return out, nil
}

// GetEventStats returns counts per status plus oldest pending and last processed timestamps.
func (s *Store) GetEventStats(ctx context.Context) (domain.EventStats, error) {
	row, err := s.q.GetEventStats(ctx)
	if err != nil {
		return domain.EventStats{}, err
	}
	stats := domain.EventStats{
		Received:   row.ReceivedCount,
		Processing: row.ProcessingCount,
		RetryWait:  row.RetryWaitCount,
		Processed:  row.ProcessedCount,
		DeadLetter: row.DeadLetterCount,
	}
	if t, ok := row.OldestPending.(time.Time); ok {
		utc := t.UTC()
		stats.OldestPending = &utc
	}
	if t, ok := row.LastProcessed.(time.Time); ok {
		utc := t.UTC()
		stats.LastProcessed = &utc
	}
	return stats, nil
}

func eventFromRow(r sqlcgen.EventInbox) domain.InboundEvent {
	var lockedAt *time.Time
	if r.LockedAt.Valid {
		t := r.LockedAt.Time.UTC()
		lockedAt = &t
	}
	var processedAt *time.Time
	if r.ProcessedAt.Valid {
		t := r.ProcessedAt.Time.UTC()
		processedAt = &t
	}
	return domain.InboundEvent{
		ID:                  r.ID,
		Source:              r.Source,
		SourceInstanceID:    r.SourceInstanceID,
		SourceEventID:       r.SourceEventID,
		EventType:           r.EventType,
		WorkflowExternalID:  r.WorkflowExternalID,
		ExecutionExternalID: r.ExecutionExternalID,
		SchemaVersion:       int(r.SchemaVersion),
		OccurredAt:          r.OccurredAt.Time.UTC(),
		ReceivedAt:          r.ReceivedAt.Time.UTC(),
		Payload:             json.RawMessage(r.Payload),
		Status:              domain.EventStatus(r.Status),
		Attempts:            int(r.Attempts),
		MaxAttempts:         int(r.MaxAttempts),
		NextAttemptAt:       r.NextAttemptAt.Time.UTC(),
		LockedAt:            lockedAt,
		LockedBy:            r.LockedBy,
		LastError:           r.LastError,
		ProcessedAt:         processedAt,
		CreatedAt:           r.CreatedAt.Time.UTC(),
		UpdatedAt:           r.UpdatedAt.Time.UTC(),
	}
}
