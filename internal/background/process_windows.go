//go:build windows

package background

import (
	"fmt"
	"os/exec"

	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
	"golang.org/x/sys/windows"
)

// stillActiveExitCode is the documented GetExitCodeProcess value for a process
// that has not terminated. x/sys/windows does not expose Windows' STILL_ACTIVE
const stillActiveExitCode uint32 = 259

var terminateProcessForTest = terminateProcess

func ConfigureChildProcessGroup(cmd *exec.Cmd) { execution.ConfigureProcessGroup(cmd) }

func terminateProcess(pid int) error {
	return execution.TerminateProcessTree(pid, 0, 0)
}

func terminateOwnedProcess(cmd *exec.Cmd) (bool, error) {
	var (
		alreadyExited bool
		terminateErr  error
	)
	err := cmd.Process.WithHandle(func(handle uintptr) {
		var exitCode uint32
		if windows.GetExitCodeProcess(windows.Handle(handle), &exitCode) == nil {
			alreadyExited = exitCode != stillActiveExitCode
		}
		terminateErr = terminateProcessForTest(cmd.Process.Pid)
	})
	if err != nil {
		return false, fmt.Errorf("pin process %d for termination: %w", cmd.Process.Pid, err)
	}
	return alreadyExited, terminateErr
}

func terminationTargetGoneAfterReap(*exec.Cmd) bool { return true }
