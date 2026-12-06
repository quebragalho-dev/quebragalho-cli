package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/skills"
)

func (m model) handleSkillCommand(raw string) (model, tea.Cmd, bool) {
	name, _ := splitUserCommand(raw)
	if name == "" {
		return m, nil, false
	}
	skill, ok := m.lookupSkillCommand(name)
	if !ok {
		return m, nil, false
	}
	if skillSlashName(skill.Name) == "computer-use" && !m.desktopControlEnabled {
		m = m.appendComputerUseDisabledNotice()
		return m, nil, true
	}
	if skillSlashName(skill.Name) == "browser-use" && !m.browserControlEnabled {
		m = m.appendBrowserUseDisabledNotice()
		return m, nil, true
	}
	if strings.TrimSpace(skill.Content) == "" {
		m.transcript = reduceTranscript(m.transcript, transcriptAction{
			kind: actionAppendError,
			text: "skill /" + name + " has an empty SKILL.md body (" + skill.Path + ")",
		})
		return m, nil, true
	}
	return m.launchOrDeferExpandedPrompt(raw)
}

func (m model) launchPinnedOrDefer(name, wire string) (model, tea.Cmd, bool) {
	if m.exiting {
		return m, nil, true
	}
	if m.pending {
		return m.queueMessage(pinnedLiteralSkill(name, wire)), nil, true
	}
	if m.compactInFlight {
		m.transcript = reduceTranscript(m.transcript, transcriptAction{
			kind: actionAppendSystem,
			text: "Compact\nstatus: warning\nCompaction is running. Re-pick the skill when it finishes.",
		})
		return m, nil, true
	}
	next, teaCmd := m.launchPinnedWire(wire)
	return next, teaCmd, true
}

func (m model) launchPinnedWire(wire string) (model, tea.Cmd) {
	next, teaCmd := m.launchPromptSilent(wire, "")
	next.lastPromptLiteral = true
	return next, teaCmd
}

const bareSkillInvocationNote = "The user invoked this skill directly without providing a request. " +
	"If these instructions need a target or details that are not already clear from the conversation " +
	"(which pull request, file, branch, topic, …), ask for them first — do not guess or pick one yourself. " +
	"If the instructions are self-contained, proceed."

func (m model) launchOrDeferExpandedPrompt(raw string) (model, tea.Cmd, bool) {
	if m.exiting {
		return m, nil, true
	}
	if m.pending {
		return m.queueMessage(raw), nil, true
	}
	if m.compactInFlight {
		if strings.TrimSpace(raw) != "" {
			m.input.SetValue(raw)
			m.input.CursorEnd()
		}
		m.transcript = reduceTranscript(m.transcript, transcriptAction{
			kind: actionAppendSystem,
			text: "Compact\nstatus: warning\nCompaction is running. Re-run the command when it finishes.",
		})
		return m, nil, true
	}
	next, teaCmd := m.launchPrompt(raw)
	return next, teaCmd, true
}

func (m model) takenSlashNames() map[string]bool {
	taken := map[string]bool{}
	for _, command := range commandDefinitions {
		taken[strings.TrimPrefix(command.name, "/")] = true
		for _, alias := range command.aliases {
			taken[strings.TrimPrefix(alias, "/")] = true
		}
	}
	for _, cmd := range m.userCommands {
		taken[cmd.Name] = true
	}
	return taken
}

func (m model) chooseSkillFromPicker(item pickerItem) (model, tea.Cmd) {
	slash := skillSlashName(item.Value)
	if slash == "" || m.takenSlashNames()[slash] {
		return m.invokeSkillByName(item.Value)
	}
	m.input.SetValue("/" + slash + " ")
	m.input.CursorEnd()
	return m, nil
}

func (m model) invokeSkillByName(name string) (model, tea.Cmd) {
	for _, skill := range m.installedSkills() {
		if strings.TrimSpace(skill.Name) != name {
			continue
		}
		if skillSlashName(skill.Name) == "computer-use" && !m.desktopControlEnabled {
			m = m.appendComputerUseDisabledNotice()
			return m, nil
		}
		if skillSlashName(skill.Name) == "browser-use" && !m.browserControlEnabled {
			m = m.appendBrowserUseDisabledNotice()
			return m, nil
		}
		body := strings.TrimSpace(skill.Content)
		if body == "" {
			m.transcript = reduceTranscript(m.transcript, transcriptAction{
				kind: actionAppendError,
				text: "skill " + name + " has an empty SKILL.md body (" + skill.Path + ")",
			})
			return m, nil
		}
		if skillSlashName(name) == "" {
			wire := composeSkillPrompt(body, "")
			next, teaCmd, _ := m.launchPinnedOrDefer(name, wire)
			return next, teaCmd
		}
		next, teaCmd, _ := m.launchOrDeferExpandedPrompt("/" + name)
		return next, teaCmd
	}
	m.transcript = reduceTranscript(m.transcript, transcriptAction{
		kind: actionAppendError,
		text: "skill " + name + " is no longer installed",
	})
	return m, nil
}

func (m model) lookupSkillCommand(name string) (skills.Skill, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return skills.Skill{}, false
	}
	for _, skill := range m.installedSkills() {
		if skillSlashName(skill.Name) == name {
			return skill, true
		}
	}
	return skills.Skill{}, false
}

func (m model) appendComputerUseDisabledNotice() model {
	return m.appendSystemNotice(
		"Controle do computador está desligado. Ligue em /config → Controle do computador (ou defina localControl.desktop.enabled=true na configuração) para usar /computer-use.",
	)
}

func (m model) appendBrowserUseDisabledNotice() model {
	return m.appendSystemNotice(
		"Controle do navegador está desligado. Ligue em /config → Controle do navegador (ou defina localControl.browser.enabled=true na configuração) para usar /browser-use.",
	)
}

func (m model) installedSkills() []skills.Skill {
	if m.loadSkills == nil {
		return nil
	}
	return m.loadSkills()
}

func skillSlashName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return ""
	}
	for _, r := range name {
		valid := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.'
		if !valid {
			return ""
		}
	}
	return name
}
