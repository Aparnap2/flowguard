package n8n

import (
	"testing"
	"time"
)

func TestEvaluateWorkflowHealth(t *testing.T) {
	t.Run("settings omitted is unknown not missing", func(t *testing.T) {
		r := EvaluateWorkflowHealth(Workflow{ID: "wf-1", Name: "orders", Active: true})
		if r.ErrorHandler != ErrorHandlerUnknown {
			t.Fatalf("expected unknown, got %s", r.ErrorHandler)
		}
	})

	t.Run("empty errorWorkflow flags missing", func(t *testing.T) {
		r := EvaluateWorkflowHealth(Workflow{
			ID: "wf-2", Name: "billing", Active: true, Settings: &WorkflowSettings{},
		})
		if r.ErrorHandler != ErrorHandlerMissing {
			t.Fatalf("expected missing, got %s", r.ErrorHandler)
		}
	})

	t.Run("configured errorWorkflow passes", func(t *testing.T) {
		r := EvaluateWorkflowHealth(Workflow{
			ID: "wf-3", Name: "crm", Active: true, Settings: &WorkflowSettings{ErrorWorkflow: "err-wf-1"},
		})
		if r.ErrorHandler != ErrorHandlerConfigured || r.Finding != "" {
			t.Fatalf("expected configured with empty finding, got %+v", r)
		}
	})
}

func TestEvaluateRetrySignal(t *testing.T) {
	orig := ID("100")
	empty := ID("")
	execs := []Execution{
		{ID: "100", Status: ExecutionStatusError},
		{ID: "101", Status: ExecutionStatusError, RetryOf: &orig},
		{ID: "102", Status: ExecutionStatusError, RetryOf: &orig},
		{ID: "103", Status: ExecutionStatusCrashed, RetryOf: &orig},
		{ID: "104", Status: ExecutionStatusSuccess, RetryOf: &empty},
	}
	sig := EvaluateRetrySignal(execs)
	if sig.RetryCount != 3 || sig.ErrorCount != 4 || !sig.RetryStorm {
		t.Fatalf("unexpected retry signal: %+v", sig)
	}
	if emptySig := EvaluateRetrySignal(nil); emptySig.RetryStorm || emptySig.TotalExecutions != 0 {
		t.Fatalf("expected zero signal for empty input, got %+v", emptySig)
	}
}

func TestEvaluateStuckExecutions(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	waitOld := now.Add(-2 * time.Hour)
	waitNew := now.Add(-10 * time.Minute)
	runOld := now.Add(-25 * time.Minute)
	doneOld := now.Add(-3 * time.Hour)

	findings := EvaluateStuckExecutions([]Execution{
		{ID: "1", WorkflowID: "wf-a", Status: ExecutionStatusWaiting, StartedAt: &waitOld},
		{ID: "2", WorkflowID: "wf-a", Status: ExecutionStatusWaiting, StartedAt: &waitNew},
		{ID: "3", WorkflowID: "wf-b", Status: ExecutionStatusRunning, StartedAt: &runOld},
		{ID: "4", WorkflowID: "wf-b", Status: ExecutionStatusSuccess, StartedAt: &doneOld},
		{ID: "5", WorkflowID: "wf-c", Status: ExecutionStatusWaiting, StartedAt: nil},
	}, now, 0, 0)

	if len(findings) != 2 {
		t.Fatalf("expected 2 stuck findings, got %d (%+v)", len(findings), findings)
	}
	if findings[0].ExecutionID != "1" || findings[1].ExecutionID != "3" {
		t.Fatalf("unexpected stuck IDs: %+v", findings)
	}
}
