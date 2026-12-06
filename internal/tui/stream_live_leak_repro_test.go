package tui

import (
	"context"
	"testing"
)

func TestStreamLiveLeakAfterEnd(t *testing.T) {
	m := newModel(context.Background(), Options{ModelName: "gpt-4.1"})
	m = m.beginRun(nil)
	rid := m.activeRunID

	updated, _ := m.Update(agentTextMsg{runID: rid, delta: "hello"})
	m = updated.(model)
	if !m.streamLive {
		t.Fatal("setup: streamed text must mark the call live")
	}

	updated, _ = m.Update(agentResponseMsg{runID: rid})
	m = updated.(model)
	if m.pending || m.activeRunID != 0 {
		t.Fatalf("setup: turn should be settled, pending=%v activeRunID=%v", m.pending, m.activeRunID)
	}
	if m.streamLive {
		t.Fatalf("streamLive leaked past end of turn (pending=%v activeRunID=%v)", m.pending, m.activeRunID)
	}
	if m.streamEstimateChars != 0 || !m.streamEstimateStart.IsZero() {
		t.Fatalf("estimate twins leaked past end of turn: chars=%d start=%v",
			m.streamEstimateChars, m.streamEstimateStart)
	}
}

func TestStreamLiveLeakAfterCancel(t *testing.T) {
	m := newModel(context.Background(), Options{ModelName: "gpt-4.1"})
	m = m.beginRun(nil)
	rid := m.activeRunID

	updated, _ := m.Update(agentTextMsg{runID: rid, delta: "hello"})
	m = updated.(model)
	if !m.streamLive {
		t.Fatal("setup: streamed text must mark the call live")
	}

	m.cancelRun()
	if m.streamLive {
		t.Fatalf("streamLive leaked past cancel (pending=%v activeRunID=%v)", m.pending, m.activeRunID)
	}
	if m.streamEstimateChars != 0 || !m.streamEstimateStart.IsZero() {
		t.Fatalf("estimate twins leaked past cancel: chars=%d start=%v",
			m.streamEstimateChars, m.streamEstimateStart)
	}
}
