package tui

import (
	"os"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
)

const mouseModeEnv = "QG_MOUSE_MODE"

func mouseModeFor(goos string, env func(string) string, underPRoot bool) tea.MouseMode {
	switch strings.ToLower(strings.TrimSpace(env(mouseModeEnv))) {
	case "all":
		return tea.MouseModeAllMotion
	case "cell":
		return tea.MouseModeCellMotion
	case "off", "none":
		return tea.MouseModeNone
	}
	if underPRoot {
		return tea.MouseModeCellMotion
	}
	if goos == "windows" && !windowsTerminalReportsAllMotion(env) {
		return tea.MouseModeCellMotion
	}
	return tea.MouseModeAllMotion
}

func windowsTerminalReportsAllMotion(env func(string) string) bool {
	return strings.TrimSpace(env("WT_SESSION")) != "" ||
		strings.TrimSpace(env("TERM_PROGRAM")) != ""
}

func parseTracerPid(data []byte) bool {
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "TracerPid:") {
			pid := strings.TrimSpace(line[10:])
			return pid != "0"
		}
	}
	return false
}

var isRunningUnderPRoot = sync.OnceValue(func() bool {
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return false
	}
	return parseTracerPid(data)
})

type mouseOverlayHit struct {
	x int
	y int
}

type mouseSelectionTarget struct {
	Scope string
	Kind  int
	Value string
	Index int
}

func (m model) scrollChatExtendingSelection(delta int, msg tea.MouseMsg) model {
	m = m.scrollChat(delta)
	if !m.transcriptSelection.dragging {
		return m
	}
	if line, ok := m.nearestTranscriptLineAtMouse(msg); ok {
		m.transcriptSelection.cursor = transcriptSelectionPointForMouse(line, mouseX(msg))
	}
	return m
}

func (m model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if mouseLeftPress(msg) || mouseRightPress(msg) {
		m = m.disarmCancelConfirmation()
	}
	if mouseRightPress(msg) {
		return m, pasteFromClipboardCmd()
	}
	if mouseLeftPress(msg) {
		switch {
		case m.mcpAddWizard != nil:
			if target, ok := m.selectMCPAddWizardAtMouse(msg); ok {
				if m.repeatMouseSelection(target) {
					m.clearMouseSelection()
					return m.handleMCPAddWizardMouseActivate()
				}
				m.lastMouseSelection = target
				return m, nil
			}
		case m.mcpManager != nil:
			if target, ok := m.selectMCPManagerAtMouse(msg); ok {
				if m.repeatMouseSelection(target) {
					m.clearMouseSelection()
					return m.chooseMCPManagerItem()
				}
				m.lastMouseSelection = target
				return m, nil
			}
		case m.picker != nil:
			if target, ok := m.selectPickerAtMouse(msg); ok {
				if m.repeatMouseSelection(target) {
					m.clearMouseSelection()
					return m.choosePicker()
				}
				m.lastMouseSelection = target
				return m, nil
			}
		case m.suggestionsActive():
			if target, ok := m.selectSuggestionAtMouse(msg); ok {
				if m.repeatMouseSelection(target) {
					m.clearMouseSelection()
					return m.chooseSuggestion()
				}
				m.lastMouseSelection = target
				return m, nil
			}
		}
	}
	if mouseLeftPress(msg) && !fileLinkClickModifier(mouseEvent(msg).Mod) {
		if chip, ok := m.attachmentChipAtMouse(msg); ok {
			return m.openAttachment(chip)
		}
	}
	if next, cmd, ok := m.handleComposerSelectionMouse(msg); ok {
		return next, cmd
	}
	if mouseLeftPress(msg) && m.subagentsCompactHit(msg) {
		m.subagents.expanded = true
		return m, nil
	}
	linkMod := linkClickMod(msg)
	if mouseLeftPress(msg) && fileLinkClickModifier(linkMod) {
		if line, ok := m.transcriptLineAtMouse(msg); ok {
			col := mouseX(msg) - line.textStart
			_, _, layout := m.transcriptHitTestLayout()
			index := -1
			for i, candidate := range layout.selectable {
				if candidate.bodyY == line.bodyY {
					index = i
					break
				}
			}
			if index >= 0 {
				if abs, ok := fileLinkClickTarget(layout.selectable, index, col, m.cwd, linkMod); ok {
					return m, fileLinkOpenCmd(abs)
				}
			}
		}
	}
	if next, cmd, ok := m.handleTranscriptSelectionMouse(msg); ok {
		return next, cmd
	}
	if mouseHover(msg) {
		return m.updateHoverTarget(msg), nil
	}

	switch {
	case mouseWheelUp(msg):
		m.clearMouseSelection()
		m = m.clearHover()
		if m.providerPanel != nil {
			return m.moveProviderPanel(-1), nil
		}
		if m.mcpAddWizard != nil {
			m.mcpAddWizard.move(-1)
			return m, nil
		}
		if m.mcpManager != nil {
			m.moveMCPManager(-1)
			return m, nil
		}
		if m.picker != nil {
			if m.modelPickerIsLoading() {
				return m, nil
			}
			return m.pickerMoved(-1)
		}
		if m.suggestionsActive() {
			m.moveSuggestion(-1)
			return m, nil
		}
		if m.mouseOverComposer(msg) {
			if next, ok := m.moveComposerVisualCursor(-1); ok {
				return next, nil
			}
		}
		return m.scrollChatExtendingSelection(chatWheelScrollLines, msg), nil
	case mouseWheelDown(msg):
		m.clearMouseSelection()
		m = m.clearHover()
		if m.providerPanel != nil {
			return m.moveProviderPanel(1), nil
		}
		if m.mcpAddWizard != nil {
			m.mcpAddWizard.move(1)
			return m, nil
		}
		if m.mcpManager != nil {
			m.moveMCPManager(1)
			return m, nil
		}
		if m.picker != nil {
			if m.modelPickerIsLoading() {
				return m, nil
			}
			return m.pickerMoved(1)
		}
		if m.suggestionsActive() {
			m.moveSuggestion(1)
			return m, nil
		}
		if m.mouseOverComposer(msg) {
			if next, ok := m.moveComposerVisualCursor(1); ok {
				return next, nil
			}
		}
		return m.scrollChatExtendingSelection(-chatWheelScrollLines, msg), nil
	default:
		return m, nil
	}
}

func (m model) repeatMouseSelection(target mouseSelectionTarget) bool {
	return target.Scope != "" && m.lastMouseSelection == target
}

func (m *model) clearMouseSelection() {
	m.lastMouseSelection = mouseSelectionTarget{}
}

func (m model) wantsMouseCapture() bool {
	if m.mouseReleased {
		return false
	}
	return m.altScreen && (m.setupWantsMouseCapture() || m.chatWantsMouseCapture() || m.mcpAddWizard != nil || m.mcpManager != nil || m.providerPanel != nil || m.picker != nil || m.terminalAttach != nil || m.suggestionsActive())
}

func (m model) setupWantsMouseCapture() bool {
	if !m.setup.visible {
		return false
	}
	return m.setup.stage == setupStageModel
}

func (m model) chatWantsMouseCapture() bool {
	return !m.setup.visible
}

func (m model) syncMouseCapture() (model, tea.Cmd) {
	want := m.wantsMouseCapture()
	if m.mouseCapture == want {
		return m, nil
	}
	m.mouseCapture = want
	return m, nil
}

func (m model) mouseOverComposer(msg tea.MouseMsg) bool {
	if !m.altScreen || m.height <= 0 || m.transcriptDetailed {
		return false
	}
	width := m.chatColumnWidth()
	frame := m.scrollableTranscriptFrame(m.pinnedTitleBar(width), m.footerView(width))
	return frame.composerRect.contains(mouseX(msg), mouseY(msg))
}

func lineSequenceIndex(lines []string, sequence []string) int {
	if len(sequence) == 0 || len(sequence) > len(lines) {
		return -1
	}
	for index := 0; index+len(sequence) <= len(lines); index++ {
		matched := true
		for offset := range sequence {
			if lines[index+offset] != sequence[offset] {
				matched = false
				break
			}
		}
		if matched {
			return index
		}
	}
	return -1
}

func (m *model) selectSuggestionAtMouse(msg tea.MouseMsg) (mouseSelectionTarget, bool) {
	if !m.suggestionsActive() || len(m.suggestions) == 0 {
		return mouseSelectionTarget{}, false
	}
	width := chatWidth(m.width)
	hit, ok := m.overlayMouseHit(msg, m.suggestionOverlay(width), width)
	if !ok {
		return mouseSelectionTarget{}, false
	}
	maxVisible := minInt(suggestionPaletteMaxVisible, len(m.suggestions))
	start := m.suggestionScroll.resolve(len(m.suggestions), maxVisible, clampInt(m.suggestionIdx, 0, len(m.suggestions)-1))
	row := hit.y - 3
	if row < 0 || row >= maxVisible {
		return mouseSelectionTarget{}, false
	}
	index := start + row
	m.suggestionIdx = index
	m.suggestionScroll.pin(start)
	scope := "command"
	if m.suggestionsAreFiles {
		scope = "file"
	}
	return mouseSelectionTarget{Scope: scope, Value: m.suggestions[index].Name, Index: index}, true
}

func (m *model) selectPickerAtMouse(msg tea.MouseMsg) (mouseSelectionTarget, bool) {
	if m.picker == nil || len(m.picker.items) == 0 || m.modelPickerIsLoading() {
		return mouseSelectionTarget{}, false
	}
	if m.picker.kind == pickerModel {
		return m.selectModelPickerAtMouse(msg)
	}
	return m.selectGenericPickerAtMouse(msg)
}

func (m *model) selectMCPManagerAtMouse(msg tea.MouseMsg) (mouseSelectionTarget, bool) {
	if m.mcpManager == nil {
		return mouseSelectionTarget{}, false
	}
	items := m.mcpManagerItems()
	if len(items) == 0 {
		return mouseSelectionTarget{}, false
	}
	width := chatWidth(m.width)
	hit, ok := m.overlayMouseHit(msg, m.mcpManagerOverlay(width), width)
	if !ok {
		return mouseSelectionTarget{}, false
	}
	_, itemRows := m.renderMCPManagerItemLines(maxInt(1, chatWidth(m.width)-4), items)
	baseRow := mcpManagerFirstItemRow(m.mcpViewState())
	row := hit.y - baseRow
	if row < 0 || row >= len(itemRows) || itemRows[row] < 0 {
		return mouseSelectionTarget{}, false
	}
	maxVisible := minInt(mcpManagerMaxVisible, len(items))
	start := m.mcpManager.scroll.resolve(len(items), maxVisible, clampInt(m.mcpManager.selected, 0, len(items)-1))
	index := itemRows[row]
	m.mcpManager.selected = index
	m.mcpManager.scroll.pin(start)
	return mouseSelectionTarget{Scope: "mcp-manager", Kind: int(items[index].Kind), Value: items[index].Name, Index: index}, true
}

func (m *model) selectMCPAddWizardAtMouse(msg tea.MouseMsg) (mouseSelectionTarget, bool) {
	if m.mcpAddWizard == nil {
		return mouseSelectionTarget{}, false
	}
	width := chatWidth(m.width)
	hit, ok := m.overlayMouseHit(msg, m.mcpAddWizardOverlay(width), width)
	if !ok {
		return mouseSelectionTarget{}, false
	}
	baseRow := 4
	if m.mcpAddWizard.err != "" {
		baseRow += 2
	}
	switch m.mcpAddWizard.step {
	case mcpAddWizardStepType:
		row := hit.y - baseRow
		if row < 0 || row >= len(mcpAddWizardTypes) {
			return mouseSelectionTarget{}, false
		}
		m.mcpAddWizard.selectedType = row
		m.mcpAddWizard.serverType = mcpAddWizardTypes[row].ID
		return mouseSelectionTarget{Scope: "mcp-add-wizard", Kind: int(m.mcpAddWizard.step), Value: m.mcpAddWizard.serverType, Index: row}, true
	case mcpAddWizardStepResult:
		actions := m.mcpAddWizard.resultActions()
		if len(actions) == 0 {
			return mouseSelectionTarget{}, false
		}
		rowStart := m.mcpAddWizard.mcpAddWizardResultActionStartRow()
		row := hit.y - rowStart
		if row < 0 || row >= len(actions) {
			return mouseSelectionTarget{}, false
		}
		m.mcpAddWizard.resultSelected = row
		return mouseSelectionTarget{Scope: "mcp-add-wizard", Kind: int(m.mcpAddWizard.step), Value: actions[row], Index: row}, true
	default:
		return mouseSelectionTarget{}, false
	}
}

func (m model) handleMCPAddWizardMouseActivate() (tea.Model, tea.Cmd) {
	if m.mcpAddWizard == nil {
		return m, nil
	}
	if m.mcpAddWizard.step == mcpAddWizardStepResult {
		return m.handleMCPAddWizardResultEnter()
	}
	return m.advanceMCPAddWizard()
}

func (wizard *mcpAddWizardState) mcpAddWizardResultActionStartRow() int {
	if wizard == nil {
		return 0
	}
	row := 7
	if wizard.err != "" {
		row += 2
	}
	if wizard.result.Message != "" {
		row++
	}
	row++
	return row
}

func (m *model) selectModelPickerAtMouse(msg tea.MouseMsg) (mouseSelectionTarget, bool) {
	if m.picker.kind == pickerModel && m.picker.panel {
		width := chatWidth(m.width)
		overlayWidth := paletteFrameWidth(width, modelPaletteMaxWidth)
		inner := maxInt(1, overlayWidth-4)
		hit, ok := m.overlayMouseHit(msg, m.modelPaletteOverlay(width), width)
		if !ok {
			return mouseSelectionTarget{}, false
		}
		visible, start, _ := m.modelPalettePage()
		y := 3
		if strings.TrimSpace(m.modelPickerLoadError) != "" {
			y++
		}
		lastGroup := ""
		for index, item := range visible {
			if item.Group != "" && item.Group != lastGroup {
				if hit.y == y {
					return mouseSelectionTarget{}, false
				}
				y++
				lastGroup = item.Group
			}
			height := 1
			if start+index == m.picker.selected {
				height += len(renderPaletteDetail(inner, item, true))
			}
			if hit.y >= y && hit.y < y+height {
				m.picker.selected = start + index
				m.picker.scroll.pin(start)
				return mouseSelectionTarget{Scope: "picker", Kind: int(pickerModel), Value: item.Value, Index: start + index}, true
			}
			y += height
		}
		return mouseSelectionTarget{}, false
	}
	width := chatWidth(m.width)
	hit, ok := m.overlayMouseHit(msg, m.modelPickerOverlay(width), width)
	if !ok {
		return mouseSelectionTarget{}, false
	}
	maxVisible := minInt(pickerOverlayMaxVisible, len(m.picker.items))
	start := m.picker.scroll.resolve(len(m.picker.items), maxVisible, clampInt(m.picker.selected, 0, len(m.picker.items)-1))
	y := 3
	if strings.TrimSpace(m.modelPickerLoadError) != "" {
		y++
	}
	lastGroup := ""
	for offset := 0; offset < maxVisible; offset++ {
		item := m.picker.items[start+offset]
		if item.Group != "" && item.Group != lastGroup {
			if hit.y == y {
				return mouseSelectionTarget{}, false
			}
			y++
			lastGroup = item.Group
		}
		if hit.y == y {
			m.picker.selected = start + offset
			m.picker.scroll.pin(start)
			return mouseSelectionTarget{Scope: "picker", Kind: int(m.picker.kind), Value: item.Value, Index: start + offset}, true
		}
		y++
	}
	return mouseSelectionTarget{}, false
}

func (m *model) selectGenericPickerAtMouse(msg tea.MouseMsg) (mouseSelectionTarget, bool) {
	if m.picker.kind == pickerEffort {
		return m.selectEffortPanelAtMouse(msg)
	}
	if m.picker.kind == pickerUsage {
		return mouseSelectionTarget{}, false
	}
	width := chatWidth(m.width)
	hit, ok := m.overlayMouseHit(msg, m.pickerOverlay(width), width)
	if !ok {
		return mouseSelectionTarget{}, false
	}
	if m.picker.kind == pickerTheme {
		overlayWidth := minInt(width, pickerOverlayMaxWidth)
		if overlayWidth < pickerOverlayMinWidth {
			overlayWidth = width
		}
		listWidth, _, showPreview := themePickerColumnWidths(maxInt(1, overlayWidth-4))
		if showPreview && hit.x >= listWidth+2 {
			return mouseSelectionTarget{}, false
		}
	}
	selected := clampInt(m.picker.selected, 0, len(m.picker.items)-1)
	details := pickerShowsDetails(m.picker, width)
	start := 0
	var visible []pickerItem
	upMore := 0
	downMore := 0
	if m.picker.kind == pickerConfig {
		var compact bool
		compact, start, visible, upMore, downMore, details = m.configPickerPlan(width, details)
		if compact {
			return m.selectCompactConfigPickerAtMouse(hit, visible, start, upMore, downMore)
		}
	} else {
		maxVisible := pickerMaxVisible(m.picker, width)
		start = m.picker.scroll.resolve(len(m.picker.items), maxVisible, selected)
		visible = m.picker.items[start : start+maxVisible]
	}
	overlayWidth := minInt(width, pickerOverlayMaxWidth)
	if overlayWidth < pickerOverlayMinWidth {
		overlayWidth = width
	}
	line := 3 + len(m.picker.wrappedHeader(maxInt(1, overlayWidth-4)))
	if upMore > 0 || downMore > 0 {
		line++
	}
	lastGroup := ""
	for offset, item := range visible {
		if item.Group != "" && item.Group != lastGroup {
			if hit.y == line {
				return mouseSelectionTarget{}, false
			}
			line++
			lastGroup = item.Group
		}
		rowLines := 1
		if details && item.Detail != "" {
			rowLines = 2
		}
		if hit.y >= line && hit.y < line+rowLines {
			index := start + offset
			m.picker.selected = index
			m.picker.scroll.pin(start)
			return mouseSelectionTarget{Scope: "picker", Kind: int(m.picker.kind), Value: item.Value, Index: index}, true
		}
		line += rowLines
	}
	return mouseSelectionTarget{}, false
}

func (m *model) selectCompactConfigPickerAtMouse(hit mouseOverlayHit, visible []pickerItem, start, upMore, downMore int) (mouseSelectionTarget, bool) {
	line := 1
	if upMore > 0 || downMore > 0 {
		if hit.y == line {
			return mouseSelectionTarget{}, false
		}
		line++
	}
	if len(visible) > 0 && hit.y == line {
		m.picker.selected = start
		m.picker.scroll.pin(start)
		return mouseSelectionTarget{Scope: "picker", Kind: int(m.picker.kind), Value: visible[0].Value, Index: start}, true
	}
	return mouseSelectionTarget{}, false
}

func (m model) overlayMouseHit(msg tea.MouseMsg, overlay string, width int) (mouseOverlayHit, bool) {
	lines := viewLines(overlay)
	if len(lines) == 0 {
		return mouseOverlayHit{}, false
	}
	left, lines, overlayWidth := normalizeOverlayBlock(lines, width)
	if overlayWidth <= 0 || len(lines) == 0 {
		return mouseOverlayHit{}, false
	}
	rect := m.overlayMouseRect(len(lines), width)
	if rect.height <= 0 || mouseY(msg) < rect.y || mouseY(msg) >= rect.y+rect.height {
		return mouseOverlayHit{}, false
	}
	if mouseX(msg) < left || mouseX(msg) >= left+overlayWidth {
		return mouseOverlayHit{}, false
	}
	return mouseOverlayHit{x: mouseX(msg) - left, y: mouseY(msg) - rect.y}, true
}

func (m model) overlayMouseRect(overlayHeight int, width int) tuiRect {
	if overlayHeight <= 0 {
		return tuiRect{}
	}
	if m.altScreen && m.height > 0 {
		frame := m.scrollableTranscriptFrame(m.pinnedTitleBar(width), m.footerView(width))
		visibleHeight := minInt(overlayHeight, frame.bodyRect.height)
		if visibleHeight <= 0 {
			return tuiRect{}
		}
		return tuiRect{
			y:      frame.bodyRect.y + maxInt(0, (frame.bodyRect.height-visibleHeight)/2),
			width:  width,
			height: visibleHeight,
		}
	}
	return tuiRect{
		y:      maxInt(0, (normalizedStartupHeight(m.height)-overlayHeight)/2),
		width:  width,
		height: overlayHeight,
	}
}
