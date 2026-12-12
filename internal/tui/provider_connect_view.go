package tui

import (
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/providerconnect"
)

const (
	providerPanelMaxWidth   = 92
	providerPanelMinWidth   = 56
	providerPanelMaxVisible = 10
)

func (m model) providerPanelOverlay(width int) string {
	state := m.providerPanel
	if state == nil {
		return ""
	}
	if width <= 0 {
		width = defaultStartupWidth
	}
	overlayWidth := minInt(width, providerPanelMaxWidth)
	if overlayWidth < providerPanelMinWidth {
		overlayWidth = width
	}
	inner := maxInt(1, overlayWidth-4)
	title := "Conectar provedor"
	var lines []string
	var footer string
	switch state.step {
	case providerStepManage:
		title = "Provedores"
		lines, footer = m.providerManageLines(inner)
	case providerStepChoose:
		lines, footer = state.chooseLines(inner)
	case providerStepMethod:
		lines, footer = state.methodLines(inner)
	case providerStepRisk:
		lines, footer = state.riskLines(inner)
	case providerStepBaseURL, providerStepKey, providerStepModel:
		lines, footer = state.inputLines(inner)
	case providerStepOAuthWait:
		lines, footer = state.oauthWaitLines(inner)
	case providerStepKeyWait:
		lines = []string{
			qgTheme.ink.Bold(true).Render("Conectando " + state.option.Name + "…"),
			qgTheme.faint.Render("Validando a credencial com o provedor."),
		}
		footer = "Esc cancelar"
	}
	if state.err != "" {
		lines = append(lines, "")
		lines = append(lines, providerWrappedLines(state.err, inner, qgTheme.red)...)
	}
	lines = append(lines,
		qgTheme.line.Render(strings.Repeat("─", inner)),
		fillPaletteLine(qgTheme.faint.Render(footer), inner, transparentSurface),
	)
	return centerRenderedBlock(styledBlockFillTitle(overlayWidth, title, lines, qgTheme.lineStrong, lipgloss.NewStyle()), width)
}

func providerWrappedLines(text string, width int, style lipgloss.Style) []string {
	wrapped := wrapPlainText(text, width)
	lines := make([]string, 0, len(wrapped))
	for _, line := range wrapped {
		lines = append(lines, style.Render(line))
	}
	return lines
}

func renderProviderPanelRow(width int, selected bool, label string, badge string, right string) string {
	surface := transparentSurface
	marker := surface(qgTheme.faintest).Render("  ")
	if selected {
		surface = qgTheme.onSel
		marker = surface(qgTheme.accent).Render("› ")
	}
	left := marker + surface(qgTheme.ink).Render(label)
	if badge != "" {
		left += surface(qgTheme.accent).Render(" · " + badge)
	}
	line := left
	if right != "" {
		rendered := surface(qgTheme.faint).Render(right)
		gap := width - lipgloss.Width(left) - lipgloss.Width(rendered)
		line += surface(qgTheme.ink).Render(strings.Repeat(" ", maxInt(1, gap))) + rendered
	}
	return fillPaletteLine(line, width, surface)
}

func providerOptionMethods(option providerconnect.Option) string {
	parts := []string{}
	if option.OAuth {
		parts = append(parts, "conta (OAuth)")
	}
	if option.APIKey {
		parts = append(parts, "chave de API")
	}
	if option.CustomBaseURL {
		parts = append(parts, "URL própria")
	}
	return strings.Join(parts, " · ")
}

func providerOptionDetail(option providerconnect.Option) (string, lipgloss.Style) {
	if reason := strings.TrimSpace(option.OAuthUnavailable); reason != "" {
		return "Conta indisponível: " + reason, qgTheme.amber
	}
	if option.OAuth {
		return "Entrar com a conta usa sua assinatura e pede a confirmação de um aviso de risco.", qgTheme.faint
	}
	return "", qgTheme.faint
}

func renderProviderSearchLine(query string, width int) string {
	prompt := qgTheme.userPrompt.Render("buscar > ")
	if strings.TrimSpace(query) == "" {
		return fitStyledLine(prompt+qgTheme.faint.Render("nome do provedor"), width)
	}
	return fitStyledLine(prompt+qgTheme.ink.Render(query), width)
}

func (state *providerPanelState) chooseLines(inner int) ([]string, string) {
	options := state.filteredOptions()
	lines := []string{
		qgTheme.ink.Bold(true).Render("Escolha o provedor"),
		renderProviderSearchLine(state.query, inner),
	}
	if len(options) == 0 {
		lines = append(lines, qgTheme.faint.Render("  Nenhum provedor encontrado."))
	} else {
		state.choice = clampInt(state.choice, 0, len(options)-1)
		visible := minInt(providerPanelMaxVisible, len(options))
		start := selectableListStart(len(options), visible, state.choice)
		for index := start; index < start+visible; index++ {
			option := options[index]
			badge := ""
			if option.Recommended {
				badge = "recomendado"
			}
			lines = append(lines, renderProviderPanelRow(inner, index == state.choice, option.Name, badge, providerOptionMethods(option)))
		}
		if more := len(options) - (start + visible); more > 0 {
			lines = append(lines, qgTheme.faint.Render("  ↓ mais "+strconv.Itoa(more)))
		}
		if detail, style := providerOptionDetail(options[state.choice]); detail != "" {
			lines = append(lines, "")
			lines = append(lines, providerWrappedLines(detail, inner, style)...)
		}
	}
	footer := "↑/↓ mover · Enter escolher · digite para buscar · Esc fechar"
	if state.fromManage {
		footer = "↑/↓ mover · Enter escolher · digite para buscar · Esc voltar"
	}
	return lines, footer
}

func (state *providerPanelState) methodLines(inner int) ([]string, string) {
	lines := []string{qgTheme.ink.Bold(true).Render(state.option.Name + ": como você quer conectar?")}
	lines = append(lines,
		renderProviderPanelRow(inner, state.methodIndex == 0, "Entrar com a conta (OAuth)", "", "usa sua assinatura"),
		renderProviderPanelRow(inner, state.methodIndex == 1, "Usar chave de API", "", "cobrança pela API"),
	)
	return lines, "↑/↓ mover · Enter escolher · Esc voltar"
}

func (state *providerPanelState) riskLines(inner int) ([]string, string) {
	lines := []string{qgTheme.amber.Bold(true).Render("Atenção: login com a conta de " + state.option.Name)}
	lines = append(lines, providerWrappedLines(providerconnect.RiskNotice, inner, qgTheme.amber)...)
	lines = append(lines, "", qgTheme.ink.Render("Você quer continuar mesmo assim?"))
	lines = append(lines,
		renderProviderPanelRow(inner, state.riskIndex == 0, "Não, voltar", "", ""),
		renderProviderPanelRow(inner, state.riskIndex == 1, "Sim, entendo o risco e quero continuar", "", ""),
	)
	return lines, "↑/↓ mover · Enter confirmar · Esc voltar"
}

func providerInputTail(value string, width int) string {
	if lipgloss.Width(value) <= width {
		return value
	}
	runes := []rune(value)
	for len(runes) > 0 && lipgloss.Width(string(runes))+1 > width {
		runes = runes[1:]
	}
	return "…" + string(runes)
}

func (state *providerPanelState) inputLines(inner int) ([]string, string) {
	lines := []string{}
	if state.fallback != "" {
		lines = append(lines, providerWrappedLines(state.fallback, inner, qgTheme.amber)...)
		lines = append(lines, "")
	}
	var intro, prompt, value, placeholder, note string
	switch state.step {
	case providerStepBaseURL:
		intro = state.option.Name + ": informe a URL base da API."
		prompt = "URL base > "
		value = state.baseURL
		placeholder = firstNonEmptyString(state.option.DefaultBaseURL, "https://api.exemplo.com/v1")
	case providerStepModel:
		intro = "Informe o modelo que " + state.option.Name + " deve usar:"
		prompt = "modelo > "
		value = state.modelID
		placeholder = "id do modelo"
	default:
		intro = "Cole ou digite sua chave de API de " + state.option.Name + ":"
		prompt = "chave de API > "
		value = maskedProviderWizardKey(state.key)
		placeholder = "cole a chave aqui"
		note = "A chave fica no cofre seguro de credenciais e nunca aparece na tela."
	}
	lines = append(lines, providerWrappedLines(intro, inner, qgTheme.ink)...)
	promptText := qgTheme.userPrompt.Render(prompt)
	available := maxInt(1, inner-lipgloss.Width(promptText)-1)
	input := promptText + qgTheme.accent.Render("▌") + qgTheme.faint.Render(placeholder)
	if value != "" {
		input = promptText + qgTheme.ink.Render(providerInputTail(value, available)) + qgTheme.accent.Render("▌")
	}
	lines = append(lines, "", fitStyledLine(input, inner))
	if note != "" {
		lines = append(lines, "")
		lines = append(lines, providerWrappedLines(note, inner, qgTheme.faint)...)
	}
	footer := "Enter conectar · Ctrl+U limpar · Esc voltar"
	if state.step == providerStepBaseURL && state.option.APIKey {
		footer = "Enter continuar · Ctrl+U limpar · Esc voltar"
	}
	return lines, footer
}

func (state *providerPanelState) oauthWaitLines(inner int) ([]string, string) {
	lines := []string{qgTheme.ink.Bold(true).Render("Entrando com a conta de " + state.option.Name)}
	if state.authURL == "" {
		lines = append(lines, qgTheme.faint.Render("Preparando o login…"))
		return lines, "Esc cancelar"
	}
	lines = append(lines, qgTheme.ink.Render("Aguardando aprovação no navegador…"))
	if state.browserErr {
		lines = append(lines, qgTheme.amber.Render("Não foi possível abrir o navegador automaticamente."))
	}
	lines = append(lines, "", qgTheme.faint.Render("Se o navegador não abrir, acesse este link:"))
	lines = append(lines, providerWrappedLines(state.authURL, inner, qgTheme.accent)...)
	return lines, "c copiar link · Esc cancelar"
}

func padProviderCell(value string, width int) string {
	if lipgloss.Width(value) > width {
		return truncateDisplayWidth(value, width)
	}
	return value + strings.Repeat(" ", width-lipgloss.Width(value))
}

func providerStateStyle(state providerconnect.State) lipgloss.Style {
	switch state {
	case providerconnect.StateConnected:
		return qgTheme.green
	case providerconnect.StateExpired:
		return qgTheme.amber
	case providerconnect.StateBindingError:
		return qgTheme.red
	default:
		return qgTheme.faint
	}
}

func (m model) providerManageLines(inner int) ([]string, string) {
	state := m.providerPanel
	lines := []string{}
	footer := "↑/↓ mover · Enter usar · c conectar · d desconectar · Esc fechar"
	switch {
	case state.loading:
		lines = append(lines, qgTheme.faint.Render("Carregando provedores…"))
		footer = "c conectar · Esc fechar"
	case len(state.rows) == 0:
		lines = append(lines, providerWrappedLines("Nenhum provedor conectado. Pressione c para conectar um.", inner, qgTheme.faint)...)
		footer = "c conectar · Esc fechar"
	default:
		state.rowIndex = clampInt(state.rowIndex, 0, len(state.rows)-1)
		nameWidth := 0
		for _, row := range state.rows {
			nameWidth = maxInt(nameWidth, lipgloss.Width(providerStatusLabel(row)))
		}
		nameWidth = minInt(nameWidth, 24)
		visible := minInt(providerPanelMaxVisible, len(state.rows))
		start := selectableListStart(len(state.rows), visible, state.rowIndex)
		for index := start; index < start+visible; index++ {
			lines = append(lines, m.renderProviderStatusRow(inner, index == state.rowIndex, state.rows[index], nameWidth))
		}
		if more := len(state.rows) - (start + visible); more > 0 {
			lines = append(lines, qgTheme.faint.Render("  ↓ mais "+strconv.Itoa(more)))
		}
		if row, ok := state.currentRow(); ok && strings.TrimSpace(row.Detail) != "" {
			lines = append(lines, "")
			lines = append(lines, providerWrappedLines(row.Detail, inner, qgTheme.faint)...)
		}
	}
	if state.confirming {
		if row, ok := state.currentRow(); ok {
			lines = append(lines, "")
			lines = append(lines, providerWrappedLines("Desconectar "+providerStatusLabel(row)+"? A credencial salva será apagada.", inner, qgTheme.red)...)
		}
		footer = "Enter/s desconectar · Esc/n cancelar"
	}
	if state.status != "" {
		lines = append(lines, "")
		lines = append(lines, providerWrappedLines(state.status, inner, qgTheme.accent)...)
	}
	return lines, footer
}

func (m model) renderProviderStatusRow(width int, selected bool, row providerconnect.ProviderStatus, nameWidth int) string {
	surface := transparentSurface
	marker := surface(qgTheme.faintest).Render("  ")
	if selected {
		surface = qgTheme.onSel
		marker = surface(qgTheme.accent).Render("› ")
	}
	separator := surface(qgTheme.faint).Render(" · ")
	segments := []string{
		surface(qgTheme.faint).Render(providerMethodLabel(row.Method)),
		surface(providerStateStyle(row.State)).Render(providerStateLabel(row.State)),
	}
	if model := strings.TrimSpace(row.Model); model != "" {
		segments = append(segments, surface(qgTheme.faint).Render(model))
	}
	line := marker + surface(qgTheme.ink).Render(padProviderCell(providerStatusLabel(row), nameWidth)) + surface(qgTheme.ink).Render("  ") + strings.Join(segments, separator)
	if m.isActiveProfileName(row.Name) && !m.activeProviderDisconnected {
		line += surface(qgTheme.accent).Render("  ● ativo")
	}
	return fillPaletteLine(line, width, surface)
}
