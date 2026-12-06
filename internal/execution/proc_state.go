package execution

type procState int

const (
	procRunning procState = iota
	procReaped
	procDone
)

func (s procState) String() string {
	switch s {
	case procRunning:
		return "running"
	case procReaped:
		return "reaped"
	case procDone:
		return "done"
	default:
		return "unknown"
	}
}

type procEvent int

const (
	procEvWaitReturned procEvent = iota
	procEvPublished
)

func (e procEvent) String() string {
	switch e {
	case procEvWaitReturned:
		return "waitReturned"
	case procEvPublished:
		return "published"
	default:
		return "unknown"
	}
}

func procNext(cur procState, ev procEvent) (procState, bool) {
	switch cur {
	case procRunning:
		if ev == procEvWaitReturned {
			return procReaped, true
		}
	case procReaped:
		if ev == procEvPublished {
			return procDone, true
		}
	case procDone:
	}
	return cur, false
}

type procDonePayload struct {
	waitErr   error
	exitCode  int
	report    AdapterReport
	reportErr error
	changes   []Change
}

func (process *managedProcess) transition(ev procEvent, payload *procDonePayload) bool {
	process.mu.Lock()
	defer process.mu.Unlock()
	next, ok := procNext(process.state, ev)
	if !ok {
		return false
	}
	switch ev {
	case procEvWaitReturned:
		process.state = next
		if process.reaped != nil {
			select {
			case <-process.reaped:
			default:
				close(process.reaped)
			}
		}
		return true
	case procEvPublished:
		if payload == nil {
			return false
		}
		process.waitErr = payload.waitErr
		value := payload.exitCode
		process.exitCode = &value
		process.resultReport = payload.report
		process.reportErr = payload.reportErr
		process.changes = append([]Change(nil), payload.changes...)
		process.state = next
		if process.done != nil {
			process.doneOnce.Do(func() { close(process.done) })
		}
		return true
	default:
		return false
	}
}
