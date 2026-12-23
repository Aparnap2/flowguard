package n8n

import "testing"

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
