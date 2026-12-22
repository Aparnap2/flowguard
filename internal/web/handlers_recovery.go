package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/auth"
	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/observability"
	"github.com/Aparnap2/flowguard/internal/reconciliation"
	"github.com/Aparnap2/flowguard/internal/recovery"
	"github.com/Aparnap2/flowguard/internal/storage"
	webui "github.com/Aparnap2/flowguard/web/templates"
)

const (
	recoveryQueueLimit        = 50
	maxRequestKeyLength       = 200
	maxDisplayedEvidenceRunes = 480
	maxDisplayedTextRunes     = 600
	maxDisplayedRefs          = 12
)

var allOperationStates = []domain.OperationState{
	domain.OperationStateReceived,
	domain.OperationStateValidating,
	domain.OperationStateProcessing,
	domain.OperationStateVerifying,
	domain.OperationStateVerified,
	domain.OperationStateFailed,
	domain.OperationStatePartiallyCompleted,
	domain.OperationStateUnknown,
	domain.OperationStateRejected,
}

// --- Recovery Center queue ---

func (s *Server) recoveryQueuePage(w http.ResponseWriter, r *http.Request) {
	if !s.requireRecovery(w, r) {
		return
	}
	s.renderRecoveryQueue(w, r, http.StatusOK, "")
}

func (s *Server) renderRecoveryQueue(w http.ResponseWriter, r *http.Request, status int, errMsg string) {
	rawState := strings.TrimSpace(r.URL.Query().Get("state"))
	var state domain.OperationState
	if rawState != "" {
		state = domain.OperationState(rawState)
		if !state.Valid() {
			s.renderError(w, r, http.StatusBadRequest, "Invalid operation state filter.")
			return
		}
	}
	items, err := s.queue.ListRecoveryQueue(r.Context(), state, recoveryQueueLimit)
	if err != nil {
		s.log.ErrorContext(r.Context(), "list recovery queue", "error", err)
		status = http.StatusInternalServerError
		if errMsg == "" {
			errMsg = "Could not load the recovery queue."
		}
	}
	rows := make([]webui.RecoveryQueueRow, 0, len(items))
	for _, item := range items {
		rows = append(rows, recoveryQueueRow(item))
	}
	data := webui.RecoveryQueueData{
		BaseData:      s.baseData(w, r, "Recovery Center", "recovery"),
		Items:         rows,
		StateOptions:  recoveryStateOptions(rawState),
		SelectedState: rawState,
		CanManage:     dataRole(r).CanApproveRecovery(),
	}
	data.Error = errMsg
	data.Flash = flashMessage(r.URL.Query().Get("flash"))
	s.renderPage(w, r, status, webui.RecoveryQueuePage(data))
}

func recoveryStateOptions(selected string) []webui.RecoveryStateOption {
	options := make([]webui.RecoveryStateOption, 0, len(allOperationStates)+1)
	options = append(options, webui.RecoveryStateOption{
		Value:    "",
		Label:    "Needs attention (all non-verified)",
		Selected: selected == "",
	})
	for _, state := range allOperationStates {
		options = append(options, webui.RecoveryStateOption{
			Value:    string(state),
			Label:    string(state),
			Selected: selected == string(state),
		})
	}
	return options
}

// --- Recovery Center detail ---

func (s *Server) recoveryDetailPage(w http.ResponseWriter, r *http.Request) {
	if !s.requireRecovery(w, r) {
		return
	}
	id, ok := s.recoveryOperationID(w, r)
	if !ok {
		return
	}
	s.renderRecoveryDetail(w, r, http.StatusOK, id, "", nil)
}

func (s *Server) renderRecoveryDetail(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID, errMsg string, preview *recovery.PlanDecision) {
	opDetail, err := s.operations.Get(r.Context(), id)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			s.renderError(w, r, http.StatusNotFound, "Operation not found.")
			return
		}
		s.log.ErrorContext(r.Context(), "load business operation", "operation_id", id, "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not load the operation.")
		return
	}
	detail, err := s.recovery.GetDetail(r.Context(), id)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			s.renderError(w, r, http.StatusNotFound, "Operation not found.")
			return
		}
		s.log.ErrorContext(r.Context(), "load recovery detail", "operation_id", id, "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not load recovery history.")
		return
	}

	classification := webui.RecoveryClassificationView{
		Available: false,
		Error:     "Classification is unavailable; recovery decisions fail closed.",
	}
	if decision, dErr := s.recovery.DryRun(r.Context(), id); dErr != nil {
		if errors.Is(dErr, storage.ErrNotFound) {
			s.renderError(w, r, http.StatusNotFound, "Operation not found.")
			return
		}
		s.log.WarnContext(r.Context(), "classify operation for recovery detail", "operation_id", id, "error", dErr)
	} else {
		classification = recoveryClassificationView(decision)
	}

	canManage := dataRole(r).CanApproveRecovery()
	plans := make([]webui.RecoveryPlanRow, 0, len(detail.Plans))
	for _, p := range detail.Plans {
		plans = append(plans, recoveryPlanRow(p, canManage))
	}
	attempts := make([]webui.RecoveryAttemptRow, 0, len(detail.Attempts))
	for _, a := range detail.Attempts {
		attempts = append(attempts, recoveryAttemptRow(a))
	}
	recs := make([]webui.RecoveryReconciliationRow, 0, len(detail.Reconciliations))
	for _, rec := range detail.Reconciliations {
		recs = append(recs, recoveryReconciliationRow(rec))
	}
	checkpoints := make([]webui.RecoveryCheckpointRow, 0, len(opDetail.Checkpoints))
	for _, cp := range opDetail.Checkpoints {
		checkpoints = append(checkpoints, recoveryCheckpointRow(cp))
	}
	transitions := make([]webui.RecoveryTransitionRow, 0, len(opDetail.Transitions))
	for _, tr := range opDetail.Transitions {
		transitions = append(transitions, webui.RecoveryTransitionRow{
			FromState:  dashIfEmpty(tr.FromState),
			ToState:    string(tr.ToState),
			Reason:     boundedText(tr.Reason, maxDisplayedTextRunes),
			Actor:      boundedText(tr.Actor, maxDisplayedTextRunes),
			OccurredAt: formatTime(tr.OccurredAt),
		})
	}

	data := webui.RecoveryDetailData{
		BaseData:        s.baseData(w, r, "Recovery · "+detail.Operation.OperationType, "recovery"),
		CanManage:       canManage,
		Operation:       recoveryOperationView(detail.Operation),
		Classification:  classification,
		Checkpoints:     checkpoints,
		Plans:           plans,
		Attempts:        attempts,
		Reconciliations: recs,
		Transitions:     transitions,
	}
	if preview != nil {
		view := recoveryClassificationView(*preview)
		data.Preview = &view
	}
	data.Error = errMsg
	data.Flash = flashMessage(r.URL.Query().Get("flash"))
	s.renderPage(w, r, status, webui.RecoveryDetailPage(data))
}

// --- Recovery actions ---

func (s *Server) recoveryDryRun(w http.ResponseWriter, r *http.Request) {
	if !s.requireRecovery(w, r) {
		return
	}
	id, ok := s.recoveryOperationID(w, r)
	if !ok {
		return
	}
	decision, err := s.recovery.DryRun(r.Context(), id)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			s.renderError(w, r, http.StatusNotFound, "Operation not found.")
			return
		}
		s.log.ErrorContext(r.Context(), "dry-run recovery classification", "operation_id", id, "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not classify the operation.")
		return
	}
	s.renderRecoveryDetail(w, r, http.StatusOK, id, "", &decision)
}

func (s *Server) recoveryCreatePlan(w http.ResponseWriter, r *http.Request) {
	if !s.requireRecovery(w, r) {
		return
	}
	id, ok := s.recoveryOperationID(w, r)
	if !ok {
		return
	}
	_, err := s.recovery.Plan(r.Context(), id, s.recoveryActor(r))
	switch {
	case err == nil:
		//nolint:gosec // G710: id is a parsed UUID and flash is a fixed constant.
		http.Redirect(w, r, "/recovery/"+id.String()+"?flash=recovery-plan-created", http.StatusSeeOther)
	case errors.Is(err, storage.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound, "Operation not found.")
	case errors.Is(err, storage.ErrRecoveryPlanActive):
		s.renderRecoveryDetail(w, r, http.StatusConflict, id, "An active recovery plan already exists for this operation.", nil)
	default:
		s.log.ErrorContext(r.Context(), "create recovery plan", "operation_id", id, "error", err)
		s.renderRecoveryDetail(w, r, http.StatusInternalServerError, id, "Could not create the recovery plan.", nil)
	}
}

func (s *Server) recoveryApprovePlan(w http.ResponseWriter, r *http.Request) {
	if !s.requireRecovery(w, r) {
		return
	}
	opID, planID, ok := s.recoveryOperationAndPlanID(w, r)
	if !ok {
		return
	}
	if _, ok := s.loadRecoveryPlan(w, r, opID, planID); !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderRecoveryDetail(w, r, http.StatusBadRequest, opID, "Could not read the form.", nil)
		return
	}
	expectedVersion, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("expected_version")))
	if err != nil || expectedVersion < 1 {
		s.renderRecoveryDetail(w, r, http.StatusBadRequest, opID, "Expected plan version is required.", nil)
		return
	}
	_, err = s.recovery.Approve(r.Context(), planID, expectedVersion, s.recoveryActor(r))
	switch {
	case err == nil:
		//nolint:gosec // G710: opID is a parsed UUID and flash is a fixed constant.
		http.Redirect(w, r, "/recovery/"+opID.String()+"?flash=recovery-plan-approved", http.StatusSeeOther)
	case errors.Is(err, storage.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound, "Recovery plan not found.")
	case errors.Is(err, recovery.ErrPlanExpired):
		s.renderRecoveryDetail(w, r, http.StatusConflict, opID, "Recovery plan has expired. Create a new plan.", nil)
	case errors.Is(err, recovery.ErrPlanPolicyMismatch):
		s.renderRecoveryDetail(w, r, http.StatusConflict, opID, "Recovery policy changed since this plan was created. Create a new plan.", nil)
	case errors.Is(err, recovery.ErrPlanStale), errors.Is(err, storage.ErrRecoveryPlanConflict):
		s.renderRecoveryDetail(w, r, http.StatusConflict, opID, "Recovery plan is stale; the operation changed after planning. Preview and create a new plan.", nil)
	case errors.Is(err, recovery.ErrInvalidPlanState), errors.Is(err, recovery.ErrPlanNotApproved):
		s.renderRecoveryDetail(w, r, http.StatusConflict, opID, "Recovery plan is not in a state that can be approved.", nil)
	default:
		s.log.ErrorContext(r.Context(), "approve recovery plan", "operation_id", opID, "plan_id", planID, "error", err)
		s.renderRecoveryDetail(w, r, http.StatusInternalServerError, opID, "Could not approve the recovery plan.", nil)
	}
}

func (s *Server) recoveryExecutePlan(w http.ResponseWriter, r *http.Request) {
	if !s.requireRecovery(w, r) {
		return
	}
	opID, planID, ok := s.recoveryOperationAndPlanID(w, r)
	if !ok {
		return
	}
	plan, ok := s.loadRecoveryPlan(w, r, opID, planID)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderRecoveryDetail(w, r, http.StatusBadRequest, opID, "Could not read the form.", nil)
		return
	}
	requestKey := strings.TrimSpace(r.PostFormValue("request_key"))
	if len(requestKey) > maxRequestKeyLength {
		s.renderRecoveryDetail(w, r, http.StatusBadRequest, opID, "Idempotency key is too long (maximum 200 characters).", nil)
		return
	}
	if plan.Safety == domain.RecoverySafetyConditional && requestKey == "" {
		s.renderRecoveryDetail(w, r, http.StatusBadRequest, opID, "An idempotency key is required to execute a conditional recovery plan.", nil)
		return
	}
	attempt, err := s.recovery.Execute(r.Context(), planID, recovery.ExecuteInput{
		RequestKey: requestKey,
		Actor:      s.recoveryActor(r),
	})
	if err != nil {
		status, msg := recoveryActionError(err)
		if status >= http.StatusInternalServerError {
			s.log.ErrorContext(r.Context(), "execute recovery plan", "operation_id", opID, "plan_id", planID, "error", err)
		} else {
			s.log.WarnContext(r.Context(), "recovery plan execution rejected", "operation_id", opID, "plan_id", planID, "error", err)
		}
		if errors.Is(err, storage.ErrNotFound) {
			s.renderError(w, r, http.StatusNotFound, "Operation or recovery plan not found.")
			return
		}
		s.renderRecoveryDetail(w, r, status, opID, msg, nil)
		return
	}
	flash := "recovery-attempt-recorded"
	switch attempt.Status {
	case domain.RecoveryAttemptSucceeded:
		flash = "recovery-attempt-succeeded"
	case domain.RecoveryAttemptFailed, domain.RecoveryAttemptAbandoned:
		flash = "recovery-attempt-failed"
	}
	//nolint:gosec // G710: opID is a parsed UUID and flash is a fixed constant.
	http.Redirect(w, r, "/recovery/"+opID.String()+"?flash="+flash, http.StatusSeeOther)
}

func (s *Server) recoveryReconcile(w http.ResponseWriter, r *http.Request) {
	if !s.requireRecovery(w, r) {
		return
	}
	id, ok := s.recoveryOperationID(w, r)
	if !ok {
		return
	}
	attempt, err := s.reconciliation.Reconcile(r.Context(), id, s.recoveryActor(r))
	if err != nil {
		status, msg := reconciliationActionError(err)
		if status >= http.StatusInternalServerError {
			s.log.ErrorContext(r.Context(), "reconcile operation", "operation_id", id, "error", err)
		} else {
			s.log.WarnContext(r.Context(), "reconciliation rejected", "operation_id", id, "error", err)
		}
		if errors.Is(err, storage.ErrNotFound) {
			s.renderError(w, r, http.StatusNotFound, "Operation not found.")
			return
		}
		s.renderRecoveryDetail(w, r, status, id, msg, nil)
		return
	}
	flash := "reconcile-inconclusive"
	switch attempt.Outcome {
	case domain.ReconciliationVerified:
		flash = "reconcile-verified"
	case domain.ReconciliationMismatch:
		flash = "reconcile-mismatch"
	case domain.ReconciliationUnavailable:
		flash = "reconcile-unavailable"
	}
	//nolint:gosec // G710: id is a parsed UUID and flash is a fixed constant.
	http.Redirect(w, r, "/recovery/"+id.String()+"?flash="+flash, http.StatusSeeOther)
}

// --- recovery helpers ---

func (s *Server) requireRecovery(w http.ResponseWriter, r *http.Request) bool {
	if s.recovery == nil || s.operations == nil || s.reconciliation == nil || s.queue == nil {
		s.renderError(w, r, http.StatusServiceUnavailable, "Recovery Center is not configured.")
		return false
	}
	return true
}

func (s *Server) recoveryOperationID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(strings.TrimSpace(chi.URLParam(r, "operationID")))
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "Operation not found.")
		return uuid.Nil, false
	}
	return id, true
}

func (s *Server) recoveryOperationAndPlanID(w http.ResponseWriter, r *http.Request) (uuid.UUID, uuid.UUID, bool) {
	opID, ok := s.recoveryOperationID(w, r)
	if !ok {
		return uuid.Nil, uuid.Nil, false
	}
	planID, err := uuid.Parse(strings.TrimSpace(chi.URLParam(r, "planID")))
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "Recovery plan not found.")
		return uuid.Nil, uuid.Nil, false
	}
	return opID, planID, true
}

// loadRecoveryPlan verifies that the addressed plan exists and belongs to the
// operation in the route, so a plan ID from another operation cannot be acted
// on through this URL.
func (s *Server) loadRecoveryPlan(w http.ResponseWriter, r *http.Request, opID, planID uuid.UUID) (domain.RecoveryPlan, bool) {
	plan, err := s.recovery.GetPlan(r.Context(), planID)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			s.renderError(w, r, http.StatusNotFound, "Recovery plan not found.")
			return domain.RecoveryPlan{}, false
		}
		s.log.ErrorContext(r.Context(), "load recovery plan", "plan_id", planID, "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not load the recovery plan.")
		return domain.RecoveryPlan{}, false
	}
	if plan.OperationID != opID {
		s.renderError(w, r, http.StatusNotFound, "Recovery plan not found.")
		return domain.RecoveryPlan{}, false
	}
	return plan, true
}

func (s *Server) recoveryActor(r *http.Request) recovery.Actor {
	actor := recovery.Actor{
		IP:        clientIP(r, s.cfg),
		RequestID: observability.RequestID(r.Context()),
	}
	if user, ok := auth.UserFrom(r.Context()); ok {
		id := user.ID
		actor.UserID = &id
		actor.Name = user.Email
	}
	return actor
}

func recoveryActionError(err error) (int, string) {
	switch {
	case errors.Is(err, recovery.ErrIdempotencyKeyRequired):
		return http.StatusBadRequest, "An idempotency key is required to execute a conditional recovery plan."
	case errors.Is(err, recovery.ErrPlanNotApproved):
		return http.StatusConflict, "Recovery plan must be approved before execution."
	case errors.Is(err, recovery.ErrPlanExpired):
		return http.StatusConflict, "Recovery plan has expired. Create a new plan."
	case errors.Is(err, recovery.ErrPlanPolicyMismatch):
		return http.StatusConflict, "Recovery policy changed since this plan was created. Create a new plan."
	case errors.Is(err, recovery.ErrPlanStale), errors.Is(err, storage.ErrRecoveryPlanConflict):
		return http.StatusConflict, "Recovery plan is stale; the operation changed after planning. Preview and create a new plan."
	case errors.Is(err, recovery.ErrInvalidPlanState):
		return http.StatusConflict, "Recovery plan is not in a valid state for this action."
	case errors.Is(err, storage.ErrRecoveryInProgress):
		return http.StatusConflict, "A recovery attempt is already in progress for this operation."
	case errors.Is(err, storage.ErrRecoveryRequestConflict):
		return http.StatusConflict, "That idempotency key was already used for another operation."
	case errors.Is(err, recovery.ErrRetryBudgetExhausted), errors.Is(err, storage.ErrRecoveryBudgetExhausted):
		return http.StatusConflict, "Recovery attempt budget is exhausted for this operation."
	case errors.Is(err, storage.ErrRecoveryLeaseLost):
		return http.StatusConflict, "Recovery attempt lease was lost; no result was recorded."
	case errors.Is(err, recovery.ErrActionNotRegistered):
		return http.StatusUnprocessableEntity, "Recovery action is not registered; replay remains disabled and no side effect was executed."
	case errors.Is(err, recovery.ErrPostconditionFailed):
		return http.StatusUnprocessableEntity, "Recovery action did not pass postcondition verification."
	case errors.Is(err, recovery.ErrActionNotExecutable):
		return http.StatusUnprocessableEntity, "Recovery action cannot be executed for this plan."
	case errors.Is(err, recovery.ErrReconcilerUnavailable):
		return http.StatusServiceUnavailable, "Reconciliation service is unavailable."
	case errors.Is(err, storage.ErrNotFound):
		return http.StatusNotFound, "Operation or recovery plan not found."
	default:
		return http.StatusInternalServerError, "Could not execute the recovery plan."
	}
}

func reconciliationActionError(err error) (int, string) {
	switch {
	case errors.Is(err, reconciliation.ErrNotReconcilable):
		return http.StatusConflict, "Operation is not eligible for reconciliation in its current state."
	case errors.Is(err, reconciliation.ErrReconciliationBackoff):
		return http.StatusConflict, "Reconciliation is in backoff; try again later."
	case errors.Is(err, reconciliation.ErrMaxAttemptsExceeded), errors.Is(err, storage.ErrReconciliationLimit):
		return http.StatusConflict, "Reconciliation attempt limit reached for this operation."
	case errors.Is(err, reconciliation.ErrReconciliationDeadlineExceeded):
		return http.StatusConflict, "Reconciliation deadline exceeded for this operation."
	case errors.Is(err, storage.ErrReconciliationInProgress):
		return http.StatusConflict, "Reconciliation is already in progress for this operation."
	case errors.Is(err, storage.ErrReconciliationLeaseLost):
		return http.StatusConflict, "Reconciliation lease was lost; no outcome was recorded."
	case errors.Is(err, storage.ErrNotFound):
		return http.StatusNotFound, "Operation not found."
	default:
		return http.StatusInternalServerError, "Could not run reconciliation."
	}
}

// --- view projection helpers ---

func recoveryQueueRow(item domain.RecoveryQueueItem) webui.RecoveryQueueRow {
	row := webui.RecoveryQueueRow{
		OperationID:       item.Operation.ID.String(),
		OperationType:     item.Operation.OperationType,
		BusinessKey:       item.Operation.BusinessKey,
		State:             string(item.Operation.State),
		StateClass:        operationStateClass(item.Operation.State),
		Version:           item.Operation.Version,
		CheckpointSummary: checkpointSummaryText(item),
		CheckpointClass:   checkpointSummaryClass(item),
		UpdatedAt:         formatTime(item.Operation.UpdatedAt),
	}
	if item.LatestPlanID != nil {
		row.LatestPlanLabel = string(item.LatestPlanStatus)
		row.LatestPlanClass = recoveryPlanStatusClass(item.LatestPlanStatus)
		row.LatestPlanDetail = string(item.LatestPlanAction) + " · " + shortID(item.LatestPlanID.String())
	}
	if item.LatestAttemptID != nil {
		row.LatestAttemptLabel = string(item.LatestAttemptStatus)
		if item.LatestAttemptErrorClass != "" {
			row.LatestAttemptLabel += " · " + item.LatestAttemptErrorClass
		}
		row.LatestAttemptClass = recoveryAttemptStatusClass(item.LatestAttemptStatus)
		row.LatestAttemptDetail = string(item.LatestAttemptAction) + " · " + shortID(item.LatestAttemptID.String())
	}
	if item.LatestReconciliationID != nil {
		if item.LatestReconciliationOutcome != "" {
			row.LatestReconciliationLabel = string(item.LatestReconciliationOutcome)
			row.LatestReconciliationClass = reconciliationOutcomeClass(item.LatestReconciliationOutcome)
		} else {
			row.LatestReconciliationLabel = string(item.LatestReconciliationStatus)
			row.LatestReconciliationClass = reconciliationStatusClass(item.LatestReconciliationStatus)
		}
		detail := shortID(item.LatestReconciliationID.String())
		if item.LatestReconciliationDetail != "" {
			detail += " · " + boundedText(item.LatestReconciliationDetail, 120)
		}
		row.LatestReconciliationDetail = detail
	}
	return row
}

func recoveryOperationView(op domain.BusinessOperation) webui.RecoveryOperationView {
	closed := "—"
	if op.ClosedAt != nil {
		closed = formatTime(*op.ClosedAt)
	}
	return webui.RecoveryOperationView{
		ID:             op.ID.String(),
		OperationType:  op.OperationType,
		BusinessKey:    op.BusinessKey,
		State:          string(op.State),
		StateClass:     operationStateClass(op.State),
		Version:        op.Version,
		OutcomeSummary: boundedText(op.OutcomeSummary, maxDisplayedTextRunes),
		CorrelationID:  boundedText(op.CorrelationID, maxDisplayedTextRunes),
		OpenedAt:       formatTime(op.OpenedAt),
		ClosedAt:       closed,
		UpdatedAt:      formatTime(op.UpdatedAt),
		CanReconcile:   operationReconcilable(op.State),
	}
}

func recoveryClassificationView(d recovery.PlanDecision) webui.RecoveryClassificationView {
	return webui.RecoveryClassificationView{
		Available:              true,
		Safety:                 string(d.Safety),
		SafetyClass:            recoverySafetyClass(d.Safety),
		Action:                 string(d.Action),
		ActionClass:            recoveryActionClass(d.Action),
		Reason:                 boundedText(d.Reason, maxDisplayedTextRunes),
		Guidance:               recoveryOperatorGuidance(d.Action),
		EvidenceRefs:           boundedList(d.EvidenceRefs, maxDisplayedRefs),
		LastVerifiedCheckpoint: boundedText(d.LastVerifiedCheckpoint, maxDisplayedTextRunes),
		PendingCheckpoints:     boundedList(d.PendingCheckpoints, maxDisplayedRefs),
	}
}

// recoveryOperatorGuidance maps the deterministic planner action to a safe,
// scope-aware next step. It never implies external provider verification or
// guarantees that an executor is registered.
func recoveryOperatorGuidance(action domain.RecoveryAction) string {
	switch action {
	case domain.RecoveryActionResumeFromCheckpoint:
		return "Inspect checkpoints to confirm the resume point. Execution requires an approved, unexpired plan, a registered executor, and postcondition verification."
	case domain.RecoveryActionRetryIdempotentStep:
		return "Inspect the failed checkpoint evidence. Replay requires an approved plan, a registered executor, and postcondition verification; FlowGuard has not independently queried the external provider."
	case domain.RecoveryActionWaitForDependency:
		return "Wait for the dependency to recover, then re-run dry-run. Execution remains blocked while the dependency is unavailable."
	case domain.RecoveryActionRequireHumanApproval:
		return "Review the conditional side effects and evidence. A conditional plan requires explicit approval and a caller-supplied idempotency key."
	case domain.RecoveryActionReconcileExternalState:
		return "Run read-only evidence reconciliation, then verify the external provider directly. Local reconciliation does not prove provider state or business success."
	case domain.RecoveryActionManualIntervention:
		return "Do not replay automatically. Investigate the irreversible or conflicting external effect and resolve it with the external system."
	case domain.RecoveryActionRejectRecovery:
		return "No recovery action is available. Inspect the operation and external systems; any correction must be handled outside FlowGuard."
	default:
		return "Inspect operation history and evidence before taking action. External provider state is not verified by this page."
	}
}

func recoveryCheckpointRow(cp domain.OperationCheckpoint) webui.RecoveryCheckpointRow {
	verified := "—"
	if cp.VerifiedAt != nil {
		verified = formatTime(*cp.VerifiedAt)
	}
	return webui.RecoveryCheckpointRow{
		Name:         cp.Name,
		Status:       string(cp.Status),
		StatusClass:  checkpointStatusClass(cp.Status),
		ReplaySafety: string(cp.ReplaySafety),
		ReplayClass:  replaySafetyClass(cp.ReplaySafety),
		ExternalRef:  boundedText(cp.ExternalRef, maxDisplayedTextRunes),
		Evidence:     boundedEvidence(cp.Evidence),
		VerifiedAt:   verified,
		UpdatedAt:    formatTime(cp.UpdatedAt),
	}
}

func recoveryPlanRow(p domain.RecoveryPlan, canManage bool) webui.RecoveryPlanRow {
	approvedAt := "—"
	if p.ApprovedAt != nil {
		approvedAt = formatTime(*p.ApprovedAt)
	}
	return webui.RecoveryPlanRow{
		ID:                     p.ID.String(),
		Version:                p.Version,
		OperationVersion:       p.OperationVersion,
		Status:                 string(p.Status),
		StatusClass:            recoveryPlanStatusClass(p.Status),
		Safety:                 string(p.Safety),
		SafetyClass:            recoverySafetyClass(p.Safety),
		Action:                 string(p.Action),
		ActionClass:            recoveryActionClass(p.Action),
		DecisionReason:         boundedText(p.DecisionReason, maxDisplayedTextRunes),
		PolicyVersion:          boundedText(p.PolicyVersion, 120),
		ContentHash:            p.ContentHash,
		LastVerifiedCheckpoint: dashIfEmpty(boundedText(p.LastVerifiedCheckpoint, maxDisplayedTextRunes)),
		PendingCheckpoints:     dashIfEmpty(boundedText(strings.Join(p.PendingCheckpoints, ", "), maxDisplayedTextRunes)),
		EvidenceRefs:           dashIfEmpty(boundedText(strings.Join(p.EvidenceRefs, ", "), maxDisplayedTextRunes)),
		CreatedAt:              formatTime(p.CreatedAt),
		ExpiresAt:              formatTime(p.ExpiresAt),
		ApprovedBy:             boundedText(p.ApprovedBy, maxDisplayedTextRunes),
		ApprovedAt:             approvedAt,
		CanApprove:             canManage && p.Status == domain.RecoveryPlanProposed,
		CanExecute:             canManage && p.Status == domain.RecoveryPlanApproved,
		ExecuteRequiresKey:     p.Safety == domain.RecoverySafetyConditional,
	}
}

func recoveryAttemptRow(a domain.RecoveryAttempt) webui.RecoveryAttemptRow {
	planID := "—"
	if a.PlanID != nil {
		planID = shortID(a.PlanID.String())
	}
	completed := "—"
	if a.CompletedAt != nil {
		completed = formatTime(*a.CompletedAt)
	}
	return webui.RecoveryAttemptRow{
		ID:                     a.ID.String(),
		PlanID:                 planID,
		RequestKey:             dashIfEmpty(boundedText(a.RequestKey, 80)),
		SourceOperationVersion: a.SourceOperationVersion,
		PolicyVersion:          boundedText(a.PolicyVersion, 120),
		Safety:                 string(a.Safety),
		SafetyClass:            recoverySafetyClass(a.Safety),
		Action:                 string(a.Action),
		ActionClass:            recoveryActionClass(a.Action),
		Status:                 string(a.Status),
		StatusClass:            recoveryAttemptStatusClass(a.Status),
		ErrorClass:             dashIfEmpty(boundedText(a.ErrorClass, 120)),
		DecisionReason:         boundedText(a.DecisionReason, maxDisplayedTextRunes),
		EvidenceRefs:           dashIfEmpty(boundedText(strings.Join(a.EvidenceRefs, ", "), maxDisplayedTextRunes)),
		Initiator:              dashIfEmpty(boundedText(a.Initiator, maxDisplayedTextRunes)),
		CorrelationID:          dashIfEmpty(boundedText(a.CorrelationID, maxDisplayedTextRunes)),
		StartedAt:              formatTime(a.StartedAt),
		CompletedAt:            completed,
	}
}

func recoveryReconciliationRow(rec domain.ReconciliationAttempt) webui.RecoveryReconciliationRow {
	completed := "—"
	if rec.CompletedAt != nil {
		completed = formatTime(*rec.CompletedAt)
	}
	outcome := string(rec.Outcome)
	outcomeClass := reconciliationOutcomeClass(rec.Outcome)
	if outcome == "" {
		outcome = "pending"
		outcomeClass = "pill-off"
	}
	return webui.RecoveryReconciliationRow{
		ID:           rec.ID.String(),
		Strategy:     boundedText(rec.Strategy, 120),
		Status:       string(rec.Status),
		StatusClass:  reconciliationStatusClass(rec.Status),
		Outcome:      outcome,
		OutcomeClass: outcomeClass,
		Attempt:      rec.Attempt,
		Detail:       dashIfEmpty(boundedText(rec.Detail, maxDisplayedTextRunes)),
		Expected:     boundedEvidence(rec.Expected),
		Observed:     boundedEvidence(rec.Observed),
		StartedAt:    formatTime(rec.StartedAt),
		CompletedAt:  completed,
	}
}

func operationReconcilable(state domain.OperationState) bool {
	switch state {
	case domain.OperationStateUnknown, domain.OperationStatePartiallyCompleted,
		domain.OperationStateProcessing, domain.OperationStateVerifying:
		return true
	}
	return false
}

func checkpointSummaryText(item domain.RecoveryQueueItem) string {
	if item.CheckpointTotal == 0 {
		return "no checkpoints"
	}
	parts := []string{strconv.Itoa(item.CheckpointCompleted) + "/" + strconv.Itoa(item.CheckpointTotal) + " complete"}
	if item.CheckpointFailed > 0 {
		parts = append(parts, strconv.Itoa(item.CheckpointFailed)+" failed")
	}
	if item.CheckpointUnknown > 0 {
		parts = append(parts, strconv.Itoa(item.CheckpointUnknown)+" unknown")
	}
	if item.CheckpointPending > 0 {
		parts = append(parts, strconv.Itoa(item.CheckpointPending)+" pending")
	}
	return strings.Join(parts, ", ")
}

func checkpointSummaryClass(item domain.RecoveryQueueItem) string {
	switch {
	case item.CheckpointTotal > 0 && item.CheckpointCompleted == item.CheckpointTotal:
		return "pill-ok"
	case item.CheckpointFailed > 0 || item.CheckpointUnknown > 0:
		return "pill-bad"
	case item.CheckpointTotal > 0:
		return "pill-warn"
	default:
		return "pill-off"
	}
}

func operationStateClass(state domain.OperationState) string {
	switch state {
	case domain.OperationStateVerified:
		return "pill-ok"
	case domain.OperationStateFailed, domain.OperationStateRejected:
		return "pill-bad"
	case domain.OperationStatePartiallyCompleted, domain.OperationStateUnknown:
		return "pill-warn"
	default:
		return "pill-off"
	}
}

func recoverySafetyClass(s domain.RecoverySafety) string {
	switch s {
	case domain.RecoverySafetySafe:
		return "pill-ok"
	case domain.RecoverySafetyUnsafe:
		return "pill-bad"
	case domain.RecoverySafetyConditional, domain.RecoverySafetyUnknown:
		return "pill-warn"
	default:
		return "pill-off"
	}
}

func recoveryActionClass(a domain.RecoveryAction) string {
	switch a {
	case domain.RecoveryActionRejectRecovery, domain.RecoveryActionManualIntervention:
		return "pill-bad"
	case domain.RecoveryActionReconcileExternalState, domain.RecoveryActionRequireHumanApproval, domain.RecoveryActionWaitForDependency:
		return "pill-warn"
	case domain.RecoveryActionResumeFromCheckpoint, domain.RecoveryActionRetryIdempotentStep:
		return "pill-ok"
	default:
		return "pill-off"
	}
}

func recoveryPlanStatusClass(s domain.RecoveryPlanStatus) string {
	switch s {
	case domain.RecoveryPlanApproved, domain.RecoveryPlanCompleted:
		return "pill-ok"
	case domain.RecoveryPlanFailed, domain.RecoveryPlanRejected:
		return "pill-bad"
	case domain.RecoveryPlanProposed, domain.RecoveryPlanExecuting:
		return "pill-warn"
	default:
		return "pill-off"
	}
}

func recoveryAttemptStatusClass(s domain.RecoveryAttemptStatus) string {
	switch s {
	case domain.RecoveryAttemptSucceeded:
		return "pill-ok"
	case domain.RecoveryAttemptFailed:
		return "pill-bad"
	case domain.RecoveryAttemptStarted, domain.RecoveryAttemptAbandoned:
		return "pill-warn"
	default:
		return "pill-off"
	}
}

func checkpointStatusClass(s domain.CheckpointStatus) string {
	switch s {
	case domain.CheckpointCompleted:
		return "pill-ok"
	case domain.CheckpointFailed:
		return "pill-bad"
	case domain.CheckpointUnknown:
		return "pill-warn"
	default:
		return "pill-off"
	}
}

func replaySafetyClass(s domain.ReplaySafety) string {
	switch s {
	case domain.ReplaySafetySafe:
		return "pill-ok"
	case domain.ReplaySafetyUnsafe:
		return "pill-bad"
	case domain.ReplaySafetyConditional, domain.ReplaySafetyUnknown:
		return "pill-warn"
	default:
		return "pill-off"
	}
}

func reconciliationStatusClass(s domain.ReconciliationAttemptStatus) string {
	switch s {
	case domain.ReconciliationAttemptCompleted:
		return "pill-ok"
	case domain.ReconciliationAttemptFailed:
		return "pill-bad"
	case domain.ReconciliationAttemptStarted:
		return "pill-warn"
	default:
		return "pill-off"
	}
}

func reconciliationOutcomeClass(o domain.ReconciliationOutcome) string {
	switch o {
	case domain.ReconciliationVerified:
		return "pill-ok"
	case domain.ReconciliationMismatch:
		return "pill-bad"
	case domain.ReconciliationInconclusive, domain.ReconciliationUnavailable:
		return "pill-warn"
	default:
		return "pill-off"
	}
}

func dashIfEmpty(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func boundedList(items []string, maxItems int) []string {
	if len(items) == 0 {
		return nil
	}
	limit := len(items)
	truncated := false
	if limit > maxItems {
		limit = maxItems
		truncated = true
	}
	out := make([]string, 0, limit+1)
	for i := 0; i < limit; i++ {
		out = append(out, boundedText(items[i], 160))
	}
	if truncated {
		out = append(out, "… more refs omitted")
	}
	return out
}

func boundedText(s string, max int) string {
	trimmed := strings.TrimSpace(s)
	runes := []rune(trimmed)
	if len(runes) <= max {
		return trimmed
	}
	return string(runes[:max]) + "… (truncated)"
}

// boundedEvidence renders evidence as bounded, escaped JSON with common secret
// keys redacted. It never returns raw internal errors or unbounded payloads.
func boundedEvidence(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "—"
	}
	var value any
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return boundedText(string(trimmed), maxDisplayedEvidenceRunes)
	}
	redacted, err := json.Marshal(redactJSONValue(value))
	if err != nil {
		return "—"
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, redacted, "", "  "); err != nil {
		return boundedText(string(redacted), maxDisplayedEvidenceRunes)
	}
	return boundedText(buf.String(), maxDisplayedEvidenceRunes)
}

func redactJSONValue(v any) any {
	switch value := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(value))
		for key, item := range value {
			if sensitiveEvidenceKey(key) {
				out[key] = "[redacted]"
				continue
			}
			out[key] = redactJSONValue(item)
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = redactJSONValue(item)
		}
		return out
	default:
		return v
	}
}

func sensitiveEvidenceKey(key string) bool {
	lower := strings.ToLower(key)
	for _, marker := range []string{"secret", "password", "passwd", "token", "api_key", "apikey", "authorization", "credential", "private_key"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}
