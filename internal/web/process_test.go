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

	"github.com/Aparnap2/flowguard/internal/auth"
	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/observability"
)

type fakeProcessGraphStore struct {
	graph    domain.ProcessGraph
	err      error
	lastType string
}

func (f *fakeProcessGraphStore) GetProcessGraph(_ context.Context, opType string) (domain.ProcessGraph, error) {
	f.lastType = opType
	if f.err != nil {
		return domain.ProcessGraph{}, f.err
	}
	return f.graph, nil
}

func newProcessTestServer(t *testing.T, proc ProcessGraphStore) (*httptest.Server, *browser) {
	t.Helper()
	store := newFakeStore()
	store.seedUser(t, "owner@example.com", "secret-pass-123", domain.RoleOwner)
	authSvc := auth.NewService(store, []byte("0123456789abcdef0123456789abcdef"), auth.SessionConfig{
		SessionTTL: time.Hour, SessionIdleTimeout: 30 * time.Minute,
		LoginRateLimit: 10, LoginRateWindow: time.Minute,
	})
	srv, err := NewServer(Deps{
		Config:  testConfig(),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:    authSvc,
		Store:   store,
		Metrics: observability.NewRegistry("test", "test"),
		Process: proc,
		Version: "test",
		Commit:  "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	b := newBrowser(t, ts)
	b.login("owner@example.com", "secret-pass-123")
	return ts, b
}

func TestProcessExplorerUnauthenticatedRedirects(t *testing.T) {
	ts, _ := newProcessTestServer(t, &fakeProcessGraphStore{})
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(ts.URL + "/process")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect, got %d", resp.StatusCode)
	}
}

func TestProcessExplorerEmptyDataset(t *testing.T) {
	_, b := newProcessTestServer(t, &fakeProcessGraphStore{graph: domain.ProcessGraph{}})
	resp, body := b.get("/process", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if !strings.Contains(body, "No persisted operation transitions yet.") {
		t.Fatalf("expected empty state message in body")
	}
	if !strings.Contains(body, "0 ops") || !strings.Contains(body, "0 paths") {
		t.Fatalf("expected 0 ops and 0 paths counts")
	}
}

func TestProcessExplorerLinearBandsLatencyAndRework(t *testing.T) {
	proc := &fakeProcessGraphStore{
		graph: domain.ProcessGraph{
			OperationType:  "retail.fulfillment",
			AvailableTypes: []string{"invoice.billing", "retail.fulfillment"},
			TotalOps:       10,
			VerifiedOps:    7,
			AvgCycleMs:     95_000,
			Nodes: []domain.ProcessNode{
				{State: "received", OperationCount: 10, EntryCount: 10},
				{State: "processing", OperationCount: 10, EntryCount: 13},
				{State: "verifying", OperationCount: 9, EntryCount: 9},
				{State: "verified", OperationCount: 7, EntryCount: 7},
				{State: "unknown", OperationCount: 2, EntryCount: 2},
				{State: "custom_state", OperationCount: 1, EntryCount: 1},
			},
			Edges: []domain.ProcessEdge{
				{FromState: "start", ToState: "received", TransitionCount: 10, OperationCount: 10},
				{FromState: "received", ToState: "processing", TransitionCount: 10, OperationCount: 10, AvgDurationMs: 5_200, P95DurationMs: 9_000, MaxDurationMs: 12_000},
				{FromState: "processing", ToState: "verifying", TransitionCount: 9, OperationCount: 9, AvgDurationMs: 38_000, P95DurationMs: 55_000, MaxDurationMs: 60_000},
				{FromState: "processing", ToState: "validating", TransitionCount: 3, OperationCount: 3, AvgDurationMs: 41_000, P95DurationMs: 48_000, MaxDurationMs: 50_000},
				{FromState: "unknown", ToState: "verifying", TransitionCount: 1, OperationCount: 1, AvgDurationMs: 134_000, P95DurationMs: 134_000, MaxDurationMs: 134_000},
				{FromState: "processing", ToState: "unknown", TransitionCount: 2, OperationCount: 2, AvgDurationMs: 60_000, P95DurationMs: 62_000, MaxDurationMs: 62_000},
			},
		},
	}
	_, b := newProcessTestServer(t, proc)
	resp, body := b.get("/process?type=retail.fulfillment&mode=latency", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if proc.lastType != "retail.fulfillment" {
		t.Fatalf("expected type filter forwarded, got %q", proc.lastType)
	}
	for _, want := range []string{
		"10 ops",
		"70.0%",
		"1m 35s",
		"2m 14s", // bottleneck edge: unknown -> verifying
		"Transition latency bands (sorted by avg)",
		"+3 retry",
		"pb-bar-rework",
		"custom_state",
		"/operations?from=processing&amp;to=unknown&amp;type=retail.fulfillment",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in rendered Process Explorer HTML", want)
		}
	}
	if strings.Contains(body, "<svg") && strings.Contains(body, "process-svg") {
		t.Fatalf("unexpected legacy flowchart SVG in linear-band Process Explorer")
	}
}

func TestProcessExplorerErrorAndUnconfigured(t *testing.T) {
	_, bErr := newProcessTestServer(t, &fakeProcessGraphStore{err: errors.New("db down")})
	resp, _ := bErr.get("/process", nil)
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("expected 500 on store error, got %d", resp.StatusCode)
	}

	_, bNil := newProcessTestServer(t, nil)
	resp2, _ := bNil.get("/process", nil)
	if resp2.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when process store is nil, got %d", resp2.StatusCode)
	}
}
