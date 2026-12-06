package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

type StreamPhase int

const (
	StreamIdle StreamPhase = iota
	StreamText
	StreamReasoning
	StreamTool
	StreamClearPending
)

func (p StreamPhase) String() string {
	switch p {
	case StreamIdle:
		return "idle"
	case StreamText:
		return "text"
	case StreamReasoning:
		return "reasoning"
	case StreamTool:
		return "tool"
	case StreamClearPending:
		return "clearPending"
	default:
		return "unknown"
	}
}

type StreamEv int

const (
	StreamEvBegin StreamEv = iota
	StreamEvText
	StreamEvReasoning
	StreamEvToolStart
	StreamEvToolDelta
	StreamEvClearThrottle
	StreamEvClearFlush
	StreamEvEnd
	StreamEvCancel
	StreamEvRetryDiscard
)

func (e StreamEv) String() string {
	switch e {
	case StreamEvBegin:
		return "begin"
	case StreamEvText:
		return "text"
	case StreamEvReasoning:
		return "reasoning"
	case StreamEvToolStart:
		return "toolStart"
	case StreamEvToolDelta:
		return "toolDelta"
	case StreamEvClearThrottle:
		return "clearThrottle"
	case StreamEvClearFlush:
		return "clearFlush"
	case StreamEvEnd:
		return "end"
	case StreamEvCancel:
		return "cancel"
	case StreamEvRetryDiscard:
		return "retryDiscard"
	default:
		return "unknown"
	}
}

var streamLegal = map[StreamPhase]map[StreamEv]bool{
	StreamIdle: {
		StreamEvBegin: true, StreamEvText: true, StreamEvReasoning: true,
		StreamEvToolStart: true, StreamEvClearThrottle: true, StreamEvClearFlush: true,
		StreamEvEnd: true, StreamEvCancel: true, StreamEvRetryDiscard: true,
	},
	StreamText: {
		StreamEvBegin: true, StreamEvText: true, StreamEvReasoning: true,
		StreamEvToolStart: true, StreamEvClearThrottle: true, StreamEvClearFlush: true,
		StreamEvEnd: true, StreamEvCancel: true, StreamEvRetryDiscard: true,
	},
	StreamReasoning: {
		StreamEvBegin: true, StreamEvText: true, StreamEvReasoning: true,
		StreamEvToolStart: true, StreamEvClearThrottle: true, StreamEvClearFlush: true,
		StreamEvEnd: true, StreamEvCancel: true, StreamEvRetryDiscard: true,
	},
	StreamTool: {
		StreamEvBegin: true, StreamEvText: true, StreamEvReasoning: true,
		StreamEvToolStart: true, StreamEvToolDelta: true, StreamEvClearThrottle: true,
		StreamEvClearFlush: true, StreamEvEnd: true, StreamEvCancel: true,
		StreamEvRetryDiscard: true,
	},
	StreamClearPending: {
		StreamEvBegin: true, StreamEvText: true, StreamEvReasoning: true,
		StreamEvToolStart: true, StreamEvClearThrottle: true, StreamEvClearFlush: true,
		StreamEvEnd: true, StreamEvCancel: true, StreamEvRetryDiscard: true,
	},
}

func streamEventLegal(phase StreamPhase, ev StreamEv) bool {
	return streamLegal[phase][ev]
}

func (m model) streamPhase() StreamPhase {
	if m.streamCallDecoder != nil {
		return StreamTool
	}
	if m.pendingStreamClear {
		return StreamClearPending
	}
	if len(m.streamingText) > 0 {
		return StreamText
	}
	if m.streamingReasoning != "" {
		return StreamReasoning
	}
	return StreamIdle
}

func (m model) validStreamState() bool {
	if m.streamCallDecoder == nil {
		if m.streamCallID != "" || m.streamCallName != "" {
			return false
		}
	}
	if m.pendingStreamClear && (!m.pending || m.activeRunID == 0) {
		return false
	}
	if m.streamLive && (!m.pending || m.activeRunID == 0) {
		return false
	}
	return true
}

type streamArgs struct {
	delta    string
	toolID   string
	toolName string
	fragment string
}

func (m model) streamClearThrottled() bool {
	return m.now().Sub(m.lastStreamClear) < streamClearThrottle
}

func (m *model) zeroStreamTwins() {
	m.streamingText = nil
	m.streamingReasoning = ""
	m.streamingReasoningExpanded = false
	m.streamCallID = ""
	m.streamCallName = ""
	m.streamCallDecoder = nil
	m.fadeActive = false
	m.lineAges = nil
	m.lastStreamActivity = time.Time{}
	m.pendingStreamClear = false
	m.streamLive = false
	m.streamEstimateChars = 0
	m.streamEstimateStart = time.Time{}
}

func (m *model) streamAppendText(delta string) {
	m.streamCallID = ""
	m.streamCallName = ""
	m.streamCallDecoder = nil
	m.streamingText = append(m.streamingText, delta...)
	m.countStreamEstimate(delta)
	m.recordStreamingDelta(delta)
}

func (m *model) streamTransition(ev StreamEv, a streamArgs) (tea.Cmd, error) {
	phase := m.streamPhase()
	if !streamEventLegal(phase, ev) {
		return nil, fmt.Errorf("illegal stream transition %s in %s", ev, phase)
	}
	switch ev {
	case StreamEvBegin, StreamEvCancel:
		m.zeroStreamTwins()
		return nil, nil
	case StreamEvEnd:
		hadPending := m.pendingStreamClear
		m.zeroStreamTwins()
		if hadPending {
			return tea.ClearScreen, nil
		}
		return nil, nil
	case StreamEvText:
		m.streamAppendText(a.delta)
		var cmds []tea.Cmd
		if strings.Contains(a.delta, "\n") && !m.streamClearDisabled {
			now := m.now()
			m.lastStreamClear = now
			m.pendingStreamClear = false
			cmds = append(cmds, tea.ClearScreen)
		}
		if !m.fadeDisabled {
			startTick := !m.fadeActive
			m.fadeActive = true
			if startTick {
				cmds = append(cmds, streamingFadeTick())
			}
		}
		return tea.Batch(cmds...), nil
	case StreamEvClearThrottle:
		m.streamAppendText(a.delta)
		var cmds []tea.Cmd
		if !m.pendingStreamClear {
			now := m.now()
			m.pendingStreamClear = true
			if d := streamClearThrottle - now.Sub(m.lastStreamClear); d > 0 {
				cmds = append(cmds, scheduleStreamClearFlush(d))
			} else {
				m.lastStreamClear = now
				m.pendingStreamClear = false
				cmds = append(cmds, tea.ClearScreen)
			}
		}
		if !m.fadeDisabled {
			startTick := !m.fadeActive
			m.fadeActive = true
			if startTick {
				cmds = append(cmds, streamingFadeTick())
			}
		}
		return tea.Batch(cmds...), nil
	case StreamEvReasoning:
		m.streamingReasoning += a.delta
		m.countStreamEstimate(a.delta)
		if a.delta != "" {
			m.lastStreamActivity = m.now()
		}
		return nil, nil
	case StreamEvToolStart:
		m.streamCallID = a.toolID
		m.streamCallName = a.toolName
		m.streamCallDecoder = newStreamingDecoder()
		m.muteStreamLive()
		return nil, nil
	case StreamEvToolDelta:
		if a.toolID != m.streamCallID || m.streamCallDecoder == nil {
			return nil, nil
		}
		m.streamCallDecoder.feed(a.fragment)
		m.countStreamEstimate(a.fragment)
		m.lastStreamActivity = m.now()
		return nil, nil
	case StreamEvClearFlush:
		now := m.now()
		if m.pendingStreamClear && now.Sub(m.lastStreamClear) >= streamClearThrottle {
			m.lastStreamClear = now
			m.pendingStreamClear = false
			return tea.ClearScreen, nil
		}
		return nil, nil
	case StreamEvRetryDiscard:
		m.streamingText = nil
		m.streamCallID = ""
		m.streamCallName = ""
		m.streamCallDecoder = nil
		m.fadeActive = false
		m.lineAges = nil
		m.lastStreamActivity = time.Time{}
		return nil, nil
	default:
		return nil, fmt.Errorf("unhandled stream event %s", ev)
	}
}
