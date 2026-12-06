package worktrees

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestDefaultRunGitSeparatesStdoutAndStderr(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()

	ok, err := defaultRunGit(context.Background(), dir, "--version")
	if err != nil {
		t.Fatalf("git --version returned error: %v", err)
	}
	if !strings.Contains(ok.Stdout, "git version") {
		t.Fatalf("Stdout = %q, want a git version line", ok.Stdout)
	}
	if strings.TrimSpace(ok.Stderr) != "" {
		t.Fatalf("Stderr should be empty on success, got %q", ok.Stderr)
	}

	bad, err := defaultRunGit(context.Background(), dir, "not-a-real-subcommand")
	if err != nil {
		t.Fatalf("a non-zero git exit must not be a runner error, got %v", err)
	}
	if bad.ExitCode == 0 {
		t.Fatalf("expected non-zero exit code for a bad subcommand")
	}
	if strings.TrimSpace(bad.Stderr) == "" {
		t.Fatalf("expected the git error on Stderr, got Stdout=%q Stderr=%q", bad.Stdout, bad.Stderr)
	}
}

func TestPrepareCreatesDetachedGitWorktree(t *testing.T) {
	root := physicalTestPath(t, t.TempDir())
	base := physicalTestPath(t, t.TempDir())
	runner := &fakeRunner{
		autoAbsoluteGitDir: true,
		results: []CommandResult{
			{Stdout: root + "\n"},
			{Stdout: "worktree " + root + "\n"},
			{Stdout: "main\n"},
			{Stdout: "abc1234\n"},
			{},
			{},
		},
	}

	result, err := Prepare(context.Background(), Options{
		Cwd:     root,
		Name:    "review-api",
		BaseDir: base,
		Now:     fixedTime("2026-06-05T10:30:00Z"),
		RunGit:  runner.Run,
	})
	if err != nil {
		t.Fatalf("Prepare returned error: %v", err)
	}

	if result.Name != "review-api" {
		t.Fatalf("Name = %q, want review-api", result.Name)
	}
	if result.RepoRoot != root || result.SourceBranch != "main" || result.SourceCommit != "abc1234" {
		t.Fatalf("unexpected result metadata: %#v", result)
	}
	if !strings.HasPrefix(result.Path, filepath.Join(base, "qg-worktree-")) {
		t.Fatalf("Path = %q, want under base %q", result.Path, base)
	}
	if got := runner.commandLine(4); got != "git worktree add --detach "+result.Path+" HEAD" {
		t.Fatalf("git worktree command = %q", got)
	}
	if got := runner.commandLine(5); got != "git worktree lock --reason qg: active task worktree "+result.Path {
		t.Fatalf("git worktree lock command = %q", got)
	}
	if !result.LockAcquired {
		t.Fatalf("LockAcquired = false, want true for a worktree this call created")
	}
	if got := runner.commandLine(6); got != "git rev-parse --absolute-git-dir" {
		t.Fatalf("marker write command = %q", got)
	}
	if len(runner.calls) != 7 {
		t.Fatalf("expected metadata calls plus lock and marker write, got %#v", runner.calls)
	}
}

func TestReleaseUnlocksWorktree(t *testing.T) {
	repoRoot := physicalTestPath(t, t.TempDir())
	base := physicalTestPath(t, t.TempDir())
	path := filepath.Join(base, "qg-worktree-"+repoKey(repoRoot), "task-a")
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	plantOwnershipMarker(t, path)
	runner := &fakeRunner{
		autoAbsoluteGitDir: true,
		results: []CommandResult{
			{Stdout: "worktree " + repoRoot + "\nworktree " + path + "\nlocked " + leaseReasonPrefix + "\n"},
			{},
		},
	}

	if err := Release(context.Background(), Options{RunGit: runner.Run}, path); err != nil {
		t.Fatalf("Release returned error: %v", err)
	}
	if len(runner.calls) != 3 {
		t.Fatalf("expected list, marker check, then unlock, got %#v", runner.calls)
	}
	if got := runner.commandLine(0); got != "git worktree list --porcelain" {
		t.Fatalf("ownership-check command = %q", got)
	}
	if got := runner.commandLine(1); got != "git rev-parse --absolute-git-dir" {
		t.Fatalf("marker-check command = %q", got)
	}
	if runner.calls[2].dir != path {
		t.Fatalf("git worktree unlock dir = %q, want %q", runner.calls[2].dir, path)
	}
	if got := runner.commandLine(2); got != "git worktree unlock "+path {
		t.Fatalf("git worktree unlock command = %q", got)
	}
}

func TestReleaseRejectsForgedZeroLeaseWithoutOwnershipMarker(t *testing.T) {
	repoRoot := physicalTestPath(t, t.TempDir())
	base := physicalTestPath(t, t.TempDir())
	path := filepath.Join(base, "qg-worktree-"+repoKey(repoRoot), "manually-owned")
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{
		autoAbsoluteGitDir: true,
		results: []CommandResult{
			{Stdout: "worktree " + repoRoot + "\nworktree " + path + "\nlocked " + leaseReasonPrefix + " manually-owned\n"},
		},
	}

	err := Release(context.Background(), Options{RunGit: runner.Run}, path)
	if err == nil || !strings.Contains(err.Error(), "missing qg ownership marker") {
		t.Fatalf("Release error = %v, want a missing-ownership-marker rejection", err)
	}
	if len(runner.calls) != 2 {
		t.Fatalf("expected only the ownership check and marker read, no unlock call, got %#v", runner.calls)
	}
}

func TestReleaseFallsBackToCwdWhenWorktreeDirMissing(t *testing.T) {
	repoRoot := physicalTestPath(t, t.TempDir())
	missingPath := filepath.Join(physicalTestPath(t, t.TempDir()), "qg-worktree-"+repoKey(repoRoot), "already-deleted")
	runner := &fakeRunner{results: []CommandResult{
		{Stdout: "worktree " + repoRoot + "\nworktree " + missingPath + "\nlocked " + leaseReasonPrefix + "\n"},
		{},
	}}

	if err := Release(context.Background(), Options{RunGit: runner.Run, Cwd: repoRoot}, missingPath); err != nil {
		t.Fatalf("Release returned error: %v", err)
	}
	if len(runner.calls) != 2 {
		t.Fatalf("expected exactly two git calls (ownership check, then unlock), got %#v", runner.calls)
	}
	if runner.calls[0].dir != repoRoot || runner.calls[1].dir != repoRoot {
		t.Fatalf("git calls = %#v, want both to fall back to Cwd %q", runner.calls, repoRoot)
	}
	if got := runner.commandLine(1); got != "git worktree unlock "+missingPath {
		t.Fatalf("git worktree unlock command = %q, want the original path as the unlock target", got)
	}
}

func TestReleaseRejectsNonZeroOwnedWorktree(t *testing.T) {
	repoRoot := t.TempDir()
	manualWorktree := filepath.Join(t.TempDir(), "my-manual-worktree")
	if err := os.MkdirAll(manualWorktree, 0o700); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{results: []CommandResult{
		{Stdout: "worktree " + repoRoot + "\n"},
	}}

	err := Release(context.Background(), Options{RunGit: runner.Run}, manualWorktree)
	if err == nil || !strings.Contains(err.Error(), "not a qg-managed worktree") {
		t.Fatalf("Release error = %v, want a not-qg-managed rejection", err)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("expected only the ownership check, no unlock call, got %#v", runner.calls)
	}
}

func TestReleaseRejectsManuallyLockedWorktree(t *testing.T) {
	repoRoot := physicalTestPath(t, t.TempDir())
	base := physicalTestPath(t, t.TempDir())
	path := filepath.Join(base, "qg-worktree-"+repoKey(repoRoot), "task-a")
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{results: []CommandResult{
		{Stdout: "worktree " + repoRoot + "\nworktree " + path + "\nlocked do not touch, in use\n"},
	}}

	err := Release(context.Background(), Options{RunGit: runner.Run}, path)
	if err == nil || !strings.Contains(err.Error(), "not a qg lease") {
		t.Fatalf("Release error = %v, want a not-a-qg-lease rejection", err)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("expected only the ownership check, no unlock call, got %#v", runner.calls)
	}
}

func TestReleaseRejectsUnregisteredWorktree(t *testing.T) {
	repoRoot := physicalTestPath(t, t.TempDir())
	base := physicalTestPath(t, t.TempDir())
	path := filepath.Join(base, "qg-worktree-"+repoKey(repoRoot), "not-registered")
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{results: []CommandResult{
		{Stdout: "worktree " + repoRoot + "\n"},
	}}

	err := Release(context.Background(), Options{RunGit: runner.Run}, path)
	if err == nil || !strings.Contains(err.Error(), "not a registered worktree") {
		t.Fatalf("Release error = %v, want a not-registered rejection", err)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("expected only the ownership check, no unlock call, got %#v", runner.calls)
	}
}

func TestReleasePropagatesGitFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "task-a")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{results: []CommandResult{{ExitCode: 1, Stderr: "fatal: not a working tree"}}}

	err := Release(context.Background(), Options{RunGit: runner.Run}, path)
	if err == nil || !strings.Contains(err.Error(), "not a working tree") {
		t.Fatalf("Release error = %v, want it to surface the git failure", err)
	}
}

func TestPrepareReusesExistingGitWorktree(t *testing.T) {
	root := physicalTestPath(t, t.TempDir())
	base := physicalTestPath(t, t.TempDir())
	sourceGit := filepath.Join(root, ".git")
	if err := os.MkdirAll(sourceGit, 0o700); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(base, "qg-worktree-"+repoKey(root), "reuse-me")
	if err := os.MkdirAll(filepath.Join(existing, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{
		autoAbsoluteGitDir: true,
		results: []CommandResult{
			{Stdout: root + "\n"},
			{Stdout: "worktree " + root + "\n"},
			{Stdout: "main\n"},
			{Stdout: "abc1234\n"},
			{Stdout: sourceGit + "\n"},
			{Stdout: sourceGit + "\n"},
			{},
		},
	}

	result, err := Prepare(context.Background(), Options{
		Cwd:     root,
		Name:    "reuse-me",
		BaseDir: base,
		RunGit:  runner.Run,
	})
	if err != nil {
		t.Fatalf("Prepare returned error: %v", err)
	}

	if !result.Reused {
		t.Fatalf("Reused = false, want true")
	}
	if result.Path != existing {
		t.Fatalf("Path = %q, want existing %q", result.Path, existing)
	}
	if len(runner.calls) != 8 {
		t.Fatalf("expected metadata git calls plus lock and marker write, got %#v", runner.calls)
	}
	if got := runner.commandLine(6); got != "git worktree lock --reason qg: active task worktree "+existing {
		t.Fatalf("git worktree lock command = %q", got)
	}
	if got := runner.commandLine(7); got != "git rev-parse --absolute-git-dir" {
		t.Fatalf("marker write command = %q", got)
	}
	if !result.LockAcquired {
		t.Fatalf("LockAcquired = false, want true for a lease this call took")
	}
}

func TestPrepareRejectsWorktreeLockedByAnotherRun(t *testing.T) {
	root := physicalTestPath(t, t.TempDir())
	base := physicalTestPath(t, t.TempDir())
	sourceGit := filepath.Join(root, ".git")
	if err := os.MkdirAll(sourceGit, 0o700); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(base, "qg-worktree-"+repoKey(root), "reuse-me")
	if err := os.MkdirAll(filepath.Join(existing, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{
		results: []CommandResult{
			{Stdout: root + "\n"},
			{Stdout: "worktree " + root + "\n"},
			{Stdout: "main\n"},
			{Stdout: "abc1234\n"},
			{Stdout: sourceGit + "\n"},
			{Stdout: sourceGit + "\n"},
			{ExitCode: 128, Stderr: "fatal: '" + existing + "' is already locked, reason: qg: active task worktree"},
			{Stdout: "worktree " + root + "\nworktree " + existing + "\nlocked " + leaseReason(os.Getpid()) + "\n"},
		},
	}

	_, err := Prepare(context.Background(), Options{
		Cwd:     root,
		Name:    "reuse-me",
		BaseDir: base,
		RunGit:  runner.Run,
	})
	if err == nil || !strings.Contains(err.Error(), "locked by another active run") {
		t.Fatalf("Prepare must reject an in-use lease, got %v", err)
	}
	for _, call := range runner.calls {
		if len(call.args) >= 2 && call.args[0] == "worktree" && call.args[1] == "unlock" {
			t.Fatalf("Prepare unlocked a live owner's lease: %#v", runner.calls)
		}
	}
}

func TestPrepareReclaimsDeadOwnerLeaseOnReuse(t *testing.T) {
	root := physicalTestPath(t, t.TempDir())
	base := physicalTestPath(t, t.TempDir())
	sourceGit := filepath.Join(root, ".git")
	if err := os.MkdirAll(sourceGit, 0o700); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(base, "qg-worktree-"+repoKey(root), "reuse-me")
	if err := os.MkdirAll(filepath.Join(existing, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	deadPID := deadProcessPID(t)
	runner := &fakeRunner{
		autoAbsoluteGitDir: true,
		results: []CommandResult{
			{Stdout: root + "\n"},
			{Stdout: "worktree " + root + "\n"},
			{Stdout: "main\n"},
			{Stdout: "abc1234\n"},
			{Stdout: sourceGit + "\n"},
			{Stdout: sourceGit + "\n"},
			{ExitCode: 128, Stderr: "fatal: '" + existing + "' is already locked"},
			{Stdout: "worktree " + root + "\nworktree " + existing + "\nlocked " + leaseReason(deadPID) + "\n"},
			{ExitCode: 0},
			{ExitCode: 0},
		},
	}

	result, err := Prepare(context.Background(), Options{
		Cwd:      root,
		Name:     "reuse-me",
		BaseDir:  base,
		LeasePID: os.Getpid(),
		RunGit:   runner.Run,
	})
	if err != nil {
		t.Fatalf("Prepare should reclaim a dead-owner lease, got %v", err)
	}
	if !result.Reused || !result.LockAcquired {
		t.Fatalf("expected reused+locked result, got %#v", result)
	}
	unlocked := false
	locked := 0
	for _, call := range runner.calls {
		if len(call.args) >= 2 && call.args[0] == "worktree" && call.args[1] == "unlock" {
			unlocked = true
		}
		if len(call.args) >= 2 && call.args[0] == "worktree" && call.args[1] == "lock" {
			locked++
		}
	}
	if !unlocked || locked < 2 {
		t.Fatalf("expected unlock then re-lock, unlocked=%v lockCalls=%d calls=%#v", unlocked, locked, runner.calls)
	}
}

func TestPrepareRollsBackWorktreeOnLockFailure(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	runner := &fakeRunner{
		results: []CommandResult{
			{Stdout: root + "\n"},
			{Stdout: "worktree " + root + "\n"},
			{Stdout: "main\n"},
			{Stdout: "abc1234\n"},
			{},
			{ExitCode: 1, Stderr: "fatal: disk full"},
			{},
		},
	}

	_, err := Prepare(context.Background(), Options{
		Cwd:     root,
		Name:    "review-api",
		BaseDir: base,
		RunGit:  runner.Run,
	})
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("Prepare must surface the lock failure, got %v", err)
	}
	if len(runner.calls) != 7 {
		t.Fatalf("expected add, lock, and a rollback removal, got %#v", runner.calls)
	}
	lastCall := runner.calls[len(runner.calls)-1]
	if lastCall.args[0] != "worktree" || lastCall.args[1] != "remove" {
		t.Fatalf("last call = %#v, want a rollback `git worktree remove`", lastCall)
	}
}

func physicalTestPath(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("resolve %s: %v", path, err)
	}
	return resolved
}

func TestPrepareFromLinkedWorktreeCanBeReleased(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	ctx := context.Background()
	mainRepo := physicalTestPath(t, t.TempDir())
	mustGit := func(dir string, args ...string) string {
		t.Helper()
		out, err := gitOutput(ctx, defaultRunGit, dir, args...)
		if err != nil {
			t.Skipf("git unavailable or failed (%v): %v", args, err)
		}
		return out
	}
	mustGit(mainRepo, "init")
	mustGit(mainRepo, "-c", "user.email=t@example.invalid", "-c", "user.name=t", "commit", "--allow-empty", "-m", "seed")

	linkedWorktree := filepath.Join(t.TempDir(), "linked")
	mustGit(mainRepo, "worktree", "add", "--detach", linkedWorktree, "HEAD")

	base := physicalTestPath(t, t.TempDir())
	result, err := Prepare(ctx, Options{Cwd: linkedWorktree, BaseDir: base, Name: "from-linked"})
	if err != nil {
		t.Fatalf("Prepare from a linked worktree: %v", err)
	}
	wantComponent := "qg-worktree-" + repoKey(mainRepo)
	if !strings.Contains(result.Path, wantComponent) {
		t.Fatalf("Path = %q, want it keyed off the main worktree %q (component %q)", result.Path, mainRepo, wantComponent)
	}

	if err := Release(ctx, Options{}, result.Path); err != nil {
		t.Fatalf("Release of a worktree Prepare created from a linked worktree: %v", err)
	}
}

func TestCleanFromLinkedWorktreePrunesStaleWorktree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	ctx := context.Background()
	mainRepo := physicalTestPath(t, t.TempDir())
	mustGit := func(dir string, args ...string) string {
		t.Helper()
		out, err := gitOutput(ctx, defaultRunGit, dir, args...)
		if err != nil {
			t.Skipf("git unavailable or failed (%v): %v", args, err)
		}
		return out
	}
	mustGit(mainRepo, "init")
	mustGit(mainRepo, "-c", "user.email=t@example.invalid", "-c", "user.name=t", "commit", "--allow-empty", "-m", "seed")

	linkedWorktree := filepath.Join(t.TempDir(), "linked")
	mustGit(mainRepo, "worktree", "add", "--detach", linkedWorktree, "HEAD")

	base := physicalTestPath(t, t.TempDir())
	result, err := Prepare(ctx, Options{Cwd: linkedWorktree, BaseDir: base, Name: "stale-from-linked"})
	if err != nil {
		t.Fatalf("Prepare from a linked worktree: %v", err)
	}
	if err := Release(ctx, Options{Cwd: linkedWorktree}, result.Path); err != nil {
		t.Fatalf("Release: %v", err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := filepath.WalkDir(result.Path, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, old, old)
	}); err != nil {
		t.Fatal(err)
	}

	if err := Clean(ctx, Options{Cwd: linkedWorktree, BaseDir: base}, 24*time.Hour); err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if _, err := os.Stat(result.Path); !os.IsNotExist(err) {
		t.Fatalf("Clean run from a linked worktree should have pruned the stale qg-owned worktree, stat err: %v", err)
	}
}

func TestCleanPrunesStaleWorktreeUnderSymlinkedBaseDir(t *testing.T) {
	ctx := context.Background()
	repo := physicalTestPath(t, t.TempDir())
	mustGit := func(args ...string) string {
		t.Helper()
		out, err := gitOutput(ctx, defaultRunGit, repo, args...)
		if err != nil {
			t.Skipf("git unavailable or failed (%v): %v", args, err)
		}
		return out
	}
	mustGit("init")
	mustGit("-c", "user.email=t@example.invalid", "-c", "user.name=t", "commit", "--allow-empty", "-m", "seed")

	realBase := physicalTestPath(t, t.TempDir())
	base := filepath.Join(t.TempDir(), "base-link")
	if err := os.Symlink(realBase, base); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	if _, err := Prepare(ctx, Options{Cwd: repo, BaseDir: base, Name: "stale-task"}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	staleDir := filepath.Join(realBase, "qg-worktree-"+repoKey(repo), "stale-task")
	if _, err := os.Stat(staleDir); err != nil {
		t.Fatalf("expected worktree created at physical base path %s: %v", staleDir, err)
	}
	if err := Release(ctx, Options{Cwd: repo}, staleDir); err != nil {
		t.Fatalf("Release: %v", err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := filepath.WalkDir(staleDir, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, old, old)
	}); err != nil {
		t.Fatal(err)
	}

	if err := Clean(ctx, Options{Cwd: repo, BaseDir: base}, 24*time.Hour); err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if _, err := os.Stat(staleDir); !os.IsNotExist(err) {
		t.Fatalf("Clean should have pruned the stale worktree under the symlinked base dir, stat err: %v", err)
	}
}

func TestReleaseRecoversDeletedWorktreeUnderSymlinkedBaseDir(t *testing.T) {
	ctx := context.Background()
	repo := physicalTestPath(t, t.TempDir())
	realBase := physicalTestPath(t, t.TempDir())
	base := filepath.Join(t.TempDir(), "base-link")
	if err := os.Symlink(realBase, base); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	deletedPath := filepath.Join(base, "qg-worktree-"+repoKey(repo), "already-deleted")
	physicalPath := filepath.Join(realBase, "qg-worktree-"+repoKey(repo), "already-deleted")

	runner := &fakeRunner{results: []CommandResult{
		{Stdout: "worktree " + repo + "\nworktree " + physicalPath + "\nlocked " + leaseReasonPrefix + "\n"},
		{},
	}}

	if err := Release(ctx, Options{RunGit: runner.Run, Cwd: repo}, deletedPath); err != nil {
		t.Fatalf("Release must recover a deleted worktree under a symlinked base dir: %v", err)
	}
	if got := runner.commandLine(1); got != "git worktree unlock "+physicalPath {
		t.Fatalf("git worktree unlock command = %q", got)
	}
}

func TestPrepareValidatesRequestBeforeCleanup(t *testing.T) {
	ctx := context.Background()
	repo := physicalTestPath(t, t.TempDir())
	mustGit := func(args ...string) string {
		t.Helper()
		out, err := gitOutput(ctx, defaultRunGit, repo, args...)
		if err != nil {
			t.Skipf("git unavailable or failed (%v): %v", args, err)
		}
		return out
	}
	mustGit("init")
	mustGit("-c", "user.email=t@example.invalid", "-c", "user.name=t", "commit", "--allow-empty", "-m", "seed")
	toplevel := filepath.Clean(mustGit("rev-parse", "--show-toplevel"))

	base := physicalTestPath(t, t.TempDir())
	staleDir := filepath.Join(base, "qg-worktree-"+repoKey(toplevel), "stale-task")
	if err := os.MkdirAll(filepath.Dir(staleDir), 0o700); err != nil {
		t.Fatal(err)
	}
	mustGit("worktree", "add", "--detach", staleDir)
	gitDir, err := gitOutput(ctx, defaultRunGit, staleDir, "rev-parse", "--absolute-git-dir")
	if err != nil {
		t.Fatalf("resolve stale worktree git dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, zeroOwnerMarkerFile), []byte(zeroOwnerMarkerContent), 0o600); err != nil {
		t.Fatalf("plant ownership marker: %v", err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := filepath.WalkDir(staleDir, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, old, old)
	}); err != nil {
		t.Fatal(err)
	}
	if err := filepath.WalkDir(gitDir, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, old, old)
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := Prepare(ctx, Options{Cwd: repo, BaseDir: base, Name: "../escape"}); err == nil {
		t.Fatal("expected invalid-name error")
	}
	if _, err := os.Stat(staleDir); err != nil {
		t.Fatalf("rejected request must not prune worktrees, stale dir: %v", err)
	}

	if _, err := Prepare(ctx, Options{Cwd: repo, BaseDir: base, Name: "fresh-task"}); err != nil {
		t.Fatalf("valid Prepare: %v", err)
	}
	if _, err := os.Stat(staleDir); !os.IsNotExist(err) {
		t.Fatalf("valid request should have pruned the stale worktree, stat err: %v", err)
	}
}

func TestPrepareRejectsExistingWorktreeFromDifferentRepo(t *testing.T) {
	root := physicalTestPath(t, t.TempDir())
	base := physicalTestPath(t, t.TempDir())
	sourceGit := filepath.Join(root, ".git")
	otherGit := filepath.Join(physicalTestPath(t, t.TempDir()), ".git")
	for _, dir := range []string{sourceGit, otherGit} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	existing := filepath.Join(base, "qg-worktree-"+repoKey(root), "other-repo")
	if err := os.MkdirAll(filepath.Join(existing, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{
		results: []CommandResult{
			{Stdout: root + "\n"},
			{Stdout: "worktree " + root + "\n"},
			{Stdout: "main\n"},
			{Stdout: "abc1234\n"},
			{Stdout: sourceGit + "\n"},
			{Stdout: otherGit + "\n"},
		},
	}

	_, err := Prepare(context.Background(), Options{
		Cwd:     root,
		Name:    "other-repo",
		BaseDir: base,
		RunGit:  runner.Run,
	})
	if err == nil || !strings.Contains(err.Error(), "different git repository") {
		t.Fatalf("expected different repository reuse error, got %v", err)
	}
}

func TestPrepareValidatesNameAndExistingDirectory(t *testing.T) {
	root := physicalTestPath(t, t.TempDir())
	base := physicalTestPath(t, t.TempDir())
	runner := &fakeRunner{
		results: []CommandResult{
			{Stdout: root + "\n"},
			{Stdout: "worktree " + root + "\n"},
			{Stdout: "main\n"},
			{Stdout: "abc1234\n"},
		},
	}

	if _, err := Prepare(context.Background(), Options{Cwd: root, Name: "../escape", BaseDir: base, RunGit: runner.Run}); err == nil || !strings.Contains(err.Error(), "worktree name") {
		t.Fatalf("expected invalid name error, got %v", err)
	}

	blocked := filepath.Join(base, "qg-worktree-"+repoKey(root), "blocked")
	if err := os.MkdirAll(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocked, "file.txt"), []byte("busy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(context.Background(), Options{Cwd: root, Name: "blocked", BaseDir: base, RunGit: runner.Run}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected non-empty directory error, got %v", err)
	}
}

func TestDefaultBaseDirUsesStateHome(t *testing.T) {
	home := t.TempDir()
	stateHome := filepath.Join(home, "state")
	got, err := DefaultBaseDir(map[string]string{
		"HOME":           home,
		"XDG_STATE_HOME": stateHome,
	})
	if err != nil {
		t.Fatalf("DefaultBaseDir returned error: %v", err)
	}
	if got != filepath.Join(stateHome, "qg", "worktrees") {
		t.Fatalf("DefaultBaseDir = %q", got)
	}
}

func TestDefaultBaseDirFallsBackForWindowsUserProfile(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("USERPROFILE fallback is Windows-specific")
	}
	profile := `C:\Users\qg`
	got, err := DefaultBaseDir(map[string]string{"USERPROFILE": profile})
	if err != nil {
		t.Fatalf("DefaultBaseDir returned error: %v", err)
	}
	expected := filepath.Join(profile, "AppData", "Local", "qg", "worktrees")
	if filepath.Clean(got) != filepath.Clean(expected) {
		t.Fatalf("DefaultBaseDir = %q, want %q", got, expected)
	}
}

type fakeRunner struct {
	calls              []gitCall
	results            []CommandResult
	autoAbsoluteGitDir bool
}

func (runner *fakeRunner) Run(ctx context.Context, dir string, args ...string) (CommandResult, error) {
	runner.calls = append(runner.calls, gitCall{dir: dir, args: append([]string{}, args...)})
	if runner.autoAbsoluteGitDir && len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--absolute-git-dir" {
		gitDir := filepath.Join(dir, ".git")
		if err := os.MkdirAll(gitDir, 0o700); err != nil {
			return CommandResult{}, err
		}
		return CommandResult{Stdout: gitDir + "\n"}, nil
	}
	if len(runner.results) == 0 {
		return CommandResult{}, nil
	}
	result := runner.results[0]
	runner.results = runner.results[1:]
	return result, nil
}

func (runner *fakeRunner) commandLine(index int) string {
	if index >= len(runner.calls) {
		return ""
	}
	return "git " + strings.Join(runner.calls[index].args, " ")
}

func (runner *fakeRunner) firstStatusCommand() string {
	for i := range runner.calls {
		if line := runner.commandLine(i); strings.HasPrefix(line, "git status ") {
			return line
		}
	}
	return ""
}

func (runner *fakeRunner) hasGitCommand(want string) bool {
	for i := range runner.calls {
		if runner.commandLine(i) == want {
			return true
		}
	}
	return false
}

func plantOwnershipMarker(t *testing.T, path string) {
	t.Helper()
	gitDir := filepath.Join(path, ".git")
	if err := os.MkdirAll(gitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, zeroOwnerMarkerFile), []byte(zeroOwnerMarkerContent), 0o600); err != nil {
		t.Fatal(err)
	}
}

type gitCall struct {
	dir  string
	args []string
}

func fixedTime(value string) func() time.Time {
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		panic(err)
	}
	return func() time.Time { return parsed }
}

func TestCleanPrunesStaleWorktrees(t *testing.T) {
	tempDir := physicalTestPath(t, t.TempDir())
	baseDir := filepath.Join(tempDir, "qg-worktrees")
	repoRoot := filepath.Join(tempDir, "repo")
	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(repoRoot))

	youngPath := filepath.Join(repoDir, "young-task")
	stalePath := filepath.Join(repoDir, "stale-task")
	if err := os.MkdirAll(youngPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stalePath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	plantOwnershipMarker(t, youngPath)
	plantOwnershipMarker(t, stalePath)

	twoDaysAgo := time.Now().Add(-48 * time.Hour)
	if err := filepath.WalkDir(stalePath, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, twoDaysAgo, twoDaysAgo)
	}); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		autoAbsoluteGitDir: true,
		results: []CommandResult{
			{Stdout: repoRoot},
			{Stdout: "worktree " + repoRoot + "\nworktree " + youngPath + "\nworktree " + stalePath + "\n"},
			{ExitCode: 0},
			{Stdout: "deadbeef"},
			{Stdout: "refs/heads/main"},
			{ExitCode: 0},
			{ExitCode: 0},
		},
	}

	options := Options{
		Cwd:     repoRoot,
		BaseDir: baseDir,
		RunGit:  runner.Run,
	}

	err := Clean(context.Background(), options, 24*time.Hour)
	if err != nil {
		t.Fatalf("Clean failed: %v", err)
	}

	if runner.commandLine(0) != "git rev-parse --show-toplevel" {
		t.Errorf("call 0 = %q", runner.commandLine(0))
	}
	if runner.commandLine(1) != "git worktree list --porcelain" {
		t.Errorf("call 1 = %q", runner.commandLine(1))
	}
	if got, want := runner.firstStatusCommand(), "git status --porcelain"; got != want {
		t.Errorf("status call = %q, want %q", got, want)
	}
	expectedRemoveCall := "git worktree remove --force " + filepath.Clean(stalePath)
	if !runner.hasGitCommand(expectedRemoveCall) {
		t.Errorf("missing remove call %q in %#v", expectedRemoveCall, runner.calls)
	}
	if !runner.hasGitCommand("git worktree prune") {
		t.Errorf("missing prune call in %#v", runner.calls)
	}
}

func TestCleanReportsErrorOnFailedRemoval(t *testing.T) {
	tempDir := physicalTestPath(t, t.TempDir())
	baseDir := filepath.Join(tempDir, "qg-worktrees")
	repoRoot := filepath.Join(tempDir, "repo")
	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(repoRoot))

	stalePath := filepath.Join(repoDir, "stale-task")
	if err := os.MkdirAll(stalePath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	plantOwnershipMarker(t, stalePath)
	twoDaysAgo := time.Now().Add(-48 * time.Hour)
	if err := filepath.WalkDir(stalePath, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, twoDaysAgo, twoDaysAgo)
	}); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		autoAbsoluteGitDir: true,
		results: []CommandResult{
			{Stdout: repoRoot},
			{Stdout: "worktree " + repoRoot + "\nworktree " + stalePath + "\n"},
			{ExitCode: 0},
			{Stdout: "deadbeef"},
			{Stdout: "refs/heads/main"},
			{ExitCode: 1, Stderr: "fatal: unable to remove worktree: in use"},
			{ExitCode: 0},
		},
	}

	err := Clean(context.Background(), Options{Cwd: repoRoot, BaseDir: baseDir, RunGit: runner.Run}, 24*time.Hour)
	if err == nil {
		t.Fatal("expected Clean to report the failed removal")
	}
	if !strings.Contains(err.Error(), "in use") {
		t.Errorf("error = %q, want it to include the git failure message", err.Error())
	}
}

func TestCleanAggregatesMultipleFailedRemovals(t *testing.T) {
	tempDir := physicalTestPath(t, t.TempDir())
	baseDir := filepath.Join(tempDir, "qg-worktrees")
	repoRoot := filepath.Join(tempDir, "repo")
	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(repoRoot))

	stalePathA := filepath.Join(repoDir, "stale-task-a")
	stalePathB := filepath.Join(repoDir, "stale-task-b")
	for _, path := range []string{stalePathA, stalePathB} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{stalePathA, stalePathB} {
		plantOwnershipMarker(t, path)
	}
	twoDaysAgo := time.Now().Add(-48 * time.Hour)
	for _, path := range []string{stalePathA, stalePathB} {
		if err := filepath.WalkDir(path, func(p string, _ os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return os.Chtimes(p, twoDaysAgo, twoDaysAgo)
		}); err != nil {
			t.Fatal(err)
		}
	}

	runner := &fakeRunner{
		autoAbsoluteGitDir: true,
		results: []CommandResult{
			{Stdout: repoRoot},
			{Stdout: "worktree " + repoRoot + "\nworktree " + stalePathA + "\n\nworktree " + stalePathB + "\n"},
			{ExitCode: 0},
			{Stdout: "deadbeefa"},
			{Stdout: "refs/heads/main"},
			{ExitCode: 1, Stderr: "fatal: unable to remove worktree A"},
			{ExitCode: 0},
			{Stdout: "deadbeefb"},
			{Stdout: "refs/heads/main"},
			{ExitCode: 1, Stderr: "fatal: unable to remove worktree B"},
			{ExitCode: 0},
		},
	}

	err := Clean(context.Background(), Options{Cwd: repoRoot, BaseDir: baseDir, RunGit: runner.Run}, 24*time.Hour)
	if err == nil {
		t.Fatal("expected Clean to report both failed removals")
	}
	if !strings.Contains(err.Error(), "unable to remove worktree A") {
		t.Errorf("error = %q, missing worktree A's failure", err.Error())
	}
	if !strings.Contains(err.Error(), "unable to remove worktree B") {
		t.Errorf("error = %q, missing worktree B's failure", err.Error())
	}
}

func TestWorktreeIsStaleFailsClosedOnInspectionError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	if worktreeIsStale(missing, time.Now()) {
		t.Fatal("expected worktreeIsStale to fail closed for an uninspectable root")
	}
}

func TestWorktreeIsStaleTrueForOldUntouchedTree(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(dir, old, old); err != nil {
		t.Fatal(err)
	}
	if !worktreeIsStale(dir, time.Now().Add(-24*time.Hour)) {
		t.Fatal("expected an old, untouched directory to be reported stale")
	}
}

func TestCleanSkipsWorktreeWithRecentNestedActivity(t *testing.T) {
	tempDir := physicalTestPath(t, t.TempDir())
	baseDir := filepath.Join(tempDir, "qg-worktrees")
	repoRoot := filepath.Join(tempDir, "repo")
	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(repoRoot))

	activePath := filepath.Join(repoDir, "active-task")
	nestedDir := filepath.Join(activePath, "internal", "pkg")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}

	twoDaysAgo := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(activePath, twoDaysAgo, twoDaysAgo); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(nestedDir, twoDaysAgo, twoDaysAgo); err != nil {
		t.Fatal(err)
	}

	nestedFile := filepath.Join(nestedDir, "handler.go")
	if err := os.WriteFile(nestedFile, []byte("package pkg"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.Chtimes(filepath.Join(activePath, "internal"), twoDaysAgo, twoDaysAgo); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		results: []CommandResult{
			{Stdout: repoRoot},
			{Stdout: "worktree " + repoRoot + "\nworktree " + activePath + "\n"},
			{ExitCode: 0},
		},
	}

	if err := Clean(context.Background(), Options{Cwd: repoRoot, BaseDir: baseDir, RunGit: runner.Run}, 24*time.Hour); err != nil {
		t.Fatalf("Clean failed: %v", err)
	}

	if got, want := runner.commandLine(1), "git worktree list --porcelain"; got != want {
		t.Fatalf("call 1 = %q, want %q", got, want)
	}
	if got, want := runner.commandLine(2), "git worktree prune"; got != want {
		t.Fatalf("call 2 = %q, want %q (not-stale skip before status/remove)", got, want)
	}
	for _, call := range runner.calls {
		if len(call.args) > 0 && call.args[0] == "remove" {
			t.Fatalf("Clean removed an actively-edited worktree: %v", call.args)
		}
		if len(call.args) > 0 && call.args[0] == "status" {
			t.Fatalf("Clean probed status on a not-stale worktree: %v", call.args)
		}
	}
}

func TestCleanSkipsLockedWorktree(t *testing.T) {
	tempDir := physicalTestPath(t, t.TempDir())
	baseDir := filepath.Join(tempDir, "qg-worktrees")
	repoRoot := filepath.Join(tempDir, "repo")
	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(repoRoot))

	lockedPath := filepath.Join(repoDir, "locked-task")
	if err := os.MkdirAll(lockedPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	twoDaysAgo := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(lockedPath, twoDaysAgo, twoDaysAgo); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		results: []CommandResult{
			{Stdout: repoRoot},
			{Stdout: "worktree " + repoRoot + "\nworktree " + lockedPath + "\nHEAD abc1234\nlocked in use by qg\n"},
			{ExitCode: 0},
		},
	}

	if err := Clean(context.Background(), Options{Cwd: repoRoot, BaseDir: baseDir, RunGit: runner.Run}, 24*time.Hour); err != nil {
		t.Fatalf("Clean failed: %v", err)
	}

	if got := runner.commandLine(2); got != "git worktree prune" {
		t.Fatalf("call 2 = %q, want git worktree prune (proves the locked entry was considered)", got)
	}
	for _, call := range runner.calls {
		if len(call.args) > 0 && call.args[0] == "remove" {
			t.Fatalf("Clean removed a locked worktree: %v", call.args)
		}
	}
}

func TestCleanSkipsLockedZeroOwnedWorktree(t *testing.T) {
	tempDir := physicalTestPath(t, t.TempDir())
	baseDir := filepath.Join(tempDir, "qg-worktrees")
	repoRoot := filepath.Join(tempDir, "repo")
	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(repoRoot))

	idlePath := filepath.Join(repoDir, "idle-task")
	if err := os.MkdirAll(idlePath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	twoDaysAgo := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(idlePath, twoDaysAgo, twoDaysAgo); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		results: []CommandResult{
			{Stdout: repoRoot},
			{Stdout: "worktree " + repoRoot + "\nworktree " + idlePath + "\nlocked qg: active task worktree\n"},
			{ExitCode: 0},
		},
	}

	if err := Clean(context.Background(), Options{Cwd: repoRoot, BaseDir: baseDir, RunGit: runner.Run}, 24*time.Hour); err != nil {
		t.Fatalf("Clean failed: %v", err)
	}

	if got := runner.commandLine(2); got != "git worktree prune" {
		t.Fatalf("call 2 = %q, want git worktree prune (proves the locked entry was considered)", got)
	}
	for _, call := range runner.calls {
		if len(call.args) > 0 && (call.args[0] == "remove" || call.args[0] == "status") {
			t.Fatalf("Clean touched a locked qg-owned worktree: %v", call.args)
		}
	}
}

func TestCleanPreservesUnreachableCommitBeforeRemoval(t *testing.T) {
	ctx := context.Background()
	repo := physicalTestPath(t, t.TempDir())
	mustGit := func(dir string, args ...string) string {
		t.Helper()
		out, err := gitOutput(ctx, defaultRunGit, dir, args...)
		if err != nil {
			t.Skipf("git unavailable or failed (%v): %v", args, err)
		}
		return out
	}
	mustGit(repo, "init")
	mustGit(repo, "-c", "user.email=t@example.invalid", "-c", "user.name=t", "commit", "--allow-empty", "-m", "seed")

	base := physicalTestPath(t, t.TempDir())
	if _, err := Prepare(ctx, Options{Cwd: repo, BaseDir: base, Name: "orphan-task"}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	staleDir := filepath.Join(base, "qg-worktree-"+repoKey(repo), "orphan-task")

	mustGit(staleDir, "-c", "user.email=t@example.invalid", "-c", "user.name=t", "commit", "--allow-empty", "-m", "orphaned work")
	orphanSHA := mustGit(staleDir, "rev-parse", "HEAD")

	if err := Release(ctx, Options{Cwd: repo}, staleDir); err != nil {
		t.Fatalf("Release: %v", err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := filepath.WalkDir(staleDir, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, old, old)
	}); err != nil {
		t.Fatal(err)
	}

	if err := Clean(ctx, Options{Cwd: repo, BaseDir: base}, 24*time.Hour); err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if _, err := os.Stat(staleDir); !os.IsNotExist(err) {
		t.Fatalf("Clean should have pruned the stale worktree, stat err: %v", err)
	}
	if _, err := gitOutput(ctx, defaultRunGit, repo, "cat-file", "-e", orphanSHA); err != nil {
		t.Fatalf("commit %s is no longer reachable after Clean: %v", orphanSHA, err)
	}
	preserved := mustGit(repo, "for-each-ref", "--contains="+orphanSHA, "--count=1", "--format=%(refname)")
	if strings.TrimSpace(preserved) == "" {
		t.Fatalf("commit %s survived only by luck (not yet GC'd); expected a durable ref to contain it", orphanSHA)
	}
}

func TestCleanReclaimsReleasedWorktreeWithOnlyIgnoredFiles(t *testing.T) {
	tempDir := physicalTestPath(t, t.TempDir())
	baseDir := filepath.Join(tempDir, "qg-worktrees")
	repoRoot := filepath.Join(tempDir, "repo")
	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(repoRoot))

	ignoredOnlyPath := filepath.Join(repoDir, "ignored-only-task")
	if err := os.MkdirAll(ignoredOnlyPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	plantOwnershipMarker(t, ignoredOnlyPath)
	twoDaysAgo := time.Now().Add(-48 * time.Hour)
	if err := filepath.WalkDir(ignoredOnlyPath, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, twoDaysAgo, twoDaysAgo)
	}); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		autoAbsoluteGitDir: true,
		results: []CommandResult{
			{Stdout: repoRoot},
			{Stdout: "worktree " + repoRoot + "\nworktree " + ignoredOnlyPath + "\n"},
			{ExitCode: 0},
			{Stdout: "deadbeef"},
			{Stdout: "refs/heads/main"},
			{ExitCode: 0},
			{ExitCode: 0},
		},
	}

	if err := Clean(context.Background(), Options{Cwd: repoRoot, BaseDir: baseDir, RunGit: runner.Run}, 24*time.Hour); err != nil {
		t.Fatalf("Clean failed: %v", err)
	}

	if got, want := runner.firstStatusCommand(), "git status --porcelain"; got != want {
		t.Fatalf("status call = %q, want %q (released worktrees must not count ignored residue)", got, want)
	}
	removed := false
	for _, call := range runner.calls {
		if len(call.args) > 1 && call.args[0] == "worktree" && call.args[1] == "remove" {
			removed = true
		}
	}
	if !removed {
		t.Fatal("Clean did not reclaim a released, stale worktree holding only ignored residue")
	}
}

func TestCleanRecoversExpiredLease(t *testing.T) {
	deadPID := deadProcessPID(t)
	tempDir := physicalTestPath(t, t.TempDir())
	baseDir := filepath.Join(tempDir, "qg-worktrees")
	repoRoot := filepath.Join(tempDir, "repo")
	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(repoRoot))

	crashedPath := filepath.Join(repoDir, "crashed-task")
	if err := os.MkdirAll(crashedPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	plantOwnershipMarker(t, crashedPath)
	twoDaysAgo := time.Now().Add(-48 * time.Hour)
	if err := filepath.WalkDir(crashedPath, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, twoDaysAgo, twoDaysAgo)
	}); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		autoAbsoluteGitDir: true,
		results: []CommandResult{
			{Stdout: repoRoot},
			{Stdout: "worktree " + repoRoot + "\nworktree " + crashedPath + "\nlocked " + leaseReason(deadPID) + "\n"},
			{ExitCode: 0},
			{Stdout: "deadbeef"},
			{Stdout: "refs/heads/main"},
			{ExitCode: 0},
			{ExitCode: 0},
			{ExitCode: 0},
		},
	}

	if err := Clean(context.Background(), Options{Cwd: repoRoot, BaseDir: baseDir, RunGit: runner.Run}, 24*time.Hour); err != nil {
		t.Fatalf("Clean failed: %v", err)
	}

	if got, want := runner.firstStatusCommand(), "git status --porcelain --ignored"; got != want {
		t.Fatalf("status call = %q, want %q (a crashed lease never signaled completion)", got, want)
	}
	if !runner.hasGitCommand("git worktree unlock " + filepath.Clean(crashedPath)) {
		t.Fatalf("missing lease recovery unlock, calls=%#v", runner.calls)
	}
	if !runner.hasGitCommand("git worktree remove --force " + filepath.Clean(crashedPath)) {
		t.Fatalf("missing remove after lease recovery, calls=%#v", runner.calls)
	}
}

func TestCleanSkipsExpiredLeaseWithIgnoredData(t *testing.T) {
	deadPID := deadProcessPID(t)
	tempDir := physicalTestPath(t, t.TempDir())
	baseDir := filepath.Join(tempDir, "qg-worktrees")
	repoRoot := filepath.Join(tempDir, "repo")
	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(repoRoot))

	crashedPath := filepath.Join(repoDir, "crashed-task")
	if err := os.MkdirAll(crashedPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	twoDaysAgo := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(crashedPath, twoDaysAgo, twoDaysAgo); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		results: []CommandResult{
			{Stdout: repoRoot},
			{Stdout: "worktree " + repoRoot + "\nworktree " + crashedPath + "\nlocked " + leaseReason(deadPID) + "\n"},
			{Stdout: "!! ignored-data\n"},
			{ExitCode: 0},
		},
	}

	if err := Clean(context.Background(), Options{Cwd: repoRoot, BaseDir: baseDir, RunGit: runner.Run}, 24*time.Hour); err != nil {
		t.Fatalf("Clean failed: %v", err)
	}
	if got, want := runner.firstStatusCommand(), "git status --porcelain --ignored"; got != want {
		t.Fatalf("status call = %q, want %q", got, want)
	}
	if !runner.hasGitCommand("git worktree prune") {
		t.Fatalf("missing prune call, calls=%#v", runner.calls)
	}
	for _, call := range runner.calls {
		if len(call.args) > 1 && call.args[0] == "worktree" && (call.args[1] == "remove" || call.args[1] == "unlock") {
			t.Fatalf("Clean touched a crashed worktree holding ignored data: %v", call.args)
		}
	}
}

func TestCleanHonorsLiveLease(t *testing.T) {
	tempDir := physicalTestPath(t, t.TempDir())
	baseDir := filepath.Join(tempDir, "qg-worktrees")
	repoRoot := filepath.Join(tempDir, "repo")
	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(repoRoot))

	livePath := filepath.Join(repoDir, "live-task")
	if err := os.MkdirAll(livePath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	twoDaysAgo := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(livePath, twoDaysAgo, twoDaysAgo); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		results: []CommandResult{
			{Stdout: repoRoot},
			{Stdout: "worktree " + repoRoot + "\nworktree " + livePath + "\nlocked " + leaseReason(os.Getpid()) + "\n"},
			{ExitCode: 0},
		},
	}

	if err := Clean(context.Background(), Options{Cwd: repoRoot, BaseDir: baseDir, RunGit: runner.Run}, 24*time.Hour); err != nil {
		t.Fatalf("Clean failed: %v", err)
	}
	if got, want := runner.commandLine(1), "git worktree list --porcelain"; got != want {
		t.Fatalf("call 1 = %q, want %q", got, want)
	}
	if got, want := runner.commandLine(2), "git worktree prune"; got != want {
		t.Fatalf("call 2 = %q, want %q (live lease skips status/remove)", got, want)
	}
	for _, call := range runner.calls {
		if len(call.args) > 0 && (call.args[0] == "remove" || call.args[0] == "status") {
			t.Fatalf("Clean touched a worktree behind a live lease: %v", call.args)
		}
	}
}

func deadProcessPID(t *testing.T) int {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not available")
	}
	cmd := exec.Command(gitPath, "version")
	if err := cmd.Run(); err != nil {
		t.Fatalf("run git version: %v", err)
	}
	return cmd.Process.Pid
}

func TestCleanHonorsTouchLiveness(t *testing.T) {
	tempDir := physicalTestPath(t, t.TempDir())
	baseDir := filepath.Join(tempDir, "qg-worktrees")
	repoRoot := filepath.Join(tempDir, "repo")
	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(repoRoot))

	touchedPath := filepath.Join(repoDir, "touched-task")
	if err := os.MkdirAll(touchedPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	twoDaysAgo := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(touchedPath, twoDaysAgo, twoDaysAgo); err != nil {
		t.Fatal(err)
	}
	plantOwnershipMarker(t, touchedPath)
	if err := filepath.WalkDir(touchedPath, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, twoDaysAgo, twoDaysAgo)
	}); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		results: []CommandResult{
			{Stdout: repoRoot},
			{Stdout: "worktree " + repoRoot + "\nworktree " + touchedPath + "\n"},
			{ExitCode: 0},
		},
	}

	if err := os.Chtimes(touchedPath, time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}

	if err := Clean(context.Background(), Options{Cwd: repoRoot, BaseDir: baseDir, RunGit: runner.Run}, 24*time.Hour); err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if got, want := runner.commandLine(1), "git worktree list --porcelain"; got != want {
		t.Fatalf("call 1 = %q, want %q", got, want)
	}
	if got, want := runner.commandLine(2), "git worktree prune"; got != want {
		t.Fatalf("call 2 = %q, want %q (fresh mtime skips status/remove)", got, want)
	}
	for _, call := range runner.calls {
		if len(call.args) > 0 && (call.args[0] == "remove" || call.args[0] == "status") {
			t.Fatalf("Clean touched a freshly-touched worktree: %v", call.args)
		}
	}
	if _, err := os.Stat(touchedPath); err != nil {
		t.Fatalf("worktree %s was incorrectly removed: %v", touchedPath, err)
	}
}

func TestWorktreeIsDirtyCountsIgnoredFilesAsDirty(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "--quiet")
	run("config", "user.email", "qg@example.com")
	run("config", "user.name", "qg")
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("ignored-data\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".gitignore")
	run("commit", "--quiet", "-m", "initial")

	if worktreeIsDirty(context.Background(), defaultRunGit, dir, true) {
		t.Fatal("expected a clean worktree with no ignored files present to report clean")
	}

	if err := os.WriteFile(filepath.Join(dir, "ignored-data"), []byte("secret task artifact"), 0o644); err != nil {
		t.Fatal(err)
	}

	if !worktreeIsDirty(context.Background(), defaultRunGit, dir, true) {
		t.Fatal("expected an ignored-but-present file to count as dirty")
	}
}

func TestCleanRejectsSiblingDirWithSharedPrefix(t *testing.T) {
	tempDir := t.TempDir()
	baseDir := filepath.Join(tempDir, "qg-worktrees")
	repoRoot := filepath.Join(tempDir, "repo")
	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(repoRoot))
	siblingDir := repoDir + "-other"

	siblingPath := filepath.Join(siblingDir, "not-ours")
	if err := os.MkdirAll(siblingPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	twoDaysAgo := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(siblingPath, twoDaysAgo, twoDaysAgo); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		results: []CommandResult{
			{Stdout: repoRoot},
			{Stdout: "worktree " + siblingPath + "\n"},
			{ExitCode: 0},
		},
	}

	if err := Clean(context.Background(), Options{Cwd: repoRoot, BaseDir: baseDir, RunGit: runner.Run}, 24*time.Hour); err != nil {
		t.Fatalf("Clean failed: %v", err)
	}

	for _, call := range runner.calls {
		if len(call.args) > 0 && call.args[0] == "remove" {
			t.Fatalf("Clean removed a sibling directory outside baseDir: %v", call.args)
		}
	}
}

func TestCleanIgnoresWorktreeOutsideOwnedSubtree(t *testing.T) {
	tempDir := t.TempDir()
	baseDir := filepath.Join(tempDir, "qg-worktrees")
	repoRoot := filepath.Join(tempDir, "repo")

	manualPath := filepath.Join(baseDir, "hand-managed-checkout")
	if err := os.MkdirAll(manualPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	twoDaysAgo := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(manualPath, twoDaysAgo, twoDaysAgo); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		results: []CommandResult{
			{Stdout: repoRoot},
			{Stdout: "worktree " + manualPath + "\n"},
			{ExitCode: 0},
		},
	}

	if err := Clean(context.Background(), Options{Cwd: repoRoot, BaseDir: baseDir, RunGit: runner.Run}, 24*time.Hour); err != nil {
		t.Fatalf("Clean failed: %v", err)
	}

	for _, call := range runner.calls {
		if len(call.args) > 0 && (call.args[0] == "remove" || call.args[0] == "status") {
			t.Fatalf("Clean touched a worktree outside its owned subtree: %v", call.args)
		}
	}
}

func TestCleanSkipsDirtyStaleWorktree(t *testing.T) {
	tempDir := physicalTestPath(t, t.TempDir())
	baseDir := filepath.Join(tempDir, "qg-worktrees")
	repoRoot := filepath.Join(tempDir, "repo")
	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(repoRoot))

	dirtyPath := filepath.Join(repoDir, "dirty-task")
	if err := os.MkdirAll(dirtyPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	twoDaysAgo := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(dirtyPath, twoDaysAgo, twoDaysAgo); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		results: []CommandResult{
			{Stdout: repoRoot},
			{Stdout: "worktree " + repoRoot + "\nworktree " + dirtyPath + "\n"},
			{Stdout: " M internal/pkg/handler.go\n"},
			{ExitCode: 0},
		},
	}

	if err := Clean(context.Background(), Options{Cwd: repoRoot, BaseDir: baseDir, RunGit: runner.Run}, 24*time.Hour); err != nil {
		t.Fatalf("Clean failed: %v", err)
	}

	if got, want := runner.firstStatusCommand(), "git status --porcelain"; got != want {
		t.Fatalf("status call = %q, want %q", got, want)
	}
	if !runner.hasGitCommand("git worktree prune") {
		t.Fatalf("missing prune call, calls=%#v", runner.calls)
	}
	for _, call := range runner.calls {
		if len(call.args) > 1 && call.args[0] == "worktree" && call.args[1] == "remove" {
			t.Fatalf("Clean removed a dirty worktree: %v", call.args)
		}
	}
}

func TestWorktreeIsDirtyFailsClosedOnInspectionError(t *testing.T) {
	runner := &fakeRunner{results: []CommandResult{{ExitCode: 1, Stderr: "fatal: not a git repository"}}}
	if !worktreeIsDirty(context.Background(), runner.Run, t.TempDir(), true) {
		t.Fatal("expected worktreeIsDirty to fail closed on a status error")
	}
}

func TestIsUnderDir(t *testing.T) {
	base := filepath.Join(string(filepath.Separator), "a", "base")
	cases := []struct {
		path string
		want bool
	}{
		{filepath.Join(base, "child"), true},
		{filepath.Join(base, "nested", "deeper"), true},
		{base, true},
		{base + "-other", false},
		{base + "-other" + string(filepath.Separator) + "child", false},
		{filepath.Join(string(filepath.Separator), "a", "elsewhere"), false},
	}
	for _, c := range cases {
		if got := isUnderDir(c.path, base); got != c.want {
			t.Errorf("isUnderDir(%q, %q) = %v, want %v", c.path, base, got, c.want)
		}
	}
}

func TestParseWorktreeListTracksLockedState(t *testing.T) {
	output := "worktree /a/one\nHEAD abc\nbranch refs/heads/main\n\n" +
		"worktree /a/two\nHEAD def\nlocked\n\n" +
		"worktree /a/three\nHEAD ghi\nlocked some reason\ndetached\n"

	entries := parseWorktreeList(output)
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d: %#v", len(entries), entries)
	}
	if entries[0].path != canonicalizePath("/a/one") || entries[0].locked {
		t.Errorf("entries[0] = %#v", entries[0])
	}
	if entries[1].path != canonicalizePath("/a/two") || !entries[1].locked {
		t.Errorf("entries[1] = %#v", entries[1])
	}
	if entries[2].path != canonicalizePath("/a/three") || !entries[2].locked {
		t.Errorf("entries[2] = %#v", entries[2])
	}
}

func TestCleanUnlocksExpiredLeaseBeforePruningMissingDir(t *testing.T) {
	deadPID := deadProcessPID(t)
	tempDir := physicalTestPath(t, t.TempDir())
	baseDir := filepath.Join(tempDir, "qg-worktrees")
	repoRoot := filepath.Join(tempDir, "repo")
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(repoRoot))
	missingPath := filepath.Join(repoDir, "missing-dead-task")

	runner := &fakeRunner{
		results: []CommandResult{
			{Stdout: repoRoot},
			{Stdout: "worktree " + repoRoot + "\nworktree " + missingPath + "\nlocked " + leaseReason(deadPID) + "\n"},
			{ExitCode: 0},
			{ExitCode: 0},
		},
	}

	if err := Clean(context.Background(), Options{Cwd: repoRoot, BaseDir: baseDir, RunGit: runner.Run}, 24*time.Hour); err != nil {
		t.Fatalf("Clean failed: %v", err)
	}

	unlocked := false
	pruned := false
	for _, call := range runner.calls {
		if len(call.args) >= 2 && call.args[0] == "worktree" {
			if call.args[1] == "unlock" {
				unlocked = true
			}
			if call.args[1] == "prune" {
				pruned = true
			}
		}
	}
	if !unlocked || !pruned {
		t.Errorf("expected unlock and prune for missing expired lease, unlocked=%v, pruned=%v, calls=%#v", unlocked, pruned, runner.calls)
	}
}

func TestCleanReportsUnlockErrorForMissingExpiredLease(t *testing.T) {
	deadPID := deadProcessPID(t)
	tempDir := physicalTestPath(t, t.TempDir())
	baseDir := filepath.Join(tempDir, "qg-worktrees")
	repoRoot := filepath.Join(tempDir, "repo")
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(repoRoot))
	missingPath := filepath.Join(repoDir, "missing-dead-task")

	runner := &fakeRunner{
		results: []CommandResult{
			{Stdout: repoRoot},
			{Stdout: "worktree " + repoRoot + "\nworktree " + missingPath + "\nlocked " + leaseReason(deadPID) + "\n"},
			{ExitCode: 128, Stderr: "fatal: unable to unlock"},
			{ExitCode: 0},
		},
	}

	err := Clean(context.Background(), Options{Cwd: repoRoot, BaseDir: baseDir, RunGit: runner.Run}, 24*time.Hour)
	if err == nil || !strings.Contains(err.Error(), "recover expired lease") {
		t.Fatalf("Clean error = %v, want recover expired lease failure", err)
	}
	pruneCalls := 0
	for _, call := range runner.calls {
		if len(call.args) >= 2 && call.args[0] == "worktree" && call.args[1] == "prune" {
			pruneCalls++
		}
	}
	if pruneCalls != 1 {
		t.Fatalf("expected only the trailing prune after unlock failure, got %d prune calls in %#v", pruneCalls, runner.calls)
	}
}

func TestPreserveUnreachableWorktreeHeadSkipsUnbornHEAD(t *testing.T) {
	runner := &fakeRunner{
		results: []CommandResult{
			{ExitCode: 1},
		},
	}
	if err := preserveUnreachableWorktreeHead(context.Background(), runner.Run, "/repo", "/wt"); err != nil {
		t.Fatalf("unborn HEAD should be nil, got %v", err)
	}
	if got := runner.commandLine(0); got != "git rev-parse --verify --quiet HEAD" {
		t.Fatalf("command = %q", got)
	}
}

func TestPreserveUnreachableWorktreeHeadFailsClosedOnProbeError(t *testing.T) {
	runner := &fakeRunner{
		results: []CommandResult{
			{ExitCode: 128, Stderr: "fatal: not a git repository"},
		},
	}
	err := preserveUnreachableWorktreeHead(context.Background(), runner.Run, "/repo", "/wt")
	if err == nil || !strings.Contains(err.Error(), "resolve worktree HEAD") {
		t.Fatalf("error = %v, want resolve worktree HEAD failure", err)
	}
}

func TestCleanMigratesAndReclaimsLegacyZeroWorktrees(t *testing.T) {
	tempDir := physicalTestPath(t, t.TempDir())
	baseDir := filepath.Join(tempDir, "qg-worktrees")
	repoRoot := filepath.Join(tempDir, "repo")
	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(repoRoot))

	legacyPath := filepath.Join(repoDir, "legacy-task")
	if err := os.MkdirAll(legacyPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	twoDaysAgo := time.Now().Add(-48 * time.Hour)
	if err := filepath.WalkDir(legacyPath, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, twoDaysAgo, twoDaysAgo)
	}); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		autoAbsoluteGitDir: true,
		results: []CommandResult{
			{Stdout: repoRoot},
			{Stdout: "worktree " + repoRoot + "\nworktree " + legacyPath + "\n"},
			{ExitCode: 0},
			{Stdout: "deadbeef"},
			{Stdout: "refs/heads/main"},
			{ExitCode: 0},
			{ExitCode: 0},
		},
	}

	if err := Clean(context.Background(), Options{Cwd: repoRoot, BaseDir: baseDir, RunGit: runner.Run}, 24*time.Hour); err != nil {
		t.Fatalf("Clean failed: %v", err)
	}

	if got, want := runner.firstStatusCommand(), "git status --porcelain --ignored"; got != want {
		t.Fatalf("status call = %q, want %q (legacy dirty probe must count ignored files)", got, want)
	}
	removed := false
	for _, call := range runner.calls {
		if len(call.args) >= 2 && call.args[0] == "worktree" && call.args[1] == "remove" {
			removed = true
		}
	}
	if !removed {
		t.Fatal("Clean did not reclaim a legacy pre-upgrade QG worktree lacking an ownership marker")
	}
}

func TestCleanSkipsLegacyWorktreeWithIgnoredData(t *testing.T) {
	tempDir := physicalTestPath(t, t.TempDir())
	baseDir := filepath.Join(tempDir, "qg-worktrees")
	repoRoot := filepath.Join(tempDir, "repo")
	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(repoRoot))

	legacyPath := filepath.Join(repoDir, "legacy-task")
	if err := os.MkdirAll(legacyPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	twoDaysAgo := time.Now().Add(-48 * time.Hour)
	if err := filepath.WalkDir(legacyPath, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, twoDaysAgo, twoDaysAgo)
	}); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		autoAbsoluteGitDir: true,
		results: []CommandResult{
			{Stdout: repoRoot},
			{Stdout: "worktree " + repoRoot + "\nworktree " + legacyPath + "\n"},
			{Stdout: "!! .env\n"},
			{ExitCode: 0},
		},
	}

	if err := Clean(context.Background(), Options{Cwd: repoRoot, BaseDir: baseDir, RunGit: runner.Run}, 24*time.Hour); err != nil {
		t.Fatalf("Clean failed: %v", err)
	}
	if got, want := runner.firstStatusCommand(), "git status --porcelain --ignored"; got != want {
		t.Fatalf("status call = %q, want %q", got, want)
	}
	for _, call := range runner.calls {
		if len(call.args) >= 2 && call.args[0] == "worktree" && call.args[1] == "remove" {
			t.Fatalf("Clean must not remove a legacy worktree with ignored data, calls=%#v", runner.calls)
		}
	}
}

// Prepare must persist the ownership marker inside the worktree's own git
// admin directory (`git rev-parse --absolute-git-dir`), never as
// <target>/qg-owner in the working tree: a marker in the tree would show up
// as untracked noise and defeat Clean's dirty check (or need a .gitignore
// entry this package has no business adding to a caller's repository).
// This exercises the real git binary so the admin-dir resolution is the one
// git itself reports, not a fixture path.
func TestPrepareWritesOwnershipMarkerIntoGitAdminDir(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := physicalTestPath(t, t.TempDir())
	base := physicalTestPath(t, t.TempDir())
	run := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				t.Fatalf("git %v: %v\n%s", args, err, string(ee.Stderr))
			}
			t.Fatalf("git %v: %v", args, err)
		}
		return string(out)
	}
	run(root, "init", "--quiet")
	run(root, "config", "user.email", "qg@example.com")
	run(root, "config", "user.name", "qg")
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(root, "add", "file")
	run(root, "commit", "--quiet", "-m", "initial")

	result, err := Prepare(context.Background(), Options{
		Cwd:     root,
		Name:    "marker-spot",
		BaseDir: base,
		Now:     fixedTime("2026-06-05T10:30:00Z"),
		RunGit:  defaultRunGit,
	})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	target := physicalTestPath(t, result.Path)

	// The marker must NOT live in the working tree.
	if _, err := os.Stat(filepath.Join(target, zeroOwnerMarkerFile)); !os.IsNotExist(err) {
		t.Fatalf("qg-owner must not exist in the working tree: %v", err)
	}
	// It must live exactly where git says the admin dir is.
	gitDir, err := filepath.EvalSymlinks(strings.TrimSpace(run(target, "rev-parse", "--absolute-git-dir")))
	if err != nil {
		t.Fatalf("resolve admin dir: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(gitDir, zeroOwnerMarkerFile))
	if err != nil {
		t.Fatalf("read marker from admin dir %q: %v", gitDir, err)
	}
	if string(content) != zeroOwnerMarkerContent {
		t.Fatalf("marker content = %q, want %q", content, zeroOwnerMarkerContent)
	}
}
