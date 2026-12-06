package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestMouseRightPressDetectsRightClick(t *testing.T) {
	if !mouseRightPress(testMouseClick(tea.MouseRight, 10, 5)) {
		t.Fatal("a right-click should be detected as a right press")
	}
	if mouseRightPress(testMouseClick(tea.MouseLeft, 10, 5)) {
		t.Fatal("a left-click must not register as a right press")
	}
}

func TestRightClickReturnsClipboardReadCmd(t *testing.T) {
	m := mouseTestModel()
	if _, cmd := m.handleMouse(testMouseClick(tea.MouseRight, 40, 10)); cmd == nil {
		t.Fatal("a right-click in the chat should return the clipboard-read command")
	}

	s := mouseTestModel()
	if _, cmd := s.handleSetupMouse(testMouseClick(tea.MouseRight, 40, 10)); cmd == nil {
		t.Fatal("a right-click in setup should return the clipboard-read command")
	}
}

func TestClipboardReadRoutesToFocusedField(t *testing.T) {
	m2 := newModel(context.Background(), Options{})
	updated2, _ := m2.Update(clipboardReadMsg{content: "hello world"})
	if next := updated2.(model); !strings.Contains(next.input.Value(), "hello world") {
		t.Fatalf("clipboard paste should fill the composer, got %q", next.input.Value())
	}
}

func TestClipboardReadErrorShowsStatus(t *testing.T) {
	m := newModel(context.Background(), Options{})
	updated, _ := m.Update(clipboardReadMsg{err: errors.New("no clipboard utility")})
	if next := updated.(model); next.copyStatus != "Falha ao colar" {
		t.Fatalf("a clipboard-read error should surface a status, got %q", next.copyStatus)
	}
}

func TestClipboardReadEmptyIsNoop(t *testing.T) {
	m := newModel(context.Background(), Options{})
	updated, _ := m.Update(clipboardReadMsg{content: ""})
	if next := updated.(model); next.input.Value() != "" {
		t.Fatalf("an empty clipboard should be a silent no-op, got %q", next.input.Value())
	}
}
