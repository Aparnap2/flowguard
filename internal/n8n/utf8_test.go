package n8n

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitizeErrorPreservesValidUTF8(t *testing.T) {
	msg := strings.Repeat("x", 499) + "→more"
	got := SanitizeError(errors.New(msg))
	if !utf8.ValidString(got) {
		t.Fatalf("SanitizeError produced invalid UTF-8")
	}
	if len(got) > 500 {
		t.Fatalf("SanitizeError exceeded 500 bytes: %d", len(got))
	}
}
