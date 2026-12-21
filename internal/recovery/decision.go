package recovery

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"

	"github.com/Aparnap2/flowguard/internal/domain"
)

// PlanDecision is the pure, deterministic output of the planner.
type PlanDecision struct {
	Safety                 domain.RecoverySafety
	Action                 domain.RecoveryAction
	Reason                 string
	EvidenceRefs           []string
	LastVerifiedCheckpoint string
	PendingCheckpoints     []string
}

type planContent struct {
	OperationID            string   `json:"operation_id"`
	OperationVersion       int      `json:"operation_version"`
	ContractVersionID      string   `json:"contract_version_id"`
	Safety                 string   `json:"safety"`
	Action                 string   `json:"action"`
	DecisionReason         string   `json:"decision_reason"`
	EvidenceRefs           []string `json:"evidence_refs"`
	PolicyVersion          string   `json:"policy_version"`
	LastVerifiedCheckpoint string   `json:"last_verified_checkpoint"`
	PendingCheckpoints     []string `json:"pending_checkpoints"`
}

// PlanContentHash pins every planning input and the resulting decision so a
// stored plan cannot be silently rewritten after creation.
func PlanContentHash(op domain.BusinessOperation, contractVersionID, policyVersion string, d PlanDecision) string {
	contract := contractVersionID
	refs := append([]string(nil), d.EvidenceRefs...)
	sort.Strings(refs)
	pending := append([]string(nil), d.PendingCheckpoints...)
	sort.Strings(pending)
	payload := planContent{
		OperationID:            op.ID.String(),
		OperationVersion:       op.Version,
		ContractVersionID:      contract,
		Safety:                 string(d.Safety),
		Action:                 string(d.Action),
		DecisionReason:         d.Reason,
		EvidenceRefs:           refs,
		PolicyVersion:          policyVersion,
		LastVerifiedCheckpoint: d.LastVerifiedCheckpoint,
		PendingCheckpoints:     pending,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		// planContent contains only marshalable primitives; this is defensive.
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
