package worktrees

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/envstr"
)

type GitRunner func(context.Context, string, ...string) (CommandResult, error)

type CommandResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

type Options struct {
	Cwd      string
	Name     string
	BaseDir  string
	Env      map[string]string
	Now      func() time.Time
	RunGit   GitRunner
	LeasePID int
}

type Result struct {
	Name         string `json:"name"`
	Path         string `json:"path"`
	RepoRoot     string `json:"repoRoot"`
	SourceBranch string `json:"sourceBranch,omitempty"`
	SourceCommit string `json:"sourceCommit,omitempty"`
	Reused       bool   `json:"reused"`
	LockAcquired bool   `json:"lockAcquired"`
}

var worktreeNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,80}$`)

func Prepare(ctx context.Context, options Options) (Result, error) {
	cwd, err := resolveCwd(options.Cwd)
	if err != nil {
		return Result{}, err
	}
	runGit := options.RunGit
	if runGit == nil {
		runGit = defaultRunGit
	}
	now := options.Now
	if now == nil {
		now = time.Now
	}
	name := strings.TrimSpace(options.Name)
	if name == "" {
		name = defaultWorktreeName(now())
	}
	if err := validateName(name); err != nil {
		return Result{}, err
	}

	if options.RunGit == nil {
		_ = Clean(ctx, options, 24*time.Hour)
	}

	repoRoot, err := gitOutput(ctx, runGit, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return Result{}, fmt.Errorf("not a git repository: %w", err)
	}
	repoRoot = filepath.Clean(repoRoot)
	primaryRoot, err := primaryWorktreeRoot(ctx, runGit, repoRoot)
	if err != nil {
		return Result{}, err
	}
	branch, _ := gitOutput(ctx, runGit, repoRoot, "rev-parse", "--abbrev-ref", "HEAD")
	commit, _ := gitOutput(ctx, runGit, repoRoot, "rev-parse", "--short", "HEAD")

	baseDir := strings.TrimSpace(options.BaseDir)
	if baseDir == "" {
		baseDir, err = DefaultBaseDir(options.Env)
		if err != nil {
			return Result{}, err
		}
	}
	baseDir, err = filepath.Abs(baseDir)
	if err != nil {
		return Result{}, fmt.Errorf("resolve worktree dir: %w", err)
	}

	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(primaryRoot))
	target := filepath.Join(repoDir, name)
	result := Result{
		Name:         name,
		Path:         target,
		RepoRoot:     primaryRoot,
		SourceBranch: branch,
		SourceCommit: commit,
	}
	reused, err := inspectTarget(target)
	if err != nil {
		return Result{}, err
	}
	if reused {
		sameRepo, err := sameGitCommonDir(ctx, runGit, repoRoot, target)
		if err != nil {
			return Result{}, fmt.Errorf("inspect existing worktree repository: %w", err)
		}
		if !sameRepo {
			return Result{}, fmt.Errorf("worktree path already exists for a different git repository: %s", target)
		}
		result.Reused = true
		acquired, err := lockWorktree(ctx, runGit, repoRoot, target, options.LeasePID)
		if err != nil {
			return Result{}, err
		}
		if !acquired {
			reclaimed, reclaimErr := reclaimDeadOwnerLease(ctx, runGit, repoRoot, target)
			if reclaimErr != nil {
				return Result{}, reclaimErr
			}
			if reclaimed {
				acquired, err = lockWorktree(ctx, runGit, repoRoot, target, options.LeasePID)
				if err != nil {
					return Result{}, err
				}
			}
		}
		if !acquired {
			return Result{}, fmt.Errorf("worktree %s is locked by another active run; release it with `qg worktrees release %s` if that run is finished, or use a different --name", target, target)
		}
		result.LockAcquired = true
		if err := os.Chtimes(target, time.Now(), time.Now()); err != nil {
			_, unlockErr := gitOutput(ctx, runGit, repoRoot, "worktree", "unlock", target)
			return Result{}, errors.Join(err, unlockErr)
		}
		if err := writeOwnershipMarker(ctx, runGit, target); err != nil {
			_, unlockErr := gitOutput(ctx, runGit, repoRoot, "worktree", "unlock", target)
			return Result{}, errors.Join(err, unlockErr)
		}
		return result, nil
	}
	if err := os.MkdirAll(repoDir, 0o700); err != nil {
		return Result{}, fmt.Errorf("create worktree directory: %w", err)
	}
	commandResult, err := runGit(ctx, repoRoot, "worktree", "add", "--detach", target, "HEAD")
	if err != nil {
		return Result{}, fmt.Errorf("create git worktree: %w", err)
	}
	if commandResult.ExitCode != 0 {
		message := strings.TrimSpace(firstNonEmpty(commandResult.Stderr, commandResult.Stdout))
		if message == "" {
			message = fmt.Sprintf("git worktree add exited with code %d", commandResult.ExitCode)
		}
		return Result{}, fmt.Errorf("create git worktree: %s", message)
	}
	acquired, err := lockWorktree(ctx, runGit, repoRoot, target, options.LeasePID)
	if err != nil {
		if _, removeErr := gitOutput(ctx, runGit, repoRoot, "worktree", "remove", "--force", target); removeErr != nil {
			return Result{}, errors.Join(err, fmt.Errorf("clean up worktree after failed lock: %w", removeErr))
		}
		return Result{}, err
	}
	if !acquired {
		return Result{}, fmt.Errorf("worktree %s is locked by another active run; release it with `qg worktrees release %s` if that run is finished, or use a different --name", target, target)
	}
	result.LockAcquired = true
	if err := writeOwnershipMarker(ctx, runGit, target); err != nil {
		_, unlockErr := gitOutput(ctx, runGit, repoRoot, "worktree", "unlock", target)
		_, removeErr := gitOutput(ctx, runGit, repoRoot, "worktree", "remove", "--force", target)
		return Result{}, errors.Join(err, unlockErr, removeErr)
	}
	return result, nil
}

const leaseReasonPrefix = "qg: active task worktree"

func leaseReason(pid int) string {
	if pid > 0 {
		return fmt.Sprintf("%s (pid %d)", leaseReasonPrefix, pid)
	}
	return leaseReasonPrefix
}

func leasePID(reason string) (int, bool) {
	rest, found := strings.CutPrefix(strings.TrimSpace(reason), leaseReasonPrefix+" (pid ")
	if !found {
		return 0, false
	}
	digits, found := strings.CutSuffix(rest, ")")
	if !found {
		return 0, false
	}
	pid, err := strconv.Atoi(digits)
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return true
	}
	return osProcessAlive(pid)
}

func lockWorktree(ctx context.Context, runGit GitRunner, repoRoot string, target string, pid int) (bool, error) {
	lockResult, err := runGit(ctx, repoRoot, "worktree", "lock", "--reason", leaseReason(pid), target)
	if err != nil {
		return false, fmt.Errorf("lock git worktree: %w", err)
	}
	if lockResult.ExitCode == 0 {
		return true, nil
	}
	message := strings.TrimSpace(firstNonEmpty(lockResult.Stderr, lockResult.Stdout))
	if strings.Contains(message, "already locked") {
		return false, nil
	}
	if message == "" {
		message = fmt.Sprintf("git worktree lock exited with code %d", lockResult.ExitCode)
	}
	return false, fmt.Errorf("lock git worktree: %s", message)
}

func reclaimDeadOwnerLease(ctx context.Context, runGit GitRunner, repoRoot string, target string) (bool, error) {
	output, err := gitOutput(ctx, runGit, repoRoot, "worktree", "list", "--porcelain")
	if err != nil {
		return false, fmt.Errorf("list git worktrees for lease reclaim: %w", err)
	}
	want := canonicalizePath(target)
	for _, entry := range parseWorktreeList(output) {
		if canonicalizePath(entry.path) != want {
			continue
		}
		if !entry.locked {
			return false, nil
		}
		pid, ok := leasePID(entry.lockReason)
		if !ok || processAlive(pid) {
			return false, nil
		}
		if _, err := gitOutput(ctx, runGit, repoRoot, "worktree", "unlock", entry.path); err != nil {
			return false, fmt.Errorf("reclaim dead-owner lease on %s: %w", entry.path, err)
		}
		return true, nil
	}
	return false, nil
}

func Release(ctx context.Context, options Options, path string) error {
	runGit := options.RunGit
	if runGit == nil {
		runGit = defaultRunGit
	}
	dir := path
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if cwd, cwdErr := resolveCwd(options.Cwd); cwdErr == nil {
			dir = cwd
		}
	}
	matchedPath, err := verifyZeroOwnedWorktree(ctx, runGit, dir, path)
	if err != nil {
		if errors.Is(err, errAlreadyUnlocked) {
			return nil
		}
		return err
	}
	if _, err := gitOutput(ctx, runGit, dir, "worktree", "unlock", matchedPath); err != nil {
		return fmt.Errorf("unlock git worktree: %w", err)
	}
	return nil
}

const zeroOwnerMarkerFile = "qg-owner"

const zeroOwnerMarkerContent = "qg: this worktree was created by `qg worktrees prepare`\n"

func writeOwnershipMarker(ctx context.Context, runGit GitRunner, target string) error {
	gitDir, err := gitOutput(ctx, runGit, target, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return fmt.Errorf("resolve worktree git dir: %w", err)
	}
	destination := filepath.Join(gitDir, zeroOwnerMarkerFile)
	temporary, err := os.CreateTemp(gitDir, zeroOwnerMarkerFile+".tmp-*")
	if err != nil {
		return fmt.Errorf("write worktree ownership marker: %w", err)
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("write worktree ownership marker: %w", err)
	}
	if _, err := temporary.WriteString(zeroOwnerMarkerContent); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("write worktree ownership marker: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("write worktree ownership marker: %w", err)
	}
	if err := os.Rename(temporaryName, destination); err != nil {
		return fmt.Errorf("write worktree ownership marker: %w", err)
	}
	return nil
}

func hasOwnershipMarker(ctx context.Context, runGit GitRunner, target string) (bool, error) {
	gitDir, err := gitOutput(ctx, runGit, target, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return false, fmt.Errorf("resolve worktree git dir: %w", err)
	}
	content, err := os.ReadFile(filepath.Join(gitDir, zeroOwnerMarkerFile))
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("read worktree ownership marker: %w", err)
	}
	return string(content) == zeroOwnerMarkerContent, nil
}

func isLegacyZeroWorktree(ctx context.Context, runGit GitRunner, target string, repoDir string, entry worktreeEntry) bool {
	if !isUnderDir(canonicalizePath(target), repoDir) {
		return false
	}
	if entry.locked {
		if !strings.HasPrefix(strings.TrimSpace(entry.lockReason), leaseReasonPrefix) {
			return false
		}
	}
	gitDir, err := gitOutput(ctx, runGit, target, "rev-parse", "--absolute-git-dir")
	if err != nil || strings.TrimSpace(gitDir) == "" {
		return false
	}
	return true
}

func verifyZeroOwnedWorktree(ctx context.Context, runGit GitRunner, dir string, path string) (string, error) {
	output, err := gitOutput(ctx, runGit, dir, "worktree", "list", "--porcelain")
	if err != nil {
		return "", fmt.Errorf("resolve repository for %s: %w", path, err)
	}
	entries := parseWorktreeList(output)
	if len(entries) == 0 {
		return "", fmt.Errorf("resolve repository for %s: git worktree list returned no entries", path)
	}
	want := "qg-worktree-" + repoKey(entries[0].path)

	target := canonicalizePath(path)

	hasZeroComponent := false
	for _, component := range strings.Split(target, string(filepath.Separator)) {
		if component == want {
			hasZeroComponent = true
			break
		}
	}
	if !hasZeroComponent {
		return "", fmt.Errorf("refusing to release %s: not a qg-managed worktree (expected an ancestor directory named %q)", path, want)
	}

	var matchedPath string
	for _, entry := range entries {
		if canonicalizePath(entry.path) != target {
			continue
		}
		matchedPath = entry.path
		if !entry.locked {
			return "", errAlreadyUnlocked
		}
		if !strings.HasPrefix(entry.lockReason, leaseReasonPrefix) {
			return "", fmt.Errorf("refusing to release %s: locked with reason %q, not a qg lease", path, entry.lockReason)
		}
		if info, statErr := os.Stat(entry.path); statErr == nil && info.IsDir() {
			owned, err := hasOwnershipMarker(ctx, runGit, entry.path)
			if err != nil {
				return "", fmt.Errorf("verify worktree ownership for %s: %w", path, err)
			}
			if !owned {
				return "", fmt.Errorf("refusing to release %s: missing qg ownership marker (not created by `qg worktrees prepare`)", path)
			}
		}
		break
	}
	if matchedPath == "" {
		return "", fmt.Errorf("refusing to release %s: not a registered worktree of this repository", path)
	}
	return matchedPath, nil
}

var errAlreadyUnlocked = errors.New("worktree already unlocked")

func canonicalizePath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return filepath.Clean(resolved)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	abs = filepath.Clean(abs)
	return resolveThroughNearestExistingAncestor(abs)
}

func resolveThroughNearestExistingAncestor(path string) string {
	var missing []string
	current := path
	for {
		if resolved, err := filepath.EvalSymlinks(current); err == nil {
			result := filepath.Clean(resolved)
			for i := len(missing) - 1; i >= 0; i-- {
				result = filepath.Join(result, missing[i])
			}
			return result
		}
		parent := filepath.Dir(current)
		if parent == current {
			return path
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}

func DefaultBaseDir(env map[string]string) (string, error) {
	if runtime.GOOS == "windows" {
		if localAppData := strings.TrimSpace(envstr.Value(env, "LOCALAPPDATA")); localAppData != "" {
			return filepath.Join(localAppData, "qg", "worktrees"), nil
		}
		if profile := strings.TrimSpace(envstr.Value(env, "USERPROFILE")); profile != "" {
			return filepath.Join(profile, "AppData", "Local", "qg", "worktrees"), nil
		}
	}

	if stateHome := strings.TrimSpace(envstr.Value(env, "XDG_STATE_HOME")); stateHome != "" {
		return filepath.Join(stateHome, "qg", "worktrees"), nil
	}
	home := strings.TrimSpace(firstNonEmpty(envstr.Value(env, "HOME"), envstr.Value(env, "USERPROFILE")))
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve user home: %w", err)
		}
	}
	return filepath.Join(home, ".local", "state", "qg", "worktrees"), nil
}

func resolveCwd(cwd string) (string, error) {
	if strings.TrimSpace(cwd) == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			return "", fmt.Errorf("resolve cwd: %w", err)
		}
	}
	absolute, err := filepath.Abs(cwd)
	if err != nil {
		return "", fmt.Errorf("resolve cwd: %w", err)
	}
	info, err := os.Stat(absolute)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("cwd must be an existing directory: %s", absolute)
	}
	return filepath.Clean(absolute), nil
}

func validateName(name string) error {
	if !worktreeNamePattern.MatchString(name) || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("invalid worktree name %q: use letters, numbers, dots, dashes, or underscores", name)
	}
	return nil
}

func inspectTarget(target string) (bool, error) {
	info, err := os.Stat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("inspect worktree path: %w", err)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("worktree path already exists and is not a directory: %s", target)
	}
	if _, err := os.Stat(filepath.Join(target, ".git")); err == nil {
		return true, nil
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return false, fmt.Errorf("inspect worktree directory: %w", err)
	}
	if len(entries) != 0 {
		return false, fmt.Errorf("worktree path already exists and is not empty: %s", target)
	}
	return false, nil
}

func gitOutput(ctx context.Context, runGit GitRunner, dir string, args ...string) (string, error) {
	result, err := runGit(ctx, dir, args...)
	if err != nil {
		return "", err
	}
	if result.ExitCode != 0 {
		message := strings.TrimSpace(firstNonEmpty(result.Stderr, result.Stdout))
		if message == "" {
			message = fmt.Sprintf("git exited with code %d", result.ExitCode)
		}
		return "", fmt.Errorf("%s", message)
	}
	return strings.TrimSpace(result.Stdout), nil
}

func primaryWorktreeRoot(ctx context.Context, runGit GitRunner, dir string) (string, error) {
	output, err := gitOutput(ctx, runGit, dir, "worktree", "list", "--porcelain")
	if err != nil {
		return "", fmt.Errorf("resolve repository root: %w", err)
	}
	entries := parseWorktreeList(output)
	if len(entries) == 0 {
		return "", fmt.Errorf("resolve repository root: git worktree list returned no entries")
	}
	return entries[0].path, nil
}

func sameGitCommonDir(ctx context.Context, runGit GitRunner, sourceDir string, targetDir string) (bool, error) {
	sourceCommonDir, err := gitCommonDir(ctx, runGit, sourceDir)
	if err != nil {
		return false, err
	}
	targetCommonDir, err := gitCommonDir(ctx, runGit, targetDir)
	if err != nil {
		return false, err
	}
	return sourceCommonDir == targetCommonDir, nil
}

func gitCommonDir(ctx context.Context, runGit GitRunner, dir string) (string, error) {
	value, err := gitOutput(ctx, runGit, dir, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(value) {
		value = filepath.Join(dir, value)
	}
	absolute, err := filepath.Abs(value)
	if err != nil {
		return "", fmt.Errorf("resolve git common dir: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", fmt.Errorf("resolve git common dir: %w", err)
	}
	return filepath.Clean(resolved), nil
}

func newHardenedCommand(ctx context.Context, dir string, name string, args ...string) *exec.Cmd {
	command := exec.CommandContext(ctx, name, args...)
	command.Dir = dir
	command.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	hardenWorktreeGit(command)
	return command
}

func defaultRunGit(ctx context.Context, dir string, args ...string) (CommandResult, error) {
	command := newHardenedCommand(ctx, dir, "git", args...)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	exitCode := 0
	if err != nil {
		exitCode = -1
		if exitError, ok := err.(*exec.ExitError); ok {
			exitCode = exitError.ExitCode()
			err = nil
		}
	}
	return CommandResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: exitCode}, err
}

func defaultWorktreeName(now time.Time) string {
	return "task-" + now.UTC().Format("20060102-150405")
}

func repoKey(repoRoot string) string {
	sum := sha1.Sum([]byte(filepath.Clean(repoRoot)))
	hash := hex.EncodeToString(sum[:])[:10]
	base := filepath.Base(repoRoot)
	base = strings.ToLower(base)
	base = strings.Trim(regexp.MustCompile(`[^a-z0-9._-]+`).ReplaceAllString(base, "-"), "-._")
	if base == "" {
		base = "repo"
	}
	return base + "-" + hash
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func Clean(ctx context.Context, options Options, maxAge time.Duration) error {
	cwd, err := resolveCwd(options.Cwd)
	if err != nil {
		return err
	}
	runGit := options.RunGit
	if runGit == nil {
		runGit = defaultRunGit
	}
	repoRoot, err := gitOutput(ctx, runGit, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("not a git repository: %w", err)
	}
	repoRoot = filepath.Clean(repoRoot)

	baseDir := strings.TrimSpace(options.BaseDir)
	if baseDir == "" {
		baseDir, err = DefaultBaseDir(options.Env)
		if err != nil {
			return err
		}
	}
	baseDir, err = filepath.Abs(baseDir)
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(baseDir); err == nil {
		baseDir = resolved
	}

	output, err := gitOutput(ctx, runGit, repoRoot, "worktree", "list", "--porcelain")
	if err != nil {
		return fmt.Errorf("list git worktrees: %w", err)
	}
	entries := parseWorktreeList(output)
	if len(entries) == 0 {
		return fmt.Errorf("list git worktrees: git worktree list returned no entries")
	}
	repoDir := filepath.Join(baseDir, "qg-worktree-"+repoKey(entries[0].path))

	cutoff := time.Now().Add(-maxAge)
	var lastErr error
	for _, entry := range entries {
		entryPath := canonicalizePath(entry.path)
		if !isUnderDir(entryPath, repoDir) {
			continue
		}

		expiredLease := false
		if entry.locked {
			pid, ok := leasePID(entry.lockReason)
			if !ok || processAlive(pid) {
				continue
			}
			expiredLease = true
		}

		statPath := entryPath
		info, err := os.Stat(statPath)
		if err != nil && statPath != entry.path {
			statPath = entry.path
			info, err = os.Stat(statPath)
		}
		if err != nil {
			if os.IsNotExist(err) {
				if expiredLease {
					if _, unlockErr := gitOutput(ctx, runGit, repoRoot, "worktree", "unlock", entry.path); unlockErr != nil {
						lastErr = errors.Join(lastErr, fmt.Errorf("recover expired lease %s: %w", entry.path, unlockErr))
						continue
					}
				}
				_, _ = runGit(ctx, repoRoot, "worktree", "prune")
			}
			continue
		}
		if !info.IsDir() {
			continue
		}

		if worktreeIsStale(statPath, cutoff) {
			owned, err := hasOwnershipMarker(ctx, runGit, statPath)
			if err != nil {
				continue
			}
			legacy := false
			if !owned {
				legacy = isLegacyZeroWorktree(ctx, runGit, statPath, repoDir, entry)
			}
			includeIgnored := expiredLease || legacy
			if worktreeIsDirty(ctx, runGit, statPath, includeIgnored) {
				continue
			}
			if !owned {
				if legacy {
					if writeErr := writeOwnershipMarker(ctx, runGit, statPath); writeErr == nil {
						owned = true
					}
				}
			}
			if !owned {
				continue
			}
			if err := preserveUnreachableWorktreeHead(ctx, runGit, repoRoot, statPath); err != nil {
				lastErr = errors.Join(lastErr, fmt.Errorf("preserve worktree HEAD %s: %w", entry.path, err))
				continue
			}
			if expiredLease {
				if _, err := gitOutput(ctx, runGit, repoRoot, "worktree", "unlock", entry.path); err != nil {
					lastErr = errors.Join(lastErr, fmt.Errorf("recover expired lease %s: %w", entry.path, err))
					continue
				}
			}
			if _, err := gitOutput(ctx, runGit, repoRoot, "worktree", "remove", "--force", entry.path); err != nil {
				lastErr = errors.Join(lastErr, fmt.Errorf("remove worktree %s: %w", entry.path, err))
			}
		}
	}

	_, _ = runGit(ctx, repoRoot, "worktree", "prune")
	return lastErr
}

type worktreeEntry struct {
	path       string
	locked     bool
	lockReason string
}

func parseWorktreeList(output string) []worktreeEntry {
	var entries []worktreeEntry
	var current *worktreeEntry
	for _, line := range strings.Split(output, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			if current != nil {
				entries = append(entries, *current)
			}
			current = &worktreeEntry{path: canonicalizePath(strings.TrimPrefix(line, "worktree "))}
		case current != nil && (line == "locked" || strings.HasPrefix(line, "locked ")):
			current.locked = true
			current.lockReason = strings.TrimSpace(strings.TrimPrefix(line, "locked"))
		}
	}
	if current != nil {
		entries = append(entries, *current)
	}
	return entries
}

func isUnderDir(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func preserveUnreachableWorktreeHead(ctx context.Context, runGit GitRunner, repoRoot, worktreePath string) error {
	result, err := runGit(ctx, worktreePath, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		return fmt.Errorf("resolve worktree HEAD: %w", err)
	}
	if result.ExitCode != 0 {
		if result.ExitCode == 1 {
			return nil
		}
		message := strings.TrimSpace(firstNonEmpty(result.Stderr, result.Stdout))
		if message == "" {
			message = fmt.Sprintf("git exited with code %d", result.ExitCode)
		}
		return fmt.Errorf("resolve worktree HEAD: %s", message)
	}
	head := strings.TrimSpace(result.Stdout)
	if head == "" {
		return nil
	}
	contained, err := gitOutput(ctx, runGit, repoRoot, "for-each-ref", "--contains="+head, "--count=1", "--format=%(refname)")
	if err != nil {
		return fmt.Errorf("check ref reachability for %s: %w", head, err)
	}
	if strings.TrimSpace(contained) != "" {
		return nil
	}
	refName := "refs/qg/orphaned-worktree/" + head
	if _, err := gitOutput(ctx, runGit, repoRoot, "update-ref", refName, head); err != nil {
		return fmt.Errorf("preserve unreachable commit %s: %w", head, err)
	}
	return nil
}

func worktreeIsStale(root string, cutoff time.Time) bool {
	stale := true
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			stale = false
			return filepath.SkipAll
		}
		info, err := d.Info()
		if err != nil {
			stale = false
			return filepath.SkipAll
		}
		if info.ModTime().After(cutoff) {
			stale = false
			return filepath.SkipAll
		}
		return nil
	})
	return stale && walkErr == nil
}

func worktreeIsDirty(ctx context.Context, runGit GitRunner, path string, includeIgnored bool) bool {
	args := []string{"status", "--porcelain"}
	if includeIgnored {
		args = append(args, "--ignored")
	}
	output, err := gitOutput(ctx, runGit, path, args...)
	if err != nil {
		return true
	}
	return output != ""
}
