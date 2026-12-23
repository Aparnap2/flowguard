package verification

import (
	"encoding/hex"
	"strings"
)

// BinaryExpectation defines metadata-only integrity constraints for a document
// or binary artifact referenced by an n8n workflow (PRD §4.6). Raw file bytes
// are never stored inside FlowGuard.
type BinaryExpectation struct {
	AllowedMIMETypes []string
	MinBytes         int64
	MaxBytes         int64
	ExpectedSHA256   string
}

// BinaryMetadata describes observed metadata for an external binary reference.
type BinaryMetadata struct {
	ExternalRef string
	MIMEType    string
	SizeBytes   int64
	SHA256      string
}

// BinaryCheckResult reports whether metadata passed all configured checks.
type BinaryCheckResult struct {
	Valid    bool
	Failures []string
}

// VerifyBinaryMetadata checks a binary artifact's metadata without downloading
// or persisting raw file contents.
func VerifyBinaryMetadata(exp BinaryExpectation, obs BinaryMetadata) BinaryCheckResult {
	var failures []string
	if strings.TrimSpace(obs.ExternalRef) == "" {
		failures = append(failures, "missing external_ref")
	}
	if obs.SizeBytes <= 0 {
		failures = append(failures, "size_bytes must be > 0")
	}
	if exp.MinBytes > 0 && obs.SizeBytes < exp.MinBytes {
		failures = append(failures, "size_bytes below minimum")
	}
	if exp.MaxBytes > 0 && obs.SizeBytes > exp.MaxBytes {
		failures = append(failures, "size_bytes exceeds maximum")
	}
	if len(exp.AllowedMIMETypes) > 0 {
		got := strings.ToLower(strings.TrimSpace(obs.MIMEType))
		matched := false
		for _, allowed := range exp.AllowedMIMETypes {
			if got == strings.ToLower(strings.TrimSpace(allowed)) {
				matched = true
				break
			}
		}
		if !matched {
			failures = append(failures, "unexpected mime_type")
		}
	}
	if strings.TrimSpace(obs.SHA256) != "" {
		b, err := hex.DecodeString(strings.TrimSpace(obs.SHA256))
		if err != nil || len(b) != 32 {
			failures = append(failures, "invalid sha256 format")
		}
	}
	if want := strings.ToLower(strings.TrimSpace(exp.ExpectedSHA256)); want != "" {
		if strings.ToLower(strings.TrimSpace(obs.SHA256)) != want {
			failures = append(failures, "sha256 mismatch")
		}
	}
	return BinaryCheckResult{Valid: len(failures) == 0, Failures: failures}
}
