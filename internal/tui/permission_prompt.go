package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
)

type permissionOption struct {
	label  string
	hotkey string
	choice permissionDecision
}

func permissionOptions(request agent.PermissionRequest) []permissionOption {
	decisions := request.AvailableDecisions
	if len(decisions) == 0 {
		decisions = []agent.PermissionDecisionAction{
			agent.PermissionDecisionAllow,
			agent.PermissionDecisionDeny,
		}
	}
	options := make([]permissionOption, 0, len(decisions))
	seen := map[agent.PermissionDecisionAction]bool{}
	for _, decision := range decisions {
		if seen[decision] {
			continue
		}
		seen[decision] = true
		switch decision {
		case agent.PermissionDecisionAllow:
			options = append(options, permissionOption{label: "permitir uma vez", hotkey: "a", choice: permissionDecisionAllow})
		case agent.PermissionDecisionAllowStrict:
			options = append(options, permissionOption{label: "permitir com revisão", hotkey: "r", choice: permissionDecisionAllowStrict})
		case agent.PermissionDecisionAllowForSession:
			options = append(options, permissionOption{label: "permitir nesta sessão", hotkey: "s", choice: permissionDecisionAllowForSession})
		case agent.PermissionDecisionAllowPrefix:
			options = append(options, permissionOption{label: "permitir prefixo de comando nesta sessão", hotkey: "p", choice: permissionDecisionAllowPrefix})
		case agent.PermissionDecisionAlwaysAllowPrefix:
			options = append(options, permissionOption{label: "sempre permitir prefixo de comando", hotkey: "y", choice: permissionDecisionAlwaysAllowPrefix})
		case agent.PermissionDecisionAlwaysAllow:
			options = append(options, permissionOption{label: "sempre permitir", hotkey: "y", choice: permissionDecisionAlwaysAllow})
		case agent.PermissionDecisionDeny:
			options = append(options, permissionOption{label: "negar", hotkey: "d", choice: permissionDecisionDeny})
		case agent.PermissionDecisionCancel:
			options = append(options, permissionOption{label: "cancelar", hotkey: "n", choice: permissionDecisionCancel})
		}
	}
	if len(options) == 0 {
		return []permissionOption{{label: "negar", hotkey: "d", choice: permissionDecisionDeny}}
	}
	return options
}

func clampPermissionCursor(cursor int, request agent.PermissionRequest) int {
	n := len(permissionOptions(request))
	if cursor < 0 {
		return 0
	}
	if cursor >= n {
		return n - 1
	}
	return cursor
}

func (m model) movePermissionCursor(delta int) model {
	if m.pendingPermission == nil || m.pendingPermission.typing {
		return m
	}
	n := len(permissionOptions(m.pendingPermission.request))
	cursor := (clampPermissionCursor(m.pendingPermission.cursor, m.pendingPermission.request) + delta) % n
	if cursor < 0 {
		cursor += n
	}
	m.pendingPermission.cursor = cursor
	return m
}

func (m model) confirmPermissionCursor() (tea.Model, tea.Cmd) {
	if m.pendingPermission == nil {
		return m, nil
	}
	if m.pendingPermission.typing {
		return m.submitPermissionFeedback()
	}
	option := permissionOptions(m.pendingPermission.request)[clampPermissionCursor(m.pendingPermission.cursor, m.pendingPermission.request)]
	return m.choosePermissionOption(option.choice)
}

func (m model) choosePermissionOption(choice permissionDecision) (tea.Model, tea.Cmd) {
	if m.pendingPermission == nil {
		return m, nil
	}
	if choice == permissionDecisionCancel {
		_ = m.promptTransition(PromptEvEnterTyping, promptArgs{})
		return m, nil
	}
	return m.resolvePermission(choice)
}

func (m model) submitPermissionFeedback() (tea.Model, tea.Cmd) {
	if m.pendingPermission == nil {
		return m, nil
	}
	feedback := strings.TrimSpace(m.input.Value())
	if feedback == "" {
		return m.resolvePermission(permissionDecisionCancel)
	}
	return m.resolvePermissionWithReason(permissionDecisionDeny, feedback)
}

func (m model) cancelPermissionTyping() (tea.Model, tea.Cmd) {
	if m.pendingPermission == nil || !m.pendingPermission.typing {
		return m, nil
	}
	_ = m.promptTransition(PromptEvCancelTyping, promptArgs{})
	return m, nil
}
