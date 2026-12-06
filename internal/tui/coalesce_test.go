package tui

import (
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

type recorder struct {
	mu   sync.Mutex
	msgs []tea.Msg
}

func (r *recorder) forward(msg tea.Msg) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.msgs = append(r.msgs, msg)
}

func (r *recorder) snapshot() []tea.Msg {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]tea.Msg, len(r.msgs))
	copy(out, r.msgs)
	return out
}

type manualTimer struct{ stopped bool }

func (m *manualTimer) Stop() bool {
	prev := m.stopped
	m.stopped = true
	return !prev
}

func TestCoalescerBatchesDeltas(t *testing.T) {
	rec := &recorder{}
	c := newTextCoalescer(rec.forward)
	c.afterFunc = func(func()) coalesceTimer { return &manualTimer{} }

	c.send(agentTextMsg{runID: 1, delta: "Hel"})
	c.send(agentTextMsg{runID: 1, delta: "lo, "})
	c.send(agentTextMsg{runID: 1, delta: "world"})

	if got := rec.snapshot(); len(got) != 0 {
		t.Fatalf("deltas should buffer, forwarded %d early: %#v", len(got), got)
	}

	c.flush()

	got := rec.snapshot()
	if len(got) != 1 {
		t.Fatalf("expected 1 coalesced message, got %d: %#v", len(got), got)
	}
	text, ok := got[0].(agentTextMsg)
	if !ok || text.delta != "Hello, world" || text.runID != 1 {
		t.Fatalf("coalesced message = %#v, want agentTextMsg{1, \"Hello, world\"}", got[0])
	}
}

func TestCoalescerFlushesTextBeforeOtherMessages(t *testing.T) {
	rec := &recorder{}
	c := newTextCoalescer(rec.forward)

	c.send(agentTextMsg{runID: 1, delta: "about to run"})
	c.send(toolCallStreamStartMsg{runID: 1, id: "t1", name: "bash"})

	got := rec.snapshot()
	if len(got) != 2 {
		t.Fatalf("expected text then tool-call, got %d: %#v", len(got), got)
	}
	if text, ok := got[0].(agentTextMsg); !ok || text.delta != "about to run" {
		t.Fatalf("first forwarded message must be the flushed text, got %#v", got[0])
	}
	if _, ok := got[1].(toolCallStreamStartMsg); !ok {
		t.Fatalf("second forwarded message must be the tool-call start, got %#v", got[1])
	}
}

func TestCoalescerFlushesOnRunSwitch(t *testing.T) {
	rec := &recorder{}
	c := newTextCoalescer(rec.forward)

	c.send(agentTextMsg{runID: 1, delta: "run one text"})
	c.send(agentTextMsg{runID: 2, delta: "run two text"})
	c.flush()

	got := rec.snapshot()
	if len(got) != 2 {
		t.Fatalf("expected one message per run, got %d: %#v", len(got), got)
	}
	if first := got[0].(agentTextMsg); first.runID != 1 || first.delta != "run one text" {
		t.Fatalf("first message = %#v, want run 1 text flushed on switch", got[0])
	}
	if second := got[1].(agentTextMsg); second.runID != 2 || second.delta != "run two text" {
		t.Fatalf("second message = %#v, want run 2 text", got[1])
	}
}

func TestCoalescerOrdersTextBeforeNonTextUnderConcurrency(t *testing.T) {
	for iter := 0; iter < 200; iter++ {
		rec := &recorder{}
		c := newTextCoalescer(rec.forward)

		c.send(agentTextMsg{runID: 1, delta: "before-tool"})
		done := make(chan struct{})
		go func() {
			c.send(toolCallStreamStartMsg{runID: 1, id: "t1", name: "bash"})
			close(done)
		}()
		<-done

		time.Sleep(2 * streamCoalesceInterval)
		c.flush()

		got := rec.snapshot()
		textIdx, toolIdx := -1, -1
		for i, m := range got {
			switch m.(type) {
			case agentTextMsg:
				if textIdx == -1 {
					textIdx = i
				}
			case toolCallStreamStartMsg:
				toolIdx = i
			}
		}
		if textIdx == -1 || toolIdx == -1 {
			t.Fatalf("iter %d: missing messages: %#v", iter, got)
		}
		if textIdx > toolIdx {
			t.Fatalf("iter %d: text (%d) forwarded after tool-call (%d): %#v", iter, textIdx, toolIdx, got)
		}
	}
}

func TestCoalescerTimerFlushes(t *testing.T) {
	rec := &recorder{}
	c := newTextCoalescer(rec.forward)

	c.send(agentTextMsg{runID: 1, delta: "timer-driven"})

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if len(rec.snapshot()) > 0 {
			break
		}
		time.Sleep(streamCoalesceInterval)
	}

	got := rec.snapshot()
	if len(got) != 1 {
		t.Fatalf("timer should have flushed exactly one message, got %d: %#v", len(got), got)
	}
	if text := got[0].(agentTextMsg); text.delta != "timer-driven" {
		t.Fatalf("timer-flushed message = %#v", got[0])
	}
}
