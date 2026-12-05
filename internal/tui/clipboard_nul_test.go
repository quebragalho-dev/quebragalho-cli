package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestNulNeverReachesTheClipboard(t *testing.T) {
	if !strings.ContainsRune(ansi.Strip(commandCardTranscriptPrefix+"Profile"), 0) {
		t.Fatal("setup: the card prefix no longer carries a NUL; this test guards the wrong thing")
	}
	for _, tc := range []struct{ name, in string }{
		{"card prefix", commandCardTranscriptPrefix + "Profile\nstatus: ok"},
		{"plan card prefix", planCardTranscriptPrefix + "plan"},
		{"binary tool output", "before\x00after"},
		{"git -z listing", "a.go\x00b.go\x00c.go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := clipboardSafeText(tc.in)
			if strings.ContainsRune(got, 0) {
				t.Fatalf("a NUL survived to the clipboard write: %q — Windows would panic here", got)
			}
			for _, want := range strings.Split(strings.ReplaceAll(tc.in, "\x00", "\n"), "\n") {
				if want = strings.TrimSpace(want); want != "" && !strings.Contains(got, want) {
					t.Fatalf("sanitising dropped real content %q from %q", want, got)
				}
			}
		})
	}
}

func TestClipboardSanitisingKeepsLayout(t *testing.T) {
	in := "line one\n\tindented\nline three"
	if got := clipboardSafeText(in); got != in {
		t.Fatalf("clean multi-line text was altered:\n got %q\nwant %q", got, in)
	}
	if got := clipboardSafeText("a\x07b\x1bc"); got != "abc" {
		t.Fatalf("control bytes survived: %q", got)
	}
}
