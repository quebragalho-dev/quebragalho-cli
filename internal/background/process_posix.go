//go:build !windows

package background

import (
	"errors"
	"os/exec"
	"syscall"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
)

var (
	terminationGracePeriod  = 3 * time.Second
	terminationPollInterval = 50 * time.Millisecond
)

func ConfigureChildProcessGroup(cmd *exec.Cmd) {
	execution.ConfigureProcessGroup(cmd)
}

func terminateProcess(pid int) error {
	return execution.TerminateProcessTree(pid, terminationGracePeriod, terminationPollInterval)
}

func terminateOwnedProcess(cmd *exec.Cmd) (bool, error) {
	alreadyExited := leaderWaitableExited(cmd.Process.Pid)
	if cmd.SysProcAttr != nil && cmd.SysProcAttr.Setpgid && cmd.SysProcAttr.Pgid == 0 {
		return alreadyExited, execution.TerminateProcessGroup(cmd.Process.Pid, terminationGracePeriod, terminationPollInterval)
	}
	return alreadyExited, terminateProcess(cmd.Process.Pid)
}

func terminationTargetGoneAfterReap(cmd *exec.Cmd) bool {
	target := cmd.Process.Pid
	if cmd.SysProcAttr != nil && cmd.SysProcAttr.Setpgid && cmd.SysProcAttr.Pgid == 0 {
		target = -target
	}
	return errors.Is(syscall.Kill(target, syscall.Signal(0)), syscall.ESRCH)
}
