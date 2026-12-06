//go:build windows

package tui

import (
	tea "charm.land/bubbletea/v2"
)

func watchStatuslineHangup(_ *tea.Program, _ <-chan struct{}) {}
