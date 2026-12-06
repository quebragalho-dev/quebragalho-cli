package swarm

type taskPhase int

const (
	phasePending taskPhase = iota
	phaseRunning
	phaseHandingOffPending
	phaseHandingOffRunning
	phaseHandedOff
	phaseDone
	phaseFailed
)

func (p taskPhase) String() string {
	switch p {
	case phasePending:
		return "pending"
	case phaseRunning:
		return "running"
	case phaseHandingOffPending:
		return "handing-off(pending)"
	case phaseHandingOffRunning:
		return "handing-off(running)"
	case phaseHandedOff:
		return "handed-off"
	case phaseDone:
		return "done"
	case phaseFailed:
		return "failed"
	default:
		return "unknown"
	}
}

func (p taskPhase) status() TaskStatus {
	switch p {
	case phasePending, phaseHandingOffPending:
		return StatusPending
	case phaseRunning, phaseHandingOffRunning:
		return StatusRunning
	case phaseHandedOff:
		return StatusHandedOff
	case phaseDone:
		return StatusDone
	case phaseFailed:
		return StatusFailed
	default:
		return ""
	}
}

func (p taskPhase) claimed() bool {
	return p == phaseHandingOffPending || p == phaseHandingOffRunning
}

func (p taskPhase) terminal() bool {
	switch p {
	case phaseHandedOff, phaseDone, phaseFailed:
		return true
	default:
		return false
	}
}

func phaseOf(status TaskStatus, handoff bool) (taskPhase, bool) {
	switch status {
	case StatusPending:
		if handoff {
			return phaseHandingOffPending, true
		}
		return phasePending, true
	case StatusRunning:
		if handoff {
			return phaseHandingOffRunning, true
		}
		return phaseRunning, true
	case StatusHandedOff:
		if handoff {
			return phaseHandedOff, false
		}
		return phaseHandedOff, true
	case StatusDone:
		if handoff {
			return phaseDone, false
		}
		return phaseDone, true
	case StatusFailed:
		if handoff {
			return phaseFailed, false
		}
		return phaseFailed, true
	default:
		return phasePending, false
	}
}

type taskEvent int

const (
	evSetPending taskEvent = iota
	evSetRunning
	evSetDone
	evSetFailed
	evSetHandedOff
	evBegin
	evAbort
	evReserve
	evCommit
	evFinishDone
	evFinishFailed
	evReassign
)

func (e taskEvent) String() string {
	switch e {
	case evSetPending:
		return "setPending"
	case evSetRunning:
		return "setRunning"
	case evSetDone:
		return "setDone"
	case evSetFailed:
		return "setFailed"
	case evSetHandedOff:
		return "setHandedOff"
	case evBegin:
		return "begin"
	case evAbort:
		return "abort"
	case evReserve:
		return "reserve"
	case evCommit:
		return "commit"
	case evFinishDone:
		return "finishDone"
	case evFinishFailed:
		return "finishFailed"
	case evReassign:
		return "reassign"
	default:
		return "unknown"
	}
}

var allTaskPhases = []taskPhase{
	phasePending,
	phaseRunning,
	phaseHandingOffPending,
	phaseHandingOffRunning,
	phaseHandedOff,
	phaseDone,
	phaseFailed,
}

var allTaskEvents = []taskEvent{
	evSetPending,
	evSetRunning,
	evSetDone,
	evSetFailed,
	evSetHandedOff,
	evBegin,
	evAbort,
	evReserve,
	evCommit,
	evFinishDone,
	evFinishFailed,
	evReassign,
}

var taskLegal = map[taskPhase]map[taskEvent]taskPhase{
	phasePending: {
		evSetPending:   phasePending,
		evSetRunning:   phaseRunning,
		evSetDone:      phaseDone,
		evSetFailed:    phaseFailed,
		evBegin:        phaseHandingOffPending,
		evAbort:        phasePending,
		evFinishDone:   phaseDone,
		evFinishFailed: phaseFailed,
		evReassign:     phasePending,
	},
	phaseRunning: {
		evSetPending:   phasePending,
		evSetRunning:   phaseRunning,
		evSetDone:      phaseDone,
		evSetFailed:    phaseFailed,
		evBegin:        phaseHandingOffRunning,
		evAbort:        phaseRunning,
		evFinishDone:   phaseDone,
		evFinishFailed: phaseFailed,
		evReassign:     phasePending,
	},
	phaseHandingOffPending: {
		evAbort:   phasePending,
		evReserve: phaseHandingOffPending,
		evCommit:  phaseHandedOff,
	},
	phaseHandingOffRunning: {
		evAbort:   phaseRunning,
		evReserve: phaseHandingOffRunning,
		evCommit:  phaseHandedOff,
	},
	phaseHandedOff: {
		evAbort:        phaseHandedOff,
		evSetHandedOff: phaseHandedOff,
	},
	phaseDone: {
		evAbort:   phaseDone,
		evSetDone: phaseDone,
	},
	phaseFailed: {
		evAbort:     phaseFailed,
		evSetFailed: phaseFailed,
	},
}

func taskNext(cur taskPhase, ev taskEvent) (taskPhase, bool) {
	next, ok := taskLegal[cur][ev]
	return next, ok
}

func setStatusEvent(status TaskStatus) (taskEvent, bool) {
	switch status {
	case StatusPending:
		return evSetPending, true
	case StatusRunning:
		return evSetRunning, true
	case StatusDone:
		return evSetDone, true
	case StatusFailed:
		return evSetFailed, true
	case StatusHandedOff:
		return evSetHandedOff, true
	default:
		return evSetPending, false
	}
}
