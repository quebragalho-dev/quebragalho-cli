//go:build !windows

package execution

import (
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func ConfigureProcessGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

func KillProcessTree(pid int) error {
	target, err := processSignalTarget(pid)
	if err != nil {
		return err
	}
	if err := syscall.Kill(target, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

func KillProcessGroup(pid int) error {
	if pid <= 1 {
		return fmt.Errorf("refusing to signal invalid pid %d", pid)
	}
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

func TerminateProcessTree(pid int, grace, poll time.Duration) error {
	target, err := processSignalTarget(pid)
	if err != nil {
		return err
	}
	return terminateTarget(pid, target, grace, poll)
}

func TerminateProcessGroup(pid int, grace, poll time.Duration) error {
	if pid <= 1 {
		return fmt.Errorf("refusing to signal invalid pid %d", pid)
	}
	return terminateTarget(pid, -pid, grace, poll)
}

func terminateTarget(reportPid, target int, grace, poll time.Duration) error {
	alive := func() bool { return signalTargetRunning(target) }
	if err := syscall.Kill(target, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
	if poll <= 0 {
		poll = 50 * time.Millisecond
	}
	if grace < 0 {
		grace = 0
	}
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if !alive() {
			return nil
		}
		time.Sleep(poll)
	}
	if !alive() {
		return nil
	}
	if err := syscall.Kill(target, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	deadline = time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if !alive() {
			return nil
		}
		time.Sleep(poll)
	}
	if alive() {
		return fmt.Errorf("process %d did not exit after SIGKILL", reportPid)
	}
	return nil
}

func signalTargetRunning(target int) bool {
	if syscall.Kill(target, syscall.Signal(0)) != nil {
		return false
	}
	var running, ok bool
	if target < 0 {
		running, ok = processGroupHasRunningMember(-target)
	} else {
		running, ok = processIsRunning(target)
	}
	if !ok {
		return true
	}
	return running
}

func processGroupHasRunningMember(pgid int) (running bool, ok bool) {
	return processTableStateMatches(func(_, rowPgid int) bool { return rowPgid == pgid })
}

func processIsRunning(pid int) (running bool, ok bool) {
	return processTableStateMatches(func(rowPid, _ int) bool { return rowPid == pid })
}

func processTableStateMatches(match func(pid, pgid int) bool) (running bool, ok bool) {
	output, err := exec.Command("ps", "-A", "-o", "pid=,pgid=,stat=").Output()
	if err != nil {
		return false, false
	}
	found := false
	for line := range strings.SplitSeq(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		rowPid, errPid := strconv.Atoi(fields[0])
		rowPgid, errPgid := strconv.Atoi(fields[1])
		if errPid != nil || errPgid != nil || !match(rowPid, rowPgid) {
			continue
		}
		found = true
		if !strings.HasPrefix(fields[2], "Z") {
			return true, true
		}
	}
	return false, found
}

func processSignalTarget(pid int) (int, error) {
	if pid <= 1 {
		return 0, fmt.Errorf("refusing to signal invalid pid %d", pid)
	}
	target := pid
	if pgid, err := syscall.Getpgid(pid); err == nil {
		if pgid == pid {
			target = -pid
		}
	} else {
		if errors.Is(err, syscall.ESRCH) {
			return pid, nil
		}
	}
	return target, nil
}
