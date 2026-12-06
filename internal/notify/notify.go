package notify

import (
	"io"
	"strings"
	"sync"
)

type Mode string

const (
	ModeOff    Mode = "off"
	ModeBell   Mode = "bell"
	ModeNotify Mode = "notify"
	ModeBoth   Mode = "both"
)

type FocusMode string

const (
	FocusUnfocused FocusMode = "unfocused"
	FocusAlways    FocusMode = "always"
	FocusFocused   FocusMode = "focused"
)

type Event int

const (
	Completion Event = iota
	AwaitingInput
)

type Config struct {
	Mode      Mode
	FocusMode FocusMode
}

const maxMessageLen = 120

type Sink interface {
	Emit(event Event, message string)
}

type Notifier struct {
	w   io.Writer
	cfg Config

	mu      sync.Mutex
	focused bool
	sinks   []Sink
}

func New(w io.Writer, cfg Config) *Notifier {
	return &Notifier{w: w, cfg: cfg}
}

func (n *Notifier) AddSink(sink Sink) {
	if sink == nil {
		return
	}
	n.mu.Lock()
	n.sinks = append(n.sinks, sink)
	n.mu.Unlock()
}

func (n *Notifier) SetFocused(focused bool) {
	n.mu.Lock()
	n.focused = focused
	n.mu.Unlock()
}

func (n *Notifier) Notify(event Event, message string) {
	if n.cfg.Mode == ModeOff || n.cfg.Mode == "" {
		return
	}

	n.mu.Lock()
	eligible := shouldEmit(n.cfg, event, n.focused)
	var sinks []Sink
	if eligible && len(n.sinks) > 0 {
		sinks = append(sinks, n.sinks...)
	}
	if eligible && n.w != nil {
		if seq := sequence(n.cfg.Mode, message); seq != "" {
			_, _ = io.WriteString(n.w, seq)
		}
	}
	n.mu.Unlock()

	for _, sink := range sinks {
		emitToSink(sink, event, message)
	}
}

type sinkPanicLogger interface {
	logSinkPanic(recovered any, event Event)
}

func emitToSink(sink Sink, event Event, message string) {
	defer func() {
		if recovered := recover(); recovered != nil {
			if logger, ok := sink.(sinkPanicLogger); ok {
				logger.logSinkPanic(recovered, event)
			}
		}
	}()
	sink.Emit(event, message)
}

func DefaultMessage(event Event) string {
	if event == AwaitingInput {
		return "QG: needs input"
	}
	return "QG: ready"
}

func shouldEmit(cfg Config, _ Event, focused bool) bool {
	if cfg.Mode == ModeOff || cfg.Mode == "" {
		return false
	}
	switch cfg.FocusMode {
	case FocusAlways:
		return true
	case FocusFocused:
		return focused
	default:
		return !focused
	}
}

func sequence(mode Mode, message string) string {
	switch mode {
	case ModeBell:
		return "\x07"
	case ModeNotify:
		return "\x1b]9;" + sanitizeMessage(message) + "\x07"
	case ModeBoth:
		return "\x07\x1b]9;" + sanitizeMessage(message) + "\x07"
	default:
		return ""
	}
}

func sanitizeMessage(s string) string {
	var b strings.Builder
	count := 0
	for _, r := range s {
		if r == 0x1b || r == 0x07 || r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			continue
		}
		b.WriteRune(r)
		count++
		if count >= maxMessageLen {
			break
		}
	}
	return b.String()
}
