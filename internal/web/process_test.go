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
	if !strings.Contains(body, "0 stages") || !strings.Contains(body, "0 paths") {
		t.Fatalf("expected 0 stages and 0 paths counts")
	}
}

func TestProcessExplorerGraphSkipColumnRoutingAndFilter(t *testing.T) {
	proc := &fakeProcessGraphStore{
		graph: domain.ProcessGraph{
			OperationType:  "retail.fulfillment",
			AvailableTypes: []string{"invoice.process", "retail.fulfillment"},
			Nodes: []domain.ProcessNode{
				{State: "received", OperationCount: 3, EntryCount: 3},
				{State: "processing", OperationCount: 3, EntryCount: 4},
				{State: "verifying", OperationCount: 2, EntryCount: 2},
				{State: "verified", OperationCount: 1, EntryCount: 1},
				{State: "unknown", OperationCount: 1, EntryCount: 1},
				{State: "custom_mystery_state", OperationCount: 1, EntryCount: 1},
			},
			Edges: []domain.ProcessEdge{
				{FromState: "start", ToState: "received", TransitionCount: 3, OperationCount: 3},
				{FromState: "received", ToState: "processing", TransitionCount: 4, OperationCount: 3},
				{FromState: "processing", ToState: "verifying", TransitionCount: 2, OperationCount: 2},
				{FromState: "verifying", ToState: "verified", TransitionCount: 1, OperationCount: 1},
				{FromState: "processing", ToState: "unknown", TransitionCount: 1, OperationCount: 1},
				{FromState: "nonexistent", ToState: "unknown", TransitionCount: 1, OperationCount: 1},
			},
		},
	}
	_, b := newProcessTestServer(t, proc)
	resp, body := b.get("/process?type=retail.fulfillment", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if proc.lastType != "retail.fulfillment" {
		t.Fatalf("expected type filter forwarded, got %q", proc.lastType)
	}
	for _, want := range []string{
		"6 stages",
		"6 paths",
		"3 ops · 4 hits",
		"custom_mystery_state",
		"/operations?state=unknown",
		"M 542 217 C",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in rendered Process Explorer HTML", want)
		}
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
