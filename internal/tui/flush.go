package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
)

type flushedMsg struct{}

func (m model) settledRow(row transcriptRow, rc rowContext) bool {
	switch row.kind {
	case rowToolCall:
		if row.id != "" && rc.resolved[rcKey(row.runID, row.id)] {
			return true
		}
		return !m.pending || row.runID == 0 || row.runID != m.activeRunID
	case rowPermission:
		event := row.permission
		if event == nil || event.ToolCallID == "" || event.Action != agent.PermissionActionPrompt {
			return true
		}
		if rc.decided[rcKey(row.runID, event.ToolCallID)] {
			return true
		}
		return !m.pending || row.runID == 0 || row.runID != m.activeRunID
	default:
		return true
	}
}

func (m model) settleTranscript() (model, tea.Cmd) {
	if m.width <= 0 {
		return m, nil
	}
	if m.flushed > len(m.transcript) {
		m.flushed = len(m.transcript)
	}
	oldFlushed := m.flushed
	rc := buildRowContext(m.transcript[m.flushed:])
	width := chatWidth(m.width)
	batch := []string{}
	previousKind, havePreviousKind := m.flushedPreviousKind, m.flushedHavePreviousKind
	for m.flushed < len(m.transcript) {
		row := m.transcript[m.flushed]
		if !m.settledRow(row, rc) {
			break
		}
		m.flushed++
		if row.kind == rowWelcome || rc.skip(row) {
			continue
		}
		if m.altScreen {
			m.flushedAny = true
			previousKind = row.kind
			havePreviousKind = true
			continue
		}
		rendered := m.renderRowMode(row, width, rc, true)
		if rendered == "" {
			continue
		}
		if m.flushedAny && startsTurn(row.kind) {
			rendered = "\n" + rendered
		}
		if (m.flushedAny || havePreviousKind) && previousKind == rowUser && row.kind == rowReasoning {
			rendered = "\n" + rendered
		}
		m.flushedAny = true
		batch = append(batch, rendered)
		previousKind = row.kind
		havePreviousKind = true
	}
	m.flushedPreviousKind = previousKind
	m.flushedHavePreviousKind = havePreviousKind
	if m.altScreen {
		bodyWidth := m.chatColumnWidth()
		if m.flushed != oldFlushed || m.altScreenSettledWidth != bodyWidth || m.altScreenSettledFrontier != m.flushed {
			m.rebuildAltScreenSettledItems(bodyWidth)
		}
		return m, nil
	}
	if len(batch) > 0 {
		m.flushQueue = append(m.flushQueue, strings.Join(batch, "\n"))
	}
	return m.drainFlushQueue()
}

func (m model) drainFlushQueue() (model, tea.Cmd) {
	if m.printInFlight || len(m.flushQueue) == 0 {
		return m, nil
	}
	out := strings.Join(m.flushQueue, "\n")
	m.flushQueue = nil
	m.printInFlight = true
	return m, tea.Sequence(tea.Println(out), func() tea.Msg { return flushedMsg{} })
}

func (m *model) resetFlushFrontier(divider string) {
	m.flushed = 0
	m.flushedPreviousKind = rowWelcome
	m.flushedHavePreviousKind = false
	m.altScreenSettledItems = nil
	m.altScreenSettledWidth = 0
	m.altScreenSettledFrontier = 0
	m.altScreenSettledDetailed = nil
	m.hover = hoverTarget{}
	if divider != "" && m.flushedAny {
		m.flushQueue = append(m.flushQueue, qgTheme.faint.Render(divider))
	}
}

func (m *model) rebuildAltScreenSettledItems(width int) {
	if !m.altScreen || m.flushed == 0 {
		m.altScreenSettledItems = nil
		m.altScreenSettledWidth = width
		m.altScreenSettledFrontier = m.flushed
		m.altScreenSettledDetailed = nil
		return
	}
	snapshot := *m
	snapshot.transcript = m.transcript[:m.flushed]
	snapshot.queuedMessages = nil
	snapshot.pendingSendNow = nil
	snapshot.interleave = nil
	snapshot.flushed = 0
	snapshot.flushedAny = false
	snapshot.flushedHavePreviousKind = false
	snapshot.altScreenSettledItems = nil
	snapshot.altScreenSettledWidth = 0
	snapshot.altScreenSettledFrontier = 0
	snapshot.altScreenSettledDetailed = nil
	snapshot.pending = false
	snapshot.pendingSpecReview = nil
	snapshot.fileView = fileViewState{}
	built := snapshot.transcriptBodyItems(width, "", false)
	m.altScreenSettledItems = make([]transcriptBodyItem, len(built), len(built)+256)
	copy(m.altScreenSettledItems, built)
	layout := newTranscriptSettledLayout(len(m.altScreenSettledItems))
	for index := range m.altScreenSettledItems {
		m.altScreenSettledItems[index].settled = layout
	}
	m.altScreenSettledWidth = width
	m.altScreenSettledFrontier = m.flushed
	m.altScreenSettledDetailed = &transcriptDetailedSnapshot{}
}
