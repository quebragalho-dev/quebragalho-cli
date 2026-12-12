package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/localcontrol"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

const (
	configRowProvider    = "provedor"
	configRowModel       = "modelo"
	configRowEffort      = "nivel"
	configRowAutoCompact = "autocompact"
	configRowPermission  = "permissao"
	configRowJudge       = "juiz-permissoes"
	configRowDesktop     = "desktop"
	configRowBrowser     = "browser"
	configRowVoice       = "voz"
	configRowSTT         = "ditado"
	configRowTheme       = "tema"
	configRowStatusline  = "statusline"
	configRowStyle       = "estilo"
	configRowRecaps      = "recaps"
	configRowMCP         = "mcp"
	configRowAPIKey      = "chave-api"
)

func ligadoDesligado(v bool) string {
	if v {
		return "ligado"
	}
	return "desligado"
}

func (m model) newConfigPicker() *commandPicker {
	permissionLabel, _ := m.modeLabel()
	items := []pickerItem{
		{Group: "MODELO", Label: "Provedor", Value: configRowProvider, Meta: displayValue(m.providerName, "nenhum")},
		{Group: "MODELO", Label: "Modelo", Value: configRowModel, Meta: displayValue(m.modelName, "nenhum")},
		{Group: "MODELO", Label: "Nível de raciocínio", Value: configRowEffort, Meta: effortDisplayLabel(m.effortDisplay())},
		{Group: "MODELO", Label: "Resumir conversa a partir de", Value: configRowAutoCompact, Meta: m.configAutoCompactValue()},
		{Group: "EXECUÇÃO", Label: "Modo de permissão", Value: configRowPermission, Meta: permissionLabel, Detail: "Shift+Tab alterna"},
		{Group: "EXECUÇÃO", Label: "Juiz de permissões", Value: configRowJudge, Meta: m.permissionJudgeDisplayValue()},
		{Group: "EXECUÇÃO", Label: "Controle do computador", Value: configRowDesktop, Meta: ligadoDesligado(m.desktopControlEnabled)},
		{Group: "EXECUÇÃO", Label: "Controle do navegador", Value: configRowBrowser, Meta: ligadoDesligado(m.browserControlEnabled)},
		{Group: "VOZ", Label: "Modo de voz", Value: configRowVoice, Meta: ligadoDesligado(m.dictation.voiceModeEnabled)},
		{Group: "VOZ", Label: "Modelo de ditado", Value: configRowSTT, Meta: m.dictation.currentModelLabel()},
		{Group: "APARÊNCIA", Label: "Tema", Value: configRowTheme, Meta: m.themeDisplayLabel()},
		{Group: "APARÊNCIA", Label: "Barra de status", Value: configRowStatusline, Meta: m.configStatuslineValue()},
		{Group: "APARÊNCIA", Label: "Estilo de resposta", Value: configRowStyle, Meta: responseStyleLabel(displayValue(m.responseStyle, defaultResponseStyle))},
		{Group: "APARÊNCIA", Label: "Resumo ao voltar", Value: configRowRecaps, Meta: ligadoDesligado(m.recapsEnabled)},
		{Group: "CONEXÕES", Label: "Servidores MCP", Value: configRowMCP, Meta: m.configMCPValue()},
		{Group: "CONEXÕES", Label: "Chave de API", Value: configRowAPIKey, Meta: m.configAPIKeyValue()},
	}
	return &commandPicker{
		kind:     pickerConfig,
		title:    "Configurações",
		items:    items,
		allItems: append([]pickerItem{}, items...),
	}
}

func (m model) permissionJudgeDisplayValue() string {
	model := strings.TrimSpace(m.permissionJudgeModel)
	if model == "" {
		return "desligado"
	}
	return model
}

func nextPermissionJudgeModel(current string) string {
	models := []string{"", "jev-1.14", "jev-1.13", "gpt-6-luna-decisions"}
	current = strings.TrimSpace(current)
	for index, model := range models {
		if current == model {
			return models[(index+1)%len(models)]
		}
	}
	return ""
}

func (m model) configAutoCompactValue() string {
	value, _ := m.autoCompactSummaryParts()
	return value
}

func (m model) configAPIKeyValue() string {
	if m.providerProfile.UsesOAuth() {
		return "conta (OAuth)"
	}
	set := strings.TrimSpace(m.providerProfile.APIKey) != "" || m.providerProfile.APIKeyStored
	return apiKeyState(set)
}

func (m model) configStatuslineValue() string {
	if m.statuslineCfg.IsCustom() {
		return "personalizada"
	}
	return "padrão"
}

func (m model) configMCPValue() string {
	if n := len(m.mcpViewState().Servers); n > 0 {
		return pluralCount(n, "server")
	}
	return "nenhum"
}

func (m model) refreshConfigPicker() model {
	query := ""
	selected := ""
	var scroll listScroll
	if m.picker != nil && m.picker.kind == pickerConfig {
		query = m.picker.query
		scroll = m.picker.scroll
		if item, ok := m.picker.current(); ok {
			selected = item.Value
		}
	}
	m.picker = m.newConfigPicker()
	m.picker.query = query
	m.picker.applyQuery()
	m.selectPickerValue(selected)
	m.picker.scroll = scroll
	return m
}

func (m model) chooseConfigRow(item pickerItem) (tea.Model, tea.Cmd) {
	switch strings.TrimSpace(item.Value) {
	case configRowRecaps:
		m.recapsEnabled = !m.recapsEnabled
		if !m.recapsEnabled {
			m = m.cancelIdleRecap()
		}
		if err := m.persistRecapsEnabled(); err != nil {
			m = m.appendSystemNotice("Resumo ao voltar: falha ao salvar: " + err.Error())
		} else {
			m = m.showTransientNoticeInline("Resumo ao voltar "+ligadoDesligado(m.recapsEnabled)+".", transientNoticeSuccess)
		}
		return m.refreshConfigPicker(), nil
	case configRowJudge:
		m.permissionJudgeModel = nextPermissionJudgeModel(m.permissionJudgeModel)
		if m.newPermissionJudge != nil {
			m.agentOptions.PermissionJudge = m.newPermissionJudge(m.permissionJudgeModel)
		} else {
			m.agentOptions.PermissionJudge = nil
		}
		if err := m.persistPermissionJudgeModel(); err != nil {
			m = m.appendSystemNotice("Juiz de permissões: falha ao salvar: " + err.Error())
		} else {
			m = m.showTransientNoticeInline("Juiz de permissões: "+m.permissionJudgeDisplayValue()+".", transientNoticeSuccess)
		}
		return m.refreshConfigPicker(), nil
	case configRowDesktop:
		m.desktopControlEnabled = !m.desktopControlEnabled
		m.syncDesktopControlTools()
		if err := m.persistDesktopControlEnabled(); err != nil {
			m = m.appendSystemNotice("Controle do computador: falha ao salvar: " + err.Error())
		} else {
			m = m.showTransientNoticeInline("Controle do computador "+ligadoDesligado(m.desktopControlEnabled)+".", transientNoticeSuccess)
		}
		return m.refreshConfigPicker(), nil
	case configRowBrowser:
		m.browserControlEnabled = !m.browserControlEnabled
		m.syncBrowserControlTools()
		if err := m.persistBrowserControlEnabled(); err != nil {
			m = m.appendSystemNotice("Controle do navegador: falha ao salvar: " + err.Error())
		} else {
			m = m.showTransientNoticeInline("Controle do navegador "+ligadoDesligado(m.browserControlEnabled)+".", transientNoticeSuccess)
		}
		return m.refreshConfigPicker(), nil
	case configRowVoice:
		next, cmd := m.toggleVoiceMode()
		m = next
		if m.picker != nil && m.picker.kind != pickerConfig {
			return m, cmd
		}
		return m.refreshConfigPicker(), cmd
	default:
		return m.openConfigRowTarget(item)
	}
}

func (m model) openConfigRowTarget(item pickerItem) (tea.Model, tea.Cmd) {
	m.picker = nil
	var target parsedCommand
	switch strings.TrimSpace(item.Value) {
	case configRowProvider, configRowModel:
		target = parsedCommand{kind: commandModel, name: "/model"}
	case configRowEffort:
		target = parsedCommand{kind: commandEffort, name: "/effort"}
	case configRowAutoCompact:
		target = parsedCommand{kind: commandAutoCompact, name: "/autocompact"}
	case configRowPermission:
		target = parsedCommand{kind: commandPermissions, name: "/permissions"}
	case configRowSTT:
		target = parsedCommand{kind: commandSTTModel, name: "/stt-model"}
	case configRowTheme:
		target = parsedCommand{kind: commandTheme, name: "/theme"}
	case configRowStatusline:
		target = parsedCommand{kind: commandStatusline, name: "/statusline"}
	case configRowStyle:
		target = parsedCommand{kind: commandStyle, name: "/style"}
	case configRowMCP:
		target = parsedCommand{kind: commandMCP, name: "/mcp"}
	case configRowAPIKey:
		target = parsedCommand{kind: commandProvider, name: "/provider"}
	default:
		return m, nil
	}
	return m.dispatchCommand(target)
}

func renderConfigPickerFooter(innerWidth int) string {
	sep := qgTheme.faint.Render(" · ")
	full := qgTheme.ink.Render("↑/↓") + qgTheme.faint.Render(" mover") + sep +
		qgTheme.ink.Render("Enter") + qgTheme.faint.Render(" alterar") + sep +
		qgTheme.faint.Render("digite para buscar") + sep +
		qgTheme.ink.Render("Esc") + qgTheme.faint.Render(" fechar")
	return fitStyledLine(full, innerWidth)
}

func (m model) localControlBrowserOptions() localcontrol.BrowserOptions {
	options := localcontrol.BrowserOptionsFromConfig(m.localControl)
	options.Enabled = m.browserControlEnabled && !m.localControl.Disabled()
	return options
}

func (m model) syncDesktopControlTools() {
	if m.registry == nil {
		return
	}
	desktopOptions := localcontrol.DesktopOptionsFromConfig(m.localControl, m.desktopControlEnabled)
	batch := make([]tools.Tool, 0, 3)
	batch = append(batch, tools.NewLocalDesktopTools(desktopOptions)...)
	batch = append(batch, tools.NewLocalControlArtifactTools(tools.LocalControlArtifactOptions{
		Browser:      m.localControlBrowserOptions(),
		Desktop:      desktopOptions,
		Terminal:     localcontrol.TerminalOptionsFromConfig(m.localControl),
		ArtifactsDir: localcontrol.ArtifactsDirFromConfig(m.cwd, m.localControl),
	})...)
	m.registry.RegisterBatch(batch)
}

func (m model) syncBrowserControlTools() {
	if m.registry == nil {
		return
	}
	browserOptions := m.localControlBrowserOptions()
	desktopOptions := localcontrol.DesktopOptionsFromConfig(m.localControl, m.desktopControlEnabled)
	batch := make([]tools.Tool, 0, 10)
	batch = append(batch, tools.NewLocalBrowserTools(browserOptions)...)
	batch = append(batch, tools.NewLocalControlArtifactTools(tools.LocalControlArtifactOptions{
		Browser:      browserOptions,
		Desktop:      desktopOptions,
		Terminal:     localcontrol.TerminalOptionsFromConfig(m.localControl),
		ArtifactsDir: localcontrol.ArtifactsDirFromConfig(m.cwd, m.localControl),
	})...)
	m.registry.RegisterBatch(batch)
}

func (m model) persistPermissionJudgeModel() error {
	if strings.TrimSpace(m.userConfigPath) == "" {
		return nil
	}
	_, err := config.SetSandboxDecisionModel(m.userConfigPath, m.permissionJudgeModel)
	return err
}

func (m model) persistDesktopControlEnabled() error {
	if strings.TrimSpace(m.userConfigPath) == "" {
		return nil
	}
	_, err := config.SetDesktopControlEnabled(m.userConfigPath, m.desktopControlEnabled)
	return err
}

func (m model) persistBrowserControlEnabled() error {
	if strings.TrimSpace(m.userConfigPath) == "" {
		return nil
	}
	_, err := config.SetBrowserControlEnabled(m.userConfigPath, m.browserControlEnabled)
	return err
}
