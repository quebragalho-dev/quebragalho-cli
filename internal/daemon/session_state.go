package daemon

type sessEvent int

const (
	sessEventStart sessEvent = iota
	sessEventFinishDone
	sessEventFinishFailed
)

func (e sessEvent) String() string {
	switch e {
	case sessEventStart:
		return "start"
	case sessEventFinishDone:
		return "finishDone"
	case sessEventFinishFailed:
		return "finishFailed"
	default:
		return "unknown"
	}
}

func (s SessionState) String() string {
	return string(s)
}

func legalSessTransition(from SessionState, event sessEvent) (to SessionState, ok bool) {
	switch from {
	case SessionQueued:
		switch event {
		case sessEventStart:
			return SessionRunning, true
		case sessEventFinishDone:
			return SessionDone, true
		case sessEventFinishFailed:
			return SessionFailed, true
		}
		return from, false
	case SessionRunning:
		switch event {
		case sessEventStart:
			return SessionRunning, true
		case sessEventFinishDone:
			return SessionDone, true
		case sessEventFinishFailed:
			return SessionFailed, true
		}
		return from, false
	case SessionDone:
		switch event {
		case sessEventFinishDone, sessEventFinishFailed:
			return SessionDone, true
		}
		return from, false
	case SessionFailed:
		switch event {
		case sessEventFinishDone, sessEventFinishFailed:
			return SessionFailed, true
		}
		return from, false
	}
	return from, false
}
