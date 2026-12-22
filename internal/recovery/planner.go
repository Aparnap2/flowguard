package recovery

import (
	"fmt"
	"sort"

	"github.com/Aparnap2/flowguard/internal/domain"
)

// PlanInput is the complete evidence snapshot used for one recovery plan.
type PlanInput struct {
	Operation     domain.BusinessOperation
	Checkpoints   []domain.OperationCheckpoint
	ContractValid bool
	Policy        Policy
}

// Planner builds deterministic recovery decisions. It never mutates state.
type Planner struct {
	policy Policy
}

// NewPlanner validates the policy and returns a Planner.
func NewPlanner(policy Policy) (*Planner, error) {
	if err := policy.Validate(); err != nil {
		return nil, err
	}
	return &Planner{policy: policy}, nil
}

// Policy returns the planner's policy.
func (p *Planner) Policy() Policy { return p.policy }

// Decide computes the safety classification and recovery action for an
// operation snapshot. It is a pure function of its inputs.
func (p *Planner) Decide(in PlanInput) PlanDecision {
	assessment := Classify(ClassificationInput{
		OperationState: in.Operation.State,
		Checkpoints:    in.Checkpoints,
		ContractValid:  in.ContractValid,
	})
	lastVerified, pending, failed := checkpointSummary(in.Checkpoints)
	d := PlanDecision{
		Safety:                 assessment.Safety,
		Reason:                 assessment.Reason,
		EvidenceRefs:           assessment.EvidenceRefs,
		LastVerifiedCheckpoint: lastVerified,
		PendingCheckpoints:     pending,
	}

	if in.Operation.State.IsTerminal() {
		d.Action = domain.RecoveryActionRejectRecovery
		d.Reason = fmt.Sprintf("operation is terminal (%s); recovery is rejected", in.Operation.State)
		return d
	}
	switch assessment.Safety {
	case domain.RecoverySafetyUnsafe:
		d.Action = domain.RecoveryActionManualIntervention
	case domain.RecoverySafetyUnknown:
		d.Action = domain.RecoveryActionReconcileExternalState
	case domain.RecoverySafetyConditional:
		d.Action = domain.RecoveryActionRequireHumanApproval
	case domain.RecoverySafetySafe:
		switch {
		case failed > 0:
			d.Action = domain.RecoveryActionRetryIdempotentStep
		case lastVerified != "":
			d.Action = domain.RecoveryActionResumeFromCheckpoint
		default:
			d.Action = domain.RecoveryActionWaitForDependency
		}
	default:
		// Unclassified values fail closed to read-only reconciliation.
		d.Safety = domain.RecoverySafetyUnknown
		d.Action = domain.RecoveryActionReconcileExternalState
		d.Reason = "unclassified safety; defaulting to read-only reconciliation"
	}
	return d
}

// checkpointSummary returns the last completed checkpoint name, the sorted list
// of pending/failed checkpoint names, and the count of failed checkpoints.
func checkpointSummary(checkpoints []domain.OperationCheckpoint) (lastVerified string, pending []string, failed int) {
	for _, cp := range checkpoints {
		switch cp.Status {
		case domain.CheckpointCompleted:
			lastVerified = cp.Name
		case domain.CheckpointFailed:
			failed++
			pending = append(pending, cp.Name)
		case domain.CheckpointPending:
			pending = append(pending, cp.Name)
		}
	}
	sort.Strings(pending)
	return lastVerified, pending, failed
}
