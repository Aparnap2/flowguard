package verification

import (
	"strings"
	"testing"
)

func TestVerifyBinaryMetadata(t *testing.T) {
	validHash := strings.Repeat("a", 64)
	exp := BinaryExpectation{
		AllowedMIMETypes: []string{"application/pdf", "image/png"},
		MinBytes:         100,
		MaxBytes:         10_000,
		ExpectedSHA256:   validHash,
	}

	ok := VerifyBinaryMetadata(exp, BinaryMetadata{
		ExternalRef: "s3://bucket/inv-1.pdf",
		MIMEType:    "application/pdf",
		SizeBytes:   2048,
		SHA256:      validHash,
	})
	if !ok.Valid || len(ok.Failures) != 0 {
		t.Fatalf("expected valid metadata, got %+v", ok)
	}

	bad := VerifyBinaryMetadata(exp, BinaryMetadata{
		ExternalRef: "",
		MIMEType:    "text/html",
		SizeBytes:   0,
		SHA256:      "not-a-hash",
	})
	if bad.Valid || len(bad.Failures) < 4 {
		t.Fatalf("expected multiple failures for invalid metadata, got %+v", bad)
	}
}
