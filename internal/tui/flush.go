package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
)

type flushedMsg struct{}

const altScreenSettledRebuildBatch = 128

func visibleTranscriptIndexBefore(rows []transcriptRow, before int, rc rowContext) int {
	if before > len(rows) {
		before = len(rows)
	}
	for index := before - 1; index >= 0; index-- {
		if rows[index].kind != rowWelcome && !rc.skip(rows[index]) {
			return index
		}
	}
	return -1
}

func visibleTranscriptIndexAtOrAfter(rows []transcriptRow, start int, rc rowContext) int {
	for index := max(start, 0); index < len(rows); index++ {
		if rows[index].kind != rowWelcome && !rc.skip(rows[index]) {
			return index
		}
	}
	return -1
}

func unsafeSettledGroupBoundary(previous transcriptRow, current transcriptRow) bool {
	return isSuccessfulExploreResult(previous) && isSuccessfulExploreResult(current) ||
		previous.kind == rowSpecialist && current.kind == rowSpecialist
}

func transcriptDependencyKey(row transcriptRow) (string, bool) {
	id := row.id
	if row.kind == rowPermission && id == "" && row.permission != nil {
		id = row.permission.ToolCallID
	}
	switch row.kind {
	case rowToolCall, rowToolResult, rowPermission:
		if id != "" {
			return rcKey(row.runID, id), true
		}
	}
	return "", false
}

func transcriptDependencyBoundaryData(rows []transcriptRow) (map[string]int, []bool) {
	first := map[string]int{}
	last := map[string]int{}
	for index, row := range rows {
		if key, ok := transcriptDependencyKey(row); ok {
			if _, exists := first[key]; !exists {
				first[key] = index
			}
			last[key] = index
		}
	}
	safe := make([]bool, len(rows)+1)
	active := 0
	seen := map[string]bool{}
	safe[0] = true
	for index, row := range rows {
		if key, ok := transcriptDependencyKey(row); ok {
			if !seen[key] {
				seen[key] = true
				active++
			}
			if last[key] == index {
				active--
			}
		}
		safe[index+1] = active == 0
	}
	return first, safe
}

func settledGroupStart(rows []transcriptRow, index int, rc rowContext, dependencyFirst map[string]int) int {
	if index < 0 {
		return 0
	}
	explore := isSuccessfulExploreResult(rows[index])
	for {
		previous := visibleTranscriptIndexBefore(rows, index, rc)
		if previous < 0 {
			break
		}
		if explore && !isSuccessfulExploreResult(rows[previous]) {
			break
		}
		if !explore && rows[previous].kind != rowSpecialist {
			break
		}
		index = previous
	}
	if explore {
		if key, ok := transcriptDependencyKey(rows[index]); ok {
			if first, exists := dependencyFirst[key]; exists && first < index {
				return first
			}
		}
	}
	return index
}

func visibleSpecialistTranscriptRowBefore(rows []transcriptRow, before int, rc rowContext) bool {
	if before > len(rows) {
		before = len(rows)
	}
	for index := 0; index < before; index++ {
		if rows[index].kind == rowSpecialist && !rc.skip(rows[index]) {
			return true
		}
	}
	return false
}

func safeAltScreenSettledFrontier(rows []transcriptRow, frontier int) int {
	if frontier < 0 {
		return 0
	}
	if frontier > len(rows) {
		frontier = len(rows)
	}
	rc := buildRowContext(rows)
	dependencyFirst, dependencySafe := transcriptDependencyBoundaryData(rows)
	for frontier > 0 {
		for frontier > 0 && !dependencySafe[frontier] {
			frontier--
		}
		if frontier == 0 {
			return 0
		}
		previousIndex := visibleTranscriptIndexBefore(rows, frontier, rc)
		nextIndex := visibleTranscriptIndexAtOrAfter(rows, frontier, rc)
		if previousIndex < 0 {
			return frontier
		}
		if nextIndex < 0 {
			if !isSuccessfulExploreResult(rows[previousIndex]) && rows[previousIndex].kind != rowSpecialist {
				return frontier
			}
		} else if !unsafeSettledGroupBoundary(rows[previousIndex], rows[nextIndex]) {
			return frontier
		}
		frontier = settledGroupStart(rows, previousIndex, rc, dependencyFirst)
	}
	return 0
}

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
		cacheValid := m.altScreenSettledWidth == bodyWidth && m.altScreenSettledFrontier <= m.flushed &&
			m.altScreenSettledSpecialistRevision == m.specialists.revision &&
			m.altScreenSettledThemeRevision == themeRevision
		rebuild := !cacheValid
		if m.flushed-m.altScreenSettledRebuildBase >= altScreenSettledRebuildBatch {
			rebuild = true
		}
		if rebuild {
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
	m.altScreenSettledRebuildBase = 0
	m.altScreenSettledPreviousKind = rowWelcome
	m.altScreenSettledHavePreviousKind = false
	m.altScreenSettledSpecialistSummaryEmitted = false
	m.altScreenSettledSpecialistRevision = 0
	m.altScreenSettledThemeRevision = 0
	m.altScreenSettledDetailed = nil
	m.hover = hoverTarget{}
	if divider != "" && m.flushedAny {
		m.flushQueue = append(m.flushQueue, qgTheme.faint.Render(divider))
	}
}

func (m *model) rebuildAltScreenSettledItems(width int) {
	frontier := safeAltScreenSettledFrontier(m.transcript, m.flushed)
	initialContext := buildRowContext(m.transcript)
	_, haveVisibleRows := previousVisibleTranscriptKind(m.transcript, frontier, initialContext)
	if !m.altScreen || frontier == 0 || !haveVisibleRows {
		frontier = 0
		m.altScreenSettledItems = nil
		m.altScreenSettledWidth = width
		m.altScreenSettledFrontier = frontier
		m.altScreenSettledRebuildBase = m.flushed
		m.altScreenSettledDetailed = nil
		m.altScreenSettledPreviousKind = rowWelcome
		m.altScreenSettledHavePreviousKind = false
		m.altScreenSettledSpecialistSummaryEmitted = false
		m.altScreenSettledSpecialistRevision = m.specialists.revision
		m.altScreenSettledThemeRevision = themeRevision
		return
	}
	snapshot := *m
	snapshot.transcript = m.transcript[:frontier]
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
	m.altScreenSettledItems = make([]transcriptBodyItem, len(built), len(built)+4*altScreenSettledRebuildBatch)
	copy(m.altScreenSettledItems, built)
	layout := newTranscriptSettledLayout(len(m.altScreenSettledItems))
	for index := range m.altScreenSettledItems {
		m.altScreenSettledItems[index].settled = layout
	}
	m.altScreenSettledWidth = width
	m.altScreenSettledFrontier = frontier
	m.altScreenSettledRebuildBase = m.flushed
	m.altScreenSettledPreviousKind, m.altScreenSettledHavePreviousKind = previousVisibleTranscriptKind(m.transcript, frontier, initialContext)
	m.altScreenSettledSpecialistSummaryEmitted = visibleSpecialistTranscriptRowBefore(m.transcript, frontier, initialContext)
	m.altScreenSettledSpecialistRevision = m.specialists.revision
	m.altScreenSettledThemeRevision = themeRevision
	m.altScreenSettledDetailed = &transcriptDetailedSnapshot{}
}
