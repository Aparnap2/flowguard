package storage

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncatePreservesValidUTF8(t *testing.T) {
	// Place a 3-byte arrow rune ('→') straddling byte 1000.
	s := strings.Repeat("a", 999) + "→tail"
	got := truncate(s, 1000)
	if !utf8.ValidString(got) {
		t.Fatalf("truncate produced invalid UTF-8: %q", got[len(got)-5:])
	}
	if len(got) > 1000 {
		t.Fatalf("truncate exceeded max bytes: %d", len(got))
	}
	if got != strings.Repeat("a", 999) {
		t.Fatalf("expected clean cut before multi-byte rune, got len=%d", len(got))
	}
}
