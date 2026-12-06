package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
)

const autoCompactUsageText = "Auto-compact\nUso: /autocompact <n|off|auto>. n é o limite em tokens, a partir de 20k (ex.: /autocompact 400k). off desliga; auto volta ao automático."

func (m model) handleAutoCompactCommand(arg string) (model, tea.Cmd) {
	trimmed := strings.TrimSpace(arg)
	if trimmed == "" {
		return m.openAutoCompactPrompt(), nil
	}
	if strings.EqualFold(trimmed, "status") {
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: m.autoCompactStatusText()})
		return m, nil
	}
	limit, err := config.ParseAutoCompactLimit(trimmed)
	if err != nil {
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: autoCompactUsageText})
		return m, nil
	}
	var notice string
	m, notice, err = m.applyAutoCompactLimit(limit)
	if err != nil {
		return m.appendSystemNotice(notice), nil
	}
	return m.showTransientNoticeInline(notice, transientNoticeSuccess), nil
}

func (m model) applyAutoCompactLimit(limit int) (model, string, error) {
	m.autoCompactLimit = limit
	text := "Auto-compact: " + m.autoCompactSummary() + "."
	if m.pending {
		text += " Vale a partir da próxima mensagem."
	}
	if strings.TrimSpace(m.userConfigPath) == "" {
		return m, text, nil
	}
	if _, err := config.SetAutoCompactLimit(m.userConfigPath, limit); err != nil {
		return m, text + " Não foi possível salvar na configuração: " + err.Error(), err
	}
	return m, text, nil
}

func (m model) autoCompactSummaryParts() (value string, note string) {
	window := modelregistry.AgentContextWindow(m.modelContextWindow(m.modelName))
	effective := agent.AutoCompactThreshold(window, m.autoCompactLimit)
	switch {
	case m.autoCompactLimit < 0:
		return "desligado", "só compacta se o provedor recusar por excesso"
	case m.autoCompactLimit == 0:
		return "automático", "compacta em " + strings.ToLower(formatContextWindow(effective)) + " tokens neste modelo"
	case effective == m.autoCompactLimit:
		return config.FormatAutoCompactLimit(m.autoCompactLimit) + " tokens", ""
	default:
		return config.FormatAutoCompactLimit(m.autoCompactLimit) + " tokens", "neste modelo compacta em " +
			strings.ToLower(formatContextWindow(effective)) + "; a janela é de " + strings.ToLower(formatContextWindow(window))
	}
}

func (m model) autoCompactSummary() string {
	value, note := m.autoCompactSummaryParts()
	if note == "" {
		return value
	}
	return value + " (" + note + ")"
}

func (m model) autoCompactStatusText() string {
	return "Auto-compact\nLimite: " + m.autoCompactSummary() + ".\nMude com /autocompact <n|off|auto> (ex.: /autocompact 400k)."
}

const autoCompactStep = 50_000
const autoCompactStepMax = 2_000_000

const autoCompactPromptMaxRunes = 12

const autoCompactPromptInvalidText = "Valor inválido: número a partir de 20k, off ou auto."

const (
	autoCompactLowLimitLine1 = "Abaixo de 50k, o QG vai compactar quase todo"
	autoCompactLowLimitLine2 = "turno e gastar mais chamadas."
)

type autoCompactPromptState struct {
	input string
	err   string // shown under the input after a rejected Enter; cleared by any edit
}

func (m model) openAutoCompactPrompt() model {
	input := ""
	if m.autoCompactLimit > 0 {
		input = config.FormatAutoCompactLimit(m.autoCompactLimit)
	}
	m.autoCompactPrompt = &autoCompactPromptState{input: input}
	m.clearSuggestions()
	return m
}

func (m model) closeAutoCompactPromptDismiss() (model, tea.Cmd) {
	m.autoCompactPrompt = nil
	return m.showTransientNoticeInline("Auto-compact: nada alterado.", transientNoticeInfo), nil
}

func stepAutoCompactLimit(current int, up bool) int {
	if up {
		stepped := (current/autoCompactStep + 1) * autoCompactStep
		if stepped < autoCompactStep {
			stepped = autoCompactStep
		}
		if stepped > autoCompactStepMax {
			stepped = autoCompactStepMax
		}
		return stepped
	}
	stepped := ((current - 1) / autoCompactStep) * autoCompactStep
	if stepped < autoCompactStep {
		stepped = autoCompactStep
	}
	return stepped
}

func (p *autoCompactPromptState) current() int {
	limit, err := config.ParseAutoCompactLimit(p.input)
	if err != nil || limit <= 0 {
		return 0
	}
	return limit
}

func (p *autoCompactPromptState) appendInput(text string) {
	runes := []rune(p.input + text)
	if len(runes) > autoCompactPromptMaxRunes {
		runes = runes[:autoCompactPromptMaxRunes]
	}
	p.input = string(runes)
	p.err = ""
}

func (m model) handleAutoCompactPromptKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	p := m.autoCompactPrompt
	switch {
	case keyIs(msg, tea.KeyEsc), keyCtrl(msg, 'c'):
		return m.closeAutoCompactPromptDismiss()
	case keyIs(msg, tea.KeyEnter):
		trimmed := strings.TrimSpace(p.input)
		if trimmed == "" {
			return m.closeAutoCompactPromptDismiss()
		}
		limit, err := config.ParseAutoCompactLimit(trimmed)
		if err != nil {
			p.err = autoCompactPromptInvalidText
			return m, nil
		}
		var notice string
		m, notice, err = m.applyAutoCompactLimit(limit)
		m.autoCompactPrompt = nil
		if err != nil {
			return m.appendSystemNotice(notice), nil
		}
		return m.showTransientNoticeInline(notice, transientNoticeSuccess), nil
	case keyIs(msg, tea.KeyUp), keyIs(msg, tea.KeyRight):
		p.input = config.FormatAutoCompactLimit(stepAutoCompactLimit(p.current(), true))
		p.err = ""
		return m, nil
	case keyIs(msg, tea.KeyDown), keyIs(msg, tea.KeyLeft):
		p.input = config.FormatAutoCompactLimit(stepAutoCompactLimit(p.current(), false))
		p.err = ""
		return m, nil
	case keyBackspace(msg):
		if r := []rune(p.input); len(r) > 0 {
			p.input = string(r[:len(r)-1])
		}
		p.err = ""
		return m, nil
	case keyCtrl(msg, 'u'):
		p.input = ""
		p.err = ""
		return m, nil
	default:
		if keyPrintable(msg) {
			p.appendInput(keyText(msg))
		}
		return m, nil
	}
}

func (m model) autoCompactPromptOverlay(width int) string {
	if m.autoCompactPrompt == nil {
		return ""
	}
	p := m.autoCompactPrompt
	overlayWidth := minInt(width, pickerOverlayMaxWidth)
	if overlayWidth < pickerOverlayMinWidth {
		overlayWidth = width
	}
	value := qgTheme.accent.Render("▌") + qgTheme.faint.Render("400k")
	if p.input != "" {
		value = qgTheme.ink.Render(p.input) + qgTheme.accent.Render("▌")
	}
	input := qgTheme.userPrompt.Render("limite > ") + value
	lines := []string{
		qgTheme.ink.Render("Compacta a conversa sozinho ao chegar perto do"),
		qgTheme.ink.Render("limite escolhido, mesmo que o modelo aceite mais."),
		qgTheme.ink.Render("As mensagens antigas viram um resumo."),
		qgTheme.ink.Render("Exemplo: /autocompact 400k"),
		"",
	}
	current, note := m.autoCompactSummaryParts()
	lines = append(lines, qgTheme.ink.Render("Atual: "+current))
	if note != "" {
		lines = append(lines, qgTheme.faint.Render("("+note+")"))
	}
	lines = append(lines, "", input)
	if p.err != "" {
		lines = append(lines, qgTheme.red.Render(p.err), "")
	} else if limit := p.current(); limit >= config.MinAutoCompactLimit && limit < autoCompactStep {
		lines = append(lines,
			qgTheme.amber.Render(autoCompactLowLimitLine1),
			qgTheme.amber.Render(autoCompactLowLimitLine2),
			"",
		)
	} else {
		lines = append(lines, "")
	}
	lines = append(lines,
		qgTheme.faint.Render("↑/↓ 50k em 50k · número, off ou auto"),
		qgTheme.faint.Render("Enter salva · Esc cancela"),
	)
	return centerRenderedBlock(styledBlockFillTitle(overlayWidth, "Auto-compact", lines, qgTheme.lineStrong, lipgloss.NewStyle()), width)
}
