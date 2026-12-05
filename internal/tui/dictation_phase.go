package tui

import (
	"context"
	"fmt"
)

func (p dictationPhase) String() string {
	switch p {
	case dictIdle:
		return "idle"
	case dictStarting:
		return "starting"
	case dictRecording:
		return "recording"
	case dictTranscribing:
		return "transcribing"
	default:
		return "unknown"
	}
}

type DictEvent int

const (
	DictEvStart DictEvent = iota
	DictEvStartedOK
	DictEvStartedErr
	DictEvStop
	DictEvTranscribed
	DictEvCancel
	DictEvVoiceDefer
)

func (e DictEvent) String() string {
	switch e {
	case DictEvStart:
		return "start"
	case DictEvStartedOK:
		return "startedOK"
	case DictEvStartedErr:
		return "startedErr"
	case DictEvStop:
		return "stop"
	case DictEvTranscribed:
		return "transcribed"
	case DictEvCancel:
		return "cancel"
	case DictEvVoiceDefer:
		return "voiceDefer"
	default:
		return "unknown"
	}
}

var dictLegal = map[dictationPhase]map[DictEvent]bool{
	dictIdle: {
		DictEvStart:       true,
		DictEvCancel:      true,
		DictEvTranscribed: true,
	},
	dictStarting: {
		DictEvStartedOK:   true,
		DictEvStartedErr:  true,
		DictEvCancel:      true,
		DictEvTranscribed: true,
		DictEvVoiceDefer:  true,
	},
	dictRecording: {
		DictEvStop:        true,
		DictEvCancel:      true,
		DictEvTranscribed: true,
	},
	dictTranscribing: {
		DictEvCancel:      true,
		DictEvTranscribed: true,
	},
}

func dictEventLegal(phase dictationPhase, ev DictEvent) bool {
	return dictLegal[phase][ev]
}

type dictArgs struct {
	recorder      Recorder
	transcriber   Transcriber
	ctx           context.Context
	cancel        context.CancelFunc
	streaming     bool
	streamStop    func() error
	spaceHeld     bool
	voiceStop     bool
	savedComposer dictComposerSnapshot
	sessionID     int64
}

func (d *dictationController) dictFullReset() {
	d.sessionID++
	d.phase = dictIdle
	d.recorder = nil
	d.transcriber = nil
	d.ctx = nil
	d.cancel = nil
	d.streaming = false
	d.streamStop = nil
	d.regionActive = false
	d.regionStart = 0
	d.regionEnd = 0
	d.regionPrefix = ""
	d.regionAnchor = ""
	d.savedComposer = dictComposerSnapshot{}
	d.waveBars = nil
	d.waveTick = 0
	d.spaceHeld = false
	d.voiceStopPending = false
}

func (d *dictationController) transition(ev DictEvent, a dictArgs) error {
	if !dictEventLegal(d.phase, ev) {
		return fmt.Errorf("illegal dictation transition %s in %s", ev, d.phase)
	}
	switch ev {
	case DictEvStart:
		d.recorder = a.recorder
		d.transcriber = a.transcriber
		d.ctx = a.ctx
		d.cancel = a.cancel
		d.streaming = a.streaming
		d.spaceHeld = a.spaceHeld
		d.voiceStopPending = a.voiceStop
		d.savedComposer = a.savedComposer
		d.phase = dictStarting
	case DictEvStartedOK:
		if a.sessionID != d.sessionID {
			return fmt.Errorf("stale dictation started for session %d in %d", a.sessionID, d.sessionID)
		}
		if a.streamStop != nil {
			d.streamStop = a.streamStop
		}
		if d.voiceStopPending {
			d.voiceStopPending = false
			d.phase = dictTranscribing
		} else {
			d.phase = dictRecording
		}
	case DictEvStartedErr:
		if a.sessionID != d.sessionID {
			return fmt.Errorf("stale dictation start error for session %d in %d", a.sessionID, d.sessionID)
		}
		d.dictFullReset()
	case DictEvStop:
		d.spaceHeld = false
		d.voiceStopPending = false
		d.phase = dictTranscribing
	case DictEvTranscribed:
		if a.sessionID != d.sessionID {
			return fmt.Errorf("stale dictation transcript for session %d in %d", a.sessionID, d.sessionID)
		}
		d.dictFullReset()
	case DictEvCancel:
		d.dictFullReset()
	case DictEvVoiceDefer:
		d.spaceHeld = false
		d.voiceStopPending = true
	}
	return nil
}
