package tui

import (
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
)

var commandHeldAtClick = func() bool {
	if remoteSession() || !ghosttyTerminal(os.Getenv) {
		return false
	}
	return systemCommandHeld()
}

func remoteSession() bool {
	for _, key := range []string{"SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY"} {
		if os.Getenv(key) != "" {
			return true
		}
	}
	return false
}

func ghosttyTerminal(getenv func(string) string) bool {
	program := strings.ToLower(getenv("TERM_PROGRAM"))
	if strings.Contains(program, "ghostty") {
		return true
	}
	if program != "" && program != "tmux" {
		return false
	}
	return strings.Contains(strings.ToLower(getenv("TERM")), "ghostty") || getenv("GHOSTTY_RESOURCES_DIR") != ""
}

func linkClickMod(msg tea.MouseMsg) tea.KeyMod {
	mod := mouseEvent(msg).Mod
	if mouseLeftPress(msg) && !fileLinkClickModifier(mod) && commandHeldAtClick() {
		mod |= tea.ModMeta
	}
	return mod
}
