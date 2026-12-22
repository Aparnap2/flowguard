package web

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/auth"
	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/events"
	"github.com/Aparnap2/flowguard/internal/observability"
	"github.com/Aparnap2/flowguard/internal/storage"
)

type fakeEventService struct {
	stats       domain.EventStats
	items       []domain.InboundEvent
	reprocessed []uuid.UUID
}

func (f *fakeEventService) Stats(context.Context) (domain.EventStats, error) { return f.stats, nil }
func (f *fakeEventService) List(_ context.Context, status domain.EventStatus, _ int) ([]domain.InboundEvent, error) {
	if status == "" {
		return f.items, nil
	}
	out := make([]domain.InboundEvent, 0, len(f.items))
	for _, e := range f.items {
		if e.Status == status {
			out = append(out, e)
		}
	}
	return out, nil
}
func (f *fakeEventService) Reprocess(_ context.Context, _ events.Actor, id uuid.UUID) (domain.InboundEvent, error) {
	for i := range f.items {
		if f.items[i].ID == id && f.items[i].Status == domain.EventStatusDeadLetter {
			f.items[i].Status = domain.EventStatusReceived
			f.reprocessed = append(f.reprocessed, id)
			return f.items[i], nil
		}
	}
	return domain.InboundEvent{}, storage.ErrNotFound
}

type fakeConsoleOpService struct {
	ops     []domain.BusinessOperation
	details map[uuid.UUID]domain.OperationDetail
}

func (f *fakeConsoleOpService) Get(_ context.Context, id uuid.UUID) (domain.OperationDetail, error) {
	d, ok := f.details[id]
	if !ok {
		return domain.OperationDetail{}, storage.ErrNotFound
	}
	return d, nil
}
func (f *fakeConsoleOpService) List(_ context.Context, state domain.OperationState, _ int) ([]domain.BusinessOperation, error) {
	if state == "" {
		return f.ops, nil
	}
	out := make([]domain.BusinessOperation, 0, len(f.ops))
	for _, o := range f.ops {
		if o.State == state {
			out = append(out, o)
		}
	}
	return out, nil
}

type fakeVerificationService struct {
	effects map[uuid.UUID][]domain.ExternalEffect
}

func (f *fakeVerificationService) ListByOperation(_ context.Context, opID uuid.UUID) ([]domain.ExternalEffect, error) {
	return f.effects[opID], nil
}

type fakeConsistencyService struct {
	runs  map[uuid.UUID][]domain.ConsistencyRun
	discs []domain.Discrepancy
}

func (f *fakeConsistencyService) ListRuns(_ context.Context, opID uuid.UUID, _ int) ([]domain.ConsistencyRun, error) {
	return f.runs[opID], nil
}
func (f *fakeConsistencyService) ListOpenDiscrepancies(_ context.Context, _ int) ([]domain.Discrepancy, error) {
	return f.discs, nil
}

func TestOperatorConsoleRoutesRBACAndTraceability(t *testing.T) {
	store := newFakeStore()
	authSvc := auth.NewService(store, []byte("0123456789abcdef0123456789abcdef"), auth.SessionConfig{
		SessionTTL: time.Hour, SessionIdleTimeout: 30 * time.Minute,
		LoginRateLimit: 10, LoginRateWindow: time.Minute,
	})
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	dlqID := uuid.New()
	opID := uuid.New()

	evSvc := &fakeEventService{
		stats: domain.EventStats{Received: 2, RetryWait: 1, DeadLetter: 1, Processed: 10, OldestPending: &now, LastProcessed: &now},
		items: []domain.InboundEvent{{
			ID: dlqID, Source: "n8n", SourceInstanceID: "inst-1", SourceEventID: "ev-1",
			EventType: "execution.failed", Status: domain.EventStatusDeadLetter,
			Attempts: 5, MaxAttempts: 5, LastError: "bad payload", ReceivedAt: now, NextAttemptAt: now,
		}},
	}
	op := domain.BusinessOperation{
		ID: opID, OperationType: "invoice.process", BusinessKey: "INV-42",
		State: domain.OperationStateUnknown, Version: 2, OutcomeSummary: "provider timeout", UpdatedAt: now,
	}
	opSvc := &fakeConsoleOpService{
		ops: []domain.BusinessOperation{op},
		details: map[uuid.UUID]domain.OperationDetail{
			opID: {
				Operation: op,
				Events:    []domain.OperationEvent{{WorkflowExternalID: "wf-1", ExecutionExternalID: "ex-1", LinkedAt: now}},
				Checkpoints: []domain.OperationCheckpoint{{
					Name: "charge", Status: domain.CheckpointUnknown, ReplaySafety: domain.ReplaySafetyUnsafe,
					Evidence: json.RawMessage(`{"err":"timeout"}`),
				}},
				Transitions: []domain.OperationTransition{{
					FromState: "processing", ToState: domain.OperationStateUnknown,
					Reason: "timeout", Actor: "n8n-adapter", OccurredAt: now,
				}},
			},
		},
	}
	verSvc := &fakeVerificationService{
		effects: map[uuid.UUID][]domain.ExternalEffect{
			opID: {{
				ID: uuid.New(), OperationID: opID, CheckpointName: "charge", Provider: "stripe",
				EffectType: "charge.create", IdempotencyKey: "stripe-idem-123456",
				VerificationStatus: domain.VerificationUnknown,
			}},
		},
	}
	consSvc := &fakeConsistencyService{
		runs: map[uuid.UUID][]domain.ConsistencyRun{
			opID: {{
				ID: uuid.New(), OperationID: opID, Status: domain.ConsistencyUnknown,
				EvaluatorVersion: "consistency-v1", TotalEffects: 1, UnknownCount: 1,
				Summary: "1/1 unknown", EvaluatedAt: now,
			}},
		},
		discs: []domain.Discrepancy{{
			ID: uuid.New(), OperationID: opID, Provider: "stripe",
			Category: domain.DiscrepancyProviderUnavailable, Severity: domain.SeverityWarning,
			ExpectedSummary: "charge confirmed", ObservedSummary: "timeout",
			EvidenceRefs: json.RawMessage(`["effect:1"]`), ResolutionStatus: "open",
			FirstDetectedAt: now, LastDetectedAt: now,
		}},
	}

	srv, err := NewServer(Deps{
		Config:       testConfig(),
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:         authSvc,
		Store:        store,
		Metrics:      observability.NewRegistry("test", "test"),
		Events:       evSvc,
		Operations:   opSvc,
		Verification: verSvc,
		Consistency:  consSvc,
		Version:      "test",
		Commit:       "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	store.seedUser(t, "admin@example.com", "secret-pass-123", domain.RoleAdmin)
	store.seedUser(t, "member@example.com", "secret-pass-123", domain.RoleMember)

	// Overview shows real counters.
	admin := newBrowser(t, ts)
	admin.login("admin@example.com", "secret-pass-123")
	resp, body := admin.get("/", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Open Discrepancies") || !strings.Contains(body, "Event Inbox") {
		t.Fatalf("overview missing console stats: status=%d", resp.StatusCode)
	}

	// Event Inbox renders DLQ item.
	resp, body = admin.get("/events?status=dead_letter", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "bad payload") || !strings.Contains(body, "Reprocess") {
		t.Fatalf("events page missing dead-letter row: status=%d", resp.StatusCode)
	}

	// Member cannot reprocess DLQ event (403).
	member := newBrowser(t, ts)
	member.login("member@example.com", "secret-pass-123")
	csrf := member.csrfFrom("/events")
	resp, _ = member.post("/events/"+dlqID.String()+"/reprocess", url.Values{"csrf_token": {csrf}}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for member reprocess, got %d", resp.StatusCode)
	}

	// Missing CSRF rejected on admin reprocess (403).
	resp, _ = admin.post("/events/"+dlqID.String()+"/reprocess", url.Values{}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF, got %d", resp.StatusCode)
	}

	// Admin can reprocess DLQ event (303 redirect).
	csrf = admin.csrfFrom("/events")
	resp, _ = admin.post("/events/"+dlqID.String()+"/reprocess", url.Values{"csrf_token": {csrf}}, nil)
	if resp.StatusCode != http.StatusSeeOther || len(evSvc.reprocessed) != 1 || evSvc.reprocessed[0] != dlqID {
		t.Fatalf("expected admin reprocess redirect, got status=%d reprocessed=%v", resp.StatusCode, evSvc.reprocessed)
	}

	// Operations explorer & full traceable detail (events -> checkpoints -> M8 effects -> M9 consistency -> recovery link).
	resp, body = admin.get("/operations?state=unknown", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "INV-42") {
		t.Fatalf("operations list missing INV-42: status=%d", resp.StatusCode)
	}
	resp, body = admin.get("/operations/"+opID.String(), nil)
	for _, needle := range []string{"wf-1", "ex-1", "charge", "stripe", "stri…3456", "consistency-v1", "/recovery/" + opID.String()} {
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, needle) {
			t.Fatalf("operation detail missing %q (status=%d)", needle, resp.StatusCode)
		}
	}

	// Malformed operation UUID returns 404.
	resp, _ = admin.get("/operations/not-a-uuid", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for invalid operation UUID, got %d", resp.StatusCode)
	}

	// Consistency Center renders open discrepancy and links to operation.
	resp, body = admin.get("/consistency", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "provider_unavailable") || !strings.Contains(body, "/operations/"+opID.String()) {
		t.Fatalf("consistency page missing open discrepancy: status=%d", resp.StatusCode)
	}
}
