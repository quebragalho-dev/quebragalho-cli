//go:build !windows

package worktrees

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }

func TestTheGitConstructorSetsAProcessGroup(t *testing.T) {
	command := newHardenedCommand(context.Background(), t.TempDir(), "git", "status")
	if command.SysProcAttr == nil || !command.SysProcAttr.Setpgid {
		t.Fatal("Setpgid is unset; a cancel signals only the direct child")
	}
	if command.Cancel == nil {
		t.Fatal("Cancel is unset; the process group is never signalled")
	}
}

func TestACancelledCommandKillsTheWholeProcessGroup(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skipf("no shell: %v", err)
	}
	previous := worktreeWaitDelay
	worktreeWaitDelay = 500 * time.Millisecond
	t.Cleanup(func() { worktreeWaitDelay = previous })

	dir := t.TempDir()
	pidFile := filepath.Join(dir, "grandchild.pid")
	ctx, cancel := context.WithCancel(context.Background())

	script := `sleep 60 & echo $! > "$1"; sleep 60`
	command := newHardenedCommand(ctx, dir, "sh", "-c", script, "sh", pidFile)
	var sink discardWriter
	command.Stdout = &sink
	command.Stderr = &sink
	if err := command.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}

	var grandchild int
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(pidFile)
		if err == nil {
			if pid, convErr := strconv.Atoi(strings.TrimSpace(string(raw))); convErr == nil && pid > 0 {
				grandchild = pid
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if grandchild == 0 {
		cancel()
		_ = command.Wait()
		t.Fatal("the grandchild never reported its pid")
	}

	cancel()

	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("Wait did not return after cancel; a leaked grandchild is holding the pipes open")
	}

	alive := false
	for attempt := 0; attempt < 50; attempt++ {
		if err := syscall.Kill(grandchild, 0); err != nil {
			alive = false
			break
		}
		alive = true
		time.Sleep(20 * time.Millisecond)
	}
	if alive {
		_ = syscall.Kill(grandchild, syscall.SIGKILL)
		t.Fatalf("grandchild %d survived the cancel; the signal did not reach the process group", grandchild)
	}
}
