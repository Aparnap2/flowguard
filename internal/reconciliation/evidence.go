package reconciliation

import (
	"bytes"
	"encoding/json"

	"github.com/Aparnap2/flowguard/internal/domain"
)

// MaxEvidenceBytes bounds every reconciliation evidence document persisted.
const MaxEvidenceBytes = 64 << 10 // 64 KiB

// hasEvidence reports whether a checkpoint evidence document carries data.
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

// clampEvidence ensures persisted evidence is valid JSON and bounded in size.
// Oversized documents are replaced by a compact summary rather than truncated
// mid-token, which would corrupt the JSON contract.
func clampEvidence(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || !json.Valid(trimmed) {
		return json.RawMessage("{}")
	}
	if len(trimmed) <= MaxEvidenceBytes {
		return append(json.RawMessage(nil), trimmed...)
	}
	summary, _ := json.Marshal(map[string]any{
		"truncated": true,
		"bytes":     len(trimmed),
	})
	return summary
}

// normalizeOutcome defaults missing or invalid strategy outcomes to
// inconclusive so an unknown strategy result can never be read as success.
func normalizeOutcome(o domain.ReconciliationOutcome) domain.ReconciliationOutcome {
	if !o.Valid() {
		return domain.ReconciliationInconclusive
	}
	return o
}
