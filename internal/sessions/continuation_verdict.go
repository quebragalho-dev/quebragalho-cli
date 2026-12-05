package sessions

type ContVerdict int

const (
	ContInvalid ContVerdict = iota
	ContExact
	ContReconstruct
)

func (v ContVerdict) String() string {
	switch v {
	case ContExact:
		return "exact"
	case ContReconstruct:
		return "reconstruct"
	default:
		return "invalid"
	}
}

var continuationToleratedEvents = map[EventType]bool{
	EventUsage:              true,
	EventError:              true,
	EventPermission:         true,
	EventPermissionRequest:  true,
	EventPermissionDecision: true,
	EventSessionCheckpoint:  true,
}

func decideContinuationVerdict(hasSnap, valid, fresh, goalMatch, nonEmpty bool) ContVerdict {
	switch {
	case !valid:
		return ContInvalid
	case !hasSnap || !fresh || !goalMatch || !nonEmpty:
		return ContReconstruct
	default:
		return ContExact
	}
}

func DecideResumeVerdict(snap *ContinuationSnapshot, readErr error, fresh bool, goalMatch bool) ContVerdict {
	hasSnap := snap != nil
	valid := readErr == nil
	nonEmpty := hasSnap && len(snap.Messages) > 0
	return decideContinuationVerdict(hasSnap, valid, fresh, goalMatch, nonEmpty)
}
