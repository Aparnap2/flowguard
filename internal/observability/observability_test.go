package observability

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMetricsExposition(t *testing.T) {
	reg := NewRegistry("1.2.3", "abc123")
	reg.Observe("GET", "/", 200, 12*time.Millisecond)
	reg.Observe("GET", "/users", 403, 200*time.Millisecond)
	reg.Observe("POST", "/login", 429, 5*time.Second)

	var buf bytes.Buffer
	reg.WritePrometheus(&buf, PoolStats{Acquired: 2, Idle: 3, Total: 5, Max: 10})
	out := buf.String()

	for _, want := range []string{
		`flowguard_build_info{version="1.2.3",commit="abc123",go_version="`,
		`flowguard_http_requests_total{method="GET",route="/",status="200"} 1`,
		`flowguard_http_requests_total{method="GET",route="/users",status="403"} 1`,
		`flowguard_http_requests_total{method="POST",route="/login",status="429"} 1`,
		`flowguard_http_request_duration_seconds_bucket{route="/",le="+Inf"} 1`,
		`flowguard_http_request_duration_seconds_count{route="/login"} 1`,
		`flowguard_db_pool_conns{state="acquired"} 2`,
		`flowguard_db_pool_conns{state="max"} 10`,
		`flowguard_uptime_seconds`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("metrics missing %q\n%s", want, out)
		}
	}
}

func TestMetricsEscapeLabels(t *testing.T) {
	reg := NewRegistry("dev", "none")
	reg.Observe("GET", `/bad"route\name`, 200, time.Millisecond)
	var buf bytes.Buffer
	reg.WritePrometheus(&buf, PoolStats{})
	if !strings.Contains(buf.String(), `route="/bad\"route\\name"`) {
		t.Fatalf("labels not escaped:\n%s", buf.String())
	}
}

func TestRequestIDPropagationAndSanitisation(t *testing.T) {
	var seen string
	handler := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = RequestID(r.Context())
		if w.Header().Get("X-Request-Id") == "" {
			t.Error("response header missing request id")
		}
	}))

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Request-Id", "client-req-123")
	handler.ServeHTTP(rec, req)
	if seen != "client-req-123" {
		t.Fatalf("valid request id not propagated: %q", seen)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Request-Id", "bad id\nwith newline")
	handler.ServeHTTP(rec, req)
	if seen == "" || strings.ContainsAny(seen, " \n") || seen == "bad id\nwith newline" {
		t.Fatalf("unsafe request id not replaced: %q", seen)
	}
}

func TestClientIPHonoursOnlyTrustedProxies(t *testing.T) {
	_, network, _ := net.ParseCIDR("10.0.0.0/8")
	trusted := []net.IPNet{*network}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.7:1234"
	req.Header.Set("X-Forwarded-For", "198.51.100.1")
	if got := ClientIP(req, trusted); got != "203.0.113.7" {
		t.Fatalf("untrusted peer XFF used: %q", got)
	}

	req.RemoteAddr = "10.0.0.5:4321"
	req.Header.Set("X-Forwarded-For", "198.51.100.1, 10.0.0.6")
	if got := ClientIP(req, trusted); got != "198.51.100.1" {
		t.Fatalf("trusted proxy chain resolved to %q", got)
	}
}

func TestSecurityHeadersAndBodyLimit(t *testing.T) {
	h := SecurityHeaders(MaxBodyMiddleware(8)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := r.Body.Read(make([]byte, 32))
		if err == nil {
			t.Error("oversized body read without error")
		}
	})))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("0123456789abcdef"))
	h.ServeHTTP(rec, req)

	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
		t.Fatalf("CSP = %q", csp)
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing security headers")
	}
}

func TestRecovererHidesPanic(t *testing.T) {
	logger := NewLogger(&bytes.Buffer{}, "error", "json")
	h := Recoverer(logger)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("secret internal detail")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "secret internal detail") {
		t.Fatal("panic detail leaked to response")
	}
}
