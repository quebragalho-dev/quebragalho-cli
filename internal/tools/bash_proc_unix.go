//go:build !windows

package tools

import (
	"os/exec"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
)

var bashWaitDelay = 2 * time.Second

func hardenProcessLifetime(command *exec.Cmd) {
	execution.ConfigureProcessGroup(command)
	command.WaitDelay = bashWaitDelay
	command.Cancel = func() error {
		if command.Process == nil {
			return nil
		}
		return execution.KillProcessTree(command.Process.Pid)
	}
}

func applyWindowsShellCommandLine(command *exec.Cmd, commandText string, wrapped bool, cmdFallback bool) {
}
