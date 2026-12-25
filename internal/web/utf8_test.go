package web

import (
	"testing"
	"unicode/utf8"
)

func TestTruncateAndMaskKeyPreserveUTF8(t *testing.T) {
	s := "🚀→αβγδεζηθ"
	got := truncateText(s, 4)
	if !utf8.ValidString(got) {
		t.Fatalf("truncateText produced invalid UTF-8: %q", got)
	}
	if got != "🚀→αβ…" {
		t.Fatalf("unexpected truncated text: %q", got)
	}
	masked := maskKey("🔑αβγδεζηθ🔒")
	if !utf8.ValidString(masked) {
		t.Fatalf("maskKey produced invalid UTF-8: %q", masked)
	}
}
