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

func TestEvaluateClockSkew(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	future := now.Add(5*time.Hour + 30*time.Minute)
	ok := now.Add(15 * time.Second)
	past := now.Add(-10 * time.Minute)

	findings := EvaluateClockSkew([]Execution{
		{ID: "1", WorkflowID: "wf-tz", StartedAt: &future},
		{ID: "2", WorkflowID: "wf-tz", StartedAt: &ok},
		{ID: "3", WorkflowID: "wf-tz", StartedAt: &past},
	}, now, 0)

	if len(findings) != 1 || findings[0].ExecutionID != "1" {
		t.Fatalf("expected only future-skewed execution 1, got %+v", findings)
	}
}

func TestEvaluateTimingAnomalies(t *testing.T) {
	t0 := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	earlier := t0.Add(-5 * time.Second)
	later := t0.Add(5 * time.Second)

	anomalies := EvaluateTimingAnomalies([]Execution{
		{ID: "1", WorkflowID: "wf-1", Finished: true, StartedAt: &t0, StoppedAt: nil},
		{ID: "2", WorkflowID: "wf-1", Finished: true, StartedAt: &t0, StoppedAt: &earlier},
		{ID: "3", WorkflowID: "wf-1", Finished: true, StartedAt: &t0, StoppedAt: &later},
		{ID: "4", WorkflowID: "wf-1", Finished: false, StartedAt: &t0, StoppedAt: nil},
	})

	if len(anomalies) != 2 {
		t.Fatalf("expected 2 timing anomalies, got %d (%+v)", len(anomalies), anomalies)
	}
	if anomalies[0].Kind != "missing_stopped_at" || anomalies[1].Kind != "inverted_duration" {
		t.Fatalf("unexpected anomaly kinds: %+v", anomalies)
	}
}
