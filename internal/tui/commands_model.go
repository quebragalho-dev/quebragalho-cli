package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

func (m model) dispatchProviderCommand(command parsedCommand) (tea.Model, tea.Cmd) {
	if m.connector == nil {
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: "Provedores\nO gerenciamento de provedores não está disponível nesta sessão. " + m.providerSetupGuidance()})
		return m, nil
	}
	switch strings.ToLower(strings.TrimSpace(command.text)) {
	case "status":
		return m, m.providerStatusTextCmd()
	case "add", "connect", "conectar", "login":
		return m.openProviderConnect("")
	}
	return m.openProviderManager()
}

func (m model) dispatchConnectCommand(command parsedCommand) (tea.Model, tea.Cmd) {
	if m.connector == nil {
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: "Conectar provedor\nA conexão de provedores não está disponível nesta sessão. " + m.providerSetupGuidance()})
		return m, nil
	}
	return m.openProviderConnect(command.text)
}

func (m model) dispatchModelCommand(command parsedCommand) (tea.Model, tea.Cmd) {
	if strings.TrimSpace(command.text) == "" {
		if m.pending {
			m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: pickerBusyText(command.name)})
			return m, nil
		}
		next, cmd := m.openModelPicker()
		if next.picker != nil {
			return next, cmd
		}
	}
	previousProvider, previousModel := m.providerName, m.modelName
	text := ""
	var persistErr error
	m, text, persistErr = m.handleModelCommand(command.text)
	if m.providerName != previousProvider || m.modelName != previousModel {
		var cmd tea.Cmd
		if m.providerName != previousProvider {
			cmd = m.activeProviderDiscoveryCmd()
		}
		notice, tone := m.modelAppliedNoticeFor(persistErr)
		return m.showTransientNoticeInline(notice, tone), cmd
	}
	m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: text})
	return m, nil
}

func (m model) dispatchSTTModelCommand(command parsedCommand) (tea.Model, tea.Cmd) {
	if m.pending {
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: pickerBusyText(command.name)})
		return m, nil
	}
	return m.openSTTModelPicker()
}

func (m model) dispatchVoiceCommand(command parsedCommand) (tea.Model, tea.Cmd) {
	return m.toggleVoiceMode()
}

func (m model) dispatchConfigCommand(command parsedCommand) (tea.Model, tea.Cmd) {
	if arg := strings.ToLower(strings.TrimSpace(command.text)); arg != "" {
		var text string
		m, text = m.handleConfigCommand(arg)
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: text})
		return m, nil
	}
	m.picker = m.newConfigPicker()
	m.clearSuggestions()
	return m, nil
}

func (m model) dispatchPlanCommand(command parsedCommand) (tea.Model, tea.Cmd) {
	text := ""
	m, text = m.handlePlanCommand(command.text)
	m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: text})
	return m, nil
}

func (m model) dispatchEffortCommand(command parsedCommand) (tea.Model, tea.Cmd) {
	if strings.TrimSpace(command.text) == "" {
		if m.pending {
			m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: pickerBusyText(command.name)})
			return m, nil
		}
		if picker := m.newEffortPicker(); picker != nil {
			m.picker = picker
			return m, nil
		}
	}
	previous := m.reasoningEffort
	text := ""
	m, text = m.handleEffortCommand(command.text)
	if m.reasoningEffort != previous {
		return m.showTransientNoticeInline(m.effortAppliedNotice(), transientNoticeSuccess), nil
	}
	m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: text})
	return m, nil
}

func (m model) dispatchStyleCommand(command parsedCommand) (tea.Model, tea.Cmd) {
	if strings.TrimSpace(command.text) == "" {
		m.picker = m.newStylePicker()
		return m, nil
	}
	previous := m.responseStyle
	text := ""
	var saveErr error
	m, text, saveErr = m.handleStyleCommand(command.text)
	if m.responseStyle != previous {
		notice, tone := m.styleResultNotice(saveErr)
		return m.showTransientNoticeInline(notice, tone), nil
	}
	m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: text})
	return m, nil
}

func (m model) dispatchSelfCorrectCommand(command parsedCommand) (tea.Model, tea.Cmd) {
	previous := m.selfCorrectTests
	text := ""
	m, text = m.handleSelfCorrectCommand(command.text)
	if m.selfCorrectTests != previous {
		return m.showTransientNoticeInline(m.selfCorrectAppliedNotice(), transientNoticeSuccess), nil
	}
	m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: text})
	return m, nil
}

func (m model) dispatchMegaBrainCommand(command parsedCommand) (tea.Model, tea.Cmd) {
	var text string
	m, text = m.handleMegaBrainCommand(command.text)
	m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: text})
	return m, nil
}

func (m model) dispatchThemeCommand(command parsedCommand) (tea.Model, tea.Cmd) {
	if strings.TrimSpace(command.text) == "" {
		m.picker = m.newThemePicker()
		return m, nil
	}
	text := ""
	m, text = m.handleThemeCommand(command.text)
	if validThemeMode(command.text) && !strings.Contains(text, "could not save theme preference") {
		return m.showTransientNotice(m.themeAppliedNotice(), transientNoticeSuccess)
	}
	m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: text})
	return m, nil
}

func (m model) dispatchStatuslineCommand(command parsedCommand) (tea.Model, tea.Cmd) {
	return m.handleStatuslineCommand(command.text)
}
