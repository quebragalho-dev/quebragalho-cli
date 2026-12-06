package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

const (
	typedPathBurstGap     = 100 * time.Millisecond
	typedPathBurstMinKeys = 3
	typedPathCheckDelay   = 150 * time.Millisecond
)

type typedPathCheckMsg struct {
	seq int
}

func (m model) afterComposerKey(msg tea.KeyMsg) (model, tea.Cmd, bool) {
	if !typedPathKey(msg) {
		m.typedPathBurst = 0
		m.typedPathSeq++
		m.typedPathLastAt = time.Time{}
		return m, nil, false
	}
	now := m.lastKeyTime
	if m.typedPathLastAt.IsZero() || now.Sub(m.typedPathLastAt) > typedPathBurstGap {
		m.typedPathBurst = 0
	}
	m.typedPathLastAt = now
	m.typedPathBurst++
	if m.typedPathBurst < typedPathBurstMinKeys {
		return m, nil, false
	}
	if _, ok := droppedAttachmentPath(m.composerValue(), m.cwd); !ok {
		return m, nil, false
	}
	m.typedPathSeq++
	seq := m.typedPathSeq
	return m, tea.Tick(typedPathCheckDelay, func(time.Time) tea.Msg {
		return typedPathCheckMsg{seq: seq}
	}), true
}

func typedPathKey(msg tea.KeyMsg) bool {
	if keyAlt(msg) || keyHasMod(msg, tea.ModCtrl) || keyHasMod(msg, tea.ModSuper) {
		return false
	}
	if keyIs(msg, tea.KeySpace) {
		return true
	}
	return keyPrintable(msg)
}

func (m model) typedPathCheck(msg typedPathCheckMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.typedPathSeq || m.typedPathBurst < typedPathBurstMinKeys {
		return m, nil
	}
	if !m.noBlockingModal() || m.transcriptDetailed || m.subchatReadOnly() || m.picker != nil || m.pendingAskUser != nil {
		return m, nil
	}
	text := m.composerValue()
	path, ok := droppedAttachmentPath(text, m.cwd)
	if !ok {
		return m, nil
	}
	m.typedPathBurst = 0
	m.typedPathSeq++
	m.clearComposer()
	m.clearSuggestions()
	return m.handleImageCommand(path)
}
