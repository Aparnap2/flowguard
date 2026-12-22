package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/auth"
	"github.com/Aparnap2/flowguard/internal/contract"
	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/observability"
	"github.com/Aparnap2/flowguard/internal/storage"
	webui "github.com/Aparnap2/flowguard/web/templates"
)

func (s *Server) contractsPage(w http.ResponseWriter, r *http.Request) {
	if !s.requireContracts(w, r) {
		return
	}
	s.renderContracts(w, r, http.StatusOK, "", contract.CreateInput{})
}

func (s *Server) createContract(w http.ResponseWriter, r *http.Request) {
	if !s.requireContracts(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderContracts(w, r, http.StatusBadRequest, "Could not read the form.", contract.CreateInput{})
		return
	}
	in := contract.CreateInput{
		Name:               r.PostFormValue("name"),
		Description:        r.PostFormValue("description"),
		WorkflowExternalID: r.PostFormValue("workflow_external_id"),
		RulesJSON:          r.PostFormValue("rules_json"),
	}
	c, _, err := s.contracts.Create(r.Context(), s.contractActor(r), in)
	switch {
	case err == nil:
		http.Redirect(w, r, "/contracts/"+c.ID.String()+"?flash=contract-created", http.StatusSeeOther)
	case errors.Is(err, contract.ErrInvalidName), errors.Is(err, contract.ErrInvalidRules):
		s.renderContracts(w, r, http.StatusBadRequest, err.Error(), in)
	default:
		s.log.ErrorContext(r.Context(), "create contract", "error", err)
		s.renderContracts(w, r, http.StatusInternalServerError, "Could not save the contract.", in)
	}
}

func (s *Server) contractDetail(w http.ResponseWriter, r *http.Request) {
	if !s.requireContracts(w, r) {
		return
	}
	id, ok := s.contractID(w, r)
	if !ok {
		return
	}
	s.renderContractDetail(w, r, http.StatusOK, id, "", nil, "", "")
}

func (s *Server) updateContract(w http.ResponseWriter, r *http.Request) {
	if !s.requireContracts(w, r) {
		return
	}
	id, ok := s.contractID(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderContractDetail(w, r, http.StatusBadRequest, id, "Could not read the form.", nil, "", "")
		return
	}
	in := contract.UpdateInput{
		ID:                 id,
		Name:               r.PostFormValue("name"),
		Description:        r.PostFormValue("description"),
		WorkflowExternalID: r.PostFormValue("workflow_external_id"),
		RulesJSON:          r.PostFormValue("rules_json"),
	}
	_, _, err := s.contracts.Update(r.Context(), s.contractActor(r), in)
	switch {
	case err == nil:
		//nolint:gosec // G710: id is a parsed UUID and flash is a fixed constant.
		http.Redirect(w, r, "/contracts/"+id.String()+"?flash=contract-updated", http.StatusSeeOther)
	case errors.Is(err, storage.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound, "Contract not found.")
	case errors.Is(err, contract.ErrInvalidName), errors.Is(err, contract.ErrInvalidRules):
		s.renderContractDetail(w, r, http.StatusBadRequest, id, err.Error(), &in, "", "")
	default:
		s.log.ErrorContext(r.Context(), "update contract", "error", err)
		s.renderContractDetail(w, r, http.StatusInternalServerError, id, "Could not update the contract.", &in, "", "")
	}
}

func (s *Server) deleteContract(w http.ResponseWriter, r *http.Request) {
	if !s.requireContracts(w, r) {
		return
	}
	id, ok := s.contractID(w, r)
	if !ok {
		return
	}
	if err := s.contracts.Delete(r.Context(), s.contractActor(r), id); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			s.renderError(w, r, http.StatusNotFound, "Contract not found.")
			return
		}
		s.log.ErrorContext(r.Context(), "delete contract", "error", err)
		s.renderContracts(w, r, http.StatusInternalServerError, "Could not delete the contract.", contract.CreateInput{})
		return
	}
	http.Redirect(w, r, "/contracts?flash=contract-deleted", http.StatusSeeOther)
}

func (s *Server) runContract(w http.ResponseWriter, r *http.Request) {
	if !s.requireContracts(w, r) {
		return
	}
	id, ok := s.contractID(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderContractDetail(w, r, http.StatusBadRequest, id, "Could not read the form.", nil, "", "")
		return
	}
	inputJSON := r.PostFormValue("input_json")
	outputJSON := r.PostFormValue("output_json")
	run, err := s.contracts.Run(r.Context(), s.contractActor(r), id, inputJSON, outputJSON)
	switch {
	case err == nil:
		flash := "contract-run-failed"
		if run.Passed {
			flash = "contract-run-passed"
		}
		//nolint:gosec // G710: id and run.ID are UUIDs and flash is a fixed constant.
		http.Redirect(w, r, "/contracts/"+id.String()+"/runs/"+run.ID.String()+"?flash="+flash, http.StatusSeeOther)
	case errors.Is(err, storage.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound, "Contract not found.")
	case errors.Is(err, contract.ErrInvalidSample), errors.Is(err, contract.ErrInvalidRules):
		s.renderContractDetail(w, r, http.StatusBadRequest, id, err.Error(), nil, inputJSON, outputJSON)
	default:
		s.log.ErrorContext(r.Context(), "run contract", "error", err)
		s.renderContractDetail(w, r, http.StatusInternalServerError, id, "Could not run the contract.", nil, inputJSON, outputJSON)
	}
}

func (s *Server) contractRunDetail(w http.ResponseWriter, r *http.Request) {
	if !s.requireContracts(w, r) {
		return
	}
	contractID, ok := s.contractID(w, r)
	if !ok {
		return
	}
	runID, err := uuid.Parse(chi.URLParam(r, "runID"))
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "Run not found.")
		return
	}
	detail, err := s.contracts.Get(r.Context(), contractID)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			s.renderError(w, r, http.StatusNotFound, "Contract not found.")
			return
		}
		s.log.ErrorContext(r.Context(), "load contract for run", "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not load contract.")
		return
	}
	run, err := s.contracts.GetRun(r.Context(), contractID, runID)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			s.renderError(w, r, http.StatusNotFound, "Run not found.")
			return
		}
		s.log.ErrorContext(r.Context(), "load contract run", "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not load run.")
		return
	}
	results := make([]webui.ContractRuleResultRow, 0, len(run.Results))
	for _, res := range run.Results {
		label, class := "fail", "pill-bad"
		if res.Passed {
			label, class = "pass", "pill-ok"
		}
		details := ""
		if len(res.Details) > 0 && string(res.Details) != "{}" {
			details = string(res.Details)
		}
		results = append(results, webui.ContractRuleResultRow{
			RuleID:      res.RuleID,
			RuleKind:    res.RuleKind,
			Evaluator:   res.Evaluator,
			Passed:      res.Passed,
			StatusLabel: label,
			StatusClass: class,
			Message:     res.Message,
			Details:     details,
		})
	}
	data := webui.ContractRunDetailData{
		BaseData:     s.baseData(w, r, "Run "+shortID(run.ID.String()), "contracts"),
		Contract:     contractRow(detail.Contract, nil),
		Run:          contractRunRow(run),
		Results:      results,
		InputSample:  prettyJSON(run.InputSample),
		OutputSample: prettyJSON(run.OutputSample),
	}
	s.renderPage(w, r, http.StatusOK, webui.ContractRunPage(data))
}

func (s *Server) renderContracts(w http.ResponseWriter, r *http.Request, status int, errMsg string, form contract.CreateInput) {
	items, err := s.contracts.List(r.Context())
	if err != nil {
		s.log.ErrorContext(r.Context(), "list contracts", "error", err)
		if errMsg == "" {
			errMsg = "Could not load contracts."
		}
	}
	rows := make([]webui.ContractRow, 0, len(items))
	for _, item := range items {
		rows = append(rows, contractRow(item.Contract, item.LatestRun))
	}
	data := webui.ContractsData{
		BaseData:  s.baseData(w, r, "Workflow Contracts", "contracts"),
		Contracts: rows,
		CanWrite:  canWriteContracts(r),
		FormName:  form.Name,
		FormDesc:  form.Description,
		FormWfID:  form.WorkflowExternalID,
		FormRules: form.RulesJSON,
	}
	if errMsg != "" {
		data.Error = errMsg
	}
	s.renderPage(w, r, status, webui.ContractsPage(data))
}

func (s *Server) renderContractDetail(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID, errMsg string, editForm *contract.UpdateInput, runInput, runOutput string) {
	detail, err := s.contracts.Get(r.Context(), id)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			s.renderError(w, r, http.StatusNotFound, "Contract not found.")
			return
		}
		s.log.ErrorContext(r.Context(), "load contract detail", "contract_id", id, "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not load contract.")
		return
	}
	prettyRules := prettyJSON(detail.LatestVersion.Rules)
	formName := detail.Contract.Name
	formDesc := detail.Contract.Description
	formWfID := detail.Contract.WorkflowExternalID
	formRules := prettyRules
	if editForm != nil {
		formName = editForm.Name
		formDesc = editForm.Description
		formWfID = editForm.WorkflowExternalID
		formRules = editForm.RulesJSON
	}

	versions := make([]webui.ContractVersionRow, 0, len(detail.Versions))
	for _, v := range detail.Versions {
		versions = append(versions, webui.ContractVersionRow{
			Version:     v.Version,
			ContentHash: shortID(v.ContentHash),
			CreatedAt:   v.CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	runs := make([]webui.ContractRunRow, 0, len(detail.Runs))
	for _, run := range detail.Runs {
		runs = append(runs, contractRunRow(run))
	}

	data := webui.ContractDetailData{
		BaseData:   s.baseData(w, r, detail.Contract.Name, "contracts"),
		Contract:   contractRow(detail.Contract, nil),
		CanWrite:   canWriteContracts(r),
		RulesJSON:  prettyRules,
		FormName:   formName,
		FormDesc:   formDesc,
		FormWfID:   formWfID,
		FormRules:  formRules,
		FormInput:  runInput,
		FormOutput: runOutput,
		Versions:   versions,
		Runs:       runs,
	}
	if errMsg != "" {
		data.Error = errMsg
	}
	s.renderPage(w, r, status, webui.ContractDetailPage(data))
}

func (s *Server) requireContracts(w http.ResponseWriter, r *http.Request) bool {
	if s.contracts == nil {
		s.renderError(w, r, http.StatusServiceUnavailable, "Contract Test Lab is not configured.")
		return false
	}
	return true
}

func (s *Server) contractID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "Contract not found.")
		return uuid.Nil, false
	}
	return id, true
}

func (s *Server) contractActor(r *http.Request) contract.Actor {
	actor := contract.Actor{IP: clientIP(r, s.cfg), RequestID: observability.RequestID(r.Context())}
	if u, ok := auth.UserFrom(r.Context()); ok {
		id := u.ID
		actor.UserID = &id
	}
	return actor
}

func canWriteContracts(r *http.Request) bool {
	u, ok := auth.UserFrom(r.Context())
	return ok && u.Role.CanWriteContracts()
}

func contractRow(c domain.Contract, latestRun *domain.ContractRun) webui.ContractRow {
	row := webui.ContractRow{
		ID:            c.ID.String(),
		Name:          c.Name,
		Description:   c.Description,
		WorkflowID:    c.WorkflowExternalID,
		LatestVersion: c.LatestVersion,
		UpdatedAt:     c.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if latestRun != nil {
		row.LastRunID = latestRun.ID.String()
		row.HasRegression = latestRun.Regression
		if latestRun.Passed {
			row.LastRunLabel = "pass"
			row.LastRunClass = "pill-ok"
		} else {
			row.LastRunLabel = "fail"
			row.LastRunClass = "pill-bad"
		}
	}
	return row
}

func contractRunRow(r domain.ContractRun) webui.ContractRunRow {
	label, class := "fail", "pill-bad"
	if r.Passed {
		label, class = "pass", "pill-ok"
	}
	regFrom := ""
	if r.RegressedFromRunID != nil {
		regFrom = r.RegressedFromRunID.String()
	}
	return webui.ContractRunRow{
		ID:                 r.ID.String(),
		ContractID:         r.ContractID.String(),
		Version:            r.Version,
		Passed:             r.Passed,
		Regression:         r.Regression,
		RegressedFromRunID: regFrom,
		StatusLabel:        label,
		StatusClass:        class,
		Summary:            r.Summary,
		CreatedAt:          r.CreatedAt.UTC().Format(time.RFC3339),
	}
}

func prettyJSON(raw json.RawMessage) string {
	if len(bytes.TrimSpace(raw)) == 0 {
		return "null"
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		return string(raw)
	}
	return buf.String()
}
