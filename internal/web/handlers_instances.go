package web

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/auth"
	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/n8n"
	"github.com/Aparnap2/flowguard/internal/observability"
	"github.com/Aparnap2/flowguard/internal/storage"
	webui "github.com/Aparnap2/flowguard/web/templates"
)

// --- n8n instances ---

func (s *Server) instancesPage(w http.ResponseWriter, r *http.Request) {
	if !s.requireN8N(w, r) {
		return
	}
	s.renderInstances(w, r, http.StatusOK, "")
}

func (s *Server) createInstance(w http.ResponseWriter, r *http.Request) {
	if !s.requireN8N(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderInstances(w, r, http.StatusBadRequest, "Could not read the form.")
		return
	}
	_, err := s.n8n.Register(r.Context(), s.n8nActor(r),
		r.PostFormValue("name"), r.PostFormValue("base_url"), r.PostFormValue("api_key"))
	switch {
	case err == nil:
		http.Redirect(w, r, "/instances?flash=instance-created", http.StatusSeeOther)
	case errors.Is(err, n8n.ErrEncryptionUnavailable):
		s.renderInstances(w, r, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, n8n.ErrInvalidName), errors.Is(err, n8n.ErrInvalidInstanceURL),
		errors.Is(err, n8n.ErrInvalidAPIKey):
		s.renderInstances(w, r, http.StatusBadRequest, err.Error())
	case errors.Is(err, n8n.ErrInstanceExists):
		s.renderInstances(w, r, http.StatusConflict, "An instance with that URL already exists.")
	default:
		s.log.ErrorContext(r.Context(), "create n8n instance", "error", err)
		s.renderInstances(w, r, http.StatusInternalServerError, "Could not save the instance.")
	}
}

func (s *Server) testInstance(w http.ResponseWriter, r *http.Request) {
	if !s.requireN8N(w, r) {
		return
	}
	id, ok := s.instanceID(w, r)
	if !ok {
		return
	}
	inst, err := s.n8n.TestConnection(r.Context(), id)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			s.renderError(w, r, http.StatusNotFound, "Instance not found.")
			return
		}
		s.log.ErrorContext(r.Context(), "test n8n instance", "error", err)
		s.renderInstances(w, r, http.StatusInternalServerError, "Could not test the connection.")
		return
	}
	flash := "instance-tested"
	if inst.Status != domain.InstanceStatusConnected {
		flash = "instance-test-failed"
	}
	//nolint:gosec // G710: id is a parsed UUID and flash is a fixed constant.
	http.Redirect(w, r, "/instances/"+id.String()+"?flash="+flash, http.StatusSeeOther)
}

func (s *Server) syncInstance(w http.ResponseWriter, r *http.Request) {
	if !s.requireN8N(w, r) {
		return
	}
	id, ok := s.instanceID(w, r)
	if !ok {
		return
	}
	if _, err := s.n8n.Sync(r.Context(), id); err != nil {
		switch {
		case errors.Is(err, storage.ErrNotFound):
			s.renderError(w, r, http.StatusNotFound, "Instance not found.")
		case errors.Is(err, n8n.ErrSyncIncomplete):
			s.renderInstanceDetail(w, r, http.StatusUnprocessableEntity, id, err.Error())
		default:
			s.log.WarnContext(r.Context(), "sync n8n instance", "error", err)
			s.renderInstanceDetail(w, r, http.StatusBadGateway, id, "Sync failed: "+n8n.SanitizeError(err))
		}
		return
	}
	//nolint:gosec // G710: id is a parsed UUID and the query string is constant.
	http.Redirect(w, r, "/instances/"+id.String()+"?flash=instance-synced", http.StatusSeeOther)
}

func (s *Server) deleteInstance(w http.ResponseWriter, r *http.Request) {
	if !s.requireN8N(w, r) {
		return
	}
	id, ok := s.instanceID(w, r)
	if !ok {
		return
	}
	if err := s.n8n.Delete(r.Context(), s.n8nActor(r), id); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			s.renderError(w, r, http.StatusNotFound, "Instance not found.")
			return
		}
		s.log.ErrorContext(r.Context(), "delete n8n instance", "error", err)
		s.renderInstances(w, r, http.StatusInternalServerError, "Could not remove the instance.")
		return
	}
	http.Redirect(w, r, "/instances?flash=instance-deleted", http.StatusSeeOther)
}

func (s *Server) instanceDetail(w http.ResponseWriter, r *http.Request) {
	if !s.requireN8N(w, r) {
		return
	}
	id, ok := s.instanceID(w, r)
	if !ok {
		return
	}
	s.renderInstanceDetail(w, r, http.StatusOK, id, "")
}

func (s *Server) renderInstances(w http.ResponseWriter, r *http.Request, status int, errMsg string) {
	instances, err := s.n8n.List(r.Context())
	if err != nil {
		s.log.ErrorContext(r.Context(), "list n8n instances", "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not load n8n instances.")
		return
	}
	rows := make([]webui.InstanceRow, 0, len(instances))
	for _, inst := range instances {
		view, vErr := s.n8n.View(r.Context(), inst.ID)
		if vErr != nil {
			s.log.ErrorContext(r.Context(), "load n8n instance view", "instance_id", inst.ID, "error", vErr)
			if errMsg == "" {
				errMsg = "Some instance details could not be loaded."
			}
			rows = append(rows, instanceRow(inst, 0, 0))
			continue
		}
		rows = append(rows, instanceRow(view.Instance, len(view.Workflows), len(view.Executions)))
	}
	data := webui.InstancesData{
		BaseData:  s.baseData(w, r, "n8n instances", "instances"),
		Instances: rows,
		CanManage: dataRole(r).CanManageInstances(),
	}
	data.Error = errMsg
	data.Flash = flashMessage(r.URL.Query().Get("flash"))
	s.renderPage(w, r, status, webui.InstancesPage(data))
}

func (s *Server) renderInstanceDetail(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID, errMsg string) {
	view, err := s.n8n.View(r.Context(), id)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			s.renderError(w, r, http.StatusNotFound, "Instance not found.")
			return
		}
		s.log.ErrorContext(r.Context(), "load n8n instance", "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not load the instance.")
		return
	}
	workflows := make([]webui.WorkflowRow, 0, len(view.Workflows))
	for _, wf := range view.Workflows {
		workflows = append(workflows, webui.WorkflowRow{
			ExternalID: wf.ExternalID,
			Name:       wf.Name,
			Active:     wf.Active,
			Present:    wf.IsPresent,
			Version:    shortVersion(wf.VersionID),
			Updated:    formatTime(wf.ExternalUpdatedAt),
		})
	}
	executions := make([]webui.ExecutionRow, 0, len(view.Executions))
	for i := len(view.Executions) - 1; i >= 0; i-- {
		ex := view.Executions[i]
		executions = append(executions, webui.ExecutionRow{
			ID:          ex.ExternalID,
			WorkflowID:  ex.WorkflowExternalID,
			Status:      ex.Status,
			StatusClass: executionStatusClass(ex.Status),
			Mode:        ex.Mode,
			Started:     formatTime(ex.StartedAt),
			Stopped:     formatTime(ex.StoppedAt),
			Finished:    ex.Finished,
		})
		if len(executions) >= 100 {
			break
		}
	}
	data := webui.InstanceDetailData{
		BaseData:   s.baseData(w, r, view.Instance.Name, "instances"),
		Instance:   instanceRow(view.Instance, len(view.Workflows), len(view.Executions)),
		Workflows:  workflows,
		Executions: executions,
		CanManage:  dataRole(r).CanManageInstances(),
	}
	data.Error = errMsg
	data.Flash = flashMessage(r.URL.Query().Get("flash"))
	s.renderPage(w, r, status, webui.InstanceDetailPage(data))
}

func (s *Server) requireN8N(w http.ResponseWriter, r *http.Request) bool {
	if s.n8n == nil {
		s.renderError(w, r, http.StatusServiceUnavailable, "n8n integration is not configured.")
		return false
	}
	return true
}

func (s *Server) instanceID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(strings.TrimSpace(chi.URLParam(r, "id")))
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "Invalid instance identifier.")
		return uuid.Nil, false
	}
	return id, true
}

func (s *Server) n8nActor(r *http.Request) n8n.Actor {
	actor := n8n.Actor{IP: clientIP(r, s.cfg), RequestID: observability.RequestID(r.Context())}
	if user, ok := auth.UserFrom(r.Context()); ok {
		id := user.ID
		actor.UserID = &id
	}
	return actor
}

func instanceRow(inst domain.N8NInstance, workflows, executions int) webui.InstanceRow {
	row := webui.InstanceRow{
		ID:             inst.ID.String(),
		Name:           inst.Name,
		BaseURL:        inst.BaseURL,
		Status:         string(inst.Status),
		StatusClass:    instanceStatusClass(inst.Status),
		StatusLabel:    instanceStatusLabel(inst.Status),
		LastError:      inst.LastError,
		WorkflowCount:  workflows,
		ExecutionCount: executions,
	}
	if inst.LastCheckedAt != nil {
		row.LastChecked = formatTime(*inst.LastCheckedAt)
	} else {
		row.LastChecked = "never"
	}
	if inst.LastSyncedAt != nil {
		row.LastSynced = formatTime(*inst.LastSyncedAt)
	} else {
		row.LastSynced = "never"
	}
	return row
}

func instanceStatusLabel(status domain.InstanceStatus) string {
	switch status {
	case domain.InstanceStatusConnected:
		return "connected"
	case domain.InstanceStatusAuthFailed:
		return "auth failed"
	case domain.InstanceStatusUnreachable:
		return "unreachable"
	case domain.InstanceStatusIncompatible:
		return "incompatible"
	case domain.InstanceStatusPaused:
		return "paused"
	default:
		return "pending"
	}
}

func instanceStatusClass(status domain.InstanceStatus) string {
	switch status {
	case domain.InstanceStatusConnected:
		return "pill-ok"
	case domain.InstanceStatusPending, domain.InstanceStatusPaused:
		return "pill-warn"
	default:
		return "pill-off"
	}
}

func executionStatusClass(status string) string {
	switch status {
	case "success":
		return "pill-ok"
	case "error", "crashed":
		return "pill-bad"
	case "new", "running", "waiting":
		return "pill-warn"
	default:
		return "pill-off"
	}
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.UTC().Format("02 Jan 15:04:05 UTC")
}

func shortVersion(v string) string {
	if v == "" {
		return "—"
	}
	if len(v) > 12 {
		return v[:12]
	}
	return v
}

func dataRole(r *http.Request) domain.Role {
	if user, ok := auth.UserFrom(r.Context()); ok {
		return user.Role
	}
	return ""
}
