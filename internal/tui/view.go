package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/i18n"
)

const (
	suggestionPaletteMaxVisible = 7
	suggestionPaletteMaxWidth   = 76
	suggestionPaletteMinWidth   = 44
	pickerOverlayMaxVisible     = 10
	pickerOverlayMaxWidth       = 92
	pickerOverlayMinWidth       = 56
	modelPickerOverlayMaxWidth  = 76
	modelPickerOverlayMinWidth  = 58
)

type layoutTier int

const (
	tierTiny layoutTier = iota
	tierNarrow
	tierMedium
	tierFull
)

func widthTier(width int) layoutTier {
	switch {
	case width >= 100:
		return tierFull
	case width >= 80:
		return tierMedium
	case width >= minStartupWidth:
		return tierNarrow
	default:
		return tierTiny
	}
}

const (
	brandMiniMascotGap       = 2
	brandMiniMascotMinHeight = 20
)

func (m model) titleBarShowsMiniMascot(width int) bool {
	if !m.titleBrandBadgeVisible() || width < minStartupWidth {
		return false
	}
	return m.height <= 0 || m.height >= brandMiniMascotMinHeight
}

func (m model) titleBarExtraRows(width int) int {
	if m.titleBarShowsMiniMascot(width) {
		return brandMiniMascotCellRows - 1
	}
	return 0
}

func (m model) titleBarRows(width int) int {
	return 2 + m.titleBarExtraRows(width)
}

func (m model) titleBar(width int) string {
	if m.titleBarShowsMiniMascot(width) {
		return m.titleBarWithMiniMascot(width)
	}
	return m.titleBarCompact(width)
}

func (m model) titleBarWithMiniMascot(width int) string {
	mascot := brandMiniMascotLines()
	gap := strings.Repeat(" ", brandMiniMascotGap)
	contentWidth := maxInt(0, width-brandMiniMascotWidth-brandMiniMascotGap)
	middle := m.titleMiniMascotContentLine(contentWidth)

	lines := make([]string, 0, len(mascot)+1)
	for row, art := range mascot {
		if row == 1 {
			lines = append(lines, fitStyledLine(art+gap+middle, width))
			continue
		}
		lines = append(lines, art+strings.Repeat(" ", maxInt(0, width-brandMiniMascotWidth)))
	}
	lines = append(lines, qgTheme.line.Render(strings.Repeat("─", maxInt(0, width))))
	return strings.Join(lines, "\n")
}

func (m model) titleMiniMascotContentLine(width int) string {
	wordmark := qgTheme.ink.Bold(true).Render("quebra") + qgTheme.accent.Bold(true).Render("galho")
	brandFull := wordmark + " " + qgTheme.faint.Render(brandTitleName)
	brandShort := qgTheme.accent.Bold(true).Render(brandTitleName)
	workspace := m.titleWorkspaceSegment()

	var candidates []headerCandidate
	if workspace == "" {
		candidates = []headerCandidate{
			{left: brandFull},
			{left: wordmark},
			{left: brandShort},
		}
	} else {
		workspaceShort := m.titleWorkspaceSegmentShort()
		candidates = []headerCandidate{
			{left: brandFull, right: workspace},
			{left: wordmark, right: workspace},
			{left: brandShort, right: workspace},
			{left: brandShort, right: workspaceShort},
			{left: brandShort, right: m.titleBranchSegment()},
		}
	}
	return startupHeaderLine(width, candidates)
}

func (m model) titleBarCompact(width int) string {
	brandFull := m.titleBrandFull()
	brandPill := m.titleBrandPill()
	brandCompact := m.titleBrandCompact()
	workspace := m.titleWorkspaceSegment()

	var candidates []headerCandidate
	if workspace == "" {
		candidates = []headerCandidate{
			{left: brandFull},
			{left: brandPill},
			{left: brandCompact},
		}
	} else {
		workspaceShort := m.titleWorkspaceSegmentShort()
		candidates = []headerCandidate{
			{left: brandFull, right: workspace},
			{left: brandPill, right: workspace},
			{left: brandPill, right: workspaceShort},
			{left: brandCompact, right: workspaceShort},
			{left: brandCompact, right: m.titleBranchSegment()},
		}
	}
	line := startupHeaderLine(width, candidates)
	return line + "\n" + qgTheme.line.Render(strings.Repeat("─", maxInt(0, width)))
}

func (m model) titleBrandBadgeVisible() bool {
	return !m.noColor && lipgloss.Writer.Profile > colorprofile.Ascii
}

func (m model) titleBrandPill() string {
	if !m.titleBrandBadgeVisible() {
		return m.titleBrandCompact()
	}
	return qgTheme.badge.Render(" " + brandTitleGlyph + " " + brandTitleName + " ")
}

func (m model) titleBrandFull() string {
	if !m.titleBrandBadgeVisible() {
		return m.titleBrandCompact() + " " + qgTheme.faint.Render("·") + " " + qgTheme.muted.Render(brandTitleFullName)
	}
	return m.titleBrandPill() + " " + qgTheme.muted.Render(brandTitleFullName)
}

func (m model) titleBrandCompact() string {
	return qgTheme.accent.Render(brandTitleGlyph) + " " + qgTheme.ink.Bold(true).Render(brandTitleName)
}

func (m model) titleWorkspaceSegment() string {
	parts := []string{}
	if branch := m.titleBranchSegment(); branch != "" {
		parts = append(parts, branch)
	}
	if pr := m.titlePRSegment(); pr != "" {
		parts = append(parts, pr)
	}
	if len(parts) > 0 {
		return strings.Join(parts, "  ")
	}
	return ""
}

func (m model) titleWorkspaceSegmentShort() string {
	parts := []string{}
	branch := strings.TrimSpace(m.gitBranch)
	if branch != "" {
		icon := qgTheme.muted.Render("")
		parts = append(parts, icon+" "+qgTheme.muted.Render(middleTruncate(branch, 22)))
	}
	if pr := m.titlePRSegment(); pr != "" {
		parts = append(parts, pr)
	}
	if len(parts) > 0 {
		return strings.Join(parts, "  ")
	}
	return ""
}

func (m model) titleBranchSegment() string {
	branch := strings.TrimSpace(m.gitBranch)
	if branch == "" {
		return ""
	}
	return qgTheme.muted.Render("") + " " + qgTheme.muted.Render(branch)
}

func (m model) titlePRSegment() string {
	return renderPRSegments(BuildPRSegments(m.prState, false))
}

func (m model) composerTopBorder(width int) string {
	model := displayValue(m.activeModelLabel(), i18n.T(i18n.KeyTUIViewNoModel))
	availableWidth := width
	rateSeg, rateWidth := m.composerRateSegment()
	padding := " "
	if rateWidth+lipgloss.Width(model) > availableWidth-4 {
		padding = ""
	}
	frameWidth := 2 + 2*len(padding)
	modelBudget := availableWidth - frameWidth - rateWidth
	if modelBudget < 8 && rateWidth > 0 {
		rateSeg = ""
		modelBudget = availableWidth - frameWidth
	}
	model = truncateDisplayWidth(model, maxInt(1, modelBudget))
	meta := rateSeg + qgTheme.ink.Render(model)
	metaWidth := lipgloss.Width(meta)
	if width < 8 {
		return qgTheme.lineStrong.Render(strings.Repeat("─", width))
	}
	if availableWidth < metaWidth+frameWidth {
		line := qgTheme.lineStrong.Render("╭" + strings.Repeat("─", availableWidth-2) + "╮")
		return line
	}
	rule := strings.Repeat("─", availableWidth-metaWidth-frameWidth)
	line := qgTheme.lineStrong.Render("╭"+rule+padding) + meta + qgTheme.lineStrong.Render(padding+"╮")
	return line
}

func (m model) composerRateSegment() (string, int) {
	rate, live := m.rateText()
	if rate == "" {
		return "", 0
	}
	if live {
		number, _, _ := strings.Cut(rate, " ")
		segment := qgTheme.accent.Render("●") + " " + qgTheme.accent.Render(number) + qgTheme.faint.Render(" tok/s") + qgTheme.faint.Render(" · ")
		return segment, lipgloss.Width("● " + rate + " · ")
	}
	segment := qgTheme.faint.Render(rate) + qgTheme.faint.Render(" · ")
	return segment, lipgloss.Width(rate + " · ")
}

func (m model) composerDividerLine(width int) string {
	if width < 8 {
		return qgTheme.lineStrong.Render(strings.Repeat("─", width))
	}
	return m.composerMeterLine(width)
}

func (m model) statusLine(width int) string {
	if m.statuslineCfg.IsCustom() {
		return m.statusLineCustom(width)
	}
	tier := widthTier(width)
	separator := qgTheme.line.Render(" │ ")
	prefix := "  "

	modeText, modeStyle := m.modeLabel()
	btwChip := ""
	if m.btw.active {
		btwChip = qgTheme.amber.Render("BTW") + qgTheme.muted.Render(" · ")
	}
	left := prefix + btwChip + qgTheme.accent.Render("●") + " " + modeStyle.Render(modeText)
	left += qgTheme.muted.Render(" · ") + qgTheme.accent.Render(m.statusEffort())
	if account := m.accountStatusLabel(); account != "" {
		left += qgTheme.muted.Render(" · ") + qgTheme.accent.Render(i18n.T(i18n.KeyTUIStatuslineAccount, account))
	}

	if tier == tierTiny {
		if m.exitConfirmActive {
			return fitStyledLine(prefix+btwChip+qgTheme.amber.Render("●")+" "+qgTheme.amber.Render(ctrlCExitConfirmLabel()), width)
		}
		if m.cancelConfirmActive {
			return fitStyledLine(prefix+btwChip+qgTheme.amber.Render("●")+" "+qgTheme.amber.Render(escCancelConfirmLabel()), width)
		}
		if m.clearConfirmActive {
			return fitStyledLine(prefix+btwChip+qgTheme.amber.Render("●")+" "+qgTheme.amber.Render(escClearConfirmLabel()), width)
		}
		if dictation := m.dictationStatusChip(); dictation != "" {
			return fitStyledLine(prefix+btwChip+dictation, width)
		}
		if goalSummary := m.goalFooterSummary(); goalSummary != "" {
			left += qgTheme.muted.Render(" · ") + qgTheme.accent.Render("◎ ") + qgTheme.muted.Render(goalSummary)
		}
		return m.statusReadout(left, width)
	}

	showWorkspace := false
	if m.exitConfirmActive {
		left = prefix + btwChip + qgTheme.amber.Render("●") + " " + qgTheme.amber.Render(ctrlCExitConfirmLabel())
	} else if m.cancelConfirmActive {
		left = prefix + btwChip + qgTheme.amber.Render("●") + " " + qgTheme.amber.Render(escCancelConfirmLabel())
	} else if m.clearConfirmActive {
		left = prefix + btwChip + qgTheme.amber.Render("●") + " " + qgTheme.amber.Render(escClearConfirmLabel())
	} else if m.dictation.downloading && (m.dictation.downloadStatus != "" || m.dictation.downloadLabel != "") {
		left = prefix + btwChip + qgTheme.accent.Render("⬇ ") + qgTheme.muted.Render(m.dictationDownloadBarText(width, prefix, btwChip))
	} else if dictation := m.dictationStatusChip(); dictation != "" && m.dictation.active() {
		left = prefix + btwChip + dictation
	} else {
		showWorkspace = true
		if voice := m.voiceModeIndicator(); voice != "" {
			left += qgTheme.muted.Render(" · ") + voice
		}
		if summary := m.backgroundTerminalSummary(); summary != "" {
			left += separator + qgTheme.muted.Render(summary)
		}
	}
	if !m.exitConfirmActive && !m.cancelConfirmActive && !m.clearConfirmActive {
		if goalSummary := m.goalFooterSummary(); goalSummary != "" {
			left += separator + qgTheme.accent.Render("◎ ") + qgTheme.muted.Render(goalSummary)
		}
		if loopSummary := m.loopFooterSummary(); loopSummary != "" {
			left += separator + qgTheme.accent.Render("↻ ") + qgTheme.muted.Render(loopSummary)
		}
	}

	if showWorkspace {
		return m.statusReadout(left, width)
	}
	return fitStyledLine(left, width)
}

func (m model) appendStatusWorkspace(left, right string, reserveAvail int) string {
	cwd := strings.TrimSpace(m.cwd)
	if cwd == "" {
		return left
	}
	sepWidth := 0
	if right != "" {
		sepWidth = lipgloss.Width(qgTheme.line.Render(" │ "))
	}
	take := minInt(lipgloss.Width(shortenPath(cwd)), reserveAvail-3-sepWidth)
	if take < 4 {
		return left
	}
	return left + qgTheme.line.Render(" │ ") + qgTheme.faint.Render(truncateDisplayWidth(shortenPath(cwd), take))
}

func nextPermissionMode(mode agent.PermissionMode) agent.PermissionMode {
	switch mode {
	case agent.PermissionModeAuto:
		return agent.PermissionModeAsk
	case agent.PermissionModeAsk:
		return agent.PermissionModeAuto
	case agent.PermissionModePlan:
		return agent.PermissionModePlan
	default:
		return agent.PermissionModeAsk
	}
}

func (m model) modeLabel() (string, lipgloss.Style) {
	switch m.permissionMode {
	case agent.PermissionModeAuto:
		return i18n.T(i18n.KeyTUIViewModeAuto), qgTheme.modeAuto
	case agent.PermissionModeAsk:
		return i18n.T(i18n.KeyTUIViewModeAsk), qgTheme.modeAsk
	case agent.PermissionModeUnsafe:
		return i18n.T(i18n.KeyTUIViewModeUnsafe), qgTheme.modeUnsafe
	case agent.PermissionModePlan:
		return i18n.T(i18n.KeyTUIViewModePlan), qgTheme.modePlan
	default:
		mode := strings.TrimSpace(string(m.permissionMode))
		if mode == "" {
			return i18n.T(i18n.KeyTUIViewModeAuto), qgTheme.modeAuto
		}
		return mode, qgTheme.muted
	}
}

func humanCount(n int) string {
	if n < 0 {
		n = 0
	}
	switch {
	case n < 1000:
		return strconv.Itoa(n)
	case n < 1_000_000:
		return humanCountScaled(float64(n)/1000, "K")
	default:
		return humanCountScaled(float64(n)/1_000_000, "M")
	}
}

func humanCountScaled(value float64, suffix string) string {
	text := fmt.Sprintf("%.1f%s", value, suffix)
	return strings.Replace(text, ".0"+suffix, suffix, 1)
}

func formatContextWindow(window int) string {
	if window <= 0 {
		return ""
	}
	if window >= 1_000_000 && window%1_000_000 < 100_000 {
		return strconv.Itoa(window/1_000_000) + "M"
	}
	return strconv.Itoa(window/1000) + "K"
}

func shortenPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return "unknown"
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if path == home {
			return "~"
		}
		if strings.HasPrefix(path, home+string(os.PathSeparator)) {
			return "~" + path[len(home):]
		}
	}
	return path
}

func gitBranch(cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return ""
	}
	gitRoot := agent.FindProjectGitRoot(cwd)
	if gitRoot == "" {
		return ""
	}
	gitPath := filepath.Join(gitRoot, ".git")
	info, err := os.Stat(gitPath)
	if err != nil {
		return ""
	}

	headPath := filepath.Join(gitPath, "HEAD")
	if !info.IsDir() {
		data, err := os.ReadFile(gitPath)
		if err != nil {
			return ""
		}
		dir := strings.TrimPrefix(strings.TrimSpace(string(data)), "gitdir: ")
		if dir == "" {
			return ""
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(gitRoot, dir)
		}
		headPath = filepath.Join(dir, "HEAD")
	}

	data, err := os.ReadFile(headPath)
	if err != nil {
		return ""
	}
	ref := strings.TrimSpace(string(data))
	if strings.HasPrefix(ref, "ref: ") {
		ref = strings.TrimPrefix(ref, "ref: ")
		return strings.TrimPrefix(ref, "refs/heads/")
	}
	if len(ref) >= 7 {
		return ref[:7]
	}
	return ref
}

func (m model) suggestionOverlay(width int) string {
	if !m.suggestionsActive() {
		return ""
	}
	title := i18n.T("tui.final.view.commandsTitle")
	query := commandSuggestionQuery(m.input.Value())
	footer := i18n.T("tui.final.view.footerExecute")
	if m.selectedCommandSuggestionRequiresInput() {
		footer = i18n.T("tui.final.view.footerInsert")
	}
	if m.suggestionsAreFiles {
		title = i18n.T("tui.final.view.filesTitle")
		query = fileSuggestionQuery(m.input.Value())
		footer = i18n.T("tui.final.view.footerInsert")
	}
	return centerRenderedBlock(renderSuggestionPalette(selectableItems(m.suggestions, m.suggestionsAreFiles), m.suggestionIdx, m.suggestionScroll, width, title, query, footer, m.suggestionsAreFiles), width)
}

func commandSuggestionQuery(value string) string {
	if query := trailingSlashToken(value); query != "" {
		return strings.TrimPrefix(query, "/")
	}
	return ""
}

func fileSuggestionQuery(value string) string {
	if token, ok := trailingAtToken(value); ok {
		return token
	}
	return ""
}

func renderSuggestionPalette(items []selectableListItem, selected int, scroll listScroll, width int, title, query, footer string, isFiles bool) string {
	if width <= 0 {
		width = defaultStartupWidth
	}
	paletteWidth := minInt(width, suggestionPaletteMaxWidth)
	if paletteWidth < suggestionPaletteMinWidth {
		paletteWidth = width
	}
	innerWidth := maxInt(1, paletteWidth-4)
	maxVisible := minInt(suggestionPaletteMaxVisible, len(items))
	visible := []selectableListItem{}
	start := 0
	if len(items) > 0 {
		selected = clampInt(selected, 0, len(items)-1)
		start = scroll.resolve(len(items), maxVisible, selected)
		visible = items[start : start+maxVisible]
	}

	labelWidth := 0
	for _, item := range visible {
		if w := lipgloss.Width(item.Label); w > labelWidth {
			labelWidth = w
		}
	}
	labelWidth = minInt(labelWidth, maxInt(8, innerWidth/2))

	lines := make([]string, 0, len(visible)+5)
	searchInset := lipgloss.Width("❯ ")
	searchPrefix := transparentSurface(qgTheme.ink).Render(strings.Repeat(" ", searchInset))
	lines = append(lines, fillPaletteLine(searchPrefix+renderSuggestionSearchLine(query, maxInt(1, innerWidth-searchInset)), innerWidth, transparentSurface))
	lines = append(lines, qgTheme.line.Render(strings.Repeat("─", innerWidth)))

	for index, item := range visible {
		absoluteIndex := start + index
		surface := transparentSurface
		marker := surface(qgTheme.faintest).Render("  ")
		if absoluteIndex == selected {
			surface = qgTheme.onSel
			marker = surface(qgTheme.accent).Render("❯ ")
		}

		labelText := truncateRunes(item.Label, labelWidth)
		label := surface(qgTheme.ink).Render(labelText)
		pad := surface(qgTheme.ink).Render(strings.Repeat(" ", maxInt(0, labelWidth-lipgloss.Width(labelText))))
		line := marker + label + pad
		if desc := strings.TrimSpace(item.Description); desc != "" {
			descWidth := innerWidth - lipgloss.Width(marker) - labelWidth - 2
			if truncated := truncateRunes(desc, maxInt(0, descWidth)); truncated != "" {
				line += surface(qgTheme.faint).Render("  " + truncated)
			}
		}
		lines = append(lines, fillPaletteLine(line, innerWidth, surface))
	}
	if len(visible) == 0 {
		message := i18n.T("tui.final.view.noCommand")
		if isFiles {
			message = i18n.T("tui.final.view.noFile")
		}
		lines = append(lines, fillPaletteLine(searchPrefix+qgTheme.faint.Render(message), innerWidth, transparentSurface))
	}

	if footer = strings.TrimSpace(footer); footer != "" {
		lines = append(lines, qgTheme.line.Render(strings.Repeat("─", innerWidth)))
		line := qgTheme.faint.Render(footer)
		lines = append(lines, fillPaletteLine(line, innerWidth, transparentSurface))
	}
	return styledBlockFillTitle(paletteWidth, strings.TrimSpace(title), lines, qgTheme.lineStrong, lipgloss.NewStyle())
}

func styledBlockFillTitle(width int, title string, lines []string, borderStyle lipgloss.Style, fill lipgloss.Style) string {
	return styledBlockFillTitleStyled(width, title, lines, borderStyle, fill, qgTheme.ink.Bold(true))
}

func styledBlockFillTitleStyled(width int, title string, lines []string, borderStyle lipgloss.Style, fill lipgloss.Style, titleStyle lipgloss.Style) string {
	if width < 4 {
		width = 4
	}
	if title = strings.TrimSpace(title); title == "" || widthTier(width) == tierTiny {
		return styledBlockFill(width, lines, borderStyle, fill)
	}
	ruleWidth := width - 2
	titleText := " " + title + " "
	titleWidth := lipgloss.Width(titleText)
	if titleWidth >= ruleWidth {
		return styledBlockFill(width, lines, borderStyle, fill)
	}

	leftRule := "──"
	rightRule := strings.Repeat("─", maxInt(0, ruleWidth-lipgloss.Width(leftRule)-titleWidth))
	top := borderStyle.Render("╭"+leftRule) + titleStyle.Render(titleText) + borderStyle.Render(rightRule+"╮")
	bottom := borderStyle.Render("╰" + strings.Repeat("─", width-2) + "╯")

	body := make([]string, 0, len(lines)+2)
	body = append(body, top)
	for _, line := range lines {
		available := width - 4
		fitted := fitStyledLine(line, available)
		pad := fill.Render(strings.Repeat(" ", maxInt(0, available-lipgloss.Width(fitted))))
		body = append(body, borderStyle.Render("│ ")+fitted+pad+borderStyle.Render(" │"))
	}
	body = append(body, bottom)
	return strings.Join(body, "\n")
}

func renderSuggestionSearchLine(query string, width int) string {
	query = strings.TrimSpace(query)
	label := qgTheme.userPrompt.Render(i18n.T("tui.final.view.searchPrompt"))
	valueWidth := maxInt(1, width-lipgloss.Width(label))
	value := qgTheme.ink.Render(truncateRunes(query, valueWidth))
	return fitStyledLine(label+value, width)
}

func transparentSurface(style lipgloss.Style) lipgloss.Style {
	return style
}

func fillPaletteLine(line string, width int, surface func(lipgloss.Style) lipgloss.Style) string {
	line = fitStyledLine(line, width)
	pad := maxInt(0, width-lipgloss.Width(line))
	if pad > 0 {
		line += surface(qgTheme.ink).Render(strings.Repeat(" ", pad))
	}
	return line
}

func centerRenderedBlock(block string, width int) string {
	if block == "" || width <= 0 {
		return block
	}
	lines := strings.Split(block, "\n")
	blockWidth := 0
	for _, line := range lines {
		if w := lipgloss.Width(line); w > blockWidth {
			blockWidth = w
		}
	}
	pad := maxInt(0, (width-blockWidth)/2)
	if pad == 0 {
		return block
	}
	return indentBlock(block, pad)
}

func selectableItems(suggestions []commandSuggestion, files bool) []selectableListItem {
	items := make([]selectableListItem, 0, len(suggestions))
	for _, suggestion := range suggestions {
		item := selectableListItem{Label: suggestion.Name, Description: suggestion.Desc}
		if files {
			item = fileSelectableItem(suggestion.Name)
		} else {
			item.Label = strings.TrimPrefix(item.Label, "/")
		}
		items = append(items, item)
	}
	return items
}

func fileSelectableItem(token string) selectableListItem {
	rel := strings.TrimPrefix(token, "@")
	rel = filepath.ToSlash(rel)
	isDir := strings.HasSuffix(rel, "/")
	cleanRel := strings.TrimSuffix(rel, "/")
	base := path.Base(cleanRel)
	if base == "." || base == "/" || base == "" {
		return selectableListItem{Label: strings.TrimPrefix(token, "@"), Description: i18n.T("tui.final.view.fileDesc")}
	}
	if isDir {
		base += "/"
	}
	dir := path.Dir(cleanRel)
	if dir == "." || dir == "" {
		return selectableListItem{Label: base}
	}
	return selectableListItem{Label: base, Description: dir}
}

func (m model) pickerOverlay(width int) string {
	if m.picker == nil {
		return ""
	}
	if m.picker.kind == pickerUsage {
		return m.usagePanelOverlay(width)
	}
	if m.picker.kind == pickerEffort {
		return m.effortPanelOverlay(width)
	}
	if m.picker.kind == pickerModel {
		return m.modelPanelOverlay(width)
	}
	if m.picker.kind == pickerTheme {
		return m.themePickerOverlay(width)
	}
	overlayWidth := minInt(width, pickerOverlayMaxWidth)
	if overlayWidth < pickerOverlayMinWidth {
		overlayWidth = width
	}
	innerWidth := maxInt(1, overlayWidth-4)
	showDetails := pickerShowsDetails(m.picker, width)
	start := 0
	visible := []pickerItem{}
	upMore, downMore := 0, 0
	compact := false
	details := showDetails
	if len(m.picker.items) > 0 {
		m.picker.selected = clampInt(m.picker.selected, 0, len(m.picker.items)-1)
		if m.picker.kind == pickerConfig {
			compact, start, visible, upMore, downMore, details = m.configPickerPlan(width, showDetails)
		} else {
			maxVisible := pickerMaxVisible(m.picker, width)
			start = m.picker.scroll.resolve(len(m.picker.items), maxVisible, m.picker.selected)
			visible = m.picker.items[start : start+maxVisible]
		}
	}

	lines := make([]string, 0, len(visible)+7)
	title := strings.TrimSpace(m.picker.title)
	if compact {
		if upMore > 0 || downMore > 0 {
			lines = append(lines, renderConfigPickerPagingLine(upMore, downMore, innerWidth))
		}
		if len(visible) > 0 {
			lines = append(lines, renderPickerItemLines(visible[0], true, innerWidth, false)...)
		}
	} else {
		lines = append(lines, renderPickerSearchLine(m.picker.query, i18n.T("tui.final.view.filterHint"), innerWidth))
		lines = append(lines, qgTheme.line.Render(strings.Repeat("─", innerWidth)))
		for _, headerLine := range m.picker.wrappedHeader(innerWidth) {
			lines = append(lines, qgTheme.faint.Render(headerLine))
		}
		if upMore > 0 || downMore > 0 {
			lines = append(lines, renderConfigPickerPagingLine(upMore, downMore, innerWidth))
		}
		lastGroup := ""
		for index, item := range visible {
			absoluteIndex := start + index
			if item.Group != "" && item.Group != lastGroup {
				lines = append(lines, qgTheme.accent.Render(pickerGroupLabel(item.Group)))
				lastGroup = item.Group
			}
			lines = append(lines, renderPickerItemLines(item, absoluteIndex == m.picker.selected, innerWidth, details)...)
		}
		if len(visible) == 0 {
			if m.picker.loading {
				lines = append(lines, qgTheme.faint.Render(i18n.T("tui.final.view.searchingModels")))
			} else {
				lines = append(lines, qgTheme.faint.Render(i18n.T("tui.final.view.noItem")))
			}
		}
	}
	if compact {
		return centerRenderedBlock(styledBlockFillTitle(overlayWidth, title, lines, qgTheme.lineStrong, lipgloss.NewStyle()), width)
	}
	if m.picker.kind == pickerAccount && m.picker.accountConfirm {
		confirmName := m.picker.accountConfirmID
		if account, found := resolveAccountArg(m.picker.accountCatalogID, confirmName); found {
			confirmName = displayValue(account.Name, account.ID)
		}
		lines = append(lines, qgTheme.muted.Render(i18n.T("tui.final.view.deleteAccount", confirmName, accountProviderName(m.picker.accountCatalogID))))
	}
	lines = append(lines, qgTheme.line.Render(strings.Repeat("─", innerWidth)))
	footer := qgTheme.faint.Render(i18n.T("tui.final.view.footerSelect"))
	switch m.picker.kind {
	case pickerAccount:
		if m.picker.accountLevel == 2 {
			if m.picker.accountConfirm {
				footer = qgTheme.faint.Render(i18n.T("tui.final.view.footerDelete"))
			} else {
				footer = qgTheme.faint.Render(i18n.T("tui.final.view.footerAccount"))
			}
		}
	case pickerConfig:
		footer = renderConfigPickerFooter(innerWidth)
	case pickerSession:
		position := 0
		if len(m.picker.items) > 0 {
			position = clampInt(m.picker.selected, 0, len(m.picker.items)-1) + 1
		}
		count := qgTheme.faint.Render(fmt.Sprintf("%d / %d", position, len(m.picker.items)))
		footer = joinHeaderLine(footer, count, innerWidth)
	}
	lines = append(lines, footer)
	return centerRenderedBlock(styledBlockFillTitle(overlayWidth, title, lines, qgTheme.lineStrong, lipgloss.NewStyle()), width)
}

func pickerShowsDetails(p *commandPicker, width int) bool {
	if p == nil || widthTier(width) < tierMedium {
		return false
	}
	for _, item := range p.items {
		if item.Detail != "" {
			return true
		}
	}
	return false
}

const configPickerChromeRows = 6

func (m model) overlayBodyHeight(width int) int {
	if m.height <= 0 {
		return 1 << 30
	}
	return m.scrollableTranscriptFrame(m.pinnedTitleBar(width), m.footerView(width)).bodyHeight
}

func configPickerNeed(start, end, total int) int {
	if start > 0 || end < total {
		return 1
	}
	return 0
}

func configPickerWindow(items []pickerItem, selected, maxRows int, showDetails bool, scroll listScroll) (int, []pickerItem, int, int) {
	total := len(items)
	if total == 0 || maxRows <= 0 {
		return 0, nil, 0, 0
	}
	selected = clampInt(selected, 0, total-1)
	count := minInt(total, maxInt(1, maxRows))
	var start, end int
	if scroll.pinned {
		start = clampInt(scroll.start, 0, total-1)
		if selected < start {
			start = selected
		}
		end = minInt(total, start+count)
		if end <= selected {
			end = selected + 1
		}
	} else {
		anchor := minInt(selectableListAnchorRow, maxInt(0, count-1))
		start = clampInt(selected-anchor, 0, total-count)
		end = start + count
	}
	for end-start > 1 && configPickerRows(items, start, end, showDetails)+configPickerNeed(start, end, total) > maxRows {
		if end-1 > selected {
			end--
		} else {
			start++
		}
	}
	return start, items[start:end], start, total - end
}

func renderPickerItemLines(item pickerItem, selected bool, innerWidth int, showDetails bool) []string {
	surface := transparentSurface
	marker := surface(qgTheme.faintest).Render("  ")
	if selected {
		surface = qgTheme.onSel
		marker = surface(qgTheme.accent).Render("❯ ")
	}
	left := marker
	switch {
	case item.Local:
		left += surface(qgTheme.blue).Render("● ")
	case item.Remote:
		left += surface(qgTheme.accent).Render("● ")
	}
	if item.Favorite {
		left += surface(qgTheme.accent).Render("* ")
	}
	left += surface(qgTheme.ink).Render(item.Label)
	right := ""
	if item.Meta != "" {
		right = surface(qgTheme.faintest).Render(item.Meta)
	}
	gap := innerWidth - lipgloss.Width(left) - lipgloss.Width(right)
	out := []string{fitStyledLine(left+surface(qgTheme.ink).Render(strings.Repeat(" ", maxInt(1, gap)))+right, innerWidth)}
	if showDetails && item.Detail != "" {
		detailText := "  " + item.Detail
		detailGap := innerWidth - lipgloss.Width(detailText)
		detail := surface(qgTheme.faint).Render(detailText) +
			surface(qgTheme.faint).Render(strings.Repeat(" ", maxInt(0, detailGap)))
		out = append(out, fitStyledLine(detail, innerWidth))
	}
	return out
}

func renderConfigPickerPagingLine(upMore, downMore, innerWidth int) string {
	var text string
	switch {
	case upMore > 0 && downMore > 0:
		text = i18n.T("tui.final.view.moreBoth", strconv.Itoa(upMore), strconv.Itoa(downMore))
	case upMore > 0:
		text = i18n.T("tui.final.view.moreUp", strconv.Itoa(upMore))
	case downMore > 0:
		text = i18n.T("tui.final.view.moreDown", strconv.Itoa(downMore))
	default:
		text = ""
	}
	if text == "" {
		return ""
	}
	return fitStyledLine(qgTheme.faint.Render(text), innerWidth)
}

func (m model) configPickerPlan(width int, showDetails bool) (bool, int, []pickerItem, int, int, bool) {
	if len(m.picker.items) == 0 {
		return false, 0, nil, 0, 0, showDetails
	}
	selected := clampInt(m.picker.selected, 0, len(m.picker.items)-1)
	body := m.overlayBodyHeight(width)
	if configPickerRows(m.picker.items, selected, selected+1, showDetails)+configPickerNeed(selected, selected+1, len(m.picker.items))+configPickerChromeRows > body {
		if configPickerRows(m.picker.items, selected, selected+1, false)+configPickerNeed(selected, selected+1, len(m.picker.items))+configPickerChromeRows > body {
			return true, selected, m.picker.items[selected : selected+1], selected, len(m.picker.items) - 1 - selected, false
		}
		showDetails = false
	}
	budget := maxInt(1, body-configPickerChromeRows)
	start, visible, upMore, downMore := configPickerWindow(m.picker.items, selected, budget, showDetails, m.picker.scroll)
	if configPickerRows(m.picker.items, start, start+len(visible), showDetails)+configPickerNeed(start, start+len(visible), len(m.picker.items))+configPickerChromeRows > body {
		return true, selected, m.picker.items[selected : selected+1], selected, len(m.picker.items) - 1 - selected, false
	}
	return false, start, visible, upMore, downMore, showDetails
}

func configPickerRows(items []pickerItem, start, end int, showDetails bool) int {
	rows := 0
	lastGroup := ""
	for _, item := range items[start:end] {
		if item.Group != "" && item.Group != lastGroup {
			rows++
			lastGroup = item.Group
		}
		rows++
		if showDetails && item.Detail != "" {
			rows++
		}
	}
	return rows
}

func pickerMaxVisible(p *commandPicker, width int) int {
	if p == nil {
		return 0
	}
	budget := pickerOverlayMaxVisible
	if pickerShowsDetails(p, width) {
		budget = pickerOverlayMaxVisible / 2
	}
	return minInt(budget, len(p.items))
}

func (m model) themePickerOverlay(width int) string {
	overlayWidth := minInt(width, pickerOverlayMaxWidth)
	if overlayWidth < pickerOverlayMinWidth {
		overlayWidth = width
	}
	innerWidth := maxInt(1, overlayWidth-4)
	listWidth, previewWidth, showPreview := themePickerColumnWidths(innerWidth)

	lines := []string{
		renderPickerSearchLine(m.picker.query, i18n.T("tui.final.themePicker.nameHint"), innerWidth),
		qgTheme.line.Render(strings.Repeat("─", innerWidth)),
	}
	listLines := m.themePickerListLines(listWidth)
	previewLines := m.themePickerPreviewLines(previewWidth)
	if showPreview {
		lines = append(lines, joinThemePickerColumns(listLines, previewLines, listWidth, previewWidth)...)
	} else {
		lines = append(lines, listLines...)
		if item, ok := m.picker.current(); ok {
			lines = append(lines, qgTheme.faint.Render(i18n.T("tui.final.themePicker.previewLine", item.Label)))
		}
	}
	lines = append(lines, qgTheme.line.Render(strings.Repeat("─", innerWidth)))
	lines = append(lines, qgTheme.faint.Render(i18n.T("tui.final.themePicker.footer")))
	title := strings.TrimSpace(m.picker.title)
	if title == "" {
		title = i18n.T("tui.final.themePicker.choose")
	}
	return centerRenderedBlock(styledBlockFillTitle(overlayWidth, title, lines, qgTheme.lineStrong, lipgloss.NewStyle()), width)
}

func themePickerColumnWidths(innerWidth int) (listWidth, previewWidth int, showPreview bool) {
	if innerWidth < 72 {
		return innerWidth, 0, false
	}
	listWidth = maxInt(28, (innerWidth*3)/5)
	previewWidth = maxInt(18, innerWidth-listWidth-3)
	return listWidth, previewWidth, true
}

func (m model) themePickerListLines(width int) []string {
	if width < 1 {
		return nil
	}
	maxVisible := minInt(pickerOverlayMaxVisible, len(m.picker.items))
	start := 0
	visible := []pickerItem{}
	if len(m.picker.items) > 0 {
		m.picker.selected = clampInt(m.picker.selected, 0, len(m.picker.items)-1)
		start = m.picker.scroll.resolve(len(m.picker.items), maxVisible, m.picker.selected)
		visible = m.picker.items[start : start+maxVisible]
	}
	lines := make([]string, 0, len(visible)+2)
	lastGroup := ""
	for index, item := range visible {
		absoluteIndex := start + index
		if item.Group != "" && item.Group != lastGroup {
			lines = append(lines, fitStyledLine(qgTheme.accent.Render(pickerGroupLabel(item.Group)), width))
			lastGroup = item.Group
		}
		surface := transparentSurface
		marker := surface(qgTheme.faintest).Render("  ")
		if absoluteIndex == m.picker.selected {
			surface = qgTheme.onSel
			marker = surface(qgTheme.accent).Render("❯ ")
		}
		left := marker + surface(qgTheme.ink).Render(item.Label)
		right := ""
		if item.Meta != "" {
			right = surface(qgTheme.faintest).Render(item.Meta)
		}
		gap := width - lipgloss.Width(left) - lipgloss.Width(right)
		line := left + surface(qgTheme.ink).Render(strings.Repeat(" ", maxInt(1, gap))) + right
		lines = append(lines, fitStyledLine(line, width))
	}
	if len(visible) == 0 {
		lines = append(lines, qgTheme.faint.Render(i18n.T("tui.final.themePicker.none")))
	}
	return lines
}

func (m model) themePickerPreviewLines(width int) []string {
	if width < 1 {
		return nil
	}
	item, ok := m.picker.current()
	if !ok {
		return []string{qgTheme.faint.Render(i18n.T("tui.final.themePicker.preview")), qgTheme.faint.Render(i18n.T("tui.final.themePicker.noneShort"))}
	}
	_, preview := themeForMode(themeMode(item.Value), m.hasDarkBg)
	fill := func(line string) string {
		return fitStyledLine(line, width)
	}
	codeOpen := tokenStyleForTheme(preview, chroma.Keyword).Render("func") + preview.ink.Render(" ") + tokenStyleForTheme(preview, chroma.NameFunction).Render("shipIt") + preview.ink.Render("() {")
	codeWork := preview.ink.Render("  ") + tokenStyleForTheme(preview, chroma.Name).Render("tests") + tokenStyleForTheme(preview, chroma.Operator).Render("++")
	codeComment := tokenStyleForTheme(preview, chroma.Comment).Render("  // no bugs, probably")
	codeClose := preview.ink.Render("}")
	status := preview.green.Render("✓") + preview.faint.Render(" tests   ") + preview.accent.Render("0") + preview.faint.Render(" bugs (probably)")
	return []string{
		fill(preview.accent.Bold(true).Render(i18n.T("tui.final.themePicker.preview"))),
		fill(codeOpen),
		fill(codeWork),
		fill(codeComment),
		fill(codeClose),
		fill(status),
	}
}

func joinThemePickerColumns(left, right []string, leftWidth, rightWidth int) []string {
	count := maxInt(len(left), len(right))
	lines := make([]string, 0, count)
	for index := 0; index < count; index++ {
		leftLine := ""
		if index < len(left) {
			leftLine = left[index]
		}
		rightLine := ""
		if index < len(right) {
			rightLine = right[index]
		}
		leftLine = fillPaletteLine(leftLine, leftWidth, transparentSurface)
		rightLine = fillPaletteLine(rightLine, rightWidth, transparentSurface)
		lines = append(lines, leftLine+qgTheme.line.Render(" │ ")+rightLine)
	}
	return lines
}

func (m model) modelPickerOverlay(width int) string {
	if m.picker == nil {
		return ""
	}
	if m.modelPickerLoading {
		return m.modelPickerLoadingOverlay(width)
	}
	overlayWidth := modelPickerOverlayWidth(width, m.picker)
	innerWidth := maxInt(1, overlayWidth-4)
	maxVisible := minInt(pickerOverlayMaxVisible, len(m.picker.items))
	start := 0
	visible := []pickerItem{}
	if len(m.picker.items) > 0 {
		m.picker.selected = clampInt(m.picker.selected, 0, len(m.picker.items)-1)
		start = m.picker.scroll.resolve(len(m.picker.items), maxVisible, m.picker.selected)
		visible = m.picker.items[start : start+maxVisible]
	}

	lines := make([]string, 0, len(visible)+6)
	searchInset := lipgloss.Width("❯ ")
	searchPrefix := transparentSurface(qgTheme.ink).Render(strings.Repeat(" ", searchInset))
	lines = append(lines, fillPaletteLine(searchPrefix+renderModelPickerSearchLine(m.picker.query, maxInt(1, innerWidth-searchInset)), innerWidth, transparentSurface))
	if status := strings.TrimSpace(m.modelPickerLoadError); status != "" {
		lines = append(lines, fillPaletteLine(searchPrefix+qgTheme.faint.Render(status), innerWidth, transparentSurface))
	}
	lines = append(lines, qgTheme.line.Render(strings.Repeat("─", innerWidth)))
	lastGroup := ""
	for index, item := range visible {
		if item.Group != "" && item.Group != lastGroup {
			lines = append(lines, fillPaletteLine(qgTheme.accent.Bold(true).Render(pickerGroupLabel(item.Group)), innerWidth, transparentSurface))
			lastGroup = item.Group
		}
		lines = append(lines, renderModelPickerRow(innerWidth, start+index == m.picker.selected, item))
	}
	if len(visible) == 0 {
		lines = append(lines, fillPaletteLine(searchPrefix+qgTheme.faint.Render(i18n.T("tui.final.modelPickerView.none")), innerWidth, transparentSurface))
	}
	if item, ok := m.picker.current(); ok {
		if detail := modelPickerItemDetail(item); detail != "" {
			lines = append(lines, qgTheme.line.Render(strings.Repeat("─", innerWidth)))
			value := strings.TrimSpace(item.Value)
			label := strings.TrimSpace(item.Label)
			meta := strings.TrimSpace(item.Meta)
			both := value != "" && value != label && meta != ""
			if !both || lipgloss.Width(searchPrefix+qgTheme.faint.Render(detail)) <= innerWidth {
				lines = append(lines, fillPaletteLine(searchPrefix+qgTheme.faint.Render(detail), innerWidth, transparentSurface))
			} else {
				lines = append(lines, fillPaletteLine(searchPrefix+qgTheme.faint.Render(value), innerWidth, transparentSurface))
				lines = append(lines, fillPaletteLine(searchPrefix+qgTheme.faint.Render(meta), innerWidth, transparentSurface))
			}
		}
	}
	lines = append(lines, qgTheme.line.Render(strings.Repeat("─", innerWidth)))
	footer := i18n.T("tui.final.modelPickerView.footer")
	lines = append(lines, fillPaletteLine(qgTheme.faint.Render(footer), innerWidth, transparentSurface))
	title := strings.TrimSpace(m.picker.title)
	if title == "" {
		title = i18n.T("tui.final.modelPickerView.choose")
	}
	return centerRenderedBlock(styledBlockFillTitle(overlayWidth, title, lines, qgTheme.lineStrong, lipgloss.NewStyle()), width)
}

func (m model) modelPickerLoadingOverlay(width int) string {
	overlayWidth := modelPickerLoadingOverlayWidth(width)
	innerWidth := maxInt(1, overlayWidth-4)
	lines := []string{
		fillPaletteLine(qgTheme.faint.Render(i18n.T("tui.final.modelPickerView.checking")), innerWidth, transparentSurface),
		fillPaletteLine(qgTheme.faint.Render(i18n.T("tui.final.modelPickerView.internalList")), innerWidth, transparentSurface),
		qgTheme.line.Render(strings.Repeat("─", innerWidth)),
		fillPaletteLine(qgTheme.faint.Render(i18n.T("tui.final.modelPickerView.close")), innerWidth, transparentSurface),
	}
	title := strings.TrimSpace(m.picker.title)
	if title == "" {
		title = i18n.T("tui.final.modelPickerView.choose")
	}
	return centerRenderedBlock(styledBlockFillTitle(overlayWidth, title, lines, qgTheme.lineStrong, lipgloss.NewStyle()), width)
}

func modelPickerLoadingOverlayWidth(terminalWidth int) int {
	if terminalWidth <= 0 {
		terminalWidth = defaultStartupWidth
	}
	available := minInt(terminalWidth, modelPickerOverlayMaxWidth)
	if terminalWidth < modelPickerOverlayMinWidth {
		available = terminalWidth
	}
	target := lipgloss.Width(i18n.T("tui.final.modelPickerView.internalList"))
	target = maxInt(target, lipgloss.Width(i18n.T("tui.final.modelPickerView.choose")))
	target = maxInt(target, lipgloss.Width(i18n.T("tui.final.modelPickerView.close")))
	overlayWidth := maxInt(modelPickerOverlayMinWidth, target+4)
	return minInt(overlayWidth, maxInt(4, available))
}

func modelPickerOverlayWidth(terminalWidth int, picker *commandPicker) int {
	if terminalWidth <= 0 {
		terminalWidth = defaultStartupWidth
	}
	available := minInt(terminalWidth, modelPickerOverlayMaxWidth)
	if terminalWidth < modelPickerOverlayMinWidth {
		available = terminalWidth
	}
	target := lipgloss.Width(i18n.T("tui.final.modelPickerView.choose"))
	target = maxInt(target, lipgloss.Width(i18n.T("tui.final.modelPickerView.searchTarget")))
	target = maxInt(target, lipgloss.Width(i18n.T("tui.final.modelPickerView.footer")))
	target = maxInt(target, lipgloss.Width(i18n.T("tui.final.modelPickerView.internalTarget")))
	if picker != nil {
		for _, item := range picker.items {
			labelWidth := lipgloss.Width(item.Label)
			if item.Favorite {
				labelWidth += lipgloss.Width("* ")
			}
			target = maxInt(target, lipgloss.Width("❯ ")+labelWidth)
			if detail := modelPickerItemDetail(item); detail != "" {
				target = maxInt(target, lipgloss.Width("  "+detail))
			}
		}
	}
	overlayWidth := maxInt(modelPickerOverlayMinWidth, target+4)
	return minInt(overlayWidth, maxInt(4, available))
}

func renderModelPickerSearchLine(query string, width int) string {
	return renderPickerSearchLine(query, i18n.T("tui.final.modelPickerView.nameHint"), width)
}

func renderPickerSearchLine(query, placeholder string, width int) string {
	query = strings.TrimSpace(query)
	prompt := qgTheme.userPrompt.Render(i18n.T("tui.final.view.searchPrompt"))
	cursor := qgTheme.accent.Render("▌")
	if query == "" {
		return fitStyledLine(prompt+cursor+qgTheme.faint.Render(placeholder), width)
	}
	return fitStyledLine(prompt+qgTheme.ink.Render(query)+cursor, width)
}

func renderModelPickerRow(width int, selected bool, item pickerItem) string {
	surface := transparentSurface
	marker := surface(qgTheme.faintest).Render("  ")
	if selected {
		surface = qgTheme.onSel
		marker = surface(qgTheme.accent).Render("❯ ")
	}
	label := strings.TrimSpace(item.Label)
	if label == "" {
		label = strings.TrimSpace(item.Value)
	}
	prefix := ""
	if item.Favorite {
		prefix = "* "
	}
	left := marker + surface(qgTheme.ink).Render(prefix+label)
	return fillPaletteLine(left, width, surface)
}

func modelPickerItemDetail(item pickerItem) string {
	parts := []string{}
	value := strings.TrimSpace(item.Value)
	label := strings.TrimSpace(item.Label)
	if value != "" && value != label {
		parts = append(parts, value)
	}
	if meta := strings.TrimSpace(item.Meta); meta != "" {
		parts = append(parts, meta)
	}
	return strings.Join(parts, " · ")
}

func argHint(raw string) string {
	return firstArgValue(raw, []string{"path", "file", "file_path", "filepath", "pattern", "query", "command", "cmd", "url", "task"})
}

func argHintSecondary(raw string) string {
	secondary := firstArgValue(raw, []string{"pattern", "query", "command", "cmd", "url"})
	if secondary == "" || secondary == argHint(raw) {
		return ""
	}
	return secondary
}

func argFlagTrue(raw string, key string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return false
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return false
	}
	enabled, _ := args[key].(bool)
	return enabled
}

func firstArgValue(raw string, keys []string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return ""
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return ""
	}
	for _, key := range keys {
		if value, ok := args[key]; ok {
			if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
				return singleLineToolHeadText(text)
			}
		}
	}
	return ""
}

func looksLikeDiff(text string) bool {
	if !strings.Contains(text, "\n") {
		return false
	}
	hasOld, hasNew := false, false
	for _, line := range strings.Split(text, "\n") {
		switch {
		case hunkHeaderPattern.MatchString(line):
			return true
		case strings.HasPrefix(line, "+++ "):
			hasNew = true
		case strings.HasPrefix(line, "--- "):
			hasOld = true
		}
		if hasOld && hasNew {
			return true
		}
	}
	return false
}

func truncateRunes(text string, limit int) string {
	// Despite the name, every caller passes a display-cell budget, so truncate
	// by terminal width: CJK runes occupy two cells each. For pure ASCII input
	// this behaves exactly like the old rune-count cut.
	return truncateDisplayWidth(text, limit)
}
