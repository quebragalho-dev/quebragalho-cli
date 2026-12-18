package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/i18n"
)

type keybinding struct {
	keys string
	desc string
}

type keybindingGroup struct {
	title    string
	bindings []keybinding
}

func (m model) buildKeybindingGroups() []keybindingGroup {
	increaseLabel := labelOr(m.keyBindings.increaseReasoningEffort, "Shift+\u2191")
	decreaseLabel := labelOr(m.keyBindings.decreaseReasoningEffort, "Shift+\u2193")
	sharedRunes := []rune{}
	increaseRunes := []rune(increaseLabel)
	decreaseRunes := []rune(decreaseLabel)
	for i := 0; i < len(increaseRunes) && i < len(decreaseRunes) && increaseRunes[i] == decreaseRunes[i]; i++ {
		sharedRunes = append(sharedRunes, increaseRunes[i])
	}
	sharedPrefix := ""
	if idx := strings.LastIndex(string(sharedRunes), "+"); idx >= 0 {
		sharedPrefix = string(sharedRunes)[:idx+1]
	}
	decreaseShort := strings.TrimPrefix(decreaseLabel, sharedPrefix)
	ctrlCDescription := i18n.T(i18n.Key("tui.keybindings.chat.ctrlC"))
	if m.btw.active {
		ctrlCDescription = i18n.T(i18n.Key("tui.keybindings.chat.ctrlCBTW"))
	}
	return []keybindingGroup{
		{
			title: i18n.T(i18n.Key("tui.keybindings.group.chat")),
			bindings: []keybinding{
				{"Enter", i18n.T(i18n.Key("tui.keybindings.chat.enter"))},
				{"Ctrl+Enter, Ctrl+X Ctrl+S", i18n.T(i18n.Key("tui.keybindings.chat.sendQueue"))},
				{"Shift+Enter / Alt+Enter", i18n.T(i18n.Key("tui.keybindings.chat.newline"))},
				{"Esc (\u00d72)", i18n.T(i18n.Key("tui.keybindings.chat.esc"))},
				{"Ctrl+V / Alt+V", i18n.T(i18n.Key("tui.keybindings.chat.paste"))},
				{"?", i18n.T(i18n.Key("tui.keybindings.chat.help"))},
				{"Ctrl+C", ctrlCDescription},
				{i18n.T(i18n.Key("tui.keybindings.chat.ctrlXLetterKey")), i18n.T(i18n.Key("tui.keybindings.chat.ctrlXLetter"))},
				{"Ctrl+X ?", i18n.T(i18n.Key("tui.keybindings.chat.ctrlXHelp"))},
			},
		},
		{
			title: i18n.T(i18n.Key("tui.keybindings.group.model")),
			bindings: []keybinding{
				{labelOr(m.keyBindings.cycleReasoning, "Ctrl+T") + " \u00b7 " + increaseLabel + "/" + decreaseShort, i18n.T(i18n.Key("tui.keybindings.model.reasoning"))},
				{"Shift+Tab", i18n.T(i18n.Key("tui.keybindings.model.permissionMode"))},
			},
		},
		{
			title: i18n.T(i18n.Key("tui.keybindings.group.navigation")),
			bindings: []keybinding{
				{"PgUp / PgDn / ↑↓", i18n.T(i18n.Key("tui.keybindings.navigation.pageScroll"))},
				{"Ctrl+P / Ctrl+N", i18n.T(i18n.Key("tui.keybindings.navigation.prevNext"))},
				{labelOr(m.keyBindings.toggleDetailed, "Ctrl+O"), i18n.T(i18n.Key("tui.keybindings.navigation.toggleDetailed"))},
				{labelOr(m.keyBindings.toggleSidebar, "Ctrl+B"), i18n.T(i18n.Key("tui.keybindings.navigation.toggleSidebar"))},
				{labelOr(m.keyBindings.toggleMouse, "Ctrl+E"), i18n.T(i18n.Key("tui.keybindings.navigation.toggleMouse"))},
				{"Tab", i18n.T(i18n.Key("tui.keybindings.navigation.confirm"))},
			},
		},
		{
			title: i18n.T(i18n.Key("tui.keybindings.group.specialists")),
			bindings: []keybinding{
				{i18n.T(i18n.Key("tui.keybindings.specialists.clickKey")), i18n.T(i18n.Key("tui.keybindings.specialists.open"))},
				{i18n.T(i18n.Key("tui.keybindings.specialists.backKey")), i18n.T(i18n.Key("tui.keybindings.specialists.back"))},
				{i18n.T(i18n.Key("tui.keybindings.specialists.favoriteKey")), i18n.T(i18n.Key("tui.keybindings.specialists.favorite"))},
				{i18n.T(i18n.Key("tui.keybindings.specialists.renameKey")), i18n.T(i18n.Key("tui.keybindings.specialists.rename"))},
				{i18n.T(i18n.Key("tui.keybindings.specialists.toolKey")), i18n.T(i18n.Key("tui.keybindings.specialists.tool"))},
				{i18n.T(i18n.Key("tui.keybindings.specialists.rightKey")), i18n.T(i18n.Key("tui.keybindings.specialists.right"))},
			},
		},
		{
			title: i18n.T(i18n.Key("tui.keybindings.group.subagents")),
			bindings: []keybinding{
				{"Ctrl+G / ↓", i18n.T(i18n.Key("tui.keybindings.subagents.panel"))},
				{"↑↓ · Enter · x", i18n.T(i18n.Key("tui.keybindings.subagents.choose"))},
				{"← → · Esc", i18n.T(i18n.Key("tui.keybindings.subagents.switch"))},
			},
		},
	}
}

func keybindingHelpFooter() string {
	return i18n.T(i18n.Key("tui.keybindings.footer"))
}

func (m model) renderKeybindingHelpLines(innerWidth int) []string {
	groups := m.buildKeybindingGroups()
	keyColumn := keybindingKeyColumnWidth(groups)
	lines := make([]string, 0, 64)
	for _, group := range groups {
		lines = append(lines, qgTheme.accent.Render(group.title))
		for _, binding := range group.bindings {
			lines = append(lines, formatKeybindingLine(binding, keyColumn, innerWidth))
		}
	}
	lines = append(lines, qgTheme.faint.Render(keybindingHelpFooter()))
	return lines
}

func keybindingKeyColumnWidth(groups []keybindingGroup) int {
	widest := 0
	for _, group := range groups {
		for _, binding := range group.bindings {
			if n := lipgloss.Width(binding.keys); n > widest {
				widest = n
			}
		}
	}
	return widest
}

func formatKeybindingLine(binding keybinding, keyColumn int, innerWidth int) string {
	keys := binding.keys
	pad := keyColumn - lipgloss.Width(keys)
	if pad < 0 {
		pad = 0
	}
	keyCell := qgTheme.ink.Render(keys) + strings.Repeat(" ", pad)
	descBudget := innerWidth - 2 - keyColumn - 2
	if descBudget < 4 {
		descBudget = 4
	}
	desc := qgTheme.muted.Render(truncateDisplayWidth(binding.desc, descBudget))
	return "  " + keyCell + "  " + desc
}

func (m model) renderKeybindingHelpOverlay(width int) string {
	overlayWidth := keybindingHelpOverlayWidth(width)
	lines := m.renderKeybindingHelpLines(overlayWidth - 4)
	block := styledBlockFillTitle(overlayWidth, i18n.T(i18n.Key("tui.keybindings.title")), lines, qgTheme.line, lipgloss.NewStyle())
	return centerRenderedBlock(block, width)
}

func keybindingHelpOverlayWidth(terminalWidth int) int {
	width := 76
	if terminalWidth-4 < width {
		width = terminalWidth - 4
	}
	if width < 24 {
		width = 24
	}
	return width
}
