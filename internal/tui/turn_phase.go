package tui

import (
	"fmt"
)

type TurnPhase int

const (
	TurnIdle TurnPhase = iota
	TurnRunning
	TurnRetryWait
	TurnDraining
	TurnExiting
)

func (p TurnPhase) String() string {
	switch p {
	case TurnIdle:
		return "idle"
	case TurnRunning:
		return "running"
	case TurnRetryWait:
		return "retryWait"
	case TurnDraining:
		return "draining"
	case TurnExiting:
		return "exiting"
	default:
		return "unknown"
	}
}

type TurnEvent int

const (
	TurnEvBegin TurnEvent = iota
	TurnEvRetryWait
	TurnEvRetryClear
	TurnEvText
	TurnEvCancel
	TurnEvResponse
	TurnEvLateResponse
	TurnEvSendNow
	TurnEvQuit
)

func (e TurnEvent) String() string {
	switch e {
	case TurnEvBegin:
		return "begin"
	case TurnEvRetryWait:
		return "retryWait"
	case TurnEvRetryClear:
		return "retryClear"
	case TurnEvText:
		return "text"
	case TurnEvCancel:
		return "cancel"
	case TurnEvResponse:
		return "response"
	case TurnEvLateResponse:
		return "lateResponse"
	case TurnEvSendNow:
		return "sendNow"
	case TurnEvQuit:
		return "quit"
	default:
		return "unknown"
	}
}

var turnLegal = map[TurnPhase]map[TurnEvent]bool{
	TurnIdle: {
		TurnEvBegin: true,
		TurnEvQuit:  true,
	},
	TurnRunning: {
		TurnEvRetryWait:  true,
		TurnEvRetryClear: true,
		TurnEvText:       true,
		TurnEvCancel:     true,
		TurnEvResponse:   true,
		TurnEvSendNow:    true,
		TurnEvQuit:       true,
	},
	TurnRetryWait: {
		TurnEvRetryClear: true,
		TurnEvText:       true,
		TurnEvCancel:     true,
		TurnEvResponse:   true,
		TurnEvSendNow:    true,
		TurnEvQuit:       true,
	},
	TurnDraining: {
		TurnEvBegin:        true,
		TurnEvLateResponse: true,
		TurnEvSendNow:      true,
		TurnEvCancel:       true,
		TurnEvQuit:         true,
	},
	TurnExiting: {
		TurnEvLateResponse: true,
		TurnEvQuit:         true,
	},
}

func turnEventLegal(phase TurnPhase, ev TurnEvent) bool {
	return turnLegal[phase][ev]
}

func (m model) turnPhase() TurnPhase {
	if m.exiting {
		return TurnExiting
	}
	if m.pending && m.activeRunID != 0 {
		if m.retryWait != nil {
			return TurnRetryWait
		}
		return TurnRunning
	}
	if len(m.flushRunIDs) > 0 {
		return TurnDraining
	}
	return TurnIdle
}

func (m model) validTurnState() bool {
	if m.retryWait != nil && (!m.pending || m.activeRunID == 0) {
		return false
	}
	if m.pendingStreamClear && (!m.pending || m.activeRunID == 0) {
		return false
	}
	if m.pending != (m.activeRunID != 0) {
		return false
	}
	if (m.runCancel != nil) != m.pending {
		if m.pending && m.runCancel == nil && m.retryWait == nil {
			return true
		}
		if m.pending {
			return false
		}
	}
	return true
}

func (m *model) clearTurnTransient() {
	m.retryWait = nil
	m.pendingStreamClear = false
}

func (m model) checkTurnEvent(ev TurnEvent) error {
	if !turnEventLegal(m.turnPhase(), ev) {
		return fmt.Errorf("illegal turn transition %s in %s", ev, m.turnPhase())
	}
	return nil
}
