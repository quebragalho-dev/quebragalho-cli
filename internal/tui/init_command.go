package tui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agentinit"
)

func (m model) handleInitCommand() (tea.Model, tea.Cmd) {
	if m.exiting {
		return m, nil
	}
	prompt := agentinit.BuildPrompt(m.ctx, m.cwd, m.now())
	return m.launchSystemPrompt(prompt)
}
