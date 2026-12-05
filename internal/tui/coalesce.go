package tui

import (
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
)

const streamCoalesceInterval = 16 * time.Millisecond

type textCoalescer struct {
	forward   func(tea.Msg) // downstream sink (external sink + program.Send)
	afterFunc func(fn func()) coalesceTimer

	mu    sync.Mutex
	buf   []byte
	runID int
	timer coalesceTimer
}

type coalesceTimer interface {
	Stop() bool
}

func newTextCoalescer(forward func(tea.Msg)) *textCoalescer {
	return &textCoalescer{
		forward: forward,
		afterFunc: func(fn func()) coalesceTimer {
			return time.AfterFunc(streamCoalesceInterval, fn)
		},
	}
}

func (c *textCoalescer) send(msg tea.Msg) {
	c.mu.Lock()
	defer c.mu.Unlock()

	text, ok := msg.(agentTextMsg)
	if !ok {
		c.drainAndForwardLocked()
		c.forward(msg)
		return
	}

	if len(c.buf) > 0 && text.runID != c.runID {
		c.drainAndForwardLocked()
	}
	c.runID = text.runID
	c.buf = append(c.buf, text.delta...)
	if c.timer == nil {
		c.timer = c.afterFunc(c.flush)
	}
}

func (c *textCoalescer) flush() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drainAndForwardLocked()
}

func (c *textCoalescer) drainAndForwardLocked() {
	if len(c.buf) == 0 {
		return
	}
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	msg := agentTextMsg{runID: c.runID, delta: string(c.buf)}
	c.buf = c.buf[:0]
	c.forward(msg)
}
