package worktrees

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

func TestTheGitConstructorHardens(t *testing.T) {
	command := newHardenedCommand(context.Background(), t.TempDir(), "git", "status")
	if command.WaitDelay == 0 {
		t.Fatal("WaitDelay is unset; a cancelled git can block Wait indefinitely")
	}
	if command.Dir == "" {
		t.Fatal("the working directory was dropped")
	}
	if runtime.GOOS != "windows" && command.Cancel == nil {
		t.Fatal("Cancel is unset; the process group is never signalled")
	}
}

func TestHardenedGitStillRuns(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("no git: %v", err)
	}
	result, err := defaultRunGit(context.Background(), t.TempDir(), "--version")
	if err != nil {
		t.Fatalf("git --version: %v", err)
	}
	if result.ExitCode != 0 || result.Stdout == "" {
		t.Fatalf("result = %+v", result)
	}
}

func TestOnlyTheHardenedConstructorBuildsSubprocesses(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	offenders := []string{}
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		for index, line := range strings.Split(string(raw), "\n") {
			if !strings.Contains(line, "exec.Command") {
				continue
			}
			if name == "worktrees.go" && strings.Contains(line, "exec.CommandContext(ctx, name, args...)") {
				continue
			}
			offenders = append(offenders, fmt.Sprintf("%s:%d: %s", name, index+1, strings.TrimSpace(line)))
		}
	}
	if checked == 0 {
		t.Fatal("no source files were scanned; this test checked nothing")
	}
	if len(offenders) > 0 {
		t.Fatalf("a subprocess is built outside newHardenedCommand, so it is not hardened:\n  %s",
			strings.Join(offenders, "\n  "))
	}
}
