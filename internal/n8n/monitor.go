package n8n

import (
	"strings"
	"time"
)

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

// StuckExecutionFinding flags an execution remaining in waiting or running past
// its configured threshold (common with Queue-Mode sub-workflow + Wait hangs).
type StuckExecutionFinding struct {
	ExecutionID ID
	WorkflowID  ID
	Status      ExecutionStatus
	Age         time.Duration
	Threshold   time.Duration
	Reason      string
}

// EvaluateStuckExecutions returns metadata-only findings for executions stuck
// in waiting (> waitingMax) or running (> runningMax). Zero/negative thresholds
// apply safe defaults (1h waiting, 15m running).
func EvaluateStuckExecutions(execs []Execution, now time.Time, waitingMax, runningMax time.Duration) []StuckExecutionFinding {
	if waitingMax <= 0 {
		waitingMax = time.Hour
	}
	if runningMax <= 0 {
		runningMax = 15 * time.Minute
	}
	var out []StuckExecutionFinding
	for _, e := range execs {
		if e.StartedAt == nil {
			continue
		}
		age := now.Sub(*e.StartedAt)
		switch e.Status {
		case ExecutionStatusWaiting:
			if age > waitingMax {
				out = append(out, StuckExecutionFinding{
					ExecutionID: e.ID, WorkflowID: e.WorkflowID, Status: e.Status,
					Age: age, Threshold: waitingMax,
					Reason: "execution stuck in waiting state past threshold",
				})
			}
		case ExecutionStatusRunning:
			if age > runningMax {
				out = append(out, StuckExecutionFinding{
					ExecutionID: e.ID, WorkflowID: e.WorkflowID, Status: e.Status,
					Age: age, Threshold: runningMax,
					Reason: "execution stuck in running state past threshold",
				})
			}
		}
	}
	return out
}

// ClockSkewFinding flags an execution whose StartedAt timestamp lies too far
// in the future relative to FlowGuard's UTC clock (typical of TZ/clock drift
// between n8n-main and n8n-worker containers).
type ClockSkewFinding struct {
	ExecutionID ID
	WorkflowID  ID
	Skew        time.Duration
	Threshold   time.Duration
	Reason      string
}

// EvaluateClockSkew flags executions whose StartedAt exceeds now+maxSkew.
// A zero or negative maxSkew defaults to 2 minutes.
func EvaluateClockSkew(execs []Execution, now time.Time, maxSkew time.Duration) []ClockSkewFinding {
	if maxSkew <= 0 {
		maxSkew = 2 * time.Minute
	}
	var out []ClockSkewFinding
	for _, e := range execs {
		if e.StartedAt == nil {
			continue
		}
		skew := e.StartedAt.Sub(now)
		if skew > maxSkew {
			out = append(out, ClockSkewFinding{
				ExecutionID: e.ID, WorkflowID: e.WorkflowID, Skew: skew, Threshold: maxSkew,
				Reason: "execution startedAt is in the future relative to FlowGuard UTC clock",
			})
		}
	}
	return out
}

// TimingAnomaly flags metadata integrity problems on n8n execution timestamps
// (finished execution missing stoppedAt, or stoppedAt earlier than startedAt).
type TimingAnomaly struct {
	ExecutionID ID
	WorkflowID  ID
	Kind        string
	Reason      string
}

// EvaluateTimingAnomalies inspects execution metadata for missing stoppedAt on
// finished executions and inverted durations (stoppedAt < startedAt).
func EvaluateTimingAnomalies(execs []Execution) []TimingAnomaly {
	var out []TimingAnomaly
	for _, e := range execs {
		if e.Finished && e.StoppedAt == nil {
			out = append(out, TimingAnomaly{
				ExecutionID: e.ID, WorkflowID: e.WorkflowID,
				Kind:   "missing_stopped_at",
				Reason: "finished execution is missing stoppedAt timestamp",
			})
		}
		if e.StartedAt != nil && e.StoppedAt != nil && e.StoppedAt.Before(*e.StartedAt) {
			out = append(out, TimingAnomaly{
				ExecutionID: e.ID, WorkflowID: e.WorkflowID,
				Kind:   "inverted_duration",
				Reason: "execution stoppedAt precedes startedAt",
			})
		}
	}
	return out
}
