package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

type StatusPhase int

const (
	StatusOff StatusPhase = iota
	StatusIdle
	StatusFlying
	StatusFlyingRefreshDue
)

func (p StatusPhase) String() string {
	switch p {
	case StatusOff:
		return "off"
	case StatusIdle:
		return "idle"
	case StatusFlying:
		return "flying"
	case StatusFlyingRefreshDue:
		return "flyingRefreshDue"
	default:
		return "unknown"
	}
}

type StatusEvent int

const (
	StatusEvStart StatusEvent = iota
	StatusEvApply
	StatusEvCancel
	StatusEvTick
	StatusEvReconfig
)

func (e StatusEvent) String() string {
	switch e {
	case StatusEvStart:
		return "start"
	case StatusEvApply:
		return "apply"
	case StatusEvCancel:
		return "cancel"
	case StatusEvTick:
		return "tick"
	case StatusEvReconfig:
		return "reconfig"
	default:
		return "unknown"
	}
}

var statusLegal = map[StatusPhase]map[StatusEvent]bool{
	StatusOff: {
		StatusEvApply:    true,
		StatusEvCancel:   true,
		StatusEvTick:     true,
		StatusEvReconfig: true,
	},
	StatusIdle: {
		StatusEvStart:    true,
		StatusEvApply:    true,
		StatusEvCancel:   true,
		StatusEvTick:     true,
		StatusEvReconfig: true,
	},
	StatusFlying: {
		StatusEvStart:    true,
		StatusEvApply:    true,
		StatusEvCancel:   true,
		StatusEvTick:     true,
		StatusEvReconfig: true,
	},
	StatusFlyingRefreshDue: {
		StatusEvStart:    true,
		StatusEvApply:    true,
		StatusEvCancel:   true,
		StatusEvTick:     true,
		StatusEvReconfig: true,
	},
}

func statusEventLegal(phase StatusPhase, ev StatusEvent) bool {
	return statusLegal[phase][ev]
}

func (m model) statusPhase() StatusPhase {
	if !m.statuslineCommandActive() {
		return StatusOff
	}
	if m.statuslineCmdInFlight {
		if m.statuslineRefreshDue {
			return StatusFlyingRefreshDue
		}
		return StatusFlying
	}
	return StatusIdle
}

type statusArgs struct {
	force   bool
	seq     int
	lines   []string
	errNote string
	gen     int
}

func (m *model) statusTransition(ev StatusEvent, a statusArgs) (tea.Cmd, error) {
	phase := m.statusPhase()
	if !statusEventLegal(phase, ev) {
		return nil, fmt.Errorf("illegal statusline transition %s in %s", ev, phase)
	}
	switch ev {
	case StatusEvStart:
		return m.statusStart(a.force), nil
	case StatusEvTick:
		if a.gen != m.statuslineTickGen {
			return nil, fmt.Errorf("stale statusline tick gen %d in %d", a.gen, m.statuslineTickGen)
		}
		if !m.statuslineCommandActive() {
			return nil, nil
		}
		return m.statusStart(false), nil
	case StatusEvApply:
		if a.seq != m.statuslineCmdSeq {
			return nil, fmt.Errorf("stale statusline seq %d in %d", a.seq, m.statuslineCmdSeq)
		}
		m.statuslineCmdInFlight = false
		m.statuslineCmdCancel = nil
		if a.errNote != "" {
			m.statuslineCmdErr = a.errNote
		} else {
			m.statuslineCmdOutput = strings.Join(a.lines, "\n")
			m.statuslineCmdErr = ""
		}
		if m.statuslineRefreshDue && m.statuslineCommandActive() {
			m.statuslineRefreshDue = false
			return m.statusStart(true), nil
		}
		return nil, nil
	case StatusEvCancel:
		if m.statuslineCmdCancel != nil {
			m.statuslineCmdCancel()
			m.statuslineCmdCancel = nil
		}
		m.statuslineCmdInFlight = false
		m.statuslineRefreshDue = false
		return nil, nil
	case StatusEvReconfig:
		if m.statuslineCmdCancel != nil {
			m.statuslineCmdCancel()
			m.statuslineCmdCancel = nil
		}
		m.statuslineCmdInFlight = false
		m.statuslineRefreshDue = false
		m.statuslineCmdStartedAt = time.Time{}
		m.statuslineCmdSeq++
		m.statuslineTickGen++
		return nil, nil
	}
	return nil, fmt.Errorf("unknown statusline event %s", ev)
}

func (m *model) statusStart(force bool) tea.Cmd {
	if m.statuslineCmdInFlight {
		if force {
			m.statuslineRefreshDue = true
		}
		return nil
	}
	refresh := time.Duration(m.statuslineCfg.EffectiveRefreshMs()) * time.Millisecond
	if !force && !m.statuslineCmdStartedAt.IsZero() && m.now().Sub(m.statuslineCmdStartedAt) < refresh {
		return nil
	}
	m.statuslineCmdInFlight = true
	m.statuslineCmdStartedAt = m.now()
	m.statuslineCmdSeq++
	seq := m.statuslineCmdSeq
	cfg := m.statuslineCfg
	stdin := string(m.statuslineStdin(m.width))
	env := statuslineChildEnv(m.width, m.height)
	timeout := time.Duration(cfg.EffectiveTimeoutMs()) * time.Millisecond
	runCtx, cancel := context.WithCancel(context.Background())
	m.statuslineCmdCancel = cancel
	done := make(chan struct{})
	m.statuslineCmdDone = done
	return func() tea.Msg {
		defer close(done)
		msg := execStatuslineRun(runCtx, cfg.Command.Command, stdin, env, timeout)
		msg.seq = seq
		return msg
	}
}
