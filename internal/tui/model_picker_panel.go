package tui

import (
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
)

const (
	modelPaletteMaxWidth = 78
	effortLadderMaxWidth = 72
)

func formatPalettePriceBRL(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if parsed, err := strconv.ParseFloat(strings.ReplaceAll(value, ",", "."), 64); err == nil {
		if parsed <= 0 {
			return ""
		}
		rounded := strconv.FormatFloat(parsed, 'f', 2, 64)
		if rounded == "0.00" {
			return "< R$ 0,01"
		}
		return "R$ " + strings.ReplaceAll(rounded, ".", ",")
	}
	return "R$ " + strings.ReplaceAll(value, ".", ",")
}

func formatPalettePriceUSD(cost float64) string {
	if cost <= 0 {
		return ""
	}
	return "$" + strconv.FormatFloat(cost, 'f', -1, 64)
}

func apiModelContextWindow(info *qgaccount.ModelInfo) int {
	if info == nil || info.ContextLength == nil {
		return 0
	}
	if *info.ContextLength <= 0 {
		return 0
	}
	return int(*info.ContextLength)
}

func orderAcceptedEfforts(efforts []modelregistry.ReasoningEffort) []modelregistry.ReasoningEffort {
	rank := map[modelregistry.ReasoningEffort]int{
		modelregistry.ReasoningEffortNone:      0,
		modelregistry.ReasoningEffortMinimal:   1,
		modelregistry.ReasoningEffortLow:       2,
		modelregistry.ReasoningEffortMedium:    3,
		modelregistry.ReasoningEffortHigh:      4,
		modelregistry.ReasoningEffort("xhigh"): 5,
		modelregistry.ReasoningEffortMax:       6,
	}
	ordered := append([]modelregistry.ReasoningEffort{}, efforts...)
	out := make([]modelregistry.ReasoningEffort, 0, len(ordered))
	seen := map[modelregistry.ReasoningEffort]bool{}
	for rankWant := 0; rankWant <= 6; rankWant++ {
		for _, effort := range ordered {
			rankGot, ok := rank[effort]
			if !ok {
				rankGot = 99
			}
			if rankGot == rankWant && !seen[effort] {
				out = append(out, effort)
				seen[effort] = true
			}
		}
	}
	for _, effort := range ordered {
		if !seen[effort] {
			out = append(out, effort)
			seen[effort] = true
		}
	}
	return out
}

func effortLadderHint(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "auto":
		return "o modelo decide quanto pensar"
	case "none":
		return "responde sem pensar"
	case "minimal":
		return "raciocínio mínimo"
	case "low":
		return "respostas rápidas"
	case "medium":
		return "equilíbrio"
	case "high":
		return "pensa com calma"
	case "xhigh":
		return "tarefas longas e difíceis"
	case "max":
		return "mais lento e mais caro"
	default:
		return ""
	}
}

func effortLadderFilled(rank, total int) int {
	if total <= 0 || rank <= 0 {
		return 0
	}
	return minInt(5, (rank*5+total-1)/total)
}

func paletteFrameWidth(termWidth, max int) int {
	return maxInt(1, minInt(max, termWidth-4))
}

func paletteFrame(content []string, overlayWidth int) string {
	border := qgTheme.accent.Render
	rows := make([]string, 0, len(content)+2)
	rows = append(rows, border("╭"+strings.Repeat("─", maxInt(0, overlayWidth-2))+"╮"))
	inner := maxInt(0, overlayWidth-4)
	for _, line := range content {
		rows = append(rows, border("│ ")+fillPaletteLine(line, inner, transparentSurface)+border(" │"))
	}
	rows = append(rows, border("╰"+strings.Repeat("─", maxInt(0, overlayWidth-2))+"╯"))
	return strings.Join(rows, "\n")
}

func paletteHints(inner int, keys []string, labels []string) []string {
	full := ""
	for i := range keys {
		if i > 0 {
			full += qgTheme.faint.Render(" · ")
		}
		full += qgTheme.ink.Render(keys[i]) + qgTheme.faint.Render(" "+labels[i])
	}
	if lipgloss.Width(full) <= inner {
		return []string{fitStyledLine(full, inner)}
	}
	half := (len(keys) + 1) / 2
	first, second := "", ""
	for i := range keys {
		part := qgTheme.ink.Render(keys[i]) + qgTheme.faint.Render(" "+labels[i])
		if i < half {
			if first != "" {
				first += qgTheme.faint.Render(" · ")
			}
			first += part
		} else {
			if second != "" {
				second += qgTheme.faint.Render(" · ")
			}
			second += part
		}
	}
	return []string{fitStyledLine(first, inner), fitStyledLine(second, inner)}
}

func padCenteredBlock(block string, width int) string {
	rows := strings.Split(block, "\n")
	for i, row := range rows {
		rows[i] = fitStyledLine(row, width) + strings.Repeat(" ", maxInt(0, width-lipgloss.Width(row)))
	}
	return strings.Join(rows, "\n")
}

func (m model) ladderCurrentLevel(levels []pickerItem) string {
	want := strings.ToLower(strings.TrimSpace(m.effortDisplay()))
	if want == "" {
		want = "auto"
	}
	if want == "auto" {
		return "auto"
	}
	for _, item := range levels {
		if strings.ToLower(strings.TrimSpace(item.Value)) == want {
			return want
		}
	}
	return "auto"
}

func (m model) paletteModelName() string {
	if m.picker != nil && strings.TrimSpace(m.picker.effortModel) != "" {
		return strings.TrimSpace(m.picker.effortModel)
	}
	return strings.TrimSpace(m.modelName)
}

func (m model) modelPalettePage() (visible []pickerItem, start int, more int) {
	p := m.picker
	total := len(p.items)
	if total == 0 {
		return nil, 0, 0
	}
	count := minInt(total, maxInt(1, minInt(8, m.height-18)))
	start = p.scroll.resolvePanel(total, count, clampInt(p.selected, 0, total-1))
	visible = p.items[start : start+count]
	more = total - (start + count)
	return visible, start, more
}

func renderPaletteSearchLine(query string, width int) string {
	prompt := qgTheme.userPrompt.Render("❯ ")
	cursor := qgTheme.accent.Render("▏")
	if strings.TrimSpace(query) == "" {
		return fitStyledLine(prompt+cursor+qgTheme.faint.Render("busque por nome"), width)
	}
	return fitStyledLine(prompt+qgTheme.ink.Render(query)+cursor, width)
}

func renderPaletteRow(inner int, selected bool, item pickerItem) []string {
	surface := transparentSurface
	marker := surface(qgTheme.faintest).Render("  ")
	star := "  "
	if selected {
		surface = qgTheme.onSel
		marker = surface(qgTheme.accent).Render("▌ ")
		star = surface(qgTheme.faintest).Render("  ")
	}
	if item.Favorite {
		star = surface(qgTheme.accent).Render("* ")
	}
	name := strings.TrimSpace(item.Label)
	if name == "" {
		name = strings.TrimSpace(item.Value)
	}
	window := ""
	if item.Window > 0 {
		window = formatContextTokens(item.Window)
	}
	right := ""
	if window != "" && strings.TrimSpace(item.PriceIn) != "" {
		right = window + " · " + strings.TrimSpace(item.PriceIn)
	} else if strings.TrimSpace(item.PriceIn) != "" {
		right = strings.TrimSpace(item.PriceIn)
	} else {
		right = window
	}
	leftBase := marker + star
	nameBudget := maxInt(1, inner-lipgloss.Width(leftBase)-1-lipgloss.Width(right)-1)
	if lipgloss.Width(leftBase)+1+lipgloss.Width(name)+1+lipgloss.Width(right) > inner {
		name = truncateDisplayWidth(name, nameBudget)
	}
	line := leftBase + surface(qgTheme.ink).Render(name)
	if strings.TrimSpace(right) != "" {
		gap := inner - lipgloss.Width(leftBase) - lipgloss.Width(name) - lipgloss.Width(right)
		line += surface(qgTheme.faint).Render(strings.Repeat(" ", maxInt(1, gap))) + surface(qgTheme.faint).Render(right)
	}
	lines := []string{fillPaletteLine(line, inner, surface)}
	if selected {
		lines = append(lines, renderPaletteDetail(inner, item, true)...)
	}
	return lines
}

func renderPaletteDetail(inner int, item pickerItem, selected bool) []string {
	surface := transparentSurface
	if selected {
		surface = qgTheme.onSel
	}
	caps := []string{}
	if item.HasTools {
		caps = append(caps, surface(qgTheme.faint).Render("ferramentas"))
	}
	if item.HasVision {
		caps = append(caps, surface(qgTheme.faint).Render("imagens"))
	}
	if item.HasReasoning {
		caps = append(caps, surface(qgTheme.faint).Render("raciocínio"))
	}
	if item.HasBonus {
		caps = append(caps, surface(qgTheme.amber).Render("bônus"))
	}
	right := ""
	if strings.TrimSpace(item.PriceOut) != "" {
		right = surface(qgTheme.faint).Render("saída " + strings.TrimSpace(item.PriceOut))
	}
	if len(caps) == 0 && right == "" {
		return nil
	}
	indent := surface(qgTheme.faint).Render("    ")
	left := indent + strings.Join(caps, surface(qgTheme.faint).Render(" · "))
	if right == "" {
		return []string{fillPaletteLine(left, inner, surface)}
	}
	if lipgloss.Width(left)+1+lipgloss.Width(right) <= inner {
		gap := inner - lipgloss.Width(left) - lipgloss.Width(right)
		return []string{fillPaletteLine(left+surface(qgTheme.faint).Render(strings.Repeat(" ", maxInt(1, gap)))+right, inner, surface)}
	}
	sep := surface(qgTheme.faint).Render(" · ")
	var wrapped []string
	current := ""
	for _, cap := range caps {
		piece := cap
		if current != "" {
			piece = sep + cap
		}
		if lipgloss.Width(indent)+lipgloss.Width(current)+lipgloss.Width(piece) <= inner {
			current += piece
			continue
		}
		if current != "" {
			wrapped = append(wrapped, current)
		}
		current = cap
	}
	if current != "" {
		wrapped = append(wrapped, current)
	}
	lines := []string{}
	for _, line := range wrapped {
		lines = append(lines, fillPaletteLine(fitStyledLine(indent+line, inner), inner, surface))
	}
	pad := inner - lipgloss.Width(right)
	lines = append(lines, fillPaletteLine(surface(qgTheme.faint).Render(strings.Repeat(" ", maxInt(0, pad)))+right, inner, surface))
	return lines
}

func (m model) modelPaletteOverlay(width int) string {
	p := m.picker
	if m.modelPickerLoading {
		return m.modelPickerLoadingOverlay(width)
	}
	overlayWidth := paletteFrameWidth(width, modelPaletteMaxWidth)
	inner := maxInt(1, overlayWidth-4)
	draft := strings.TrimSpace(p.effort)
	levelLabel := effortDisplayLabel(m.effortDisplay())
	if draft != "" {
		levelLabel = effortDisplayLabel(draft)
	}
	headerLeft := qgTheme.accent.Bold(true).Render("modelo")
	headerRight := qgTheme.faint.Render("nível "+levelLabel+" · ") + qgTheme.ink.Render("Tab")
	headerGap := inner - lipgloss.Width(headerLeft) - lipgloss.Width(headerRight)
	header := headerLeft
	if headerGap < 1 {
		header = fitStyledLine(headerLeft, inner)
	} else {
		header += strings.Repeat(" ", headerGap) + headerRight
	}
	content := []string{fillPaletteLine(header, inner, transparentSurface), renderPaletteSearchLine(p.query, inner)}
	if status := strings.TrimSpace(m.modelPickerLoadError); status != "" {
		content = append(content, fillPaletteLine(qgTheme.faint.Render(status), inner, transparentSurface))
	}
	visible, start, more := m.modelPalettePage()
	if len(p.items) == 0 {
		content = append(content, fillPaletteLine(qgTheme.faint.Render("Nenhum modelo correspondente"), inner, transparentSurface))
	} else {
		lastGroup := ""
		for index, item := range visible {
			if item.Group != "" && item.Group != lastGroup {
				content = append(content, fillPaletteLine(qgTheme.faint.Render(item.Group), inner, transparentSurface))
				lastGroup = item.Group
			}
			content = append(content, renderPaletteRow(inner, start+index == p.selected, item)...)
		}
		if more > 0 {
			content = append(content, fillPaletteLine(qgTheme.faint.Render("↓ mais "+strconv.Itoa(more)), inner, transparentSurface))
		}
	}
	content = append(content, paletteHints(inner,
		[]string{"Enter", "Alt+s", "Tab", "Alt+f", "Esc"},
		[]string{"usar", "sessão", "nível", "favoritar", "fechar"})...)
	return padCenteredBlock(centerRenderedBlock(paletteFrame(content, overlayWidth), width), width)
}

func (m model) effortLadderOverlay(width int) string {
	p := m.picker
	overlayWidth := paletteFrameWidth(width, effortLadderMaxWidth)
	inner := maxInt(1, overlayWidth-4)
	modelName := m.paletteModelName()
	levels := []pickerItem{}
	for _, item := range p.items {
		if strings.ToLower(strings.TrimSpace(item.Value)) == "auto" {
			continue
		}
		levels = append(levels, item)
	}
	current := m.ladderCurrentLevel(levels)
	showHints := true
	for index, item := range p.items {
		hintWidth := lipgloss.Width(effortLadderHint(item.Value))
		need := 2 + 13 + 1 + 5 + 2 + hintWidth
		rowCurrent := index == 0 && current == "auto" ||
			index > 0 && strings.ToLower(strings.TrimSpace(item.Value)) == current
		if rowCurrent {
			need += 1 + lipgloss.Width("atual")
		}
		if need > inner {
			showHints = false
			break
		}
	}
	rangeLine := modelName + " não tem níveis ajustáveis"
	if len(levels) > 0 {
		rangeLine = modelName + " aceita de " + effortDisplayLabel(levels[0].Value) + " a " + effortDisplayLabel(levels[len(levels)-1].Value)
	}
	content := []string{
		fillPaletteLine(qgTheme.accent.Bold(true).Render("Nível"), inner, transparentSurface),
		fillPaletteLine(qgTheme.faint.Render(truncateDisplayWidth(rangeLine, inner)), inner, transparentSurface),
	}
	autoSelected := p.selected == 0
	content = append(content, renderLadderRow(inner, autoSelected, "automático", 0, effortLadderHint("auto"), current == "auto", showHints)...)
	for rank, item := range levels {
		selected := p.selected == rank+1
		content = append(content, renderLadderRow(inner, selected, effortDisplayLabel(item.Value), effortLadderFilled(rank+1, len(levels)), effortLadderHint(item.Value), strings.ToLower(strings.TrimSpace(item.Value)) == current, showHints)...)
	}
	content = append(content, paletteHints(inner,
		[]string{"↑/↓", "Enter", "s", "Esc"},
		[]string{"mover", "usar sempre", "só nesta sessão", "fechar"})...)
	return padCenteredBlock(centerRenderedBlock(paletteFrame(content, overlayWidth), width), width)
}

func renderLadderRow(inner int, selected bool, name string, filled int, hint string, isCurrent bool, showHints bool) []string {
	surface := transparentSurface
	mark := "  "
	if selected {
		surface = qgTheme.onSel
		mark = surface(qgTheme.accent).Render("› ")
	}
	nameCell := truncateDisplayWidth(name, 13)
	nameCell += strings.Repeat(" ", maxInt(0, 13-lipgloss.Width(nameCell)))
	dotCells := ""
	if filled == 0 {
		dotCells = surface(qgTheme.faint).Render("·····")
	} else {
		for i := 0; i < 5; i++ {
			if i < filled {
				dotCells += surface(qgTheme.accent).Render("●")
			} else {
				dotCells += surface(qgTheme.faint).Render("●")
			}
		}
	}
	base := mark + surface(qgTheme.ink).Render(nameCell) + surface(qgTheme.faint).Render(" ") + dotCells
	current := ""
	if isCurrent {
		current = surface(qgTheme.accent).Render("atual")
	}
	hintText := ""
	if showHints {
		hintText = truncateDisplayWidth(hint, maxInt(0, inner-lipgloss.Width(base)-2-lipgloss.Width(current)-1))
	}
	line := base
	if hintText != "" {
		line += surface(qgTheme.faint).Render("  ") + surface(qgTheme.faint).Render(hintText)
	}
	if current != "" {
		line += surface(qgTheme.faint).Render(strings.Repeat(" ", maxInt(1, inner-lipgloss.Width(line)-lipgloss.Width(current)))) + current
	}
	return []string{fillPaletteLine(line, inner, surface)}
}
