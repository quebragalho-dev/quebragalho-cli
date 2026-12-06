package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestFooterDoesNotPinPlanDuringSubchat(t *testing.T) {
	m := runningPlanModel(t, 3)
	m.altScreen = true
	m.height = 30
	width := m.chatColumnWidth()

	withoutSubchat := m.footerView(width)
	if strings.Contains(withoutSubchat, "Step number 1 here") {
		t.Fatalf("plan must render in the transcript rather than footer, got:\n%s", withoutSubchat)
	}

	m.subchat.active = true
	m.subchat.childSessionID = "child-1"
	withSubchat := m.footerView(width)
	if strings.Contains(withSubchat, "Step number 1 here") {
		t.Fatalf("plan must not appear in a child-session footer, got:\n%s", withSubchat)
	}
}

func TestTranscriptSelectionInSubchatUsesChildSessionRows(t *testing.T) {
	m := mouseTestModel()
	m.mouseCapture = true
	m.transcript = appendRow(m.transcript, rowUser, "parent transcript text")
	m.subchat.active = true
	m.subchat.childSessionID = "child-1"
	m.subchat.childRows = appendRow(nil, rowUser, "hello world")

	textY := topmostVisibleTranscriptMouseY(t, m)
	updated, _ := m.Update(testMouseClick(tea.MouseLeft, 3, textY))
	m = updated.(model)
	updated, _ = m.Update(testMouseMotion(tea.MouseLeft, 8, textY))
	m = updated.(model)

	if got := m.selectedTranscriptText(); got != "hello" {
		t.Fatalf("selectedTranscriptText() in subchat = %q, want hello (from the CHILD session's rows)", got)
	}
}

func TestTranscriptSelectionExtendsAcrossWheelScroll(t *testing.T) {
	m := mouseTestModel()
	m.mouseCapture = true
	for i := 0; i < 80; i++ {
		m.transcript = appendRow(m.transcript, rowUser, "line content")
	}
	textY := topmostVisibleTranscriptMouseY(t, m)

	updated, _ := m.Update(testMouseClick(tea.MouseLeft, 0, textY))
	m = updated.(model)
	if !m.transcriptSelection.active {
		t.Fatal("selection should be active after a left click on transcript text")
	}
	cursorBefore := m.transcriptSelection.cursor.bodyY
	scrollBefore := m.chatScrollOffset

	updated, _ = m.Update(testMouseWheel(tea.MouseWheelUp, 0, textY))
	m = updated.(model)

	if m.chatScrollOffset == scrollBefore {
		t.Fatal("sanity check failed: wheel-up should have scrolled (80 rows overflow a 30-row terminal)")
	}
	if !m.transcriptSelection.active {
		t.Fatal("selection must survive a wheel-scroll, not be cleared")
	}
	if m.transcriptSelection.cursor.bodyY >= cursorBefore {
		t.Fatalf("selection cursor bodyY = %d, want < %d (it must extend to follow the scroll, not freeze)", m.transcriptSelection.cursor.bodyY, cursorBefore)
	}
}

func topmostVisibleTranscriptMouseY(t *testing.T, m model) int {
	t.Helper()
	header, items, width := m.transcriptHitTestSource()
	frame := m.scrollableTranscriptFrame(header, m.footerView(width))
	metrics := measureTranscriptBodyItems(items, m.transcriptBodyHeights)
	window := transcriptViewportForLayout(metrics, frame, m.chatScrollOffset).window()
	layout := layoutVisibleTranscriptBodyItems(items, metrics, window)
	for _, line := range layout.selectable {
		if line.text != "" && !line.toggle {
			return frame.bodyRect.y + (line.bodyY - window.start)
		}
	}
	t.Fatalf("no selectable visible transcript text line found: %#v", layout.selectable)
	return 0
}
