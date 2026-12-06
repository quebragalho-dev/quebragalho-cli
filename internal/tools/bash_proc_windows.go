//go:build windows

package tools

import (
	"os/exec"
	"syscall"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
	qgSandbox "github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
)

var bashWaitDelay = 2 * time.Second

func hardenProcessLifetime(command *exec.Cmd) {
	command.WaitDelay = bashWaitDelay
	command.Cancel = func() error {
		if command.Process == nil {
			return nil
		}
		return execution.KillProcessTree(command.Process.Pid)
	}
}

func applyWindowsShellCommandLine(command *exec.Cmd, commandText string, wrapped bool, cmdFallback bool) {
	if wrapped || !cmdFallback {
		return
	}
	command.SysProcAttr = &syscall.SysProcAttr{CmdLine: qgSandbox.WindowsShellCommandLine(commandText)}
}
