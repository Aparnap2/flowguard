package recovery

import (
	"fmt"

	"github.com/Aparnap2/flowguard/internal/domain"
)

// Classify deterministically maps durable operation evidence to a replay-safety
// classification. Missing, unrecognised, or contradictory evidence always
// resolves to unknown; it never resolves to safe.
func Classify(in ClassificationInput) SafetyAssessment {
	refs := checkpointEvidenceRefs(in.Checkpoints)
	if !in.OperationState.Valid() {
		return SafetyAssessment{
			Safety:       domain.RecoverySafetyUnknown,
			Reason:       "operation state is not recognised",
			EvidenceRefs: refs,
		}
	}
	switch in.OperationState {
	case domain.OperationStateVerified:
		return SafetyAssessment{
			Safety:       domain.RecoverySafetyUnsafe,
			Reason:       "business outcome already verified; replay would duplicate an irreversible effect",
			EvidenceRefs: refs,
		}
	case domain.OperationStateFailed, domain.OperationStateRejected:
		return SafetyAssessment{
			Safety:       domain.RecoverySafetyUnknown,
			Reason:       "operation is in a terminal state without replay evidence",
			EvidenceRefs: refs,
		}
	}
	if !in.ContractValid {
		return SafetyAssessment{
			Safety:       domain.RecoverySafetyUnknown,
			Reason:       "operation contract version is invalid or unavailable",
			EvidenceRefs: refs,
		}
	}
	if len(in.Checkpoints) == 0 {
		if in.OperationState == domain.OperationStateReceived || in.OperationState == domain.OperationStateValidating {
			return SafetyAssessment{
				Safety:       domain.RecoverySafetySafe,
				Reason:       "no side effects started",
				EvidenceRefs: refs,
			}
		}
		return SafetyAssessment{
			Safety:       domain.RecoverySafetyUnknown,
			Reason:       "no checkpoint evidence; external state unconfirmed",
			EvidenceRefs: refs,
		}
	}

	var completed, failed, pending, unknownStatus int
	var safeEffects, conditionalEffects, unsafeEffects, unknownSafety, missingEvidence int
	for _, cp := range in.Checkpoints {
		switch cp.Status {
		case domain.CheckpointCompleted:
			completed++
		case domain.CheckpointFailed:
			failed++
		case domain.CheckpointPending:
			pending++
		case domain.CheckpointUnknown:
			unknownStatus++
		default:
			return SafetyAssessment{
				Safety:       domain.RecoverySafetyUnknown,
				Reason:       fmt.Sprintf("checkpoint %q has an unrecognised status", cp.Name),
				EvidenceRefs: refs,
			}
		}
		if cp.Status != domain.CheckpointCompleted && cp.Status != domain.CheckpointFailed {
			continue
		}
		if !cp.ReplaySafety.Valid() {
			unknownSafety++
			continue
		}
		switch domain.RecoverySafety(cp.ReplaySafety) {
		case domain.RecoverySafetySafe:
			safeEffects++
		case domain.RecoverySafetyConditional:
			conditionalEffects++
		case domain.RecoverySafetyUnsafe:
			unsafeEffects++
		case domain.RecoverySafetyUnknown:
			unknownSafety++
		}
		if !hasEvidence(cp.Evidence) {
			missingEvidence++
		}
	}

	// Ordering is intentional: ambiguous and missing evidence is checked before
	// any "safe" conclusion; irreversible effects are checked before the
	// weaker conditional classification.
	switch {
	case unknownStatus > 0:
		return SafetyAssessment{
			Safety:       domain.RecoverySafetyUnknown,
			Reason:       fmt.Sprintf("%d checkpoint(s) report an unknown external outcome", unknownStatus),
			EvidenceRefs: refs,
		}
	case unknownSafety > 0:
		return SafetyAssessment{
			Safety:       domain.RecoverySafetyUnknown,
			Reason:       fmt.Sprintf("%d executed checkpoint(s) have no replay-safety evidence", unknownSafety),
			EvidenceRefs: refs,
		}
	case missingEvidence > 0:
		return SafetyAssessment{
			Safety:       domain.RecoverySafetyUnknown,
			Reason:       fmt.Sprintf("%d executed checkpoint(s) are missing evidence", missingEvidence),
			EvidenceRefs: refs,
		}
	case unsafeEffects > 0:
		return SafetyAssessment{
			Safety:       domain.RecoverySafetyUnsafe,
			Reason:       fmt.Sprintf("%d irreversible side effect(s) already confirmed", unsafeEffects),
			EvidenceRefs: refs,
		}
	case conditionalEffects > 0:
		return SafetyAssessment{
			Safety:       domain.RecoverySafetyConditional,
			Reason:       fmt.Sprintf("%d side effect(s) require verified idempotency before replay", conditionalEffects),
			EvidenceRefs: refs,
		}
	case completed == 0 && failed == 0:
		return SafetyAssessment{
			Safety:       domain.RecoverySafetySafe,
			Reason:       fmt.Sprintf("no side effects started; %d checkpoint(s) pending", pending),
			EvidenceRefs: refs,
		}
	default:
		return SafetyAssessment{
			Safety:       domain.RecoverySafetySafe,
			Reason:       fmt.Sprintf("%d recorded side effect(s) are safely replayable", safeEffects),
			EvidenceRefs: refs,
		}
	}
}
