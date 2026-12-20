package auth

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/observability"
)

type contextKey int

const (
	sessionKey contextKey = iota
)

// WithSession stores the authenticated session in the context.
func WithSession(ctx context.Context, s domain.Session) context.Context {
	return context.WithValue(ctx, sessionKey, s)
}

// SessionFrom returns the authenticated session, if any.
func SessionFrom(ctx context.Context) (domain.Session, bool) {
	s, ok := ctx.Value(sessionKey).(domain.Session)
	return s, ok
}

// UserFrom returns the authenticated user, if any.
func UserFrom(ctx context.Context) (domain.User, bool) {
	s, ok := SessionFrom(ctx)
	if !ok {
		return domain.User{}, false
	}
	return s.User, true
}

// LoadSession resolves the session cookie and attaches the user to the request
// context. Invalid or expired cookies are cleared. It never blocks the request:
// authorization is enforced by RequireAuth.
func (s *Service) LoadSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(SessionCookieName)
		if err != nil || cookie.Value == "" {
			next.ServeHTTP(w, r)
			return
		}
		session, err := s.Authenticate(r.Context(), cookie.Value)
		if err != nil {
			if !errors.Is(err, ErrUnauthenticated) {
				// Storage failure: fail closed but do not leak details.
				http.Error(w, "authentication unavailable", http.StatusServiceUnavailable)
				return
			}
			http.SetCookie(w, s.ClearSessionCookie())
			next.ServeHTTP(w, r)
			return
		}
		ctx := WithSession(r.Context(), session)
		ctx = observability.WithUserID(ctx, session.UserID.String())
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// RequireAuth redirects anonymous browser requests to login and returns 401 for
// HTMX requests so the client can redirect without swapping content.
func RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := UserFrom(r.Context()); ok {
			next.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("HX-Request") == "true" {
			w.Header().Set("HX-Redirect", "/login")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		target := "/login"
		if r.Method == http.MethodGet && r.URL.Path != "/" {
			target += "?next=" + urlQueryEscape(r.URL.RequestURI())
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	})
}

// RequireRole allows only the listed roles.
func RequireRole(roles ...domain.Role) func(http.Handler) http.Handler {
	allowed := make(map[domain.Role]struct{}, len(roles))
	for _, role := range roles {
		allowed[role] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, ok := UserFrom(r.Context())
			if !ok {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
				return
			}
			if _, ok := allowed[user.Role]; !ok {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// CSRFMiddleware rejects state-changing requests without a valid signed
// double-submit token bound to the session.
func (s *Service) CSRFMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
			next.ServeHTTP(w, r)
			return
		}
		sessionID := ""
		if session, ok := SessionFrom(r.Context()); ok {
			sessionID = session.ID.String()
		}
		submitted := r.Header.Get(CSRFHeaderName)
		if submitted == "" {
			if err := r.ParseForm(); err == nil {
				submitted = r.PostFormValue(CSRFFormField)
			}
		}
		cookie, err := r.Cookie(CSRFCookieName)
		if err != nil || !s.ValidateCSRF(sessionID, cookie.Value, submitted) {
			http.Error(w, "invalid or missing CSRF token", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// SessionCookie builds the session cookie for a freshly minted token.
func (s *Service) SessionCookie(token string) *http.Cookie {
	//nolint:gosec // G124: Secure/HttpOnly/SameSite policy is set explicitly below.
	return &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookies,
		SameSite: http.SameSiteLaxMode,
		Expires:  s.now().Add(s.sessionTTL),
		MaxAge:   int(s.sessionTTL.Seconds()),
	}
}

// ClearSessionCookie expires the session cookie.
func (s *Service) ClearSessionCookie() *http.Cookie {
	//nolint:gosec // G124: Secure/HttpOnly/SameSite policy is set explicitly below.
	return &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookies,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
	}
}

// CSRFCookie stores the double-submit token (readable by the page).
func (s *Service) CSRFCookie(token string) *http.Cookie {
	//nolint:gosec // G124: Secure/HttpOnly/SameSite policy is set explicitly below.
	return &http.Cookie{
		Name:     CSRFCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: false,
		Secure:   s.secureCookies,
		SameSite: http.SameSiteLaxMode,
		Expires:  s.now().Add(s.sessionTTL),
		MaxAge:   int(s.sessionTTL.Seconds()),
	}
}

// SessionTTL returns the absolute session lifetime (for cookie policy).
func (s *Service) SessionTTL() time.Duration { return s.sessionTTL }

func urlQueryEscape(s string) string {
	// Minimal escaper for relative paths; net/url escapes "/" as %2F which is
	// undesirable in a `next` parameter, so escape only unsafe characters.
	const hex = "0123456789ABCDEF"
	var b []byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '-', c == '_', c == '.', c == '~', c == '/', c == '?', c == '&', c == '=', c == ':':
			b = append(b, c)
		default:
			b = append(b, '%', hex[c>>4], hex[c&0x0f])
		}
	}
	return string(b)
}
