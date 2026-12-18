package tui

import (
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/i18n"
	"github.com/quebragalho-dev/quebragalho-cli/internal/localcontrol"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

const (
	configRowProvider          = "provedor"
	configRowModel             = "modelo"
	configRowRoles             = "roles"
	configRowEffort            = "nivel"
	configRowAutoCompact       = "autocompact"
	configRowAccountAutoSwitch = "troca-conta"
	configRowPermission        = "permissao"
	configRowJudge             = "juiz-permissoes"
	configRowDesktop           = "desktop"
	configRowBrowser           = "browser"
	configRowVoice             = "voz"
	configRowSTT               = "ditado"
	configRowTheme             = "tema"
	configRowLanguage          = "idioma"
	configRowStatusline        = "statusline"
	configRowStyle             = "estilo"
	configRowRecaps            = "recaps"
	configRowMCP               = "mcp"
	configRowAPIKey            = "chave-api"
)

func ligadoDesligado(v bool) string {
	if v {
		return i18n.T("tui.config.on")
	}
	return i18n.T("tui.config.off")
}

func (m model) newConfigPicker() *commandPicker {
	permissionLabel, _ := m.modeLabel()
	items := []pickerItem{
		{Group: i18n.T("tui.config.group.model"), Label: i18n.T("tui.config.provider"), Value: configRowProvider, Meta: displayValue(m.providerName, i18n.T("tui.config.none"))},
		{Group: i18n.T("tui.config.group.model"), Label: i18n.T("tui.config.model"), Value: configRowModel, Meta: displayValue(m.displayModelID(m.modelName), i18n.T("tui.config.none"))},
		{Group: i18n.T("tui.config.group.model"), Label: i18n.T("tui.config.roles"), Value: configRowRoles, Meta: m.configRolesValue()},
		{Group: i18n.T("tui.config.group.model"), Label: i18n.T("tui.config.effort"), Value: configRowEffort, Meta: effortDisplayLabel(m.effortDisplay())},
		{Group: i18n.T("tui.config.group.model"), Label: i18n.T("tui.config.autoCompact"), Value: configRowAutoCompact, Meta: m.configAutoCompactValue()},
		{Group: i18n.T("tui.config.group.model"), Label: i18n.T("tui.config.accountAutoSwitch"), Value: configRowAccountAutoSwitch, Meta: m.configAccountAutoSwitchValue()},
		{Group: i18n.T("tui.config.group.execution"), Label: i18n.T("tui.config.permission"), Value: configRowPermission, Meta: permissionLabel, Detail: i18n.T("tui.config.permissionDetail")},
		{Group: i18n.T("tui.config.group.execution"), Label: i18n.T("tui.config.judge"), Value: configRowJudge, Meta: m.permissionJudgeDisplayValue()},
		{Group: i18n.T("tui.config.group.execution"), Label: i18n.T("tui.config.desktop"), Value: configRowDesktop, Meta: ligadoDesligado(m.desktopControlEnabled)},
		{Group: i18n.T("tui.config.group.execution"), Label: i18n.T("tui.config.browser"), Value: configRowBrowser, Meta: ligadoDesligado(m.browserControlEnabled)},
		{Group: i18n.T("tui.config.group.voice"), Label: i18n.T("tui.config.voice"), Value: configRowVoice, Meta: ligadoDesligado(m.dictation.voiceModeEnabled)},
		{Group: i18n.T("tui.config.group.voice"), Label: i18n.T("tui.config.stt"), Value: configRowSTT, Meta: m.dictation.currentModelLabel()},
		{Group: i18n.T("tui.config.group.appearance"), Label: i18n.T("tui.config.theme"), Value: configRowTheme, Meta: m.themeDisplayLabel()},
		{Group: i18n.T("tui.config.group.appearance"), Label: i18n.T("tui.config.language"), Value: configRowLanguage, Meta: m.configLanguageValue()},
		{Group: i18n.T("tui.config.group.appearance"), Label: i18n.T("tui.config.statusline"), Value: configRowStatusline, Meta: m.configStatuslineValue()},
		{Group: i18n.T("tui.config.group.appearance"), Label: i18n.T("tui.config.style"), Value: configRowStyle, Meta: responseStyleLabel(displayValue(m.responseStyle, defaultResponseStyle))},
		{Group: i18n.T("tui.config.group.appearance"), Label: i18n.T("tui.config.recaps"), Value: configRowRecaps, Meta: ligadoDesligado(m.recapsEnabled)},
		{Group: i18n.T("tui.config.group.connections"), Label: i18n.T("tui.config.mcp"), Value: configRowMCP, Meta: m.configMCPValue()},
		{Group: i18n.T("tui.config.group.connections"), Label: i18n.T("tui.config.apiKey"), Value: configRowAPIKey, Meta: m.configAPIKeyValue()},
	}
	return &commandPicker{
		kind:     pickerConfig,
		title:    i18n.T("tui.config.title"),
		items:    items,
		allItems: append([]pickerItem{}, items...),
	}
}

func (m model) permissionJudgeDisplayValue() string {
	model := strings.TrimSpace(m.permissionJudgeModel)
	if model == "" {
		return i18n.T("tui.config.off")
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
		return i18n.T("tui.config.apiKey.account")
	}
	set := strings.TrimSpace(m.providerProfile.APIKey) != "" || m.providerProfile.APIKeyStored
	return apiKeyState(set)
}

func (m model) configStatuslineValue() string {
	if m.statuslineCfg.IsCustom() {
		return i18n.T("tui.config.statusline.custom")
	}
	return i18n.T("tui.config.statusline.default")
}

func (m model) configMCPValue() string {
	if n := len(m.mcpViewState().Servers); n > 0 {
		return pluralCount(n, "server")
	}
	return i18n.T("tui.config.none")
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
	case configRowLanguage:
		m.language = nextLanguageSetting(m.language)
		if err := m.persistLanguageSetting(); err != nil {
			m = m.appendSystemNotice(i18n.T("tui.config.notice.languageFail", err.Error()))
		} else {
			i18n.SetLanguage(i18n.Resolve(m.language, os.Getenv))
			m = m.showTransientNoticeInline(i18n.T("tui.config.notice.language", m.configLanguageValue()), transientNoticeSuccess)
		}
		return m.refreshConfigPicker(), nil
	case configRowRecaps:
		m.recapsEnabled = !m.recapsEnabled
		if !m.recapsEnabled {
			m = m.cancelIdleRecap()
		}
		if err := m.persistRecapsEnabled(); err != nil {
			m = m.appendSystemNotice(i18n.T("tui.config.notice.recapsFail", err.Error()))
		} else {
			m = m.showTransientNoticeInline(i18n.T("tui.config.notice.recaps", ligadoDesligado(m.recapsEnabled)), transientNoticeSuccess)
		}
		return m.refreshConfigPicker(), nil
	case configRowAccountAutoSwitch:
		m.accountAutoSwitch = nextAccountAutoSwitch(m.accountAutoSwitch)
		m.accountAutoSwitchSeq++
		m.accountAutoSwitchChecking = false
		m.accountAutoSwitchResumePending = false
		m.accountAutoSwitchDeferred = nil
		if err := m.persistAccountAutoSwitch(); err != nil {
			m = m.appendSystemNotice(i18n.T("tui.config.notice.accountFail", err.Error()))
		} else {
			m = m.showTransientNoticeInline(i18n.T("tui.config.notice.account", m.configAccountAutoSwitchValue()), transientNoticeSuccess)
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
			m = m.appendSystemNotice(i18n.T("tui.config.notice.judgeFail", err.Error()))
		} else {
			m = m.showTransientNoticeInline(i18n.T("tui.config.notice.judge", m.permissionJudgeDisplayValue()), transientNoticeSuccess)
		}
		return m.refreshConfigPicker(), nil
	case configRowDesktop:
		m.desktopControlEnabled = !m.desktopControlEnabled
		m.syncDesktopControlTools()
		if err := m.persistDesktopControlEnabled(); err != nil {
			m = m.appendSystemNotice(i18n.T("tui.config.notice.desktopFail", err.Error()))
		} else {
			m = m.showTransientNoticeInline(i18n.T("tui.config.notice.desktop", ligadoDesligado(m.desktopControlEnabled)), transientNoticeSuccess)
		}
		return m.refreshConfigPicker(), nil
	case configRowBrowser:
		m.browserControlEnabled = !m.browserControlEnabled
		m.syncBrowserControlTools()
		if err := m.persistBrowserControlEnabled(); err != nil {
			m = m.appendSystemNotice(i18n.T("tui.config.notice.browserFail", err.Error()))
		} else {
			m = m.showTransientNoticeInline(i18n.T("tui.config.notice.browser", ligadoDesligado(m.browserControlEnabled)), transientNoticeSuccess)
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
	case configRowRoles:
		target = parsedCommand{kind: commandRoles, name: "/roles"}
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
	full := qgTheme.ink.Render("↑/↓") + qgTheme.faint.Render(i18n.T("tui.config.footer.move")) + sep +
		qgTheme.ink.Render("Enter") + qgTheme.faint.Render(i18n.T("tui.config.footer.change")) + sep +
		qgTheme.faint.Render(i18n.T("tui.config.footer.search")) + sep +
		qgTheme.ink.Render("Esc") + qgTheme.faint.Render(i18n.T("tui.config.footer.close"))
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

func normalizeLanguageSetting(value string) string {
	v := strings.ToLower(strings.TrimSpace(value))
	switch {
	case strings.HasPrefix(v, "pt"):
		return "pt"
	case strings.HasPrefix(v, "en"):
		return "en"
	case strings.HasPrefix(v, "ja"):
		return "ja"
	case strings.HasPrefix(v, "ko"):
		return "ko"
	case strings.HasPrefix(v, "zh"):
		return "zh-CN"
	default:
		return "auto"
	}
}

func nextLanguageSetting(current string) string {
	switch normalizeLanguageSetting(current) {
	case "auto":
		return "pt"
	case "pt":
		return "en"
	case "en":
		return "ja"
	case "ja":
		return "ko"
	case "ko":
		return "zh-CN"
	default:
		return "auto"
	}
}

func languageDisplayName(lang i18n.Lang) string {
	switch lang {
	case i18n.EN:
		return "English"
	case i18n.JA:
		return "日本語"
	case i18n.KO:
		return "한국어"
	case i18n.ZHCN:
		return "简体中文"
	default:
		return "Português"
	}
}

func (m model) configLanguageValue() string {
	switch normalizeLanguageSetting(m.language) {
	case "pt":
		return "Português"
	case "en":
		return "English"
	case "ja":
		return "日本語"
	case "ko":
		return "한국어"
	case "zh-CN":
		return "简体中文"
	default:
		return i18n.T("tui.config.language.auto", languageDisplayName(m.detectedLanguage))
	}
}

func (m model) persistLanguageSetting() error {
	if strings.TrimSpace(m.userConfigPath) == "" {
		return nil
	}
	_, err := config.SetLanguage(m.userConfigPath, m.language)
	return err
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
