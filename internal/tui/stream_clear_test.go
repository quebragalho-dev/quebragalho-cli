package tui

import (
	"reflect"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func isClearScreenCmd(c tea.Cmd) bool {
	return c != nil && reflect.ValueOf(c).Pointer() == reflect.ValueOf(tea.ClearScreen).Pointer()
}

func cmdIncludesClearScreen(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	if isClearScreenCmd(cmd) {
		return true
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	select {
	case msg := <-ch:
		return msgIncludesClearScreen(msg)
	case <-time.After(20 * time.Millisecond):
		return false
	}
}

func msgIncludesClearScreen(msg tea.Msg) bool {
	if msg == nil {
		return false
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			if cmdIncludesClearScreen(c) {
				return true
			}
		}
		return false
	}
	return msg == tea.ClearScreen()
}

func withFrozenClock(m *model, t0 time.Time) {
	m.now = func() time.Time { return t0 }
}

func TestStreamClearThrottledNewlineIsDeferredNotDropped(t *testing.T) {
	m := newModel(t.Context(), Options{ModelName: "gpt-4.1"})
	m = m.beginRun(nil)
	rid := m.activeRunID
	t0 := time.Unix(1_700_000_000, 0)
	withFrozenClock(&m, t0)

	updated, cmd := m.Update(agentTextMsg{runID: rid, delta: "first line\n"})
	m = updated.(model)
	if !cmdIncludesClearScreen(cmd) {
		t.Fatal("first newline after a long gap should fire an immediate ClearScreen")
	}
	if m.pendingStreamClear {
		t.Fatal("an immediate clear should not also leave a clear pending")
	}
	if !m.lastStreamClear.Equal(t0) {
		t.Fatalf("lastStreamClear should record m.now()=%v, got %v", t0, m.lastStreamClear)
	}

	updated, cmd = m.Update(agentTextMsg{runID: rid, delta: "second line\n"})
	m = updated.(model)
	if cmdIncludesClearScreen(cmd) {
		t.Fatal("a throttled newline should not fire its own ClearScreen")
	}
	if !m.pendingStreamClear {
		t.Fatal("a throttled newline must mark a clear as pending instead of dropping it")
	}

	updated, cmd = m.Update(agentResponseMsg{runID: rid})
	m = updated.(model)
	if !cmdIncludesClearScreen(cmd) {
		t.Fatal("stream end must flush a pending stream-clear rather than dropping it")
	}
	if m.pendingStreamClear {
		t.Fatal("stream end should clear the pending flag once it's flushed")
	}
}

func TestStreamClearTwoNewlinesWithinThrottleWindow(t *testing.T) {
	m := newModel(t.Context(), Options{ModelName: "gpt-4.1"})
	m = m.beginRun(nil)
	rid := m.activeRunID
	t0 := time.Unix(1_700_000_000, 0)
	withFrozenClock(&m, t0)

	updated, cmd := m.Update(agentTextMsg{runID: rid, delta: "line one\n"})
	m = updated.(model)
	if !cmdIncludesClearScreen(cmd) {
		t.Fatal("setup: first newline should clear immediately")
	}

	updated, cmd = m.Update(agentTextMsg{runID: rid, delta: "line two\n"})
	m = updated.(model)
	if cmdIncludesClearScreen(cmd) {
		t.Fatal("second newline inside the window must not ClearScreen immediately")
	}
	if !m.pendingStreamClear {
		t.Fatal("second newline inside the window must set pendingStreamClear")
	}

	updated, cmd = m.Update(agentTextMsg{runID: rid, delta: "line three\n"})
	m = updated.(model)
	if cmdIncludesClearScreen(cmd) {
		t.Fatal("third newline inside the window must not ClearScreen immediately")
	}
	if !m.pendingStreamClear {
		t.Fatal("pendingStreamClear must remain set across coalesced newlines")
	}

	withFrozenClock(&m, t0.Add(streamClearThrottle))
	updated, cmd = m.Update(streamClearFlushMsg{})
	m = updated.(model)
	if !cmdIncludesClearScreen(cmd) {
		t.Fatal("flush after the window must fire ClearScreen for coalesced newlines")
	}
	if m.pendingStreamClear {
		t.Fatal("flush should clear the pending flag")
	}
}

func TestStreamClearScheduledFlushRepairsGhostCaretMidStream(t *testing.T) {
	m := newModel(t.Context(), Options{ModelName: "gpt-4.1"})
	m = m.beginRun(nil)
	rid := m.activeRunID
	t0 := time.Unix(1_700_000_000, 0)
	withFrozenClock(&m, t0)

	updated, _ := m.Update(agentTextMsg{runID: rid, delta: "first line\n"})
	m = updated.(model)
	updated, _ = m.Update(agentTextMsg{runID: rid, delta: "second line\n"})
	m = updated.(model)
	if !m.pendingStreamClear {
		t.Fatal("setup: expected the second newline to be throttled and pending")
	}

	withFrozenClock(&m, t0.Add(time.Second))

	updated, cmd := m.Update(streamClearFlushMsg{})
	m = updated.(model)
	if !cmdIncludesClearScreen(cmd) {
		t.Fatal("the scheduled flush should fire ClearScreen once the throttle window has elapsed")
	}
	if m.pendingStreamClear {
		t.Fatal("the scheduled flush should clear the pending flag once it's flushed")
	}
}

func TestStreamClearScheduledFlushNoopsWhenNothingPending(t *testing.T) {
	m := newModel(t.Context(), Options{ModelName: "gpt-4.1"})
	m = m.beginRun(nil)

	updated, cmd := m.Update(streamClearFlushMsg{})
	m = updated.(model)
	if cmd != nil {
		t.Fatal("a flush with nothing pending should be a no-op")
	}
	if m.pendingStreamClear {
		t.Fatal("a no-op flush should not set the pending flag")
	}
}
