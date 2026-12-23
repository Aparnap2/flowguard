package n8n

import "strings"

// ErrorHandlerState honestly classifies whether a workflow has a configured
// Error Workflow in the metadata returned by the n8n public API.
type ErrorHandlerState string

const (
	// ErrorHandlerConfigured means settings.errorWorkflow is non-empty.
	ErrorHandlerConfigured ErrorHandlerState = "configured"
	// ErrorHandlerMissing means settings was returned but errorWorkflow is empty.
	ErrorHandlerMissing ErrorHandlerState = "missing"
	// ErrorHandlerUnknown means the n8n API response did not include settings.
	ErrorHandlerUnknown ErrorHandlerState = "unknown"
)

// WorkflowHealthReport summarizes non-sensitive reliability findings for a
// discovered n8n workflow.
type WorkflowHealthReport struct {
	WorkflowID   ID
	WorkflowName string
	Active       bool
	ErrorHandler ErrorHandlerState
	Finding      string
}

// EvaluateWorkflowHealth inspects workflow metadata for a missing error
// handler without guessing when n8n omits settings.
func EvaluateWorkflowHealth(wf Workflow) WorkflowHealthReport {
	report := WorkflowHealthReport{
		WorkflowID:   wf.ID,
		WorkflowName: wf.Name,
		Active:       wf.Active,
		ErrorHandler: ErrorHandlerUnknown,
	}
	if wf.Settings == nil {
		report.Finding = "settings not exposed by n8n API response"
		return report
	}
	if strings.TrimSpace(wf.Settings.ErrorWorkflow) != "" {
		report.ErrorHandler = ErrorHandlerConfigured
		return report
	}
	report.ErrorHandler = ErrorHandlerMissing
	if wf.Active {
		report.Finding = "active workflow has no configured errorWorkflow"
	} else {
		report.Finding = "inactive workflow has no configured errorWorkflow"
	}
	return report
}

// RetrySignal summarizes retry amplification across a bounded slice of
// discovered execution metadata.
type RetrySignal struct {
	TotalExecutions int
	RetryCount      int
	ErrorCount      int
	RetryRatio      float64
	RetryStorm      bool
}

// EvaluateRetrySignal flags potential retry storms when at least 3 retries are
// observed and retries represent >= 30% of executions in the sample.
func EvaluateRetrySignal(execs []Execution) RetrySignal {
	sig := RetrySignal{TotalExecutions: len(execs)}
	if len(execs) == 0 {
		return sig
	}
	for _, e := range execs {
		if e.RetryOf != nil && strings.TrimSpace(string(*e.RetryOf)) != "" {
			sig.RetryCount++
		}
		if e.Status == ExecutionStatusError || e.Status == ExecutionStatusCrashed {
			sig.ErrorCount++
		}
	}
	sig.RetryRatio = float64(sig.RetryCount) / float64(sig.TotalExecutions)
	sig.RetryStorm = sig.RetryCount >= 3 && sig.RetryRatio >= 0.30
	return sig
}
