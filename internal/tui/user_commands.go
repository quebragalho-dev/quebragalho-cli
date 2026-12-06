package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/usercommands"
)

func (m model) handleUserCommand(raw string, humanLine string) (model, tea.Cmd, bool) {
	name, args := splitUserCommand(raw)
	if name == "" {
		return m, nil, false
	}
	cmd, ok := m.lookupUserCommand(name)
	if !ok {
		return m, nil, false
	}
	prompt := usercommands.Expand(cmd.Template, args)
	if strings.TrimSpace(prompt) == "" {
		return m, nil, false
	}
	if m.exiting {
		return m, nil, true
	}
	if m.pending {
		return m.queueMessage(raw), nil, true
	}
	if m.compactInFlight {
		m.input.SetValue(raw)
		m.input.CursorEnd()
		m.transcript = reduceTranscript(m.transcript, transcriptAction{
			kind: actionAppendSystem,
			text: "Compact\nstatus: warning\nCompaction is running. Re-run the command when it finishes.",
		})
		return m, nil, true
	}
	next, teaCmd := m.launchPromptSilent(prompt, humanLine)
	next.lastPrompt = raw
	next.lastPrompts = []string{raw}
	return next, teaCmd, true
}

func (m model) lookupUserCommand(name string) (usercommands.Command, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, cmd := range m.userCommands {
		if cmd.Name == name {
			return cmd, true
		}
	}
	return usercommands.Command{}, false
}

func splitUserCommand(raw string) (string, string) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "/") {
		return "", ""
	}
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return "", ""
	}
	name := strings.ToLower(strings.TrimPrefix(fields[0], "/"))
	args := strings.TrimSpace(raw[len(fields[0]):])
	return name, args
}
