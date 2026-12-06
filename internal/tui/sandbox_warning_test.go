package tui

import (
	"context"
	"strings"
	"testing"
)

func TestSandboxWarningAppearsOnceAtStartup(t *testing.T) {
	m := newModel(context.Background(), Options{
		Cwd:            t.TempDir(),
		SandboxWarning: "Ambiente isolado indisponível: os comandos rodam sem isolamento nativo.",
	})
	if got := strings.Count(transcriptText(m.transcript), "Ambiente isolado"); got != 1 {
		t.Fatalf("sandbox warning appears %d times, want exactly 1: %q", got, transcriptText(m.transcript))
	}
}

func TestSandboxWarningAbsentStaysSilent(t *testing.T) {
	m := newModel(context.Background(), Options{Cwd: t.TempDir()})
	if transcriptContains(m.transcript, "Ambiente isolado") {
		t.Fatalf("empty sandbox warning must stay silent: %q", transcriptText(m.transcript))
	}
}
