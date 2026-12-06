//go:build !windows

package tui

import (
	"os"
	"os/signal"
	"syscall"

	tea "charm.land/bubbletea/v2"
)

func sighupShouldWatch() bool {
	return !signal.Ignored(syscall.SIGHUP)
}

func watchStatuslineHangup(program *tea.Program, stop <-chan struct{}) {
	if !sighupShouldWatch() {
		return
	}
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	select {
	case <-hup:
		program.Quit()
	case <-stop:
	}
}
