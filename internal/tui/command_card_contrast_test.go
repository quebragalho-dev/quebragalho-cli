package tui

import (
	"strings"
	"testing"
)

func TestHelpRoutesThroughStyledCard(t *testing.T) {
	if _, ok := commandCardTranscriptPayload(helpText()); !ok {
		t.Fatal("helpText() must carry the command-card prefix so it renders as a styled card, not a grey note")
	}
}

func TestRenderCommandOutputRoutesThroughStyledCard(t *testing.T) {
	out := renderCommandOutput(commandOutput{Title: "Status", Status: commandStatusInfo})
	if _, ok := commandCardTranscriptPayload(out); !ok {
		t.Fatal("renderCommandOutput must carry the command-card prefix")
	}
}

func TestCommandCardDropsNeutralStatusLine(t *testing.T) {
	m := limeTestModel()
	payload, ok := commandCardTranscriptPayload(helpText())
	if !ok {
		t.Fatal("expected command-card payload")
	}
	got := plainRender(t, renderCommandCardRow(payload, 96))
	if strings.Contains(got, "status: info") {
		t.Fatalf("the neutral 'status: info' line should be dropped, got:\n%s", got)
	}
	for _, want := range []string{"Modelo", "/model", "Sessão", "/help"} {
		if !strings.Contains(got, want) {
			t.Fatalf("command card missing %q, got:\n%s", want, got)
		}
	}
	_ = m
}

func TestCommandCardKeepsNonOkStatus(t *testing.T) {
	warn := renderCommandOutput(commandOutput{Title: "Sandbox", Status: commandStatusWarning})
	payload, _ := commandCardTranscriptPayload(warn)
	got := plainRender(t, renderCommandCardRow(payload, 80))
	if !strings.Contains(got, "status: warning") {
		t.Fatalf("a non-ok status should stay visible, got:\n%s", got)
	}
}

func TestStyleCommandCardContentRowTwoTonesCommands(t *testing.T) {
	styled := styleCommandCardContentRow("  /model [id] - switch the model")
	plain := ansiPattern.ReplaceAllString(styled, "")
	if !strings.HasPrefix(plain, "  /model [id]") {
		t.Fatalf("indent + command name should lead the row, got %q", plain)
	}
	if !strings.Contains(plain, "switch the model") {
		t.Fatalf("description should be preserved, got %q", plain)
	}
	if styled == plain {
		t.Fatalf("command row should be styled (carry color), got identical plain/styled: %q", styled)
	}
}

func TestStyleCommandCardContentRowHandlesPlainFields(t *testing.T) {
	styled := styleCommandCardContentRow("  registered  2")
	plain := ansiPattern.ReplaceAllString(styled, "")
	if plain != "  registered  2" {
		t.Fatalf("field row content should be preserved verbatim, got %q", plain)
	}
}
