package tui

import (
	"strings"
)

func (m model) handleAddDirCommand(arg string) model {
	engine := m.agentOptions.Sandbox
	if engine == nil || engine.Scope() == nil {
		return m.appendSystemNotice("add-dir: sandbox scope is unavailable in this session.")
	}
	scope := engine.Scope()
	trimmed := strings.TrimSpace(arg)
	if trimmed == "" {
		return m.appendSystemNotice("Write roots:\n  " + strings.Join(scope.Roots(), "\n  ") + "\nUsage: /add-dir <path>  (grants are session-only; use sandbox.additionalWriteRoots in the global config to persist)")
	}
	root, err := scope.Add(trimmed)
	if err != nil {
		return m.appendSystemNotice("add-dir: " + err.Error())
	}
	return m.showTransientNoticeInline("Write access added: "+root+" (this session only).", transientNoticeSuccess)
}

func (m model) appendSystemNotice(text string) model {
	m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: text})
	return m
}
