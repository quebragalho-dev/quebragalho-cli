//go:build !windows

package tui

import (
	"os/exec"

	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
)

type statuslineProcessHandle struct {
	cmd *exec.Cmd
}

func statuslineHardenCmd(cmd *exec.Cmd) *statuslineProcessHandle {
	execution.ConfigureProcessGroup(cmd)
	cmd.WaitDelay = statuslineTreeKillGrace
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return execution.KillProcessGroup(cmd.Process.Pid)
	}
	return &statuslineProcessHandle{cmd: cmd}
}

func (h *statuslineProcessHandle) afterStart() {}

func (h *statuslineProcessHandle) killOnFailure() {
	if h.cmd.Process != nil {
		_ = execution.KillProcessGroup(h.cmd.Process.Pid)
	}
}

func (h *statuslineProcessHandle) close() {}
