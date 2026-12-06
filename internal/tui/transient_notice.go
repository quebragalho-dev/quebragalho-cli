package tui

import (
	"strings"
	"time"

	"charm.land/bubbletea/v2"
)

func (m model) modelAppliedNotice() string {
	return "Modelo: " + displayValue(m.modelName, "nenhum") + " · " + displayValue(m.providerName, "provedor padrão") + " · nível " + effortDisplayLabel(m.effortDisplay())
}

func (m model) modelAppliedNoticeFor(persistErr error) (string, transientNoticeTone) {
	if persistErr != nil {
		return m.modelAppliedNotice() + " · não salvo (" + persistErr.Error() + ")", transientNoticeWarning
	}
	return m.modelAppliedNotice(), transientNoticeSuccess
}

func (m model) effortAppliedNotice() string {
	return "Nível de raciocínio: " + effortDisplayLabel(m.effortDisplay())
}

func (m model) selfCorrectAppliedNotice() string {
	if m.selfCorrectTests {
		return "Autocorreção: ativada"
	}
	return "Autocorreção: desativada"
}

const transientNoticeDuration = 4 * time.Second

type transientNoticeTone uint8

const (
	transientNoticeInfo transientNoticeTone = iota
	transientNoticeSuccess
	transientNoticeWarning
)

type transientNotice struct {
	text string
	tone transientNoticeTone
}

type transientNoticeExpiredMsg struct {
	seq int
}

func (m model) showTransientNotice(text string, tone transientNoticeTone) (model, tea.Cmd) {
	m, shown := m.setTransientNotice(text, tone)
	if !shown {
		return m, nil
	}
	seq := m.transientNoticeSeq
	m.transientNoticeTimerSeq = seq
	return m, transientNoticeExpiryCmd(seq)
}

func (m model) showTransientNoticeInline(text string, tone transientNoticeTone) model {
	m, _ = m.setTransientNotice(text, tone)
	return m
}

func transientNoticeExpiryCmd(seq int) tea.Cmd {
	return tea.Tick(transientNoticeDuration, func(time.Time) tea.Msg {
		return transientNoticeExpiredMsg{seq: seq}
	})
}

func (m model) ensureTransientNoticeTimer() (model, tea.Cmd) {
	if m.transientNotice.text == "" || m.transientNoticeTimerSeq == m.transientNoticeSeq {
		return m, nil
	}
	m.transientNoticeTimerSeq = m.transientNoticeSeq
	return m, transientNoticeExpiryCmd(m.transientNoticeSeq)
}

func (m model) setTransientNotice(text string, tone transientNoticeTone) (model, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return m, false
	}
	m.transientNotice = transientNotice{
		text: text,
		tone: tone,
	}
	m.transientNoticeSeq++
	return m, true
}

func (m model) transientNoticeLine(width int) string {
	notice := m.transientNotice
	if strings.TrimSpace(notice.text) == "" {
		return ""
	}
	style := qgTheme.muted
	switch notice.tone {
	case transientNoticeSuccess:
		style = qgTheme.ink
	case transientNoticeWarning:
		style = qgTheme.amber
	}
	return fitStyledLine("  "+style.Render(notice.text), width)
}
