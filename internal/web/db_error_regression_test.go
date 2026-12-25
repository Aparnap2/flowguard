package web

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/auth"
	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/events"
	"github.com/Aparnap2/flowguard/internal/observability"
)

type failingEventService struct{ err error }

func (f failingEventService) Stats(context.Context) (domain.EventStats, error) {
	return domain.EventStats{}, f.err
}
func (f failingEventService) List(context.Context, domain.EventStatus, int) ([]domain.InboundEvent, error) {
	return nil, f.err
}
func (f failingEventService) Reprocess(context.Context, events.Actor, uuid.UUID) (domain.InboundEvent, error) {
	return domain.InboundEvent{}, f.err
}

type failingConsistencyService struct{ err error }

func (f failingConsistencyService) ListRuns(context.Context, uuid.UUID, int) ([]domain.ConsistencyRun, error) {
	return nil, f.err
}
func (f failingConsistencyService) ListOpenDiscrepancies(context.Context, int) ([]domain.Discrepancy, error) {
	return nil, f.err
}

func TestConsolePagesReturn500OnDBErrorInsteadOfFakeEmpty(t *testing.T) {
	store := newFakeStore()
	authSvc := auth.NewService(store, []byte("0123456789abcdef0123456789abcdef"), auth.SessionConfig{
		SessionTTL: time.Hour, SessionIdleTimeout: 30 * time.Minute,
		LoginRateLimit: 10, LoginRateWindow: time.Minute,
	})
	dbErr := errors.New("db connection reset")
	srv, err := NewServer(Deps{
		Config:      testConfig(),
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:        authSvc,
		Store:       store,
		Metrics:     observability.NewRegistry("test", "test"),
		Events:      failingEventService{err: dbErr},
		Consistency: failingConsistencyService{err: dbErr},
		Version:     "test",
		Commit:      "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	store.seedUser(t, "admin@example.com", "secret-pass-123", domain.RoleAdmin)
	b := newBrowser(t, ts)
	b.login("admin@example.com", "secret-pass-123")

	for _, path := range []string{"/events", "/consistency"} {
		resp, body := b.get(path, nil)
		if resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("%s: expected 500 on DB error, got %d", path, resp.StatusCode)
		}
		if strings.Contains(body, "No open discrepancies") {
			t.Fatalf("%s: must not claim 'No open discrepancies' on DB error", path)
		}
	}
}
