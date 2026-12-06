package qggit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
)

type Runner func(context.Context, string, ...string) (CommandResult, error)
type EnvRunner func(context.Context, string, []string, ...string) (CommandResult, error)

type CommandResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

type InspectOptions struct {
	Cwd          string
	BaseRef      string
	MaxDiffBytes int
	RunGit       Runner
	RunGitEnv    EnvRunner
}

type CommitOptions struct {
	Cwd          string
	Message      string
	DryRun       bool
	MaxDiffBytes int
	RunGit       Runner
	RunGitEnv    EnvRunner
}

type FileChange struct {
	Path      string `json:"path"`
	Status    string `json:"status"`
	Staged    bool   `json:"staged,omitempty"`
	Unstaged  bool   `json:"unstaged,omitempty"`
	Untracked bool   `json:"untracked,omitempty"`
}

type ChangeSummary struct {
	Root      string       `json:"root"`
	Branch    string       `json:"branch,omitempty"`
	Base      string       `json:"base,omitempty"`
	Commit    string       `json:"commit,omitempty"`
	Clean     bool         `json:"clean"`
	Files     []FileChange `json:"files"`
	DiffStat  string       `json:"diffStat,omitempty"`
	Diff      string       `json:"diff,omitempty"`
	Truncated bool         `json:"truncated,omitempty"`
}

type CommitResult struct {
	Root       string        `json:"root"`
	Message    string        `json:"message"`
	DryRun     bool          `json:"dryRun"`
	Committed  bool          `json:"committed"`
	CommitHash string        `json:"commitHash,omitempty"`
	Before     ChangeSummary `json:"before"`
}

const defaultMaxDiffBytes = 120000

func Inspect(ctx context.Context, options InspectOptions) (ChangeSummary, error) {
	cwd, err := resolveCwd(options.Cwd)
	if err != nil {
		return ChangeSummary{}, err
	}
	runGit, runGitEnv := resolveRunners(options.RunGit, options.RunGitEnv)

	root, err := gitOutput(ctx, runGit, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return ChangeSummary{}, fmt.Errorf("not a git repository: %w", err)
	}
	root = filepath.Clean(root)
	branch, _ := gitOutput(ctx, runGit, root, "rev-parse", "--abbrev-ref", "HEAD")
	commit, _ := gitOutput(ctx, runGit, root, "rev-parse", "--short", "HEAD")

	maxDiffBytes := firstPositive(options.MaxDiffBytes, defaultMaxDiffBytes)

	base := strings.TrimSpace(options.BaseRef)
	if base != "" {
		nameStatus, err := gitRawOutput(ctx, runGit, root, "diff", "--name-status", "-z", base+"...HEAD", "--")
		if err != nil {
			return ChangeSummary{}, fmt.Errorf("inspect base diff status: %w", err)
		}
		diffStat, err := gitRawOutputEnv(ctx, runGitEnv, root, parseableLocaleEnv, "diff", "--stat", base+"...HEAD", "--")
		if err != nil {
			return ChangeSummary{}, fmt.Errorf("inspect base diff stat: %w", err)
		}
		diff, err := gitRawOutput(ctx, runGit, root, "diff", base+"...HEAD", "--")
		if err != nil {
			return ChangeSummary{}, fmt.Errorf("inspect base diff: %w", err)
		}
		redactedDiff, truncated := truncateString(redactText(diff), maxDiffBytes)
		files := parseNameStatus(nameStatus)
		return ChangeSummary{
			Root:      root,
			Branch:    redactText(branch),
			Base:      redactText(base),
			Commit:    redactText(commit),
			Clean:     len(files) == 0,
			Files:     files,
			DiffStat:  redactText(diffStat),
			Diff:      redactedDiff,
			Truncated: truncated,
		}, nil
	}

	status, err := gitRawOutput(ctx, runGit, root, "status", "--porcelain", "-z", "--untracked-files=all")
	if err != nil {
		return ChangeSummary{}, fmt.Errorf("inspect git status: %w", err)
	}
	diffStat, diff, err := stagedSnapshotDiff(ctx, runGitEnv, root)
	if err != nil {
		return ChangeSummary{}, err
	}

	redactedDiff, truncated := truncateString(redactText(diff), maxDiffBytes)
	files := parseStatus(status)
	return ChangeSummary{
		Root:      root,
		Branch:    redactText(branch),
		Commit:    redactText(commit),
		Clean:     len(files) == 0,
		Files:     files,
		DiffStat:  redactText(diffStat),
		Diff:      redactedDiff,
		Truncated: truncated,
	}, nil
}

func Commit(ctx context.Context, options CommitOptions) (CommitResult, error) {
	summary, err := Inspect(ctx, InspectOptions{
		Cwd:          options.Cwd,
		MaxDiffBytes: options.MaxDiffBytes,
		RunGit:       options.RunGit,
		RunGitEnv:    options.RunGitEnv,
	})
	if err != nil {
		return CommitResult{}, err
	}
	if summary.Clean {
		return CommitResult{}, fmt.Errorf("no changes to commit")
	}
	message := strings.TrimSpace(options.Message)
	if message == "" {
		message = GenerateMessage(summary)
	}
	if err := ValidateMessage(message); err != nil {
		return CommitResult{}, err
	}
	result := CommitResult{
		Root:      summary.Root,
		Message:   message,
		DryRun:    options.DryRun,
		Committed: false,
		Before:    summary,
	}
	if options.DryRun {
		return result, nil
	}

	runGit, _ := resolveRunners(options.RunGit, options.RunGitEnv)
	if _, err := gitOutput(ctx, runGit, summary.Root, "add", "-A"); err != nil {
		return CommitResult{}, fmt.Errorf("stage changes: %w", err)
	}
	if _, err := gitOutput(ctx, runGit, summary.Root, "commit", "-m", message); err != nil {
		return CommitResult{}, fmt.Errorf("commit changes: %w", err)
	}
	hash, err := gitOutput(ctx, runGit, summary.Root, "rev-parse", "--short", "HEAD")
	if err != nil {
		return CommitResult{}, fmt.Errorf("resolve created commit: %w", err)
	}
	result.Committed = true
	result.CommitHash = redactText(hash)
	return result, nil
}

func GenerateMessage(summary ChangeSummary) string {
	count := len(summary.Files)
	switch count {
	case 0:
		return "Update workspace"
	case 1:
		return truncateSubject("Update " + summary.Files[0].Path)
	default:
		return fmt.Sprintf("Update %d files", count)
	}
}

func ValidateMessage(message string) error {
	trimmed := strings.TrimSpace(message)
	if trimmed == "" {
		return fmt.Errorf("commit message is required")
	}
	firstLine := strings.Split(trimmed, "\n")[0]
	if utf8.RuneCountInString(firstLine) > 72 {
		return fmt.Errorf("commit message subject must be 72 characters or fewer")
	}
	return nil
}

func parseStatus(status string) []FileChange {
	files := []FileChange{}
	fields := strings.Split(status, "\x00")
	for i := 0; i < len(fields); i++ {
		entry := fields[i]
		if len(entry) < 3 {
			continue
		}
		code := entry[:2]
		path := entry[3:]
		if code[0] == 'R' || code[0] == 'C' {
			i++
		}
		if path == "" {
			continue
		}
		files = append(files, FileChange{
			Path:      redactText(path),
			Status:    statusName(code),
			Staged:    code[0] != ' ' && code[0] != '?',
			Unstaged:  code[1] != ' ' && code[1] != '?',
			Untracked: code == "??",
		})
	}
	return files
}

func parseNameStatus(output string) []FileChange {
	files := []FileChange{}
	fields := strings.Split(output, "\x00")
	for i := 0; i+1 < len(fields); i++ {
		code := fields[i]
		if code == "" {
			continue
		}
		i++
		path := fields[i]
		if code[0] == 'R' || code[0] == 'C' {
			i++
			if i >= len(fields) {
				break
			}
			path = fields[i]
		}
		if path == "" {
			continue
		}
		files = append(files, FileChange{
			Path:   redactText(path),
			Status: nameStatusName(code[:1]),
		})
	}
	return files
}

func nameStatusName(letter string) string {
	switch letter {
	case "A":
		return "added"
	case "D":
		return "deleted"
	case "R":
		return "renamed"
	case "C":
		return "copied"
	case "U":
		return "conflicted"
	case "T":
		return "modified"
	default:
		return "modified"
	}
}

func statusName(code string) string {
	if code == "??" {
		return "untracked"
	}
	if strings.Contains(code, "U") {
		return "conflicted"
	}
	if code[0] == 'A' || code[1] == 'A' {
		return "added"
	}
	if code[0] == 'D' || code[1] == 'D' {
		return "deleted"
	}
	if code[0] == 'R' || code[1] == 'R' {
		return "renamed"
	}
	if code[0] == 'C' || code[1] == 'C' {
		return "copied"
	}
	return "modified"
}

func resolveCwd(cwd string) (string, error) {
	if strings.TrimSpace(cwd) == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			return "", fmt.Errorf("resolve git cwd: %w", err)
		}
	}
	absolute, err := filepath.Abs(cwd)
	if err != nil {
		return "", fmt.Errorf("resolve git cwd: %w", err)
	}
	info, err := os.Stat(absolute)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("git cwd must be an existing directory: %s", absolute)
	}
	return filepath.Clean(absolute), nil
}

func gitOutput(ctx context.Context, runGit Runner, dir string, args ...string) (string, error) {
	output, err := gitRawOutput(ctx, runGit, dir, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(output), nil
}

func gitRawOutput(ctx context.Context, runGit Runner, dir string, args ...string) (string, error) {
	result, err := runGit(ctx, dir, args...)
	return gitResultOutput(result, err)
}

func gitRawOutputEnv(ctx context.Context, runGit EnvRunner, dir string, env []string, args ...string) (string, error) {
	result, err := runGit(ctx, dir, env, args...)
	return gitResultOutput(result, err)
}

func gitResultOutput(result CommandResult, err error) (string, error) {
	if err != nil {
		return "", err
	}
	if result.ExitCode != 0 {
		message := strings.TrimSpace(firstNonEmpty(result.Stderr, result.Stdout))
		if message == "" {
			message = fmt.Sprintf("git exited with code %d", result.ExitCode)
		}
		return "", fmt.Errorf("%s", redactText(message))
	}
	return result.Stdout, nil
}

var parseableLocaleEnv = []string{"LC_ALL=C", "LANG=C"}

func stagedSnapshotDiff(ctx context.Context, runGit EnvRunner, root string) (string, string, error) {
	tempDir, err := os.MkdirTemp("", "qg-git-index-")
	if err != nil {
		return "", "", fmt.Errorf("prepare preview index: %w", err)
	}
	defer func() { _ = os.RemoveAll(tempDir) }()

	env := []string{"GIT_INDEX_FILE=" + filepath.Join(tempDir, "index")}
	if _, err := gitRawOutputEnv(ctx, runGit, root, env, "rev-parse", "--verify", "HEAD"); err != nil {
		if _, emptyErr := gitRawOutputEnv(ctx, runGit, root, env, "read-tree", "--empty"); emptyErr != nil {
			return "", "", fmt.Errorf("prepare empty preview index: %w", emptyErr)
		}
	} else if _, err := gitRawOutputEnv(ctx, runGit, root, env, "read-tree", "HEAD"); err != nil {
		return "", "", fmt.Errorf("prepare preview index from HEAD: %w", err)
	}
	if _, err := gitRawOutputEnv(ctx, runGit, root, env, "add", "-A"); err != nil {
		return "", "", fmt.Errorf("stage preview index: %w", err)
	}
	diffStat, err := gitRawOutputEnv(ctx, runGit, root, append(append([]string{}, env...), parseableLocaleEnv...), "diff", "--cached", "--stat", "--")
	if err != nil {
		return "", "", fmt.Errorf("inspect git diff stat: %w", err)
	}
	diff, err := gitRawOutputEnv(ctx, runGit, root, env, "diff", "--cached", "--")
	if err != nil {
		return "", "", fmt.Errorf("inspect git diff: %w", err)
	}
	return diffStat, diff, nil
}

func defaultRunGit(ctx context.Context, dir string, args ...string) (CommandResult, error) {
	return defaultRunGitEnv(ctx, dir, nil, args...)
}

func defaultRunGitEnv(ctx context.Context, dir string, env []string, args ...string) (CommandResult, error) {
	command := exec.CommandContext(ctx, "git", args...)
	command.Dir = dir
	if len(env) > 0 {
		command.Env = append(os.Environ(), env...)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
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

func resolveRunners(runGit Runner, runGitEnv EnvRunner) (Runner, EnvRunner) {
	if runGit == nil {
		runGit = defaultRunGit
		if runGitEnv == nil {
			runGitEnv = defaultRunGitEnv
		}
	} else if runGitEnv == nil {
		runGitEnv = func(ctx context.Context, dir string, _ []string, args ...string) (CommandResult, error) {
			return runGit(ctx, dir, args...)
		}
	}
	return runGit, runGitEnv
}

func truncateString(value string, maxBytes int) (string, bool) {
	if maxBytes <= 0 || len(value) <= maxBytes {
		return value, false
	}
	suffix := "\n[truncated]"
	if maxBytes <= len(suffix) {
		return suffix[:maxBytes], true
	}
	head := cutGitRuneBoundary(value, maxBytes-len(suffix))
	if strings.Contains(value, redaction.RedactedSecret) && !strings.Contains(head, redaction.RedactedSecret) {
		marker := "\n" + redaction.RedactedSecret
		budget := maxBytes - len(suffix) - len(marker)
		if budget <= 0 {
			allowed := maxBytes - len(suffix)
			if allowed > len(redaction.RedactedSecret) {
				allowed = len(redaction.RedactedSecret)
			}
			return redaction.RedactedSecret[:allowed] + suffix, true
		}
		return cutGitRuneBoundary(value, budget) + marker + suffix, true
	}
	return head + suffix, true
}

func cutGitRuneBoundary(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func truncateSubject(value string) string {
	runes := []rune(value)
	if len(runes) <= 72 {
		return value
	}
	return strings.TrimSpace(string(runes[:69])) + "..."
}

func redactText(value string) string {
	return redaction.RedactString(value, redaction.Options{})
}

func firstPositive(values ...int) int {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

type PushOptions struct {
	Cwd                    string
	Remote                 string
	Branch                 string
	Force                  bool
	DryRun                 bool
	RequireNewRemoteBranch bool
	AllowPushDefaultBranch bool
	RunGit                 Runner
	RunGitEnv              EnvRunner
}

type PushResult struct {
	Remote string `json:"remote"`
	Branch string `json:"branch"`
	Output string `json:"output"`
}

func Push(ctx context.Context, options PushOptions) (PushResult, error) {
	cwd, err := resolveCwd(options.Cwd)
	if err != nil {
		return PushResult{}, err
	}
	runGit, _ := resolveRunners(options.RunGit, options.RunGitEnv)

	root, err := gitOutput(ctx, runGit, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return PushResult{}, fmt.Errorf("not a git repository: %w", err)
	}
	root = filepath.Clean(root)

	branch := strings.TrimSpace(options.Branch)
	if branch == "" {
		branch, err = gitOutput(ctx, runGit, root, "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil {
			return PushResult{}, fmt.Errorf("resolve current branch: %w", err)
		}
	}
	if branch == "HEAD" {
		return PushResult{}, fmt.Errorf("cannot push: not currently on a branch")
	}

	remote := strings.TrimSpace(options.Remote)
	if remote == "" {
		if upstream, err := gitOutput(ctx, runGit, root, "config", "branch."+branch+".remote"); err == nil && upstream != "" {
			remote = upstream
		} else {
			remote = "origin"
		}
	}

	if !options.AllowPushDefaultBranch {
		isDefault, err := isDefaultBranch(ctx, runGit, root, remote, branch)
		if err != nil {
			return PushResult{}, fmt.Errorf("cannot verify %q is not the default/protected branch: %w; use --yes to override", branch, err)
		}
		if isDefault {
			return PushResult{}, fmt.Errorf("refusing to push to %q (default/protected branch); use --yes to override", branch)
		}
	}

	args := []string{"push"}
	if options.DryRun {
		args = append(args, "--dry-run")
	}
	switch {
	case options.RequireNewRemoteBranch:
		args = append(args, "--force-with-lease="+branch+":")
	case options.Force:
		args = append(args, "--force-with-lease")
	}
	args = append(args, "-u", "--", remote, branch)

	output, err := gitRawOutput(ctx, runGit, root, args...)
	if err != nil {
		return PushResult{}, fmt.Errorf("push: %w", err)
	}

	expectedUpstream := remote + "/" + branch
	if !options.DryRun && IsNamedRemote(ctx, root, remote, runGit) && UpstreamRef(ctx, root, branch, runGit) != expectedUpstream {
		if _, setErr := gitOutput(ctx, runGit, root, "branch", "--set-upstream-to="+expectedUpstream, branch); setErr != nil {
			return PushResult{Remote: remote, Branch: branch, Output: output}, fmt.Errorf(
				"push published %s but failed to configure local upstream %s: %w; run `git branch --set-upstream-to=%s %s` then retry",
				expectedUpstream, expectedUpstream, setErr, expectedUpstream, branch)
		}
		if UpstreamRef(ctx, root, branch, runGit) != expectedUpstream {
			return PushResult{Remote: remote, Branch: branch, Output: output}, fmt.Errorf(
				"push published %s but local upstream is still not %s; run `git branch --set-upstream-to=%s %s` then retry",
				expectedUpstream, expectedUpstream, expectedUpstream, branch)
		}
	}

	return PushResult{
		Remote: remote,
		Branch: branch,
		Output: output,
	}, nil
}

func isDefaultBranch(ctx context.Context, runGit Runner, dir, remote, branch string) (bool, error) {
	if out, err := gitOutput(ctx, runGit, dir, "ls-remote", "--symref", "--", remote, "HEAD"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "ref: refs/heads/") && strings.HasSuffix(line, "\tHEAD") {
				symref := strings.TrimPrefix(line, "ref: refs/heads/")
				symref = strings.TrimSuffix(symref, "\tHEAD")
				return branch == symref, nil
			}
		}
		if strings.TrimSpace(out) == "" {
			if heads, headsErr := gitOutput(ctx, runGit, dir, "ls-remote", "--heads", "--", remote); headsErr == nil && strings.TrimSpace(heads) == "" {
				if branch == "main" || branch == "master" {
					return true, nil
				}
				return false, nil
			}
		}
	}
	if out, err := gitOutput(ctx, runGit, dir, "symbolic-ref", "--quiet", "refs/remotes/"+remote+"/HEAD"); err == nil {
		if name, ok := strings.CutPrefix(strings.TrimSpace(out), "refs/remotes/"+remote+"/"); ok && name == branch {
			return true, nil
		}
	}
	if branch == "main" || branch == "master" {
		return true, nil
	}
	return false, fmt.Errorf("default branch for remote %q is unknown (remote lookup failed and no local refs/remotes/%s/HEAD record exists; run `git remote set-head %s --auto` to record it)", remote, remote, remote)
}

type DefaultBranchOptions struct {
	Cwd    string
	Remote string
	Branch string
	RunGit Runner
}

func IsDefaultBranch(ctx context.Context, options DefaultBranchOptions) (bool, string, string, error) {
	cwd, err := resolveCwd(options.Cwd)
	if err != nil {
		return false, "", "", err
	}
	runGit, _ := resolveRunners(options.RunGit, nil)

	root, err := gitOutput(ctx, runGit, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return false, "", "", fmt.Errorf("not a git repository: %w", err)
	}
	root = filepath.Clean(root)

	branch := strings.TrimSpace(options.Branch)
	if branch == "" {
		branch, err = gitOutput(ctx, runGit, root, "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil {
			return false, "", "", fmt.Errorf("resolve current branch: %w", err)
		}
	}
	remote := strings.TrimSpace(options.Remote)
	if remote == "" {
		if upstream, err := gitOutput(ctx, runGit, root, "config", "branch."+branch+".remote"); err == nil && upstream != "" {
			remote = upstream
		} else {
			remote = "origin"
		}
	}
	isDefault, err := isDefaultBranch(ctx, runGit, root, remote, branch)
	if err != nil {
		return false, branch, remote, err
	}
	return isDefault, branch, remote, nil
}

type BranchOptions struct {
	Cwd    string
	Name   string
	DryRun bool
	RunGit Runner
	Remote string
}

type BranchResult struct {
	Branch string `json:"branch"`
}

func CreateBranch(ctx context.Context, options BranchOptions) (BranchResult, error) {
	cwd, err := resolveCwd(options.Cwd)
	if err != nil {
		return BranchResult{}, err
	}
	runGit, _ := resolveRunners(options.RunGit, nil)

	root, err := gitOutput(ctx, runGit, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return BranchResult{}, fmt.Errorf("not a git repository: %w", err)
	}
	root = filepath.Clean(root)

	name := strings.TrimSpace(options.Name)
	if name == "" {
		return BranchResult{}, fmt.Errorf("branch name required")
	}
	if strings.HasPrefix(name, "-") || strings.HasPrefix(name, "/") ||
		strings.Contains(name, "..") || strings.ContainsAny(name, "\\ \t\n") {
		return BranchResult{}, fmt.Errorf("invalid branch name %q", name)
	}
	if options.DryRun {
		return BranchResult{Branch: name}, nil
	}
	remoteTaken := map[string]bool{}
	if remote := strings.TrimSpace(options.Remote); remote != "" {
		out, err := gitOutput(ctx, runGit, root, "ls-remote", "--heads", "--", remote)
		if err != nil {
			return BranchResult{}, fmt.Errorf("cannot check branch names against remote %q: %w", remote, err)
		}
		for _, line := range strings.Split(out, "\n") {
			if _, ref, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok {
				remoteTaken[strings.TrimPrefix(strings.TrimSpace(ref), "refs/heads/")] = true
			}
		}
	}
	base := name
	for suffix := 2; ; suffix++ {
		_, localErr := gitOutput(ctx, runGit, root, "rev-parse", "--verify", "--quiet", "refs/heads/"+name)
		if localErr != nil && !remoteTaken[name] {
			break
		}
		if suffix > 9 {
			return BranchResult{}, fmt.Errorf("branch %q already exists locally or on the remote (as do %s-2 through %s-9); delete the stale branches or create one explicitly with `git checkout -b`", base, base, base)
		}
		name = fmt.Sprintf("%s-%d", base, suffix)
	}
	if _, err := gitOutput(ctx, runGit, root, "checkout", "-b", name, "--"); err != nil {
		return BranchResult{}, fmt.Errorf("create branch %q: %w", name, err)
	}
	return BranchResult{Branch: name}, nil
}

func HeadCommitSubject(ctx context.Context, cwd string, runGit Runner) string {
	runGit, _ = resolveRunners(runGit, nil)
	if subject, err := gitOutput(ctx, runGit, cwd, "log", "-1", "--format=%s"); err == nil {
		return strings.TrimSpace(subject)
	}
	return ""
}

func CommitsAhead(ctx context.Context, cwd, remote, branch string, runGit Runner) (int, error) {
	runGit, _ = resolveRunners(runGit, nil)
	var baseRef string
	if IsNamedRemote(ctx, cwd, remote, runGit) {
		baseRef = remote + "/" + branch
	} else {
		out, err := gitOutput(ctx, runGit, cwd, "ls-remote", "--heads", "--", remote, "refs/heads/"+branch)
		if err != nil {
			return 0, fmt.Errorf("cannot check remote branch %s on %s: %w", branch, remote, err)
		}
		var remoteSHA string
		for _, line := range strings.Split(out, "\n") {
			if sha, ref, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok {
				if strings.TrimSpace(ref) == "refs/heads/"+branch {
					remoteSHA = strings.TrimSpace(sha)
					break
				}
			}
		}
		if remoteSHA == "" {
			out, err := gitOutput(ctx, runGit, cwd, "rev-list", "--count", "HEAD")
			if err != nil {
				return 0, err
			}
			count, err := strconv.Atoi(strings.TrimSpace(out))
			if err != nil {
				return 0, fmt.Errorf("parse commit count %q: %w", out, err)
			}
			return count, nil
		}
		baseRef = remoteSHA
	}
	if strings.HasPrefix(baseRef, "-") {
		return 0, fmt.Errorf("invalid base ref %q", baseRef)
	}
	out, err := gitOutput(ctx, runGit, cwd, "rev-list", "--count", baseRef+"..HEAD")
	if err != nil {
		return 0, err
	}
	count, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0, fmt.Errorf("parse commit count %q: %w", out, err)
	}
	return count, nil
}

func RefreshTrackingRef(ctx context.Context, cwd, remote, branch string, runGit Runner) error {
	runGit, _ = resolveRunners(runGit, nil)
	if !IsNamedRemote(ctx, cwd, remote, runGit) {
		return nil
	}
	refspec := fmt.Sprintf("+refs/heads/%s:refs/remotes/%s/%s", branch, remote, branch)
	_, err := gitOutput(ctx, runGit, cwd, "fetch", "--", remote, refspec)
	return err
}

func ResolveRemoteBranchTip(ctx context.Context, cwd, remote, branch string, runGit Runner) (string, error) {
	runGit, _ = resolveRunners(runGit, nil)
	if IsNamedRemote(ctx, cwd, remote, runGit) {
		out, err := gitOutput(ctx, runGit, cwd, "rev-parse", "--verify", "refs/remotes/"+remote+"/"+branch+"^{commit}")
		if err != nil {
			return "", fmt.Errorf("resolve restore tip refs/remotes/%s/%s: %w", remote, branch, err)
		}
		return strings.TrimSpace(out), nil
	}
	out, err := gitOutput(ctx, runGit, cwd, "ls-remote", "--heads", "--", remote, "refs/heads/"+branch)
	if err != nil {
		return "", fmt.Errorf("cannot resolve branch %s on %s: %w", branch, remote, err)
	}
	for _, line := range strings.Split(out, "\n") {
		if sha, ref, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok {
			if strings.TrimSpace(ref) == "refs/heads/"+branch && strings.TrimSpace(sha) != "" {
				return strings.TrimSpace(sha), nil
			}
		}
	}
	return "", fmt.Errorf("remote %s has no branch %s to restore to", remote, branch)
}

func isRemoteURLOrPath(remote string) bool {
	remote = strings.TrimSpace(remote)
	if remote == "" {
		return false
	}
	if strings.Contains(remote, "://") ||
		strings.HasPrefix(remote, "/") ||
		strings.HasPrefix(remote, "\\") ||
		strings.HasPrefix(remote, ".") ||
		strings.HasPrefix(remote, "~") {
		return true
	}
	if len(remote) >= 3 && unicode.IsLetter(rune(remote[0])) && remote[1] == ':' && (remote[2] == '/' || remote[2] == '\\') {
		return true
	}
	if strings.Contains(remote, "@") && strings.Contains(remote, ":") {
		return true
	}
	return false
}

func IsNamedRemote(ctx context.Context, cwd, remote string, runGit Runner) bool {
	remote = strings.TrimSpace(remote)
	if remote == "" || isRemoteURLOrPath(remote) {
		return false
	}
	return true
}

func UpstreamRemoteAndMergeBranch(ctx context.Context, cwd, branch string, runGit Runner) (remote string, mergeBranch string) {
	runGit, _ = resolveRunners(runGit, nil)
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return "", ""
	}
	r, _ := gitOutput(ctx, runGit, cwd, "config", "branch."+branch+".remote")
	m, _ := gitOutput(ctx, runGit, cwd, "config", "branch."+branch+".merge")
	remote = strings.TrimSpace(r)
	mergeBranch = strings.TrimPrefix(strings.TrimSpace(m), "refs/heads/")
	return remote, mergeBranch
}

func RemoteHasBranch(ctx context.Context, cwd, remote, branch string, runGit Runner) (bool, error) {
	runGit, _ = resolveRunners(runGit, nil)
	remote = strings.TrimSpace(remote)
	branch = strings.TrimSpace(branch)
	if remote == "" || branch == "" {
		return false, nil
	}
	ref := "refs/heads/" + branch
	out, err := gitOutput(ctx, runGit, cwd, "ls-remote", "--heads", "--", remote, ref)
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if _, got, ok := strings.Cut(line, "\t"); ok && strings.TrimSpace(got) == ref {
			return true, nil
		}
	}
	return false, nil
}

func UpstreamRef(ctx context.Context, cwd, branch string, runGit Runner) string {
	runGit, _ = resolveRunners(runGit, nil)
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return ""
	}
	out, err := gitOutput(ctx, runGit, cwd, "rev-parse", "--abbrev-ref", branch+"@{upstream}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func UpstreamRemote(ctx context.Context, cwd, branch string, runGit Runner) string {
	runGit, _ = resolveRunners(runGit, nil)
	out, err := gitOutput(ctx, runGit, cwd, "config", "branch."+branch+".remote")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func DeleteBranch(ctx context.Context, cwd, fallbackBranch, branchToDelete string, runGit Runner) error {
	runGit, _ = resolveRunners(runGit, nil)
	if _, err := gitOutput(ctx, runGit, cwd, "switch", "--", fallbackBranch); err != nil {
		return err
	}
	_, err := gitOutput(ctx, runGit, cwd, "branch", "-D", "--", branchToDelete)
	return err
}

func CurrentBranchTip(ctx context.Context, cwd string, runGit Runner) string {
	runGit, _ = resolveRunners(runGit, nil)
	out, err := gitOutput(ctx, runGit, cwd, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func CurrentBranch(ctx context.Context, cwd string, runGit Runner) string {
	runGit, _ = resolveRunners(runGit, nil)
	out, err := gitOutput(ctx, runGit, cwd, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	branch := strings.TrimSpace(out)
	if branch == "" || branch == "HEAD" {
		return ""
	}
	return branch
}

var ErrCompareAndSwapConflict = errors.New("compare-and-swap conflict")

func checkedOutInWorktrees(ctx context.Context, cwd, branch string, runGit Runner) (bool, string, error) {
	out, err := gitOutput(ctx, runGit, cwd, "worktree", "list", "--porcelain")
	if err != nil {
		return false, "", err
	}
	var currentWorktree string
	targetRef := "refs/heads/" + branch
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "worktree ") {
			currentWorktree = strings.TrimPrefix(line, "worktree ")
		} else if strings.HasPrefix(line, "branch ") {
			b := strings.TrimPrefix(line, "branch ")
			if b == targetRef || b == branch {
				return true, currentWorktree, nil
			}
		}
	}
	return false, "", nil
}

func ResetBranchRef(ctx context.Context, cwd, branch, newTip string, runGit Runner, expectedOld ...string) error {
	runGit, _ = resolveRunners(runGit, nil)
	branch = strings.TrimSpace(branch)
	newTip = strings.TrimSpace(newTip)
	if branch == "" {
		return fmt.Errorf("branch name required")
	}
	if newTip == "" {
		return fmt.Errorf("new tip required")
	}
	if strings.Contains(branch, "..") || strings.HasPrefix(branch, "/") || strings.ContainsAny(branch, "\\ \t\n") {
		return fmt.Errorf("invalid branch name %q", branch)
	}
	if inUse, wtPath, wtErr := checkedOutInWorktrees(ctx, cwd, branch, runGit); wtErr == nil && inUse {
		return fmt.Errorf("refusing to move currently checked-out branch %q (checked out in worktree %s)", branch, wtPath)
	} else if wtErr != nil {
		headBranch, err := gitOutput(ctx, runGit, cwd, "rev-parse", "--abbrev-ref", "HEAD")
		if err == nil && strings.TrimSpace(headBranch) == branch {
			return fmt.Errorf("refusing to move currently checked-out branch %q", branch)
		}
	}
	tipSHA, err := gitOutput(ctx, runGit, cwd, "rev-parse", "--verify", newTip+"^{commit}")
	if err != nil {
		return fmt.Errorf("resolve tip %q: %w", newTip, err)
	}
	args := []string{"update-ref", "refs/heads/" + branch, strings.TrimSpace(tipSHA)}
	if len(expectedOld) > 0 && strings.TrimSpace(expectedOld[0]) != "" {
		args = append(args, strings.TrimSpace(expectedOld[0]))
	}
	if _, err := gitOutput(ctx, runGit, cwd, args...); err != nil {
		if len(expectedOld) > 0 && strings.TrimSpace(expectedOld[0]) != "" {
			return fmt.Errorf("%w: update-ref refs/heads/%s: %v", ErrCompareAndSwapConflict, branch, err)
		}
		return fmt.Errorf("update-ref refs/heads/%s: %w", branch, err)
	}
	return nil
}

func IsUnbornRemote(ctx context.Context, cwd, remote string, runGit Runner) (bool, error) {
	runGit, _ = resolveRunners(runGit, nil)
	out, err := gitOutput(ctx, runGit, cwd, "ls-remote", "--heads", "--", remote)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) == "", nil
}

var currentUser = user.Current

func CurrentGitUser(ctx context.Context, cwd string, runGit Runner) string {
	runGit, _ = resolveRunners(runGit, nil)
	if name, err := gitOutput(ctx, runGit, cwd, "config", "user.name"); err == nil && name != "" {
		return name
	}
	if u, err := currentUser(); err == nil && u.Username != "" {
		return u.Username
	}
	return "user"
}

var slugComponentRe = regexp.MustCompile(`[^a-z0-9]+`)

const maxSlugComponentLen = 40

func SlugifyBranchComponent(s string) string {
	slug := slugComponentRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-")
	slug = strings.Trim(slug, "-")
	if len(slug) > maxSlugComponentLen {
		slug = strings.Trim(slug[:maxSlugComponentLen], "-")
	}
	return slug
}

func BuildBranchName(gitUser, slug string) string {
	userSlug := SlugifyBranchComponent(gitUser)
	if userSlug == "" {
		userSlug = "user"
	}
	featureSlug := SlugifyBranchComponent(slug)
	if featureSlug == "" {
		featureSlug = "changes"
	}
	return userSlug + "/" + featureSlug
}

type PROptions struct {
	Cwd   string
	Fill  bool
	Draft bool
	Title string
	Body  string
	RunGH Runner
}

type PRResult struct {
	Output string `json:"output"`
}

func CreatePR(ctx context.Context, options PROptions) (PRResult, error) {
	cwd, err := resolveCwd(options.Cwd)
	if err != nil {
		return PRResult{}, err
	}

	runGH := options.RunGH
	if runGH == nil {
		runGH = func(ctx context.Context, dir string, args ...string) (CommandResult, error) {
			cmd := exec.CommandContext(ctx, "gh", args...)
			cmd.Dir = dir
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			err := cmd.Run()

			var exitCode int
			if err != nil {
				if exitError, ok := err.(*exec.ExitError); ok {
					exitCode = exitError.ExitCode()
				} else {
					exitCode = -1
				}
			}
			return CommandResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: exitCode}, err
		}
	}

	prArgs := []string{"pr", "create"}
	if options.Fill {
		prArgs = append(prArgs, "--fill")
	}
	if options.Draft {
		prArgs = append(prArgs, "--draft")
	}
	if options.Title != "" {
		prArgs = append(prArgs, "--title", options.Title)
	}
	if options.Body != "" {
		prArgs = append(prArgs, "--body", options.Body)
	}

	res, err := runGH(ctx, cwd, prArgs...)
	if err != nil {
		return PRResult{}, fmt.Errorf("gh pr create failed: %w\n%s", err, res.Stderr)
	}

	return PRResult{
		Output: res.Stdout,
	}, nil
}
