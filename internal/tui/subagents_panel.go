package tui

import (
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/background"
	"github.com/quebragalho-dev/quebragalho-cli/internal/i18n"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/specialist"
)

func (m model) composerCursorOnLastVisualLine() bool {
	width := chatWidth(m.width)
	if width < 8 {
		return true
	}
	state := normalizeComposerState(m.currentComposerState())
	if state.text == "" {
		return true
	}
	previews := validComposerPastePreviews(state, m.composerPastePreviews)
	displayState := composerDisplayStateForPastePreviews(state, previews)
	segments := composerWrappedVisualLines(m.input, displayState, maxInt(1, width-4))
	if len(segments) <= 1 {
		return true
	}
	return composerCursorVisualLine(segments, displayState.cursor) >= len(segments)-1
}

func (m model) subagentsEnterOpens() bool {
	return m.subagents.expanded && m.subagentsPanelVisible() && m.noBlockingModal() && !m.subchat.active
}

func (m model) openSelectedSubagent() (model, tea.Cmd) {
	rows := m.subagents.visibleRows(m.now())
	if m.subagents.selected < 0 || m.subagents.selected >= len(rows) {
		return m, nil
	}
	row := rows[m.subagents.selected]
	sessionID := row.sessionID
	if sessionID == "" {
		if resolved, _ := m.resolveSubagentSession(row); resolved != "" {
			sessionID = resolved
		}
	}
	if sessionID == "" {
		sessionID = row.key
	}
	if strings.TrimSpace(sessionID) == "" {
		m = m.showTransientNoticeInline(i18n.T("tui.subagents.notice.unknownSession"), transientNoticeWarning)
		return m, nil
	}
	title := row.name
	if strings.TrimSpace(row.description) != "" {
		title += " · " + strings.TrimSpace(row.description)
	}
	if errText := m.subchat.enter(m.sessionStore, sessionID, title, m.chatScrollOffset); errText != "" {
		m = m.showTransientNoticeInline(errText, transientNoticeWarning)
		return m, nil
	}
	order := make([]string, 0, len(rows))
	for i := range rows {
		order = append(order, rows[i].key)
	}
	m.subchat.panelOrder = order
	m.subchat.panelIndex = m.subagents.selected
	m.subagents.expanded = false
	return m, nil
}

func (m model) panelRowByOrderID(id string) (subagentRow, bool) {
	for _, row := range m.subagents.visibleRows(m.now()) {
		if row.key == id || row.callKey == id || (row.sessionID != "" && row.sessionID == id) {
			return row, true
		}
	}
	return subagentRow{}, false
}

func (m model) subchatPanelOrder() []string {
	if len(m.subchat.panelOrder) > 0 {
		return m.subchat.panelOrder
	}
	rows := m.subagents.visibleRows(m.now())
	order := make([]string, 0, len(rows))
	for _, row := range rows {
		order = append(order, row.key)
	}
	return order
}

func (m model) stepSubchatPanel(delta int) (model, tea.Cmd) {
	order := m.subchatPanelOrder()
	if len(order) == 0 {
		return m, nil
	}
	current := m.subchat.panelIndex
	if len(m.subchat.panelOrder) == 0 {
		current = 0
		for i, id := range order {
			if row, ok := m.panelRowByOrderID(id); ok {
				session := row.sessionID
				if session == "" {
					session = row.key
				}
				if session == m.subchat.childSessionID {
					current = i
					break
				}
			}
		}
	}
	next := (current + delta%len(order) + len(order)) % len(order)
	m.subchat.panelOrder = order
	m.subchat.panelIndex = next
	key := order[next]
	row, ok := m.panelRowByOrderID(key)
	if !ok {
		return m, nil
	}
	sessionID := row.sessionID
	if sessionID == "" {
		if resolved, _ := m.resolveSubagentSession(row); resolved != "" {
			sessionID = resolved
		}
	}
	if sessionID == "" {
		sessionID = row.key
	}
	title := row.name
	if strings.TrimSpace(row.description) != "" {
		title += " · " + strings.TrimSpace(row.description)
	}
	if errText := m.subchat.enter(m.sessionStore, sessionID, title, m.subchat.parentScrollOffset); errText != "" {
		m = m.showTransientNoticeInline(errText, transientNoticeWarning)
	}
	return m, nil
}

func (m model) subchatReadOnly() bool {
	return m.subchat.active && len(m.subchatPanelOrder()) > 0
}

func (m model) subchatFollowsToolCall(toolCallID string) bool {
	if !m.subchat.active || toolCallID == "" {
		return false
	}
	if row, ok := m.subchatPanelRow(); ok && row.key == toolCallID {
		return true
	}
	return false
}

func (m *model) reloadOpenSubchat(toolCallID string) {
	if m.subchatFollowsToolCall(toolCallID) {
		m.subchat.reload(m.sessionStore)
	}
}

func (m model) subagentsConfirmKey(msg tea.KeyMsg) (model, tea.Cmd, bool) {
	if !m.subagents.confirmStop {
		return m, nil, false
	}
	switch {
	case keyIs(msg, tea.KeyEsc):
		m.subagents.confirmStop = false
		return m, nil, true
	case keyText(msg) == "s" && !keyAlt(msg) && !keyHasMod(msg, tea.ModCtrl):
		key := m.subagents.confirmKey
		if m.subagents.pendingStop == nil {
			m.subagents.pendingStop = map[string]bool{}
		}
		m.subagents.pendingStop[key] = true
		m.subagents.confirmStop = false
		return m, m.buildStopCmd(key), true
	case keyText(msg) == "n" && !keyAlt(msg) && !keyHasMod(msg, tea.ModCtrl):
		m.subagents.confirmStop = false
		return m, nil, true
	default:
		return m, nil, true
	}
}

type subagentStopDoneMsg struct {
	key string
	err error
}

var liveChildPIDFunc = specialist.LiveChildPID

func (m model) buildStopCmd(key string) tea.Cmd {
	row, ok := m.subagents.rowByKey(key)
	if !ok || row.state != subagentRunning {
		return func() tea.Msg {
			return subagentStopDoneMsg{key: key, err: fmt.Errorf("%s", i18n.T("tui.subagents.err.finished"))}
		}
	}
	sessionID := row.sessionID
	if sessionID == "" {
		sessionID, _ = m.resolveSubagentSession(row)
	}
	if sessionID == "" {
		sessionID = row.key
	}
	if row.background {
		lister, ok := m.subagentTaskTool()
		if !ok {
			return func() tea.Msg {
				return subagentStopDoneMsg{key: key, err: fmt.Errorf("%s", i18n.T("tui.subagents.err.noTaskStop"))}
			}
		}
		return func() tea.Msg {
			return subagentStopDoneMsg{key: key, err: lister.KillTask(sessionID)}
		}
	}
	pid, ok := liveChildPIDFunc(sessionID)
	if !ok || pid <= 0 {
		return func() tea.Msg {
			return subagentStopDoneMsg{key: key, err: fmt.Errorf("%s", i18n.T("tui.subagents.err.noProcess"))}
		}
	}
	return func() tea.Msg {
		return subagentStopDoneMsg{key: key, err: background.TerminateProcess(pid)}
	}
}

func (m model) resolveSubagentSession(row subagentRow) (string, time.Time) {
	if m.sessionStore == nil || m.activeSession.SessionID == "" {
		return "", time.Time{}
	}
	events, err := m.sessionStore.ReadEvents(m.activeSession.SessionID)
	if err != nil {
		return "", time.Time{}
	}
	for _, event := range events {
		if event.Type != sessions.EventSpecialistStart {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			continue
		}
		if payloadString(payload, "source") != "specialist" {
			continue
		}
		child := payloadString(payload, "childSessionId")
		if child == "" {
			continue
		}
		if payloadString(payload, "toolCallId") != row.key && child != row.key && child != row.sessionID {
			continue
		}
		var startedAt time.Time
		if raw := strings.TrimSpace(payloadString(payload, "startedAt")); raw != "" {
			if parsed, parseErr := time.Parse(time.RFC3339Nano, raw); parseErr == nil {
				startedAt = parsed
			}
		}
		return child, startedAt
	}
	return "", time.Time{}
}

func subagentTickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return spinner.TickMsg{} })
}

func (m model) subagentsCompactHit(msg tea.MouseMsg) bool {
	if m.height <= 0 || m.setup.visible || m.mcpAddWizard != nil || m.mcpManager != nil || m.providerPanel != nil ||
		m.picker != nil || m.renamePrompt != nil || m.terminalAttach != nil || m.suggestionsActive() {
		return false
	}
	if m.subagents.expanded || !m.subagentsPanelVisible() {
		return false
	}
	frame, _, _ := m.transcriptHitTestLayout()
	composerLines := viewLines(m.composerBox(frame.width))
	rect := frame.footerLineRect(1 + len(composerLines))
	return rect.contains(mouseX(msg), mouseY(msg))
}

func (m model) subchatPanelRow() (subagentRow, bool) {
	if !m.subchat.active {
		return subagentRow{}, false
	}
	order := m.subchatPanelOrder()
	if len(order) == 0 {
		return subagentRow{}, false
	}
	index := m.subchat.panelIndex
	if len(m.subchat.panelOrder) == 0 {
		index = 0
		for i, id := range order {
			if row, ok := m.panelRowByOrderID(id); ok {
				session := row.sessionID
				if session == "" {
					session = row.key
				}
				if session == m.subchat.childSessionID {
					index = i
					break
				}
			}
		}
	}
	if index < 0 || index >= len(order) {
		return subagentRow{}, false
	}
	return m.panelRowByOrderID(order[index])
}

func (m model) subchatOpenRowKey() string {
	if row, ok := m.subchatPanelRow(); ok {
		return row.key
	}
	return m.subchat.childSessionID
}

func (m model) renderSubchatPanelNavBar(width int) (string, bool) {
	if !m.subchat.active || len(m.subchatPanelOrder()) == 0 {
		return "", false
	}
	row, ok := m.subchatPanelRow()
	if !ok {
		return "", false
	}
	icon := subagentStateIcon(row.state)
	left := "qg › " + icon + " " + row.name
	if strings.TrimSpace(row.description) != "" {
		left += " · " + strings.TrimSpace(row.description)
	}
	right := subagentStateWord(row.state) + " · ⏱ " + formatSpecialistElapsed(subagentElapsed(row, m.now()))
	if row.hasUsage {
		right += " · " + formatPanelTokens(row.promptTokens+row.completionTokens) + " tok"
	}
	if row.hasCost {
		right += " · " + formatPanelCostBRL(row.costBRL)
	}
	return joinHeaderLine(qgTheme.ink.Render(left), qgTheme.muted.Render(right), width), true
}

func (m model) renderSubchatPanelFooter(width int) (string, bool) {
	if !m.subchat.active || len(m.subchatPanelOrder()) == 0 {
		return "", false
	}
	if m.subagents.confirmStop {
		name := ""
		if row, ok := m.subchatPanelRow(); ok {
			name = row.name
		}
		return qgTheme.amber.Render(i18n.T("tui.subagents.confirmStop", name)), true
	}
	left := i18n.T("tui.subagents.subchat.footerLeft")
	order := m.subchatPanelOrder()
	index := m.subchat.panelIndex
	if len(m.subchat.panelOrder) == 0 {
		index = 0
		for i, id := range order {
			if row, ok := m.panelRowByOrderID(id); ok {
				session := row.sessionID
				if session == "" {
					session = row.key
				}
				if session == m.subchat.childSessionID {
					index = i
					break
				}
			}
		}
	}
	right := i18n.T("tui.subagents.subchat.footerRight", index+1, len(order))
	return joinHeaderLine(qgTheme.faint.Render(left), qgTheme.faint.Render(right), width), true
}

func subchatReadonlyBox(width int) string {
	text := i18n.T("tui.subagents.readonlyBox")
	textWidth := lipgloss.Width(text)
	inner := maxInt(textWidth+2, 20)
	if inner > maxInt(0, width-2) {
		inner = maxInt(0, width-2)
	}
	if textWidth > inner {
		text = truncateDisplayWidth(text, inner)
		textWidth = lipgloss.Width(text)
	}
	bar := strings.Repeat("┄", inner)
	pad := maxInt(0, (inner-textWidth)/2)
	line := "┆" + strings.Repeat(" ", pad) + text + strings.Repeat(" ", maxInt(0, inner-pad-textWidth)) + "┆"
	return qgTheme.faint.Render(bar + "\n" + line + "\n" + bar)
}

func (m model) subagentsPanelVisible() bool {
	return len(m.subagents.visibleRows(m.now())) > 0
}

type subagentRunState int

const (
	subagentRunning subagentRunState = iota
	subagentDone
	subagentFailed
	subagentStopped
)

const subagentRetention = 30 * time.Second

type subagentRow struct {
	key              string
	callKey          string
	name             string
	description      string
	swarm            bool
	background       bool
	state            subagentRunState
	detail           string
	startedAt        time.Time
	finishedAt       time.Time
	promptTokens     int64
	completionTokens int64
	hasUsage         bool
	modelID          string
	costBRL          float64
	hasCost          bool
	sessionID        string
	runID            int
}

type subagentsPanel struct {
	rows                []subagentRow
	expanded            bool
	selected            int
	confirmStop         bool
	confirmKey          string
	pendingTask         string
	pendingRunID        int
	pendingStop         map[string]bool
	nextBackgroundCheck time.Time
}

func (panel *subagentsPanel) find(key string) int {
	for index := range panel.rows {
		if panel.rows[index].key == key {
			return index
		}
	}
	return -1
}

func (panel *subagentsPanel) upsertStart(key, name, description string, swarm, background bool, runID int, now time.Time) {
	entry := subagentRow{
		key:         key,
		callKey:     key,
		name:        name,
		description: description,
		swarm:       swarm,
		background:  background,
		state:       subagentRunning,
		startedAt:   now,
		runID:       runID,
	}
	if index := panel.find(key); index >= 0 {
		entry.promptTokens, entry.completionTokens = 0, 0
		panel.rows[index] = entry
	} else {
		panel.rows = append(panel.rows, entry)
	}
}

func (panel *subagentsPanel) setActivity(key, detail string) {
	if index := panel.find(key); index >= 0 {
		panel.rows[index].detail = detail
	}
}

func (panel *subagentsPanel) setUsage(key string, prompt, completion int64, modelID string, costBRL float64, hasCost bool) {
	if index := panel.find(key); index >= 0 {
		panel.rows[index].promptTokens = prompt
		panel.rows[index].completionTokens = completion
		panel.rows[index].hasUsage = true
		panel.rows[index].modelID = modelID
		panel.rows[index].costBRL = costBRL
		panel.rows[index].hasCost = hasCost
	}
}

func (panel *subagentsPanel) completeToolCall(toolCallID, sessionID string, ok bool, errMsg string, now time.Time) {
	index := panel.find(toolCallID)
	if index < 0 {
		return
	}
	if sessionID != "" && sessionID != toolCallID {
		panel.rows[index].key = sessionID
		panel.rows[index].sessionID = sessionID
	}
	if panel.rows[index].background {
		return
	}
	if panel.pendingStop[toolCallID] || panel.pendingStop[panel.rows[index].key] {
		panel.rows[index].state = subagentStopped
		delete(panel.pendingStop, toolCallID)
		delete(panel.pendingStop, panel.rows[index].key)
	} else if ok {
		panel.rows[index].state = subagentDone
	} else {
		panel.rows[index].state = subagentFailed
		panel.rows[index].detail = errMsg
	}
	panel.rows[index].finishedAt = now
}

func (panel *subagentsPanel) visibleRows(now time.Time) []subagentRow {
	var out []subagentRow
	for _, row := range panel.rows {
		if row.state == subagentRunning {
			out = append(out, row)
			continue
		}
		if row.finishedAt.IsZero() || now.Sub(row.finishedAt) < subagentRetention {
			out = append(out, row)
		}
	}
	return out
}

func (panel *subagentsPanel) prune(now time.Time) {
	kept := panel.rows[:0]
	for _, row := range panel.rows {
		if row.state == subagentRunning {
			kept = append(kept, row)
			continue
		}
		if row.finishedAt.IsZero() || now.Sub(row.finishedAt) < subagentRetention {
			kept = append(kept, row)
		}
	}
	panel.rows = kept
	if panel.selected >= len(kept) {
		panel.selected = maxInt(0, len(kept)-1)
	}
	if len(kept) == 0 {
		panel.expanded = false
		panel.confirmStop = false
	}
}

func (panel *subagentsPanel) selectNext() {
	if len(panel.rows) == 0 {
		return
	}
	panel.selected = (panel.selected + 1) % len(panel.rows)
	panel.confirmStop = false
}

func (panel *subagentsPanel) selectPrev() {
	if len(panel.rows) == 0 {
		return
	}
	panel.selected = (panel.selected - 1 + len(panel.rows)) % len(panel.rows)
	panel.confirmStop = false
}

func subagentElapsed(row subagentRow, now time.Time) time.Duration {
	end := row.finishedAt
	if row.state == subagentRunning || end.IsZero() {
		end = now
	}
	if end.Before(row.startedAt) {
		return 0
	}
	return end.Sub(row.startedAt)
}

func formatPanelTokens(n int64) string {
	if n < 0 {
		n = 0
	}
	if n < 1000 {
		return strconv.FormatInt(n, 10)
	}
	if n < 1_000_000 {
		return strings.Replace(strconv.FormatFloat(float64(n)/1000, 'f', 1, 64), ".", panelDecimalSep(), 1) + "k"
	}
	return strings.Replace(strconv.FormatFloat(float64(n)/1_000_000, 'f', 1, 64), ".", panelDecimalSep(), 1) + "M"
}

func panelDecimalSep() string {
	return i18n.DecimalSep()
}

func formatPanelCostBRL(cost float64) string {
	if cost < 0 {
		cost = 0
	}
	if cost > 0 && cost < 0.01 {
		return "~R$ " + strings.Replace(strconv.FormatFloat(cost, 'f', 3, 64), ".", panelDecimalSep(), 1)
	}
	return "~R$ " + strings.Replace(strconv.FormatFloat(cost, 'f', 2, 64), ".", panelDecimalSep(), 1)
}

func (panel *subagentsPanel) totals(now time.Time) (total, running int, elapsed time.Duration, tokens int64, hasTokens bool, cost float64, hasCost bool) {
	rows := panel.visibleRows(now)
	total = len(rows)
	if total == 0 {
		return 0, 0, 0, 0, false, 0, false
	}
	oldest := rows[0].startedAt
	for _, row := range rows {
		if row.state == subagentRunning {
			running++
		}
		if row.startedAt.Before(oldest) {
			oldest = row.startedAt
		}
		if row.hasUsage {
			hasTokens = true
			tokens += row.promptTokens + row.completionTokens
		}
		if row.hasCost {
			hasCost = true
			cost += row.costBRL
		}
	}
	elapsed = now.Sub(oldest)
	if elapsed < 0 {
		elapsed = 0
	}
	return total, running, elapsed, tokens, hasTokens, cost, hasCost
}

func subagentCountNoun(total int) string {
	if total == 1 {
		return i18n.T("tui.subagents.countOne")
	}
	return i18n.T("tui.subagents.countMany", total)
}

func (panel *subagentsPanel) compactSummary(now time.Time) string {
	total, running, elapsed, tokens, hasTokens, cost, hasCost := panel.totals(now)
	if total == 0 {
		return ""
	}
	parts := []string{"● " + subagentCountNoun(total), i18n.T("tui.subagents.running", running)}
	parts = append(parts, "⏱ "+formatSpecialistElapsed(elapsed))
	if hasTokens {
		parts = append(parts, formatPanelTokens(tokens)+" tok")
	}
	if hasCost {
		parts = append(parts, formatPanelCostBRL(cost))
	}
	return strings.Join(parts, " · ")
}

func subagentStateIcon(state subagentRunState) string {
	switch state {
	case subagentRunning:
		return "●"
	case subagentDone:
		return "✓"
	case subagentFailed:
		return "✗"
	default:
		return "■"
	}
}

func subagentStateWord(state subagentRunState) string {
	switch state {
	case subagentRunning:
		return i18n.T("tui.subagents.state.running")
	case subagentDone:
		return i18n.T("tui.subagents.state.done")
	case subagentFailed:
		return i18n.T("tui.subagents.state.failed")
	default:
		return i18n.T("tui.subagents.state.stopped")
	}
}

func stateCountsLabel(counts map[subagentRunState]int) string {
	order := []subagentRunState{subagentRunning, subagentDone, subagentFailed, subagentStopped}
	words := map[subagentRunState]i18n.Key{
		subagentRunning: "tui.subagents.counts.running",
		subagentDone:    "tui.subagents.counts.done",
		subagentFailed:  "tui.subagents.counts.failed",
		subagentStopped: "tui.subagents.counts.stopped",
	}
	parts := []string{}
	for _, state := range order {
		if counts[state] > 0 {
			parts = append(parts, i18n.T(words[state], counts[state]))
		}
	}
	return strings.Join(parts, " · ")
}

func (m model) renderSubagentsExpandedBox(width int) string {
	if !m.subagents.expanded {
		return ""
	}
	now := m.now()
	if len(m.subagents.visibleRows(now)) == 0 {
		return ""
	}
	body := m.renderSubagentsExpanded(width-4, now)
	if body == "" {
		return ""
	}
	return styledBlockFill(width, strings.Split(body, "\n"), qgTheme.line, qgTheme.panel)
}

func (m model) renderSubagentsExpanded(width int, now time.Time) string {
	rows := m.subagents.visibleRows(now)
	if len(rows) == 0 {
		return ""
	}
	if m.subagents.selected >= len(rows) {
		m.subagents.selected = len(rows) - 1
	}
	counts := map[subagentRunState]int{}
	for _, row := range rows {
		counts[row.state]++
	}
	_, _, elapsed, tokens, hasTokens, cost, hasCost := m.subagents.totals(now)
	total := i18n.T("tui.subagents.total", formatSpecialistElapsed(elapsed))
	if hasTokens {
		total += " · " + formatPanelTokens(tokens) + " tok"
	}
	if hasCost {
		total += " · " + formatPanelCostBRL(cost)
	}
	header := i18n.T("tui.subagents.header", stateCountsLabel(counts))
	lines := []string{qgTheme.faint.Render(header + "  " + total)}
	for index, row := range rows {
		icon := subagentStateIcon(row.state)
		var styled string
		switch row.state {
		case subagentRunning, subagentDone:
			styled = qgTheme.green.Render(icon)
		case subagentFailed:
			styled = qgTheme.red.Render(icon)
		default:
			styled = qgTheme.faint.Render(icon)
		}
		text := styled + " " + row.name
		if strings.TrimSpace(row.detail) != "" {
			text += " " + subagentDetailLabel(strings.TrimSpace(row.detail))
		}
		text += " · " + subagentStateWord(row.state)
		text += " · ⏱ " + formatSpecialistElapsed(subagentElapsed(row, now))
		if row.hasUsage {
			text += " · " + formatPanelTokens(row.promptTokens+row.completionTokens) + " tok"
		}
		if row.hasCost {
			text += " · " + formatPanelCostBRL(row.costBRL)
		}
		if index == m.subagents.selected {
			text = qgTheme.accent.Render("❯ ") + text
		}
		lines = append(lines, fitStyledLine(text, maxInt(1, width)))
	}
	if m.subagents.confirmStop {
		name := ""
		for _, row := range rows {
			if row.key == m.subagents.confirmKey {
				name = row.name
				break
			}
		}
		lines = append(lines, qgTheme.amber.Render(i18n.T("tui.subagents.confirmStop", name)))
	} else {
		lines = append(lines, qgTheme.faint.Render(i18n.T("tui.subagents.expandedHint")))
	}
	return strings.Join(lines, "\n")
}

func (m model) subagentsCompactLine(width int) string {
	now := m.now()
	rows := m.subagents.visibleRows(now)
	if len(rows) == 0 {
		return ""
	}
	summary := m.subagents.compactSummary(now)
	if summary == "" {
		return ""
	}
	hint := i18n.T("tui.subagents.compactHint")
	head := summary
	tail := ""
	if index := strings.Index(summary, " "); index >= 0 {
		head, tail = summary[:index], summary[index:]
	}
	icon := qgTheme.green.Render(head)
	if strings.HasPrefix(summary, "✗") {
		icon = qgTheme.red.Render(head)
	}
	line := icon + tail + "  " + qgTheme.faint.Render(hint)
	if width > 0 && lipgloss.Width(line) > width {
		line = fitStyledLine(line, width)
	}
	return line
}

func subagentDetailLabel(detail string) string {
	switch detail {
	case "turno encerrado":
		return i18n.T("tui.subagents.detail.turnEnded")
	case "execução cancelada":
		return i18n.T("tui.subagents.detail.cancelled")
	case "parado":
		return i18n.T("tui.subagents.state.stopped")
	default:
		return detail
	}
}

func (panel *subagentsPanel) setSwarmSessions(sessions map[string]string) {
	for taskID, sessionID := range sessions {
		if index := panel.find(taskID); index >= 0 {
			panel.rows[index].sessionID = sessionID
			if panel.rows[index].key == taskID {
				panel.rows[index].key = sessionID
			}
		}
	}
}

func (panel *subagentsPanel) observeSwarmRow(row transcriptRow, runID int, now time.Time) {
	if row.runID != runID {
		return
	}
	switch row.kind {
	case rowToolCall:
		if row.tool == "swarm_spawn" {
			panel.pendingTask = strings.TrimSpace(row.detail)
			panel.pendingRunID = row.runID
		}
	case rowToolResult:
		switch row.tool {
		case "swarm_spawn":
			match := swarmSpawnRe.FindStringSubmatch(row.detail)
			if match == nil {
				return
			}
			id := match[1]
			name := shortTaskName(panel.pendingTask)
			if name == "" {
				name = id
			}
			panel.pendingTask = ""
			panel.upsertStart(id, name, "", true, false, row.runID, now)
		case "swarm_status", "swarm_collect":
			for _, mt := range swarmStatusRe.FindAllStringSubmatch(row.detail, -1) {
				index := panel.find(mt[1])
				if index < 0 {
					continue
				}
				switch strings.ToLower(mt[2]) {
				case "done", "completed":
					panel.rows[index].state = subagentDone
					panel.rows[index].finishedAt = now
				case "failed", "error":
					panel.rows[index].state = subagentFailed
					panel.rows[index].finishedAt = now
				case "cancelled", "killed", "stopped":
					panel.rows[index].state = subagentStopped
					panel.rows[index].finishedAt = now
				default:
					panel.rows[index].state = subagentRunning
				}
			}
		}
	}
}

func (panel *subagentsPanel) indexBySession(sessionID, toolCallID string) int {
	if index := panel.find(sessionID); index >= 0 {
		return index
	}
	return panel.find(toolCallID)
}

func (panel *subagentsPanel) rowByKey(key string) (subagentRow, bool) {
	if index := panel.find(key); index >= 0 {
		return panel.rows[index], true
	}
	return subagentRow{}, false
}

func (panel *subagentsPanel) settleRun(now time.Time) {
	for index := range panel.rows {
		row := &panel.rows[index]
		if row.state != subagentRunning || row.background {
			continue
		}
		row.state = subagentFailed
		row.detail = "turno encerrado"
		row.finishedAt = now
	}
}

func (m *model) housekeepSubagents(now time.Time) {
	m.subagents.prune(now)
	m.refreshBackgroundSubagents(now)
}

type backgroundTaskLister interface {
	KillTask(taskID string) error
	BackgroundTask(taskID string) (background.Task, bool)
}

func (m model) subagentTaskTool() (backgroundTaskLister, bool) {
	if m.registry == nil {
		return nil, false
	}
	tool, ok := m.registry.Get("TaskStop")
	if !ok {
		return nil, false
	}
	lister, ok := tool.(backgroundTaskLister)
	return lister, ok
}

func (m *model) refreshBackgroundSubagents(now time.Time) {
	running := false
	for _, row := range m.subagents.rows {
		if row.state == subagentRunning && row.background {
			running = true
			break
		}
	}
	if !running || now.Before(m.subagents.nextBackgroundCheck) {
		return
	}
	m.subagents.nextBackgroundCheck = now.Add(2 * time.Second)
	lister, ok := m.subagentTaskTool()
	if !ok {
		return
	}
	for index := range m.subagents.rows {
		row := &m.subagents.rows[index]
		if row.state != subagentRunning || !row.background {
			continue
		}
		taskID := row.sessionID
		if taskID == "" {
			taskID = row.key
		}
		task, ok := lister.BackgroundTask(taskID)
		if !ok || task.Status == background.StatusRunning {
			continue
		}
		switch task.Status {
		case background.StatusCompleted:
			row.state = subagentDone
		case background.StatusKilled:
			row.state = subagentStopped
			row.detail = "parado"
		default:
			row.state = subagentFailed
			if row.detail == "" {
				row.detail = string(task.Status)
			}
		}
		if !task.CompletedAt.IsZero() {
			row.finishedAt = task.CompletedAt
		} else {
			row.finishedAt = now
		}
		m.refreshSubagentUsage(row)
	}
}

func (m model) refreshSubagentUsage(row *subagentRow) {
	if m.sessionStore == nil || m.activeSession.SessionID == "" {
		return
	}
	if sessionID, startedAt := m.resolveSubagentSession(*row); sessionID != "" {
		row.sessionID = sessionID
		if !startedAt.IsZero() {
			row.startedAt = startedAt
		}
	}
	sessionID := row.sessionID
	if sessionID == "" {
		sessionID = row.key
	}
	events, err := m.sessionStore.ReadEvents(m.activeSession.SessionID)
	if err != nil {
		return
	}
	var prompt, completion int64
	for _, event := range events {
		if event.Type != sessions.EventUsage {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			continue
		}
		if payloadString(payload, "source") != "specialist" {
			continue
		}
		if payloadString(payload, "childSessionId") != sessionID {
			continue
		}
		prompt += payloadInt64(payload, "promptTokens")
		completion += payloadInt64(payload, "completionTokens")
	}
	if prompt+completion == 0 {
		return
	}
	row.promptTokens = prompt
	row.completionTokens = completion
	row.hasUsage = true
	meta, err := m.sessionStore.Get(sessionID)
	if err != nil || meta == nil {
		return
	}
	row.modelID = strings.TrimSpace(meta.ModelID)
	info := m.apiModel(row.modelID)
	if info == nil {
		return
	}
	amount, err := info.PricingBRL.Cost(qgruntime.Usage{InputTokens: int(prompt), OutputTokens: int(completion)})
	if err != nil {
		return
	}
	cost, _ := new(big.Rat).Set(amount).Float64()
	row.costBRL = cost
	row.hasCost = true
}

func (panel *subagentsPanel) cancelAll(now time.Time) {
	for index := range panel.rows {
		row := &panel.rows[index]
		if row.state != subagentRunning || row.background {
			continue
		}
		row.state = subagentStopped
		row.detail = "execução cancelada"
		row.finishedAt = now
	}
}
