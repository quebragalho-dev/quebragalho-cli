//go:build !windows

package agenteval

import (
	"os/exec"

	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
)

type agentProcessHandle struct {
	cmd *exec.Cmd
}

func prepareAgentProcess(cmd *exec.Cmd) *agentProcessHandle {
	execution.ConfigureProcessGroup(cmd)
	cmd.WaitDelay = defaultAgentWaitDelay
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return execution.KillProcessGroup(cmd.Process.Pid)
	}
	return &agentProcessHandle{cmd: cmd}
}

func (handle *agentProcessHandle) afterStart() {}

func (handle *agentProcessHandle) cleanup() {
	if handle != nil && handle.cmd != nil && handle.cmd.Process != nil {
		_ = execution.KillProcessGroup(handle.cmd.Process.Pid)
	}
}
