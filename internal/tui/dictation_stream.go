package tui

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/dictation"
)

type sttPartialMsg struct {
	sessionID int64
	text      string
	final     bool
}

func (m model) startStreamingDictation() (model, tea.Cmd) {
	chunks, stop, err := m.dictation.recorder.StartStreaming()
	if err != nil {
		sid := m.dictation.sessionID
		_ = m.dictation.transition(DictEvStartedErr, dictArgs{sessionID: sid})
		return m.appendSystemNotice(dictationErrorText(err)), nil
	}
	_ = m.dictation.transition(DictEvStartedOK, dictArgs{sessionID: m.dictation.sessionID, streamStop: stop})

	sink := m.runtimeMessageSink
	ctx := m.dictation.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	transcriber := m.dictation.transcriber
	submit := m.dictation.cfg.AutoSubmitEnabled()
	sessionID := m.dictation.sessionID

	tapped := make(chan []byte, 16)
	go func() {
		defer close(tapped)
		for chunk := range chunks {
			if sink != nil {
				sink(sttLevelMsg{level: dictation.ChunkLevel(chunk)})
			}
			select {
			case tapped <- chunk:
			case <-ctx.Done():
				return
			}
		}
	}()

	streamCmd := func() tea.Msg {
		onPartial := func(text string, final bool) {
			if sink != nil {
				sink(sttPartialMsg{sessionID: sessionID, text: text, final: final})
			}
		}
		text, err := transcriber.StreamTranscribe(ctx, tapped, onPartial)
		return dictationTranscribedMsg{sessionID: sessionID, text: text, err: err, submit: submit, streaming: true}
	}
	return m, streamCmd
}

func (m model) handleDictationPartial(msg sttPartialMsg) model {
	if msg.sessionID != m.dictation.sessionID {
		return m
	}
	if m.dictation.phase != dictRecording && m.dictation.phase != dictTranscribing {
		return m
	}
	m.applyStreamingText(msg.text)
	return m
}

func (m *model) applyStreamingText(text string) {
	state := m.currentComposerState()
	runes := []rune(state.text)
	if !m.dictation.regionActive {
		m.dictation.regionActive = true
		m.dictation.regionStart = state.cursor
		m.dictation.regionEnd = state.cursor
		m.dictation.regionPrefix = ""
		m.dictation.regionAnchor = string(runes[:state.cursor])
		if needsLeadingSpace(state) {
			m.dictation.regionPrefix = " "
		}
	} else if m.dictation.regionStart < 0 || m.dictation.regionStart > len(runes) || m.dictation.regionEnd < m.dictation.regionStart || m.dictation.regionEnd > len(runes) {
		m.dictation.regionStart = state.cursor
		m.dictation.regionEnd = state.cursor
		m.dictation.regionPrefix = ""
		if needsLeadingSpace(state) {
			m.dictation.regionPrefix = " "
		}
		m.dictation.regionAnchor = string(runes[:state.cursor])
	} else {
		prefix := string(runes[:m.dictation.regionStart])
		anchor := m.dictation.regionAnchor
		switch {
		case prefix == anchor:
		case len(prefix) > len(anchor) && strings.HasPrefix(prefix, anchor):
			delta := len([]rune(prefix)) - len([]rune(anchor))
			m.dictation.regionStart += delta
			m.dictation.regionEnd += delta
			m.dictation.regionAnchor = prefix
		case len(anchor) > len(prefix) && strings.HasPrefix(anchor, prefix):
			delta := len([]rune(anchor)) - len([]rune(prefix))
			m.dictation.regionStart -= delta
			m.dictation.regionEnd -= delta
			m.dictation.regionAnchor = prefix
		default:
			m.dictation.regionStart = state.cursor
			m.dictation.regionEnd = state.cursor
			m.dictation.regionPrefix = ""
			m.dictation.regionAnchor = string(runes[:state.cursor])
		}
	}
	rendered := m.dictation.regionPrefix + text
	cleared, nextPreviews := deleteComposerRangeWithPastePreviews(state, m.composerPastePreviews, m.dictation.regionStart, m.dictation.regionEnd)
	outsideCursor := -1
	if state.cursor < m.dictation.regionStart {
		outsideCursor = state.cursor
	} else if state.cursor > m.dictation.regionEnd {
		outsideCursor = state.cursor - (m.dictation.regionEnd - m.dictation.regionStart) + len([]rune(rendered))
	}
	insertAt := m.dictation.regionStart
	cleared.cursor = insertAt
	nextPreviews = composerPastePreviewsAfterInsert(nextPreviews, insertAt, len([]rune(rendered)))
	updated := insertComposerText(cleared, rendered)
	if outsideCursor >= 0 {
		updated.cursor = outsideCursor
	}
	m.dictation.regionEnd = m.dictation.regionStart + len([]rune(rendered))
	m.setComposerState(updated)
	m.composerPastePreviews = nextPreviews
}

func (m model) commitDictationRegion() model {
	m.dictation.regionActive = false
	m.dictation.regionStart = 0
	m.dictation.regionEnd = 0
	m.dictation.regionPrefix = ""
	m.dictation.regionAnchor = ""
	return m
}

func (m model) discardDictationRegion() model {
	if m.dictation.regionActive {
		state := m.currentComposerState()
		nextState, nextPreviews := deleteComposerRangeWithPastePreviews(state, m.composerPastePreviews, m.dictation.regionStart, m.dictation.regionEnd)
		m.setComposerState(nextState)
		m.composerPastePreviews = nextPreviews
		m.dictation.regionActive = false
	}
	return m
}
