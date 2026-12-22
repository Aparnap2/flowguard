package n8n

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientListWorkflowsAndAuthHeader(t *testing.T) {
	t.Parallel()
	var gotPath, gotQuery, gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotKey = r.Header.Get("X-N8N-API-KEY")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": [
				{"id":"wf-1","name":"Healthy","active":true,"activeVersionId":"ver-a","versionId":"ver-b","triggerCount":1,"isArchived":false,"createdAt":"2026-12-01T10:00:00.000Z","updatedAt":"2026-12-02T11:30:00.000Z"},
				{"id":42,"name":"Numeric ID","active":false,"activeVersionId":null,"triggerCount":0}
			],
			"nextCursor":"opaque-cursor"
		}`))
	}))
	defer srv.Close()

	// Leaving HTTPClient nil exercises the SSRF-guarded transport against 127.0.0.1.
	client, err := New(Config{BaseURL: srv.URL + "/prefix/", APIKey: "secret-key"})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	active := true
	page, err := client.ListWorkflows(context.Background(), ListWorkflowsParams{Limit: 2, Cursor: "c1", Active: &active, Name: "Healthy"})
	if err != nil {
		t.Fatalf("list workflows: %v", err)
	}
	if gotPath != "/prefix/api/v1/workflows" {
		t.Fatalf("path = %q", gotPath)
	}
	if gotKey != "secret-key" {
		t.Fatalf("API key header = %q", gotKey)
	}
	for _, want := range []string{"limit=2", "cursor=c1", "active=true", "name=Healthy"} {
		if !strings.Contains(gotQuery, want) {
			t.Fatalf("query %q missing %q", gotQuery, want)
		}
	}
	if len(page.Data) != 2 || page.NextCursor != "opaque-cursor" {
		t.Fatalf("unexpected page: %+v", page)
	}
	if page.Data[0].ID != "wf-1" || !page.Data[0].Active || *page.Data[0].ActiveVersionID != "ver-a" {
		t.Fatalf("workflow 0 = %+v", page.Data[0])
	}
	if page.Data[0].UpdatedAt == nil || page.Data[0].UpdatedAt.UTC().Format(time.RFC3339) != "2026-12-02T11:30:00Z" {
		t.Fatalf("updatedAt = %v", page.Data[0].UpdatedAt)
	}
	if page.Data[1].ID != "42" || page.Data[1].ActiveVersionID != nil {
		t.Fatalf("workflow 1 = %+v", page.Data[1])
	}
}

func TestClientListWorkflowsNullDataBecomesEmptySlice(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":null,"nextCursor":null}`))
	}))
	defer srv.Close()
	client := mustClient(t, Config{BaseURL: srv.URL, APIKey: "k"})
	page, err := client.ListWorkflows(context.Background(), ListWorkflowsParams{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if page.Data == nil || len(page.Data) != 0 || page.NextCursor != "" {
		t.Fatalf("unexpected page: %+v", page)
	}
}

func TestClientListExecutions(t *testing.T) {
	t.Parallel()
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		if r.URL.Path != "/api/v1/executions" {
			t.Fatalf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{
			"data":[
				{"id":"177","workflowId":"wf-1","status":"success","mode":"webhook","startedAt":"2026-12-04T04:43:35.023Z","stoppedAt":"2026-12-04T04:43:36.000Z","finished":true,"retryOf":null,"retrySuccessId":"12","workflowVersionId":"ver-1"},
				{"id":176,"workflowId":"wf-1","status":"crashed","mode":"webhook","finished":false}
			],
			"nextCursor":"next-1"
		}`))
	}))
	defer srv.Close()

	client := mustClient(t, Config{BaseURL: srv.URL, APIKey: "k"})
	after := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	page, err := client.ListExecutions(context.Background(), ListExecutionsParams{
		Limit: 50, Cursor: "cur", Status: ExecutionStatusCrashed, WorkflowID: "wf-1", StartedAfter: &after,
	})
	if err != nil {
		t.Fatalf("list executions: %v", err)
	}
	if !strings.Contains(gotQuery, "includeData=false") || !strings.Contains(gotQuery, "status=crashed") ||
		!strings.Contains(gotQuery, "workflowId=wf-1") || !strings.Contains(gotQuery, "startedAfter=2026-12-01T00%3A00%3A00Z") ||
		!strings.Contains(gotQuery, "cursor=cur") || !strings.Contains(gotQuery, "limit=50") {
		t.Fatalf("query = %q", gotQuery)
	}
	if len(page.Data) != 2 || page.NextCursor != "next-1" {
		t.Fatalf("page = %+v", page)
	}
	ex0 := page.Data[0]
	if ex0.ID != "177" || ex0.Status != ExecutionStatusSuccess || ex0.Mode != "webhook" || ex0.StartedAt == nil || !ex0.Finished {
		t.Fatalf("execution 0 = %+v", ex0)
	}
	if ex0.WorkflowVersionID == nil || *ex0.WorkflowVersionID != "ver-1" || ex0.RetrySuccessID == nil || *ex0.RetrySuccessID != "12" {
		t.Fatalf("execution 0 optional ids = %+v", ex0)
	}
	ex1 := page.Data[1]
	if ex1.ID != "176" || ex1.RetryOf != nil || ex1.WorkflowVersionID != nil || ex1.Status != ExecutionStatusCrashed {
		t.Fatalf("execution 1 = %+v", ex1)
	}
}

func TestClientRejectsInvalidParamsWithoutRequest(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	defer srv.Close()
	client := mustClient(t, Config{BaseURL: srv.URL, APIKey: "k"})
	ctx := context.Background()

	if _, err := client.ListWorkflows(ctx, ListWorkflowsParams{Limit: -1}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("negative limit error = %v", err)
	}
	if _, err := client.ListWorkflows(ctx, ListWorkflowsParams{Limit: 251}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("over max limit error = %v", err)
	}
	if _, err := client.ListExecutions(ctx, ListExecutionsParams{Status: "bogus"}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("bogus status error = %v", err)
	}
	if _, err := client.GetWorkflow(ctx, ""); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("empty workflow id error = %v", err)
	}
	if _, err := client.GetExecution(ctx, ""); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("empty execution id error = %v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("invalid params made %d requests", calls.Load())
	}
}

func TestClientMapsAPIErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		status int
		body   string
		want   error
	}{
		{http.StatusUnauthorized, `{"message":"Unauthorized"}`, ErrUnauthorized},
		{http.StatusForbidden, `{"message":"Forbidden"}`, ErrForbidden},
		{http.StatusNotFound, `{"message":"Not Found"}`, ErrNotFound},
		{http.StatusBadRequest, `{"message":"request/query/limit bad"}`, ErrBadRequest},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			client := mustClient(t, Config{BaseURL: srv.URL, APIKey: "k", Sleep: noSleep})
			_, err := client.ListWorkflows(context.Background(), ListWorkflowsParams{})
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.status {
				t.Fatalf("APIError = %+v", apiErr)
			}
		})
	}
}

func TestClientRetriesServerErrorExactlyThreeTimes(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"message":"upstream down"}`))
	}))
	defer srv.Close()
	var waits []time.Duration
	client := mustClient(t, Config{
		BaseURL: srv.URL, APIKey: "k", MaxAttempts: 10,
		Sleep: func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil },
	})
	_, err := client.ListWorkflows(context.Background(), ListWorkflowsParams{})
	if !errors.Is(err, ErrServer) {
		t.Fatalf("error = %v, want ErrServer", err)
	}
	if calls.Load() != 3 {
		t.Fatalf("calls = %d, want hard cap 3", calls.Load())
	}
	if len(waits) != 2 {
		t.Fatalf("waits = %v", waits)
	}
}

func TestClientHonorsRateLimitRetryAfter(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"message":"Too Many Requests"}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[],"nextCursor":null}`))
	}))
	defer srv.Close()
	var waits []time.Duration
	client := mustClient(t, Config{
		BaseURL: srv.URL, APIKey: "k",
		Sleep: func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil },
	})
	if _, err := client.ListWorkflows(context.Background(), ListWorkflowsParams{}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(waits) != 1 || waits[0] != time.Second {
		t.Fatalf("waits = %v, want [1s]", waits)
	}
}

func TestClientDoesNotWaitPastMaxRetryAfter(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"message":"slow down"}`))
	}))
	defer srv.Close()
	slept := false
	client := mustClient(t, Config{
		BaseURL: srv.URL, APIKey: "k", MaxRetryWait: 5 * time.Second,
		Sleep: func(context.Context, time.Duration) error { slept = true; return nil },
	})
	_, err := client.ListWorkflows(context.Background(), ListWorkflowsParams{})
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("error = %v, want ErrRateLimited", err)
	}
	if calls.Load() != 1 || slept {
		t.Fatalf("calls = %d slept = %v", calls.Load(), slept)
	}
}

func TestClientDoesNotRetryAuthFailure(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"Unauthorized"}`))
	}))
	defer srv.Close()
	client := mustClient(t, Config{BaseURL: srv.URL, APIKey: "k", Sleep: noSleep})
	if _, err := client.ListWorkflows(context.Background(), ListWorkflowsParams{}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("error = %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}
}

func TestClientBlocksRedirects(t *testing.T) {
	t.Parallel()
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[],"nextCursor":null}`))
	}))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/elsewhere", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	client := mustClient(t, Config{BaseURL: srv.URL, APIKey: "k", Sleep: noSleep})
	_, err := client.ListWorkflows(context.Background(), ListWorkflowsParams{})
	if !errors.Is(err, ErrUnexpectedStatus) {
		t.Fatalf("error = %v, want ErrUnexpectedStatus", err)
	}
}

func TestClientBreakerOpensAndRecovers(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	var healthy atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		if !healthy.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"down"}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[],"nextCursor":null}`))
	}))
	defer srv.Close()
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	client := mustClient(t, Config{
		BaseURL: srv.URL, APIKey: "k", MaxAttempts: 1,
		BreakerThreshold: 2, BreakerCooldown: 30 * time.Second,
		Now: func() time.Time { return now }, Sleep: noSleep,
	})
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if _, err := client.ListWorkflows(ctx, ListWorkflowsParams{}); !errors.Is(err, ErrServer) {
			t.Fatalf("attempt %d error = %v", i, err)
		}
	}
	before := calls.Load()
	if _, err := client.ListWorkflows(ctx, ListWorkflowsParams{}); !errors.Is(err, ErrCircuitOpen) {
		t.Fatalf("open breaker error = %v", err)
	}
	if calls.Load() != before {
		t.Fatalf("open breaker still made request")
	}
	// Half-open probe after cooldown succeeds and closes the breaker.
	healthy.Store(true)
	now = now.Add(31 * time.Second)
	if _, err := client.ListWorkflows(ctx, ListWorkflowsParams{}); err != nil {
		t.Fatalf("half-open probe: %v", err)
	}
	if _, err := client.ListWorkflows(ctx, ListWorkflowsParams{}); err != nil {
		t.Fatalf("closed breaker: %v", err)
	}
}

func TestClientCancellationStopsRetries(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	client := mustClient(t, Config{
		BaseURL: srv.URL, APIKey: "k",
		Sleep: func(context.Context, time.Duration) error { cancel(); return context.Canceled },
	})
	_, err := client.ListWorkflows(ctx, ListWorkflowsParams{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

func TestNewValidatesConfig(t *testing.T) {
	t.Parallel()
	bad := []Config{
		{BaseURL: "", APIKey: "k"},
		{BaseURL: "ftp://example.com", APIKey: "k"},
		{BaseURL: "https://", APIKey: "k"},
		{BaseURL: "https://user:pass@example.com", APIKey: "k"},
		{BaseURL: "https://example.com/?x=1", APIKey: "k"},
		{BaseURL: "https://example.com/#frag", APIKey: "k"},
		{BaseURL: "https://example.com", APIKey: ""},
		{BaseURL: "://bad", APIKey: "k"},
	}
	for _, cfg := range bad {
		if _, err := New(cfg); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("New(%+v) error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func TestErrorEnvelopeWithoutMessage(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`not json`))
	}))
	defer srv.Close()
	client := mustClient(t, Config{BaseURL: srv.URL, APIKey: "k", MaxAttempts: 1})
	_, err := client.ListWorkflows(context.Background(), ListWorkflowsParams{})
	if !errors.Is(err, ErrServer) || !strings.Contains(err.Error(), "not json") {
		t.Fatalf("error = %v", err)
	}
}

func TestJSONDecodeErrorIsReported(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":`))
	}))
	defer srv.Close()
	client := mustClient(t, Config{BaseURL: srv.URL, APIKey: "k", MaxAttempts: 1})
	_, err := client.ListWorkflows(context.Background(), ListWorkflowsParams{})
	if err == nil || !strings.Contains(err.Error(), "decode n8n response") {
		t.Fatalf("error = %v", err)
	}
}

func TestExecutionStatusValid(t *testing.T) {
	t.Parallel()
	for _, s := range []ExecutionStatus{"new", "running", "waiting", "success", "error", "crashed", "canceled", "unknown"} {
		if !s.Valid() {
			t.Errorf("%q should be valid", s)
		}
	}
	if ExecutionStatus("bogus").Valid() {
		t.Fatal("bogus status reported valid")
	}
}

func TestIDJSON(t *testing.T) {
	t.Parallel()
	var wrap struct {
		A ID  `json:"a"`
		B *ID `json:"b"`
		C ID  `json:"c"`
	}
	if err := json.Unmarshal([]byte(`{"a":177,"b":null,"c":"wf-1"}`), &wrap); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if wrap.A != "177" || wrap.B != nil || wrap.C != "wf-1" {
		t.Fatalf("decoded = %+v", wrap)
	}
	out, err := json.Marshal(wrap.A)
	if err != nil || string(out) != `"177"` {
		t.Fatalf("marshal = %s, %v", out, err)
	}
}

func TestIDIntString(t *testing.T) {
	t.Parallel()
	n, err := ID("177").IntString()
	if err != nil || n != 177 {
		t.Fatalf("IntString = %d, %v", n, err)
	}
	if _, err := ID("abc").IntString(); err == nil {
		t.Fatal("expected error for non-numeric id")
	}
}

func TestClientDisablesEnvironmentProxy(t *testing.T) {
	// Not parallel: t.Setenv mutates the process environment.
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:3128")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:3128")
	client := mustClient(t, Config{BaseURL: "http://127.0.0.1:5678", APIKey: "k"})
	transport, ok := client.httpClient.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport = %T", client.httpClient.Transport)
	}
	if transport.Proxy != nil {
		t.Fatal("n8n client must not route through an environment proxy")
	}
}

func noSleep(context.Context, time.Duration) error { return nil }

func mustClient(t *testing.T, cfg Config) *Client {
	t.Helper()
	client, err := New(cfg)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	return client
}
