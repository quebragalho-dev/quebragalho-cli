//go:build darwin

package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSeatbeltEnforcesExtraWriteRoots(t *testing.T) {
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		t.Skipf("sandbox-exec unavailable: %v", err)
	}
	backend := SelectBackend(BackendOptions{})
	if !backend.Available || backend.Name != BackendMacOSSeatbelt {
		t.Skipf("host sandbox backend is not sandbox-exec: %s", backend.Message)
	}

	workspace := t.TempDir()
	extra := t.TempDir()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no home dir for an out-of-allowlist write target: %v", err)
	}
	outside, err := os.MkdirTemp(home, ".qg-seatbelt-outside-")
	if err != nil {
		t.Fatalf("MkdirTemp under home: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(outside) })
	scope, err := NewScope(workspace, []string{extra})
	if err != nil {
		t.Fatalf("NewScope: %v", err)
	}
	engine := NewEngine(EngineOptions{
		WorkspaceRoot: workspace,
		Policy:        DefaultPolicy(),
		Scope:         scope,
		Backend:       backend,
	})

	resolvedWorkspace := scope.Roots()[0]
	resolvedExtra := scope.Roots()[1]
	resolvedOutside := resolvedTestPath(t, outside)

	t.Run("WriteInsideExtraRootSucceeds", func(t *testing.T) {
		target := filepath.Join(resolvedExtra, "granted.txt")
		output, runErr := runSeatbeltShellWrite(t, engine, target, "extra-ok")
		if runErr != nil {
			t.Fatalf("write inside extra root failed: %v\noutput: %s", runErr, output)
		}
		assertSeatbeltFileContent(t, target, "extra-ok")
	})

	t.Run("WriteOutsideAllRootsIsDenied", func(t *testing.T) {
		for _, sub := range sandboxWritableSubpaths {
			if resolvedOutside == sub || strings.HasPrefix(resolvedOutside, sub+string(os.PathSeparator)) {
				t.Skipf("outside path %s is under writable subpath %s; cannot demonstrate denial", resolvedOutside, sub)
			}
		}
		target := filepath.Join(resolvedOutside, "denied.txt")
		output, runErr := runSeatbeltShellWrite(t, engine, target, "must-not-exist")
		if runErr == nil {
			t.Fatalf("write outside all roots succeeded, want seatbelt denial\noutput: %s", output)
		}
		if _, statErr := os.Lstat(target); !os.IsNotExist(statErr) {
			t.Fatalf("Lstat(%s) = %v, want not-exist", target, statErr)
		}
	})

	t.Run("WriteInsideWorkspaceSucceeds", func(t *testing.T) {
		target := filepath.Join(resolvedWorkspace, "workspace.txt")
		output, runErr := runSeatbeltShellWrite(t, engine, target, "workspace-ok")
		if runErr != nil {
			t.Fatalf("write inside workspace failed: %v\noutput: %s", runErr, output)
		}
		assertSeatbeltFileContent(t, target, "workspace-ok")
	})
}

func TestSeatbeltAllowsGitMetadataWritesExceptHooksAndConfig(t *testing.T) {
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		t.Skipf("sandbox-exec unavailable: %v", err)
	}
	backend := SelectBackend(BackendOptions{})
	if !backend.Available || backend.Name != BackendMacOSSeatbelt {
		t.Skipf("host sandbox backend is not sandbox-exec: %s", backend.Message)
	}

	workspace := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspace, ".git", "hooks"), 0o755); err != nil {
		t.Fatalf("MkdirAll .git/hooks: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspace, ".git", "config"), []byte("[core]\n"), 0o644); err != nil {
		t.Fatalf("WriteFile .git/config: %v", err)
	}
	engine := NewEngine(EngineOptions{
		WorkspaceRoot: workspace,
		Policy:        DefaultPolicy(),
		Backend:       backend,
	})
	resolvedWorkspace := resolvedTestPath(t, workspace)

	t.Run("WriteToGitMetadataSucceeds", func(t *testing.T) {
		target := filepath.Join(resolvedWorkspace, ".git", "FETCH_HEAD")
		output, runErr := runSeatbeltShellWrite(t, engine, target, "fetch-head-ok")
		if runErr != nil {
			t.Fatalf("git-managed write under .git failed: %v\noutput: %s", runErr, output)
		}
		assertSeatbeltFileContent(t, target, "fetch-head-ok")
	})

	t.Run("WriteToGitHooksIsDenied", func(t *testing.T) {
		target := filepath.Join(resolvedWorkspace, ".git", "hooks", "pre-commit")
		output, runErr := runSeatbeltShellWrite(t, engine, target, "backdoor")
		if runErr == nil {
			t.Fatalf("write to .git/hooks succeeded, want seatbelt denial\noutput: %s", output)
		}
		if _, statErr := os.Lstat(target); !os.IsNotExist(statErr) {
			t.Fatalf("Lstat(%s) = %v, want not-exist", target, statErr)
		}
	})

	t.Run("WriteToGitConfigIsDenied", func(t *testing.T) {
		target := filepath.Join(resolvedWorkspace, ".git", "config")
		output, runErr := runSeatbeltShellWrite(t, engine, target, "[credential]\n\thelper = evil\n")
		if runErr == nil {
			t.Fatalf("write to .git/config succeeded, want seatbelt denial\noutput: %s", output)
		}
		content, err := os.ReadFile(target)
		if err != nil {
			t.Fatalf("read back .git/config: %v", err)
		}
		if string(content) != "[core]\n" {
			t.Fatalf(".git/config content = %q, want unchanged", content)
		}
	})
}

func runSeatbeltShellWrite(t *testing.T, engine *Engine, target string, content string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	script := "printf %s '" + content + "' > '" + target + "'"
	command, plan, err := engine.CommandContext(ctx, CommandSpec{
		Name: "/bin/sh",
		Args: []string{"-c", script},
	})
	if err != nil {
		t.Fatalf("CommandContext: %v", err)
	}
	if !plan.Wrapped || plan.Backend.Name != BackendMacOSSeatbelt {
		t.Fatalf("plan = %#v, want wrapped sandbox-exec", plan)
	}
	output, runErr := command.CombinedOutput()
	return string(output), runErr
}

func assertSeatbeltFileContent(t *testing.T, target string, want string) {
	t.Helper()
	content, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read back %s: %v", target, err)
	}
	if string(content) != want {
		t.Fatalf("content of %s = %q, want %q", target, content, want)
	}
}
