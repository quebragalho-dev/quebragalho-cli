package tui

import (
	"context"
	"strings"
	"testing"
)

func TestResumeTextHandlesNilSessionStore(t *testing.T) {
	m := newModel(context.Background(), Options{})
	m.sessionStore = nil

	got := m.resumeText()
	if !strings.Contains(got, "indisponível") {
		t.Fatalf("expected a safe 'store unavailable' message, got %q", got)
	}
}
