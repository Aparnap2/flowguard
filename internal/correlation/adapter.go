// Package correlation bridges durable inbound events (internal/events) and
// n8n execution lifecycle notifications into BusinessOperations
// (internal/operation). Technical execution success never implies verified
// business completion.
package correlation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/events"
	"github.com/Aparnap2/flowguard/internal/operation"
	"github.com/Aparnap2/flowguard/internal/storage"
)

// Supported n8n execution lifecycle event types.
const (
	EventExecutionStarted   = "execution.started"
	EventExecutionSucceeded = "execution.succeeded"
	EventExecutionFailed    = "execution.failed"
	EventExecutionCancelled = "execution.cancelled"
	EventExecutionTimeout   = "execution.timeout"
	EventExecutionUnknown   = "execution.unknown"
)

// OperationService is the operation surface required by Adapter.
type OperationService interface {
	OpenOrGet(ctx context.Context, in operation.OpenInput) (domain.BusinessOperation, bool, error)
	Transition(ctx context.Context, in operation.TransitionInput) (domain.BusinessOperation, error)
	LinkEvent(ctx context.Context, in operation.LinkEventInput) error
	RecordCheckpoint(ctx context.Context, in operation.CheckpointInput) (domain.OperationCheckpoint, error)
}

// Adapter implements events.Processor for n8n execution lifecycle events.
type Adapter struct {
	ops OperationService
	log *slog.Logger
}

// NewAdapter constructs a correlation Adapter.
func NewAdapter(ops OperationService, logger *slog.Logger) (*Adapter, error) {
	if ops == nil {
		return nil, errors.New("correlation: operation service is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Adapter{ops: ops, log: logger}, nil
}

type payloadMeta struct {
	BusinessKey   string `json:"business_key"`
	OperationType string `json:"operation_type"`
	Error         string `json:"error"`
	ReplaySafety  string `json:"replay_safety"`
}

// Process correlates one InboundEvent with a BusinessOperation and updates
// technical execution checkpoints without conflating execution success with
// verified business outcomes.
func (a *Adapter) Process(ctx context.Context, evt domain.InboundEvent) error {
	var meta payloadMeta
	if len(evt.Payload) > 0 {
		if err := json.Unmarshal(evt.Payload, &meta); err != nil {
			return events.Permanent(fmt.Errorf("decode event payload: %w", err))
		}
	}

	opType := strings.TrimSpace(meta.OperationType)
	if opType == "" {
		if evt.WorkflowExternalID != "" {
			opType = "n8n.workflow." + evt.WorkflowExternalID
		} else {
			opType = "n8n.execution"
		}
	}
	bizKey := strings.TrimSpace(meta.BusinessKey)
	if bizKey == "" {
		if evt.ExecutionExternalID != "" {
			bizKey = evt.SourceInstanceID + ":" + evt.ExecutionExternalID
		} else {
			bizKey = evt.SourceInstanceID + ":" + evt.SourceEventID
		}
	}

	op, _, err := a.ops.OpenOrGet(ctx, operation.OpenInput{
		OperationType: opType,
		BusinessKey:   bizKey,
		CorrelationID: evt.ID.String(),
		Actor:         "n8n-adapter",
		Reason:        "correlated from " + evt.EventType,
	})
	if err != nil {
		return err
	}

	evtID := evt.ID
	if err := a.ops.LinkEvent(ctx, operation.LinkEventInput{
		OperationID:         op.ID,
		EventInboxID:        &evtID,
		WorkflowExternalID:  evt.WorkflowExternalID,
		ExecutionExternalID: evt.ExecutionExternalID,
	}); err != nil {
		return err
	}

	if evt.ExecutionExternalID != "" {
		cpStatus, ok := executionCheckpointStatus(evt.EventType)
		if !ok {
			return events.Permanent(fmt.Errorf("unsupported event type %q", evt.EventType))
		}
		safety := domain.ReplaySafety(strings.TrimSpace(meta.ReplaySafety))
		if !safety.Valid() {
			safety = domain.ReplaySafetyUnknown
		}
		evidence, _ := json.Marshal(map[string]any{
			"event_type": evt.EventType,
			"source":     evt.Source,
			"error":      meta.Error,
		})
		if _, err := a.ops.RecordCheckpoint(ctx, operation.CheckpointInput{
			OperationID:  op.ID,
			Name:         "n8n_execution:" + evt.ExecutionExternalID,
			Status:       cpStatus,
			ExternalRef:  evt.ExecutionExternalID,
			ReplaySafety: safety,
			Evidence:     evidence,
		}); err != nil {
			return err
		}
	}

	return a.advanceState(ctx, op, evt.EventType, meta.Error)
}

func (a *Adapter) advanceState(ctx context.Context, op domain.BusinessOperation, eventType, errMsg string) error {
	if op.State.IsTerminal() {
		return nil
	}
	switch eventType {
	case EventExecutionStarted:
		if op.State == domain.OperationStateReceived {
			var err error
			op, err = a.transitionIgnoringConflict(ctx, op, domain.OperationStateValidating, "execution started", "")
			if err != nil {
				return err
			}
		}
		if op.State == domain.OperationStateValidating {
			_, err := a.transitionIgnoringConflict(ctx, op, domain.OperationStateProcessing, "execution running", "")
			return err
		}
		return nil

	case EventExecutionSucceeded:
		// Critical invariant: n8n execution success moves the operation to
		// Verifying — NEVER directly to Verified — because technical execution
		// success does not prove the business outcome completed.
		if op.State == domain.OperationStateReceived {
			var err error
			op, err = a.transitionIgnoringConflict(ctx, op, domain.OperationStateValidating, "execution succeeded (fast path)", "")
			if err != nil {
				return err
			}
		}
		if op.State == domain.OperationStateValidating {
			var err error
			op, err = a.transitionIgnoringConflict(ctx, op, domain.OperationStateProcessing, "execution succeeded (fast path)", "")
			if err != nil {
				return err
			}
		}
		if op.State == domain.OperationStateProcessing || op.State == domain.OperationStatePartiallyCompleted || op.State == domain.OperationStateUnknown {
			_, err := a.transitionIgnoringConflict(ctx, op, domain.OperationStateVerifying, "execution succeeded; awaiting business verification", "n8n execution succeeded; business verification pending")
			return err
		}
		return nil

	case EventExecutionFailed, EventExecutionCancelled:
		summary := "n8n execution " + strings.TrimPrefix(eventType, "execution.")
		if errMsg != "" {
			summary += ": " + errMsg
		}
		_, err := a.transitionIgnoringConflict(ctx, op, domain.OperationStateFailed, eventType, summary)
		return err

	case EventExecutionTimeout, EventExecutionUnknown:
		// Ambiguous outcome: never treat timeout/unknown as Failed because an
		// external side effect may have already committed.
		summary := "n8n execution outcome unconfirmed (" + eventType + ")"
		if errMsg != "" {
			summary += ": " + errMsg
		}
		_, err := a.transitionIgnoringConflict(ctx, op, domain.OperationStateUnknown, eventType, summary)
		return err

	default:
		return events.Permanent(fmt.Errorf("unsupported event type %q", eventType))
	}
}

func (a *Adapter) transitionIgnoringConflict(ctx context.Context, op domain.BusinessOperation, to domain.OperationState, reason, summary string) (domain.BusinessOperation, error) {
	if !domain.CanTransition(op.State, to) {
		return op, nil
	}
	next, err := a.ops.Transition(ctx, operation.TransitionInput{
		ID:              op.ID,
		ExpectedState:   op.State,
		ExpectedVersion: op.Version,
		ToState:         to,
		OutcomeSummary:  summary,
		Reason:          reason,
		Actor:           "n8n-adapter",
	})
	if errors.Is(err, storage.ErrOperationConflict) {
		return op, nil
	}
	return next, err
}

func executionCheckpointStatus(eventType string) (domain.CheckpointStatus, bool) {
	switch eventType {
	case EventExecutionStarted:
		return domain.CheckpointPending, true
	case EventExecutionSucceeded:
		return domain.CheckpointCompleted, true
	case EventExecutionFailed, EventExecutionCancelled:
		return domain.CheckpointFailed, true
	case EventExecutionTimeout, EventExecutionUnknown:
		return domain.CheckpointUnknown, true
	default:
		return "", false
	}
}

var _ events.Processor = (*Adapter)(nil)
var _ = uuid.Nil
