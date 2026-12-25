package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/auth"
	"github.com/Aparnap2/flowguard/internal/config"
	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/observability"
	"github.com/Aparnap2/flowguard/internal/storage"
	webui "github.com/Aparnap2/flowguard/web/templates"
)

// --- public endpoints ---

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"version": s.version,
		"commit":  s.commit,
	})
}

func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status":   "unavailable",
			"database": "unreachable",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready"})
}

func (s *Server) metricsHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	s.metrics.WritePrometheus(w, s.store.PoolStats())
}

// --- authentication ---

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.UserFrom(r.Context()); ok {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	data := webui.LoginData{
		BaseData: s.baseData(w, r, "Sign in", ""),
		Next:     safeNext(r.URL.Query().Get("next")),
	}
	s.renderPage(w, r, http.StatusOK, webui.LoginPage(data))
}

func (s *Server) loginSubmit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderLoginError(w, r, http.StatusBadRequest, "Could not read the sign-in form.")
		return
	}
	email := r.PostFormValue("email")
	password := r.PostFormValue("password")
	next := safeNext(r.PostFormValue("next"))

	result, err := s.auth.Login(r.Context(), email, password, s.requestMeta(r))
	switch {
	case err == nil:
		http.SetCookie(w, s.auth.SessionCookie(result.Token))
		if next == "" {
			next = "/"
		}
		//nolint:gosec // G710: next is constrained to a local absolute path by safeNext.
		http.Redirect(w, r, next, http.StatusSeeOther)
		return
	case errors.Is(err, auth.ErrRateLimited):
		if d := s.auth.RetryAfter(clientIP(r, s.cfg)); d > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(d.Seconds()+0.5)))
		}
		s.renderLoginError(w, r, http.StatusTooManyRequests, "Too many sign-in attempts. Try again later.")
		return
	case errors.Is(err, auth.ErrInvalidCredentials):
		s.renderLoginError(w, r, http.StatusUnauthorized, "Invalid email or password.")
		return
	default:
		s.log.ErrorContext(r.Context(), "login failed", "request_id", observability.RequestID(r.Context()), "error", err)
		s.renderLoginError(w, r, http.StatusInternalServerError, "Sign-in is temporarily unavailable.")
		return
	}
}

func (s *Server) renderLoginError(w http.ResponseWriter, r *http.Request, status int, message string) {
	data := webui.LoginData{
		BaseData: s.baseData(w, r, "Sign in", ""),
		Next:     safeNext(r.PostFormValue("next")),
		Email:    r.PostFormValue("email"),
	}
	data.Error = message
	s.renderPage(w, r, status, webui.LoginPage(data))
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if session, ok := auth.SessionFrom(r.Context()); ok {
		if err := s.auth.Logout(r.Context(), session, s.requestMeta(r)); err != nil {
			s.log.ErrorContext(r.Context(), "logout failed", "request_id", observability.RequestID(r.Context()), "error", err)
		}
	}
	http.SetCookie(w, s.auth.ClearSessionCookie())
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// --- authenticated pages ---

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	users, err := s.auth.ListUsers(ctx)
	if err != nil {
		s.log.ErrorContext(ctx, "list users", "error", err)
	}
	audit, err := s.auth.RecentAudit(ctx, 10)
	if err != nil {
		s.log.ErrorContext(ctx, "list audit", "error", err)
	}
	rows := make([]webui.AuditRow, 0, len(audit))
	for _, e := range audit {
		actor := "system"
		if e.ActorUserID != nil {
			actor = shortID(e.ActorUserID.String())
		}
		target := e.TargetID
		if len(target) > 8 {
			target = shortID(target)
		}
		rows = append(rows, webui.AuditRow{
			Time:   e.OccurredAt.UTC().Format("02 Jan 15:04:05"),
			Action: e.Action,
			Actor:  actor,
			Target: target,
			IP:     e.IP,
		})
	}
	data := webui.DashboardData{
		BaseData:  s.baseData(w, r, "Overview", "dashboard"),
		Status:    s.status(r.Context()),
		Audit:     rows,
		UserCount: len(users),
	}
	if s.events != nil {
		if st, sErr := s.events.Stats(ctx); sErr == nil {
			v := eventStatsView(st)
			data.EventStats = &v
		} else {
			s.log.ErrorContext(ctx, "dashboard event stats", "error", sErr)
		}
	}
	if s.consistency != nil {
		if discs, dErr := s.consistency.ListOpenDiscrepancies(ctx, consoleListLimit); dErr == nil {
			data.OpenDiscrepancy = len(discs)
			data.HasConsoleStats = true
		} else {
			s.log.ErrorContext(ctx, "dashboard discrepancy stats", "error", dErr)
		}
	}
	s.renderPage(w, r, http.StatusOK, webui.DashboardPage(data))
}

func (s *Server) statusPartial(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := renderComponent(r.Context(), w, webui.StatusPartial(s.status(r.Context()))); err != nil {
		s.log.ErrorContext(r.Context(), "render status partial", "error", err)
		http.Error(w, "render error", http.StatusInternalServerError)
	}
}

func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	session, _ := auth.SessionFrom(r.Context())
	data := webui.SettingsData{
		BaseData:         s.baseData(w, r, "Settings", "settings"),
		SessionStarted:   session.CreatedAt.UTC().Format("02 Jan 2006 15:04 UTC"),
		SessionExpires:   session.ExpiresAt.UTC().Format("02 Jan 2006 15:04 UTC"),
		SessionUserAgent: session.UserAgent,
	}
	s.renderPage(w, r, http.StatusOK, webui.SettingsPage(data))
}

// --- user administration ---

func (s *Server) usersPage(w http.ResponseWriter, r *http.Request) {
	s.renderUsers(w, r, http.StatusOK, "")
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.UserFrom(r.Context())
	if err := r.ParseForm(); err != nil {
		s.renderUsers(w, r, http.StatusBadRequest, "Could not read the form.")
		return
	}
	_, err := s.auth.CreateUser(r.Context(), actor,
		r.PostFormValue("email"),
		r.PostFormValue("display_name"),
		r.PostFormValue("password"),
		domain.Role(r.PostFormValue("role")),
		s.requestMeta(r),
	)
	switch {
	case err == nil:
		http.Redirect(w, r, "/users?flash=created", http.StatusSeeOther)
	case errors.Is(err, auth.ErrForbidden):
		s.renderError(w, r, http.StatusForbidden, "You are not allowed to create that account.")
	case errors.Is(err, auth.ErrInvalidEmail), errors.Is(err, auth.ErrInvalidRole),
		errors.Is(err, auth.ErrPasswordTooShort), errors.Is(err, auth.ErrPasswordTooLong),
		errors.Is(err, auth.ErrPasswordTooWeak):
		s.renderUsers(w, r, http.StatusBadRequest, err.Error())
	default:
		s.log.ErrorContext(r.Context(), "create user", "error", err)
		s.renderUsers(w, r, http.StatusInternalServerError, "Could not create the account.")
	}
}

func (s *Server) setUserActive(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.UserFrom(r.Context())
	id, err := uuid.Parse(strings.TrimSpace(chi.URLParam(r, "id")))
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "Invalid account identifier.")
		return
	}
	active := r.PostFormValue("active") == "true"
	err = s.auth.SetUserActive(r.Context(), actor, id, active, s.requestMeta(r))
	switch {
	case err == nil:
		flash := "disabled"
		if active {
			flash = "enabled"
		}
		http.Redirect(w, r, "/users?flash="+flash, http.StatusSeeOther)
	case errors.Is(err, auth.ErrForbidden):
		s.renderError(w, r, http.StatusForbidden, "You are not allowed to change that account.")
	case errors.Is(err, auth.ErrLastOwner):
		s.renderUsers(w, r, http.StatusBadRequest, "The last active owner cannot be disabled.")
	case errors.Is(err, auth.ErrSelfModification):
		s.renderUsers(w, r, http.StatusBadRequest, "You cannot disable your own account.")
	case errors.Is(err, storage.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound, "Account not found.")
	default:
		s.log.ErrorContext(r.Context(), "set user active", "error", err)
		s.renderUsers(w, r, http.StatusInternalServerError, "Could not update the account.")
	}
}

func (s *Server) renderUsers(w http.ResponseWriter, r *http.Request, status int, errMsg string) {
	users, err := s.auth.ListUsers(r.Context())
	if err != nil {
		s.log.ErrorContext(r.Context(), "list users", "error", err)
	}
	current, _ := auth.UserFrom(r.Context())
	rows := make([]webui.UserRow, 0, len(users))
	for _, u := range users {
		last := "never"
		if u.LastLoginAt != nil {
			last = u.LastLoginAt.UTC().Format("02 Jan 15:04")
		}
		rows = append(rows, webui.UserRow{
			ID:          u.ID.String(),
			Email:       u.Email,
			DisplayName: u.DisplayName,
			Role:        string(u.Role),
			Active:      u.IsActive,
			LastLogin:   last,
			IsSelf:      u.ID == current.ID,
		})
	}
	data := webui.UsersData{
		BaseData: s.baseData(w, r, "Users", "users"),
		Users:    rows,
		IsOwner:  current.Role == domain.RoleOwner,
	}
	data.Error = errMsg
	data.Flash = flashMessage(r.URL.Query().Get("flash"))
	s.renderPage(w, r, status, webui.UsersPage(data))
}

// --- errors ---

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	s.renderError(w, r, http.StatusNotFound, "The page you requested does not exist.")
}

func (s *Server) methodNotAllowed(w http.ResponseWriter, r *http.Request) {
	s.renderError(w, r, http.StatusMethodNotAllowed, "That method is not allowed for this page.")
}

func (s *Server) renderError(w http.ResponseWriter, r *http.Request, status int, message string) {
	data := webui.ErrorData{
		BaseData: s.baseData(w, r, http.StatusText(status), ""),
		Code:     status,
		Message:  message,
	}
	s.renderPage(w, r, status, webui.ErrorPage(data))
}

// --- helpers ---

func (s *Server) renderPage(w http.ResponseWriter, r *http.Request, status int, component templ.Component) {
	var buf bytes.Buffer
	if err := component.Render(r.Context(), &buf); err != nil {
		s.log.ErrorContext(r.Context(), "render page", "error", err)
		http.Error(w, "render error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if _, err := w.Write(buf.Bytes()); err != nil {
		s.log.ErrorContext(r.Context(), "write page", "error", err)
	}
}

func (s *Server) baseData(w http.ResponseWriter, r *http.Request, title, active string) webui.BaseData {
	b := webui.BaseData{
		Title:   title,
		Active:  active,
		Version: s.version,
		Env:     s.cfg.Env,
		CSRF:    s.csrfToken(w, r),
	}
	if user, ok := auth.UserFrom(r.Context()); ok {
		u := user
		b.User = &u
		b.CanManageUsers = user.Role.CanManageUsers()
	}
	return b
}

// csrfToken mints a session-bound token and sets the double-submit cookie.
func (s *Server) csrfToken(w http.ResponseWriter, r *http.Request) string {
	sessionID := ""
	if session, ok := auth.SessionFrom(r.Context()); ok {
		sessionID = session.ID.String()
	}
	token, err := s.auth.NewCSRFToken(sessionID)
	if err != nil {
		s.log.ErrorContext(r.Context(), "mint csrf token", "error", err)
		return ""
	}
	http.SetCookie(w, s.auth.CSRFCookie(token))
	return token
}

func (s *Server) requestMeta(r *http.Request) auth.RequestMeta {
	return auth.RequestMeta{
		IP:        clientIP(r, s.cfg),
		UserAgent: r.UserAgent(),
		RequestID: observability.RequestID(r.Context()),
	}
}

func (s *Server) status(ctx context.Context) webui.StatusView {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	start := time.Now()
	err := s.store.Ping(ctx)
	latency := float64(time.Since(start).Microseconds()) / 1000
	return webui.StatusView{
		Healthy:   err == nil,
		LatencyMS: latency,
		Uptime:    time.Since(s.started).Round(time.Second).String(),
		Version:   s.version,
		CheckedAt: time.Now(),
	}
}

func clientIP(r *http.Request, cfg config.Config) string {
	return observability.ClientIP(r, cfg.HTTP.TrustedProxies)
}

func safeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.Contains(next, "\\") {
		return ""
	}
	return next
}

func flashMessage(code string) string {
	switch code {
	case "created":
		return "User created."
	case "enabled":
		return "User enabled."
	case "disabled":
		return "User disabled."
	case "instance-created":
		return "n8n instance saved."
	case "instance-deleted":
		return "n8n instance removed."
	case "instance-synced":
		return "Sync complete."
	case "instance-tested":
		return "Connection OK."
	case "instance-test-failed":
		return "Connection check failed; see the status below."
	case "contract-created":
		return "Contract created."
	case "contract-updated":
		return "New contract version saved."
	case "contract-deleted":
		return "Contract deleted."
	case "contract-run-passed":
		return "Contract run passed."
	case "contract-run-failed":
		return "Contract run failed; see rule results below."
	case "event-reprocessed":
		return "Dead-letter event requeued for processing."
	case "recovery-plan-created":
		return "Recovery plan created. Review and approve it before execution."
	case "recovery-plan-approved":
		return "Recovery plan approved."
	case "recovery-attempt-succeeded":
		return "Recovery action succeeded and postcondition verification passed."
	case "recovery-attempt-failed":
		return "Recovery action recorded as failed; review attempt history below."
	case "recovery-attempt-recorded":
		return "Recovery request resolved to an existing durable attempt; review attempt history below."
	case "reconcile-verified":
		return "Reconciliation finished: external state verified."
	case "reconcile-mismatch":
		return "Reconciliation finished: mismatch recorded; operation state was not changed."
	case "reconcile-inconclusive":
		return "Reconciliation finished: inconclusive; operation state was not changed."
	case "reconcile-unavailable":
		return "Reconciliation finished: unavailable; operation state was not changed."
	case "scan-complete":
		return "Bounded drift scan completed against persisted operations and discrepancies."
	default:
		return ""
	}
}

func shortID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:8]
}

func writeJSON(w http.ResponseWriter, status int, body map[string]any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		_, _ = fmt.Fprintln(w, `{"status":"error"}`)
	}
}
