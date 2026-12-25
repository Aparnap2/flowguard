package web

import (
	"net/http"
	"time"

	"github.com/Aparnap2/flowguard/internal/auth"
	"github.com/Aparnap2/flowguard/internal/domain"
	webui "github.com/Aparnap2/flowguard/web/templates"
)

const compDriftListLimit = 50

func (s *Server) compensationsPage(w http.ResponseWriter, r *http.Request) {
	if s.compensations == nil {
		s.renderError(w, r, http.StatusServiceUnavailable, "Compensations view is not configured.")
		return
	}
	contracts, err := s.compensations.ListCompensationContracts(r.Context(), compDriftListLimit)
	if err != nil {
		s.log.ErrorContext(r.Context(), "list compensation contracts", "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not load compensation contracts.")
		return
	}
	plans, err := s.compensations.ListRecentCompensationPlans(r.Context(), compDriftListLimit)
	if err != nil {
		s.log.ErrorContext(r.Context(), "list compensation plans", "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not load compensation plans.")
		return
	}

	cRows := make([]webui.CompensationContractRow, 0, len(contracts))
	for _, c := range contracts {
		cRows = append(cRows, webui.CompensationContractRow{
			Provider:         c.Provider,
			EffectType:       c.EffectType,
			Version:          c.Version,
			ActionName:       c.ActionName,
			Reversible:       c.Reversible,
			RequiresApproval: c.RequiresApproval,
		})
	}
	pRows := make([]webui.CompensationPlanRow, 0, len(plans))
	for _, p := range plans {
		pRows = append(pRows, webui.CompensationPlanRow{
			ID:              shortID(p.ID.String()),
			OperationID:     shortID(p.OperationID.String()),
			OperationHref:   "/operations/" + p.OperationID.String(),
			ContractVersion: p.ContractVersion,
			IdempotencyKey:  truncateText(p.IdempotencyKey, 36),
			Status:          string(p.Status),
			StatusClass:     compStatusClass(p.Status),
			ExpiresAt:       p.ExpiresAt.UTC().Format(time.RFC3339),
			Reason:          truncateText(p.Reason, 100),
		})
	}

	s.renderPage(w, r, http.StatusOK, webui.CompensationsPage(webui.CompensationsData{
		BaseData:  s.baseData(w, r, "Compensations", "compensations"),
		Contracts: cRows,
		Plans:     pRows,
	}))
}

func (s *Server) driftPage(w http.ResponseWriter, r *http.Request) {
	if s.drift == nil {
		s.renderError(w, r, http.StatusServiceUnavailable, "Drift detection is not configured.")
		return
	}
	findings, err := s.drift.ListOpen(r.Context(), compDriftListLimit)
	if err != nil {
		s.log.ErrorContext(r.Context(), "list drift findings", "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not load drift findings.")
		return
	}
	rows := make([]webui.DriftFindingRow, 0, len(findings))
	for _, f := range findings {
		href := ""
		if f.ScopeType == "operation" && f.ScopeID != "" {
			href = "/operations/" + f.ScopeID
		}
		rows = append(rows, webui.DriftFindingRow{
			Kind:          string(f.Kind),
			Severity:      string(f.Severity),
			SeverityClass: severityClass(f.Severity),
			ScopeType:     f.ScopeType,
			ScopeID:       shortID(f.ScopeID),
			ScopeHref:     href,
			Summary:       truncateText(f.Summary, 140),
			Threshold:     f.ThresholdValue,
			Observed:      f.ObservedValue,
			LastDetected:  f.LastDetectedAt.UTC().Format(time.RFC3339),
		})
	}
	canScan := false
	if u, ok := auth.UserFrom(r.Context()); ok {
		canScan = u.Role == domain.RoleOwner || u.Role == domain.RoleAdmin
	}
	s.renderPage(w, r, http.StatusOK, webui.DriftPage(webui.DriftData{
		BaseData: s.baseData(w, r, "Drift Detection", "drift"),
		Findings: rows,
		CanScan:  canScan,
		Flash:    flashMessage(r.URL.Query().Get("flash")),
	}))
}

func (s *Server) runDriftScan(w http.ResponseWriter, r *http.Request) {
	if s.drift == nil {
		s.renderError(w, r, http.StatusServiceUnavailable, "Drift detection is not configured.")
		return
	}
	if _, _, err := s.drift.Scan(r.Context()); err != nil {
		s.log.ErrorContext(r.Context(), "run drift scan", "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not run drift scan.")
		return
	}
	http.Redirect(w, r, "/drift?flash=scan-complete", http.StatusSeeOther)
}

func compStatusClass(s domain.CompensationStatus) string {
	switch s {
	case domain.CompensationCompensated:
		return "pill-ok"
	case domain.CompensationUnknown, domain.CompensationManualReview, domain.CompensationProposed, domain.CompensationApproved, domain.CompensationExecuting:
		return "pill-warn"
	case domain.CompensationFailed, domain.CompensationRefused, domain.CompensationExpired:
		return "pill-bad"
	default:
		return "pill-muted"
	}
}
