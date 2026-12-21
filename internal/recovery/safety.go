// Package recovery implements deterministic, fail-closed recovery decisions for
// BusinessOperations. Planning and execution are deliberately separate: the
// planner decides what is safe, and the executor performs only registered,
// approved actions after revalidating every precondition.
package recovery

import (
	"bytes"
	"encoding/json"
	"sort"

	"github.com/Aparnap2/flowguard/internal/domain"
)

// DefaultPolicyVersion identifies the built-in recovery policy.
const DefaultPolicyVersion = "recovery-policy/v1"

// SafetyAssessment is the deterministic, fail-closed result of classifying
// whether unfinished work can be replayed.
type SafetyAssessment struct {
	Safety       domain.RecoverySafety
	Reason       string
	EvidenceRefs []string
}

// ClassificationInput carries the durable evidence used to classify safety.
// Operation state, checkpoints, and contract validity are the only inputs so
// the result can be reproduced and tested deterministically.
type ClassificationInput struct {
	OperationState domain.OperationState
	Checkpoints    []domain.OperationCheckpoint
	ContractValid  bool
}

// checkpointEvidenceRefs returns stable, sorted references to checkpoint rows.
func checkpointEvidenceRefs(checkpoints []domain.OperationCheckpoint) []string {
	refs := make([]string, 0, len(checkpoints))
	for _, cp := range checkpoints {
		refs = append(refs, "checkpoint:"+cp.ID.String())
	}
	sort.Strings(refs)
	return refs
}

// hasEvidence reports whether checkpoint evidence carries at least one field.
// Empty objects and null are treated as missing evidence so they fail closed.
func hasEvidence(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return false
	}
	switch string(trimmed) {
	case "null", "{}", "[]":
		return false
	}
	var obj map[string]any
	if err := json.Unmarshal(trimmed, &obj); err == nil {
		return len(obj) > 0
	}
	return json.Valid(trimmed)
}
