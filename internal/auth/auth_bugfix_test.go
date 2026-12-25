package auth

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestCSRFRejectsFutureIssuedToken(t *testing.T) {
	base := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	csrf := NewCSRF([]byte("0123456789abcdef0123456789abcdef"), time.Hour)
	csrf.now = func() time.Time { return base.Add(24 * time.Hour) }

	futureToken, err := csrf.Token("sess-1")
	if err != nil {
		t.Fatal(err)
	}
	// Roll clock back to present: token appears 24h in the future.
	csrf.now = func() time.Time { return base }
	if csrf.Validate("sess-1", futureToken) {
		t.Fatalf("expected future-dated CSRF token to be rejected")
	}

	// Small clock skew (1m in future) remains tolerated.
	csrf.now = func() time.Time { return base.Add(1 * time.Minute) }
	slightFuture, err := csrf.Token("sess-1")
	if err != nil {
		t.Fatal(err)
	}
	csrf.now = func() time.Time { return base }
	if !csrf.Validate("sess-1", slightFuture) {
		t.Fatalf("expected slightly skewed CSRF token (1m) to pass")
	}
}

func TestRequireAuthPreservesMultiParamNextURL(t *testing.T) {
	handler := RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	orig := "/operations?from=processing&to=validating&type=retail.fulfillment"
	req := httptest.NewRequest(http.MethodGet, orig, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303, got %d", rec.Code)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if got := loc.Query().Get("next"); got != orig {
		t.Fatalf("next truncated/corrupted: got %q, want %q", got, orig)
	}
}
