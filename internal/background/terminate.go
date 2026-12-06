package background

import (
	"errors"
	"fmt"
	"os/exec"
	"time"
)

const commandReapTimeout = 3 * time.Second

var terminateOwnedProcessForTest = terminateOwnedProcess

func TerminateProcess(pid int) error {
	return terminateProcess(pid)
}

func TerminateCommand(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return errors.New("terminate command: process was never started")
	}
	leaderAlreadyExited, terminateErr := terminateOwnedProcessForTest(cmd)
	reapErr := waitForTerminatedCommandWithin(cmd, commandReapTimeout)
	if reapErr != nil {
		if terminateErr != nil {
			return fmt.Errorf("%v (reap failed: %w)", terminateErr, reapErr)
		}
		return reapErr
	}
	if terminateErr != nil {
		if !leaderAlreadyExited || !terminationTargetGoneAfterReap(cmd) {
			return terminateErr
		}
	}
	return nil
}

func classifyWaitError(waitErr error) error {
	var exitErr *exec.ExitError
	if waitErr != nil && !errors.As(waitErr, &exitErr) {
		return fmt.Errorf("reap process: %w", waitErr)
	}
	return nil
}

func waitForTerminatedCommandWithin(cmd *exec.Cmd, timeout time.Duration) error {
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	select {
	case waitErr := <-waitDone:
		return classifyWaitError(waitErr)
	case <-time.After(timeout):
		return fmt.Errorf("process %d did not reap after termination", cmd.Process.Pid)
	}
}
