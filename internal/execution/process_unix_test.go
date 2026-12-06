//go:build !windows

package execution

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func requireProcessState(t *testing.T) {
	t.Helper()
	self := os.Getpid()
	var reasons []string
	if running, ok := processIsRunning(self); !ok || !running {
		reasons = append(reasons, "the process table read used by signalTargetRunning reported no live state for this test process")
	}
	if zombie, ok := processIsZombie(self); !ok || zombie {
		reasons = append(reasons, "the per-PID state read used by this test file reported no live state for this test process")
	}
	if len(reasons) == 0 {
		return
	}
	reason := "cannot read process state, so ps-based zombie detection is unverifiable here: " + strings.Join(reasons, "; ")
	if requireWorkingPS() {
		t.Fatal(reason + " — failing rather than skipping because CI (or QG_REQUIRE_PS) is set, where ps is expected to work")
	}
	t.Skip(reason)
}

func requireWorkingPS() bool {
	if strings.TrimSpace(os.Getenv("QG_REQUIRE_PS")) != "" {
		return true
	}
	return strings.TrimSpace(os.Getenv("CI")) != ""
}

func awaitZombie(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		zombie, ok := processIsZombie(pid)
		if ok && zombie {
			return
		}
		if time.Now().After(deadline) {
			if !ok {
				t.Fatalf("pid %d left the process table without being reaped; this test never waited on it, so its zombie row must persist", pid)
			}
			t.Fatalf("pid %d did not reach the zombie state within 5s", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTerminateProcessTreeTreatsZombieGroupAsExited(t *testing.T) {
	requireProcessState(t)

	cmd := exec.Command("sh", "-c", "exit 0")
	ConfigureProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() { _ = cmd.Wait() })

	awaitZombie(t, pid)

	psPathReachable := true
	if err := syscall.Kill(-pid, syscall.Signal(0)); err != nil {
		if !errors.Is(err, syscall.EPERM) {
			t.Fatalf("zombie group %d is unsignalable with an unexpected error (%v); the zombie case is not present, so nothing below would be meaningful", pid, err)
		}
		psPathReachable = false
		t.Logf("kernel refuses to signal zombie-only group %d (EPERM); signalTargetRunning answers from kill(2) rather than ps here, so the ps-based zombie check is asserted directly on platforms that allow the signal", pid)
	}

	if psPathReachable {
		running, ok := processGroupHasRunningMember(pid)
		if !ok {
			t.Fatalf("process group %d has no rows while its zombie is unreaped; ps stopped reporting the group rather than the group being gone", pid)
		}
		if running {
			t.Fatal("the ps-based group check must not report a zombie-only group as running")
		}
	}

	if signalTargetRunning(-pid) {
		t.Fatal("a group holding only a zombie must not count as running")
	}

	if !psPathReachable {
		t.Log("skipping the TerminateProcessTree assertion: its kill(2) would hit the same EPERM as the probe above")
		return
	}
	if err := TerminateProcessTree(pid, 50*time.Millisecond, 10*time.Millisecond); err != nil {
		t.Fatalf("TerminateProcessTree on an already-exited tree: %v", err)
	}
}

func TestTerminateProcessTreeStopsRunningGroup(t *testing.T) {
	requireProcessState(t)

	cmd := exec.Command("sh", "-c", "sleep 30")
	ConfigureProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	pid := cmd.Process.Pid
	defer func() { _ = cmd.Wait() }()

	if !signalTargetRunning(-pid) {
		t.Fatal("a group with a live member must count as running")
	}
	if err := TerminateProcessTree(pid, time.Second, 10*time.Millisecond); err != nil {
		t.Fatalf("TerminateProcessTree: %v", err)
	}
	running, ok := processGroupHasRunningMember(pid)
	if !ok {
		t.Fatalf("process group %d has no rows after termination; the unreaped child's zombie row must persist, so the group's state is undeterminable rather than clean", pid)
	}
	if running {
		t.Fatal("the group still has a running member after termination")
	}
}

func TestSignalTargetRunningTreatsZombieIndividualPIDAsExited(t *testing.T) {
	requireProcessState(t)

	cmd := exec.Command("sh", "-c", "exit 0")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() { _ = cmd.Wait() })

	awaitZombie(t, pid)

	target, err := processSignalTarget(pid)
	if err != nil {
		t.Fatalf("processSignalTarget: %v", err)
	}
	if target != pid {
		t.Fatalf("processSignalTarget(%d) = %d, want the individual PID: the child inherited this process's group, so it is not its own leader", pid, target)
	}
	if signalTargetRunning(target) {
		t.Fatal("a zombie individual-PID target must not count as running")
	}
}

func processIsZombie(pid int) (zombie bool, ok bool) {
	output, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return false, false
	}
	state := strings.TrimLeft(string(output), " \n\t")
	if state == "" {
		return false, false
	}
	return state[0] == 'Z', true
}
