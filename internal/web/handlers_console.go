package web

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/auth"
	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/events"
	"github.com/Aparnap2/flowguard/internal/observability"
	"github.com/Aparnap2/flowguard/internal/storage"
	webui "github.com/Aparnap2/flowguard/web/templates"
)

const consoleListLimit = 50

// --- Event Inbox ---

func (s *Server) eventsPage(w http.ResponseWriter, r *http.Request) {
	if s.events == nil {
		s.renderError(w, r, http.StatusServiceUnavailable, "Event Inbox is not configured.")
		return
	}
	statusFilter := r.URL.Query().Get("status")
	var filter domain.EventStatus
	if statusFilter != "" {
		candidate := domain.EventStatus(statusFilter)
		if !candidate.Valid() {
			statusFilter = ""
		} else {
			filter = candidate
		}
	}

	stats, err := s.events.Stats(r.Context())
	if err != nil {
		s.log.ErrorContext(r.Context(), "load event stats", "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not load event statistics.")
		return
	}
	list, err := s.events.List(r.Context(), filter, consoleListLimit)
	if err != nil {
		s.log.ErrorContext(r.Context(), "list events", "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not load events.")
		return
	}

	rows := make([]webui.EventRow, 0, len(list))
	for _, e := range list {
		rows = append(rows, webui.EventRow{
			ID:            e.ID.String(),
			Source:        e.Source,
			InstanceID:    e.SourceInstanceID,
			SourceEventID: e.SourceEventID,
			EventType:     e.EventType,
			WorkflowID:    e.WorkflowExternalID,
			ExecutionID:   e.ExecutionExternalID,
			Status:        string(e.Status),
			StatusClass:   eventStatusClass(e.Status),
			Attempts:      e.Attempts,
			MaxAttempts:   e.MaxAttempts,
			NextAttemptAt: e.NextAttemptAt.UTC().Format(time.RFC3339),
			LastError:     truncateText(e.LastError, 160),
			ReceivedAt:    e.ReceivedAt.UTC().Format(time.RFC3339),
			CanReprocess:  e.Status == domain.EventStatusDeadLetter,
		})
	}

	canReprocess := false
	if u, ok := auth.UserFrom(r.Context()); ok {
		canReprocess = u.Role == domain.RoleOwner || u.Role == domain.RoleAdmin
	}

	data := webui.EventsData{
		BaseData:     s.baseData(w, r, "Event Inbox", "events"),
		Stats:        eventStatsView(stats),
		Events:       rows,
		StatusFilter: statusFilter,
		CanReprocess: canReprocess,
	}
	s.renderPage(w, r, http.StatusOK, webui.EventsPage(data))
}

func (s *Server) reprocessEvent(w http.ResponseWriter, r *http.Request) {
	if s.events == nil {
		s.renderError(w, r, http.StatusServiceUnavailable, "Event Inbox is not configured.")
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "Event not found.")
		return
	}
	actor := events.Actor{IP: clientIP(r, s.cfg), RequestID: observability.RequestID(r.Context())}
	if u, ok := auth.UserFrom(r.Context()); ok {
		uid := u.ID
		actor.UserID = &uid
	}
	if _, err := s.events.Reprocess(r.Context(), actor, id); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			s.renderError(w, r, http.StatusNotFound, "Dead-letter event not found.")
			return
		}
		s.log.ErrorContext(r.Context(), "reprocess event", "event_id", id, "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not reprocess event.")
		return
	}
	http.Redirect(w, r, "/events?flash=event-reprocessed", http.StatusSeeOther)
}

// --- Business Operations Explorer ---

func (s *Server) operationsPage(w http.ResponseWriter, r *http.Request) {
	if s.operations == nil {
		s.renderError(w, r, http.StatusServiceUnavailable, "Operations Explorer is not configured.")
		return
	}
	stateFilter := r.URL.Query().Get("state")
	var filter domain.OperationState
	if stateFilter != "" {
		candidate := domain.OperationState(stateFilter)
		if !candidate.Valid() {
			stateFilter = ""
		} else {
			filter = candidate
		}
	}

	query := strings.TrimSpace(r.URL.Query().Get("q"))
	qLower := strings.ToLower(query)
	typeFilter := strings.TrimSpace(r.URL.Query().Get("type"))
	fromEdge := strings.TrimSpace(r.URL.Query().Get("from"))
	toEdge := strings.TrimSpace(r.URL.Query().Get("to"))

	var ops []domain.BusinessOperation
	if fromEdge != "" && toEdge != "" {
		edgeStore, ok := s.process.(interface {
			ListOperationIDsByTransition(context.Context, string, string) ([]uuid.UUID, error)
		})
		if ok {
			ids, eErr := edgeStore.ListOperationIDsByTransition(r.Context(), fromEdge, toEdge)
			if eErr != nil {
				s.log.ErrorContext(r.Context(), "filter operations by transition", "from", fromEdge, "to", toEdge, "error", eErr)
				s.renderError(w, r, http.StatusInternalServerError, "Could not filter operations by transition.")
				return
			}
			for _, id := range ids {
				detail, gErr := s.operations.Get(r.Context(), id)
				if gErr != nil {
					if errors.Is(gErr, storage.ErrNotFound) {
						continue
					}
					s.log.ErrorContext(r.Context(), "load edge-filtered operation", "operation_id", id, "error", gErr)
					s.renderError(w, r, http.StatusInternalServerError, "Could not load filtered operations.")
					return
				}
				if filter != "" && detail.Operation.State != filter {
					continue
				}
				ops = append(ops, detail.Operation)
				if len(ops) >= consoleListLimit {
					break
				}
			}
		}
	} else {
		var err error
		ops, err = s.operations.List(r.Context(), filter, consoleListLimit)
		if err != nil {
			s.log.ErrorContext(r.Context(), "list operations", "error", err)
			s.renderError(w, r, http.StatusInternalServerError, "Could not load operations.")
			return
		}
	}
	rows := make([]webui.OperationListRow, 0, len(ops))
	for _, op := range ops {
		if typeFilter != "" && op.OperationType != typeFilter {
			continue
		}
		if qLower != "" {
			matches := strings.Contains(strings.ToLower(op.BusinessKey), qLower) ||
				strings.Contains(strings.ToLower(op.OperationType), qLower) ||
				strings.Contains(strings.ToLower(op.ID.String()), qLower)
			if !matches {
				continue
			}
		}
		rows = append(rows, operationListRow(op))
	}
	data := webui.OperationsData{
		BaseData:    s.baseData(w, r, "Operations Explorer", "operations"),
		Operations:  rows,
		StateFilter: stateFilter,
		Query:       query,
	}
	s.renderPage(w, r, http.StatusOK, webui.OperationsPage(data))
}

func (s *Server) operationDetailPage(w http.ResponseWriter, r *http.Request) {
	if s.operations == nil {
		s.renderError(w, r, http.StatusServiceUnavailable, "Operations Explorer is not configured.")
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "Operation not found.")
		return
	}
	detail, err := s.operations.Get(r.Context(), id)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			s.renderError(w, r, http.StatusNotFound, "Operation not found.")
			return
		}
		s.log.ErrorContext(r.Context(), "load operation detail", "operation_id", id, "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not load operation.")
		return
	}

	evRows := make([]webui.OperationEventRow, 0, len(detail.Events))
	for _, ev := range detail.Events {
		evID := "—"
		if ev.EventInboxID != nil {
			evID = shortID(ev.EventInboxID.String())
		}
		evRows = append(evRows, webui.OperationEventRow{
			EventID:     evID,
			WorkflowID:  emptyDash(ev.WorkflowExternalID),
			ExecutionID: emptyDash(ev.ExecutionExternalID),
			LinkedAt:    ev.LinkedAt.UTC().Format(time.RFC3339),
		})
	}

	cpRows := make([]webui.OperationCheckpointRow, 0, len(detail.Checkpoints))
	for _, cp := range detail.Checkpoints {
		verified := "—"
		if cp.VerifiedAt != nil {
			verified = cp.VerifiedAt.UTC().Format(time.RFC3339)
		}
		cpRows = append(cpRows, webui.OperationCheckpointRow{
			Name:         cp.Name,
			Status:       string(cp.Status),
			StatusClass:  checkpointStatusClass(cp.Status),
			ExternalRef:  emptyDash(cp.ExternalRef),
			ReplaySafety: string(cp.ReplaySafety),
			Evidence:     string(cp.Evidence),
			VerifiedAt:   verified,
		})
	}

	var effRows []webui.ExternalEffectRow
	if s.verification != nil {
		effects, eErr := s.verification.ListByOperation(r.Context(), id)
		if eErr != nil {
			s.log.ErrorContext(r.Context(), "list external effects", "operation_id", id, "error", eErr)
			s.renderError(w, r, http.StatusInternalServerError, "Could not load external effects.")
			return
		}
		effRows = make([]webui.ExternalEffectRow, 0, len(effects))
		for _, ef := range effects {
			lastVer := "never"
			if ef.LastVerifiedAt != nil {
				lastVer = ef.LastVerifiedAt.UTC().Format(time.RFC3339)
			}
			effRows = append(effRows, webui.ExternalEffectRow{
				ID:             shortID(ef.ID.String()),
				CheckpointName: ef.CheckpointName,
				Provider:       ef.Provider,
				EffectType:     ef.EffectType,
				IdempotencyKey: maskKey(ef.IdempotencyKey),
				ExternalRef:    emptyDash(ef.ExternalRef),
				Status:         string(ef.VerificationStatus),
				StatusClass:    verificationStatusClass(ef.VerificationStatus),
				LastVerifiedAt: lastVer,
			})
		}
	}

	var crRows []webui.ConsistencyRunRow
	if s.consistency != nil {
		runs, cErr := s.consistency.ListRuns(r.Context(), id, 20)
		if cErr != nil {
			s.log.ErrorContext(r.Context(), "list consistency runs", "operation_id", id, "error", cErr)
			s.renderError(w, r, http.StatusInternalServerError, "Could not load consistency runs.")
			return
		}
		crRows = make([]webui.ConsistencyRunRow, 0, len(runs))
		for _, cr := range runs {
			crRows = append(crRows, webui.ConsistencyRunRow{
				ID:               shortID(cr.ID.String()),
				Status:           string(cr.Status),
				StatusClass:      consistencyStatusClass(cr.Status),
				EvaluatorVersion: cr.EvaluatorVersion,
				TotalEffects:     cr.TotalEffects,
				ConfirmedCount:   cr.ConfirmedCount,
				DiscrepancyCount: cr.DiscrepancyCount,
				UnknownCount:     cr.UnknownCount,
				Summary:          cr.Summary,
				EvaluatedAt:      cr.EvaluatedAt.UTC().Format(time.RFC3339),
			})
		}
	}

	trRows := buildWaterfallRows(detail.Transitions)

	data := webui.OperationDetailData{
		BaseData:    s.baseData(w, r, detail.Operation.BusinessKey, "operations"),
		Operation:   operationListRow(detail.Operation),
		Events:      evRows,
		Checkpoints: cpRows,
		Effects:     effRows,
		Consistency: crRows,
		Transitions: trRows,
	}
	s.renderPage(w, r, http.StatusOK, webui.OperationDetailPage(data))
}

// --- Consistency Center ---

func (s *Server) consistencyPage(w http.ResponseWriter, r *http.Request) {
	if s.consistency == nil {
		s.renderError(w, r, http.StatusServiceUnavailable, "Consistency Center is not configured.")
		return
	}
	discs, err := s.consistency.ListOpenDiscrepancies(r.Context(), consoleListLimit)
	if err != nil {
		s.log.ErrorContext(r.Context(), "list open discrepancies", "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not load open discrepancies.")
		return
	}
	rows := make([]webui.DiscrepancyRow, 0, len(discs))
	for _, d := range discs {
		rows = append(rows, webui.DiscrepancyRow{
			ID:               shortID(d.ID.String()),
			OperationID:      d.OperationID.String(),
			Provider:         d.Provider,
			Category:         string(d.Category),
			Severity:         string(d.Severity),
			SeverityClass:    severityClass(d.Severity),
			ExpectedSummary:  d.ExpectedSummary,
			ObservedSummary:  d.ObservedSummary,
			EvidenceRefs:     string(d.EvidenceRefs),
			ResolutionStatus: d.ResolutionStatus,
			FirstDetectedAt:  d.FirstDetectedAt.UTC().Format(time.RFC3339),
			LastDetectedAt:   d.LastDetectedAt.UTC().Format(time.RFC3339),
		})
	}
	data := webui.ConsistencyData{
		BaseData:      s.baseData(w, r, "Consistency Center", "consistency"),
		Discrepancies: rows,
	}
	s.renderPage(w, r, http.StatusOK, webui.ConsistencyPage(data))
}

// --- Helpers ---

func eventStatsView(st domain.EventStats) webui.EventStatsView {
	oldest := "none"
	if st.OldestPending != nil {
		oldest = st.OldestPending.UTC().Format(time.RFC3339)
	}
	last := "never"
	if st.LastProcessed != nil {
		last = st.LastProcessed.UTC().Format(time.RFC3339)
	}
	return webui.EventStatsView{
		Received:      st.Received,
		Processing:    st.Processing,
		RetryWait:     st.RetryWait,
		Processed:     st.Processed,
		DeadLetter:    st.DeadLetter,
		OldestPending: oldest,
		LastProcessed: last,
	}
}

func operationListRow(op domain.BusinessOperation) webui.OperationListRow {
	return webui.OperationListRow{
		ID:             op.ID.String(),
		OperationType:  op.OperationType,
		BusinessKey:    op.BusinessKey,
		State:          string(op.State),
		StateClass:     opStateClass(op.State),
		Version:        op.Version,
		OutcomeSummary: emptyDash(op.OutcomeSummary),
		UpdatedAt:      op.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func eventStatusClass(s domain.EventStatus) string {
	switch s {
	case domain.EventStatusProcessed:
		return "pill-ok"
	case domain.EventStatusDeadLetter:
		return "pill-bad"
	case domain.EventStatusRetryWait, domain.EventStatusProcessing:
		return "pill-warn"
	default:
		return "pill-off"
	}
}

func opStateClass(s domain.OperationState) string {
	switch s {
	case domain.OperationStateVerified:
		return "pill-ok"
	case domain.OperationStateFailed, domain.OperationStateRejected:
		return "pill-bad"
	case domain.OperationStateUnknown, domain.OperationStatePartiallyCompleted, domain.OperationStateVerifying:
		return "pill-warn"
	default:
		return "pill-off"
	}
}

func verificationStatusClass(s domain.VerificationStatus) string {
	switch s {
	case domain.VerificationConfirmed:
		return "pill-ok"
	case domain.VerificationAbsent, domain.VerificationConflicting:
		return "pill-bad"
	default:
		return "pill-warn"
	}
}

func consistencyStatusClass(s domain.ConsistencyStatus) string {
	switch s {
	case domain.ConsistencyConsistent:
		return "pill-ok"
	case domain.ConsistencyInconsistent:
		return "pill-bad"
	case domain.ConsistencyPartiallyConsistent, domain.ConsistencyUnknown, domain.ConsistencyPending:
		return "pill-warn"
	default:
		return "pill-off"
	}
}

func severityClass(s domain.DiscrepancySeverity) string {
	switch s {
	case domain.SeverityCritical, domain.SeverityError:
		return "pill-bad"
	case domain.SeverityWarning:
		return "pill-warn"
	default:
		return "pill-off"
	}
}

func truncateText(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func emptyDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func maskKey(k string) string {
	r := []rune(k)
	if len(r) <= 8 {
		return k
	}
	return string(r[:4]) + "…" + string(r[len(r)-4:])
}

// buildWaterfallRows maps persisted state transitions into waterfall span rows
// using only real OccurredAt timestamps (no invented durations).
func buildWaterfallRows(transitions []domain.OperationTransition) []webui.OperationTransitionRow {
	rows := make([]webui.OperationTransitionRow, 0, len(transitions))
	if len(transitions) == 0 {
		return rows
	}
	start := transitions[0].OccurredAt
	end := transitions[len(transitions)-1].OccurredAt
	total := end.Sub(start)

	for i, tr := range transitions {
		var dur time.Duration
		durLabel := "event"
		offsetPct := 0
		widthPct := 4
		if total > 0 {
			offsetPct = int(tr.OccurredAt.Sub(start) * 100 / total)
			if i+1 < len(transitions) {
				dur = transitions[i+1].OccurredAt.Sub(tr.OccurredAt)
				if dur > 0 {
					durLabel = dur.Round(time.Millisecond).String()
					widthPct = int(dur * 100 / total)
				}
			} else {
				durLabel = "current"
			}
			if widthPct < 4 {
				widthPct = 4
			}
			if offsetPct+widthPct > 100 {
				offsetPct = 100 - widthPct
			}
		}
		// Quantize to 5% buckets (0..100) so waterfall bars use pure CSS classes
		// with zero inline style attributes (CSP-safe).
		offsetPct = (offsetPct / 5) * 5
		if offsetPct > 95 {
			offsetPct = 95
		}
		widthPct = ((widthPct + 4) / 5) * 5
		if widthPct < 5 {
			widthPct = 5
		}
		if offsetPct+widthPct > 100 {
			widthPct = 100 - offsetPct
		}
		rows = append(rows, webui.OperationTransitionRow{
			FromState:     emptyDash(tr.FromState),
			ToState:       string(tr.ToState),
			StateClass:    opStateClass(tr.ToState),
			Reason:        tr.Reason,
			Actor:         emptyDash(tr.Actor),
			OccurredAt:    tr.OccurredAt.UTC().Format(time.RFC3339),
			DurationLabel: durLabel,
			OffsetPct:     offsetPct,
			WidthPct:      widthPct,
		})
	}
	return rows
}
