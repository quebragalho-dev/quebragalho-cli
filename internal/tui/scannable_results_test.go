package tui

import (
	"strings"
	"testing"
)

func TestToolCardGlyphLeadsHeadRow(t *testing.T) {
	head := qgTheme.toolName.Render("bash")
	glyph := qgTheme.green.Render("•")
	out := toolCard(head, glyph, nil, "", qgTheme.line, 60)
	first := strings.SplitN(out, "\n", 2)[0]

	glyphIdx := strings.Index(first, "•")
	nameIdx := strings.Index(first, "bash")
	if glyphIdx < 0 {
		t.Fatalf("head row missing status glyph: %q", first)
	}
	if nameIdx < 0 {
		t.Fatalf("head row missing tool name: %q", first)
	}
	if glyphIdx > nameIdx {
		t.Fatalf("status glyph must lead the tool name, got glyph@%d after name@%d: %q", glyphIdx, nameIdx, first)
	}
}
