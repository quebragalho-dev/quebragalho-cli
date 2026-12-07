package agenteval

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
)

type Materializer struct{}

type MaterializeInput struct {
	WorkRoot string
	RepoPath string
}

type Workspace struct {
	Path        string
	TaskID      string
	FixturePath string
	HiddenPath  string
}

func (Materializer) MaterializeTask(ctx context.Context, suitePath string, task Task, input MaterializeInput) (Workspace, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	workRoot := strings.TrimSpace(input.WorkRoot)
	if workRoot == "" {
		return Workspace{}, errors.New("work root is required")
	}
	hasFixture := strings.TrimSpace(task.WorkspaceFixture) != ""
	hasGit := task.WorkspaceGit != nil
	switch {
	case !hasFixture && !hasGit:
		return Workspace{}, errors.New("one of workspaceFixture or workspaceGit is required")
	case hasFixture && hasGit:
		return Workspace{}, errors.New("only one of workspaceFixture or workspaceGit is allowed")
	}
	fixturePath := ""
	if hasFixture {
		resolved, err := resolveFixturePath(suitePath, task.WorkspaceFixture)
		if err != nil {
			return Workspace{}, err
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return Workspace{}, fmt.Errorf("workspace fixture: %w", err)
		}
		if !info.IsDir() {
			return Workspace{}, fmt.Errorf("workspace fixture must be a directory: %s", resolved)
		}
		fixturePath = resolved
	}
	hiddenPath := ""
	if strings.TrimSpace(task.HiddenFiles) != "" {
		resolved, err := resolveSuiteRelativePath(suitePath, task.HiddenFiles, "hiddenFiles")
		if err != nil {
			return Workspace{}, err
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return Workspace{}, fmt.Errorf("hiddenFiles: %w", err)
		}
		if !info.IsDir() {
			return Workspace{}, fmt.Errorf("hiddenFiles must be a directory: %s", resolved)
		}
		hiddenPath = resolved
	}
	if err := os.MkdirAll(workRoot, 0o755); err != nil {
		return Workspace{}, fmt.Errorf("create work root: %w", err)
	}
	workspacePath, err := os.MkdirTemp(workRoot, safeWorkspaceName(task.ID)+"-")
	if err != nil {
		return Workspace{}, fmt.Errorf("create workspace: %w", err)
	}
	if hasGit {
		err = materializeGitArchive(ctx, input.RepoPath, task.WorkspaceGit.Commit, workspacePath)
	} else {
		err = copyFixtureDir(fixturePath, workspacePath)
	}
	if err != nil {
		_ = os.RemoveAll(workspacePath)
		return Workspace{}, err
	}
	if err := initGitBaseline(ctx, workspacePath); err != nil {
		_ = os.RemoveAll(workspacePath)
		return Workspace{}, err
	}
	return Workspace{Path: workspacePath, TaskID: task.ID, FixturePath: fixturePath, HiddenPath: hiddenPath}, nil
}

func resolveFixturePath(suitePath string, fixture string) (string, error) {
	return resolveSuiteRelativePath(suitePath, fixture, "workspace fixture")
}

func resolveSuiteRelativePath(suitePath string, value string, field string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("%s is required", field)
	}
	if filepath.IsAbs(value) {
		return "", fmt.Errorf("%s must be relative to suite path", field)
	}
	base, err := filepath.Abs(filepath.Dir(suitePath))
	if err != nil {
		return "", err
	}
	canonicalBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", fmt.Errorf("resolve suite directory: %w", err)
	}
	resolved, err := filepath.Abs(filepath.Join(base, filepath.FromSlash(value)))
	if err != nil {
		return "", err
	}
	canonicalResolved, err := evalSymlinkPath(resolved)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(canonicalBase, canonicalResolved)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("%s must stay within suite directory", field)
	}
	return canonicalResolved, nil
}

func evalSymlinkPath(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	current := filepath.Clean(path)
	missing := []string{}
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", err
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}

func materializeGitArchive(ctx context.Context, repoPath string, commit string, workspacePath string) error {
	repoPath = strings.TrimSpace(repoPath)
	if repoPath == "" {
		return errors.New("git repository path is required for workspaceGit")
	}
	commit = strings.TrimSpace(commit)
	if commit == "" {
		return errors.New("workspaceGit commit is required")
	}
	if !validGitCommitSHA(commit) {
		return fmt.Errorf("workspaceGit commit must be a hexadecimal commit SHA: %q", commit)
	}
	info, err := os.Stat(repoPath)
	if err != nil {
		return fmt.Errorf("git repository: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("git repository must be a directory: %s", repoPath)
	}
	archivePath := workspacePath + ".tar"
	defer func() { _ = os.Remove(archivePath) }()
	cmd := exec.CommandContext(ctx, "git", "-C", repoPath, "archive", "--format=tar", "--output", archivePath, commit)
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("git archive %s: %w: %s", commit, err, strings.TrimSpace(output.String()))
	}
	archive, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("open git archive: %w", err)
	}
	defer func() { _ = archive.Close() }()
	if err := extractGitTarArchive(archive, workspacePath); err != nil {
		return err
	}
	return nil
}

func extractGitTarArchive(reader io.Reader, workspacePath string) error {
	root, err := os.OpenRoot(workspacePath)
	if err != nil {
		return fmt.Errorf("open git archive destination: %w", err)
	}
	defer func() { _ = root.Close() }()
	archive := tar.NewReader(reader)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read git archive: %w", err)
		}
		if header.Typeflag == tar.TypeXGlobalHeader || header.Typeflag == tar.TypeXHeader {
			continue
		}
		name, err := cleanGitArchivePath(header.Name)
		if err != nil {
			return err
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(filepath.FromSlash(name), 0o755); err != nil {
				return fmt.Errorf("extract git archive directory %q: %w", name, err)
			}
		case tar.TypeReg:
			if err := extractGitTarFile(root, archive, filepath.FromSlash(name), os.FileMode(header.Mode).Perm(), name); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported git archive entry %q: only regular files and directories are supported", name)
		}
	}
}

func cleanGitArchivePath(name string) (string, error) {
	name = strings.TrimPrefix(strings.ReplaceAll(name, "\\", "/"), "./")
	clean := path.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) || strings.Contains(clean, ":") {
		return "", fmt.Errorf("git archive entry must be a relative workspace path: %q", name)
	}
	if clean == ".git" || strings.HasPrefix(clean, ".git/") {
		return "", fmt.Errorf("git archive entry must not write into .git: %q", name)
	}
	return clean, nil
}

func extractGitTarFile(root *os.Root, source io.Reader, target string, mode os.FileMode, name string) error {
	if mode == 0 {
		mode = 0o644
	}
	if parent := filepath.Dir(target); parent != "." {
		if err := root.MkdirAll(parent, 0o755); err != nil {
			return fmt.Errorf("extract git archive file %q: %w", name, err)
		}
	}
	file, err := root.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return fmt.Errorf("extract git archive file %q: %w", name, err)
	}
	_, copyErr := io.Copy(file, source)
	closeErr := file.Close()
	if copyErr != nil {
		return fmt.Errorf("extract git archive file %q: %w", name, copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("extract git archive file %q: %w", name, closeErr)
	}
	return nil
}

func copyFixtureDir(src string, dst string) error {
	return filepath.WalkDir(src, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported fixture entry %q: only regular files and directories are supported", rel)
		}
		return copyFixtureFile(path, target, info.Mode().Perm())
	})
}

func copyHiddenFilesDir(src string, dst string) error {
	root, err := os.OpenRoot(dst)
	if err != nil {
		return fmt.Errorf("open hidden files destination: %w", err)
	}
	defer func() { _ = root.Close() }()
	return filepath.WalkDir(src, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if entry.IsDir() {
			return ensureHiddenDirectory(root, rel)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported hiddenFiles entry %q: only regular files and directories are supported", rel)
		}
		return copyHiddenFile(root, path, rel, info.Mode().Perm())
	})
}

func ensureHiddenDirectory(root *os.Root, rel string) error {
	current := ""
	for _, component := range strings.Split(filepath.Clean(rel), string(filepath.Separator)) {
		if component == "" || component == "." {
			continue
		}
		if current == "" {
			current = component
		} else {
			current = filepath.Join(current, component)
		}
		info, err := root.Lstat(current)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if err := root.Mkdir(current, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
			continue
		}
		if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 || !info.IsDir() {
			if err := root.RemoveAll(current); err != nil {
				return err
			}
			if err := root.Mkdir(current, 0o755); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyHiddenFile(root *os.Root, src string, rel string, mode os.FileMode) error {
	parent := filepath.Dir(rel)
	if parent != "." {
		if err := ensureHiddenDirectory(root, parent); err != nil {
			return err
		}
	}
	if info, err := root.Lstat(rel); err == nil {
		if info.IsDir() {
			if err := root.RemoveAll(rel); err != nil {
				return err
			}
		} else if err := root.Remove(rel); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	source, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()
	perm := mode
	if perm == 0 {
		perm = 0o644
	}
	target, err := root.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(target, source)
	closeErr := target.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func copyFixtureFile(src string, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	source, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()
	target, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(target, source)
	closeErr := target.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func initGitBaseline(ctx context.Context, workspace string) error {
	commands := [][]string{
		{"init"},
		{"config", "user.name", "QG Eval"},
		{"config", "user.email", "qg-eval@example.invalid"},
		{"add", "."},
		{"commit", "-m", "baseline"},
	}
	for _, args := range commands {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = workspace
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=QG Eval",
			"GIT_AUTHOR_EMAIL=qg-eval@example.invalid",
			"GIT_COMMITTER_NAME=QG Eval",
			"GIT_COMMITTER_EMAIL=qg-eval@example.invalid",
		)
		var output bytes.Buffer
		cmd.Stdout = &output
		cmd.Stderr = &output
		if err := cmd.Run(); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(output.String()))
		}
	}
	return nil
}

func safeWorkspaceName(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "task"
	}
	var builder strings.Builder
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			builder.WriteRune(r)
		} else {
			builder.WriteByte('-')
		}
	}
	name := strings.Trim(builder.String(), "-")
	if name == "" {
		return "task"
	}
	return name
}
