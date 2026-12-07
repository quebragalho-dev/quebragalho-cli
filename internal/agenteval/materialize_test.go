package agenteval

import (
	"archive/tar"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestMaterializeTaskCopiesFixtureAndInitializesGit(t *testing.T) {
	suitePath := filepath.Join("testdata", "sample_suite.json")
	suite, err := LoadSuite(suitePath)
	if err != nil {
		t.Fatal(err)
	}
	task := suite.Tasks[0]
	workRoot := t.TempDir()

	workspace, err := Materializer{}.MaterializeTask(context.Background(), suitePath, task, MaterializeInput{WorkRoot: workRoot})
	if err != nil {
		t.Fatalf("MaterializeTask: %v", err)
	}

	if workspace.TaskID != task.ID {
		t.Fatalf("TaskID = %q, want %q", workspace.TaskID, task.ID)
	}
	if workspace.Path == "" || !strings.HasPrefix(filepath.Base(workspace.Path), task.ID) {
		t.Fatalf("workspace path %q does not use task id prefix %q", workspace.Path, task.ID)
	}
	if workspace.FixturePath == "" || !filepath.IsAbs(workspace.FixturePath) {
		t.Fatalf("FixturePath = %q, want absolute path", workspace.FixturePath)
	}
	if _, err := os.Stat(filepath.Join(workspace.Path, "go.mod")); err != nil {
		t.Fatalf("fixture was not copied: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if output, err := exec.CommandContext(ctx, "git", "-C", workspace.Path, "status", "--porcelain").CombinedOutput(); err != nil || strings.TrimSpace(string(output)) != "" {
		t.Fatalf("workspace baseline is dirty: err=%v output=%s", err, output)
	}
}

func TestMaterializeTaskExtractsWorkspaceGitArchiveAtCommit(t *testing.T) {
	repoPath, commit := writeWorkspaceGitRepo(t)
	task := Task{ID: "git-archive-task", WorkspaceGit: &WorkspaceGit{Commit: commit}}

	workspace, err := Materializer{}.MaterializeTask(context.Background(), filepath.Join(t.TempDir(), "suite.json"), task, MaterializeInput{
		WorkRoot: t.TempDir(),
		RepoPath: repoPath,
	})
	if err != nil {
		t.Fatalf("MaterializeTask: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(workspace.Path, "src", "app.txt"))
	if err != nil {
		t.Fatalf("read archived file: %v", err)
	}
	if string(data) != "first commit" {
		t.Fatalf("archived file content = %q, want first commit", data)
	}
	if _, err := os.Stat(workspace.Path + ".tar"); !os.IsNotExist(err) {
		t.Fatalf("temporary git archive was not removed, stat err=%v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if output, err := exec.CommandContext(ctx, "git", "-C", workspace.Path, "status", "--porcelain").CombinedOutput(); err != nil || strings.TrimSpace(string(output)) != "" {
		t.Fatalf("workspace baseline is dirty: err=%v output=%s", err, output)
	}
}

func TestCopyHiddenFilesReplacesSymlinkWithoutEscapingWorkspace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on windows")
	}
	root := t.TempDir()
	hidden := filepath.Join(root, "hidden")
	workspace := filepath.Join(root, "workspace")
	outside := filepath.Join(root, "outside.txt")
	for _, dir := range []string{hidden, workspace} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(hidden, "target.txt"), []byte("hidden"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(workspace, "target.txt")); err != nil {
		t.Fatal(err)
	}

	if err := copyHiddenFilesDir(hidden, workspace); err != nil {
		t.Fatalf("copyHiddenFilesDir: %v", err)
	}

	outsideData, err := os.ReadFile(outside)
	if err != nil || string(outsideData) != "outside" {
		t.Fatalf("outside file = %q, err=%v", outsideData, err)
	}
	target, err := os.Lstat(filepath.Join(workspace, "target.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if target.Mode()&os.ModeSymlink != 0 || !target.Mode().IsRegular() {
		t.Fatalf("hidden target mode = %v", target.Mode())
	}
	data, err := os.ReadFile(filepath.Join(workspace, "target.txt"))
	if err != nil || string(data) != "hidden" {
		t.Fatalf("hidden target = %q, err=%v", data, err)
	}
}

func TestMaterializeTaskRejectsSymlinkFixtureEntryAndCleansUp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on windows")
	}
	root := t.TempDir()
	suitePath := filepath.Join(root, "suite.json")
	fixturePath := filepath.Join(root, "fixtures", "source")
	if err := os.MkdirAll(fixturePath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixturePath, "real.txt"), []byte("real"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real.txt", filepath.Join(fixturePath, "link.txt")); err != nil {
		t.Skipf("symlink unsupported on this platform: %v", err)
	}
	task := Task{ID: "symlink-task", WorkspaceFixture: "fixtures/source"}
	workRoot := t.TempDir()

	_, err := Materializer{}.MaterializeTask(context.Background(), suitePath, task, MaterializeInput{WorkRoot: workRoot})
	if err == nil {
		t.Fatal("MaterializeTask returned nil error for a symlink fixture entry")
	}
	if !strings.Contains(err.Error(), "unsupported fixture entry") {
		t.Fatalf("error %q does not mention unsupported fixture entry", err)
	}
	entries, readErr := os.ReadDir(workRoot)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("work root was not cleaned up after error: %v", entries)
	}
}

func TestMaterializeTaskRejectsSymlinkFixtureRootEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on windows")
	}
	root := t.TempDir()
	suitePath := filepath.Join(root, "suite.json")
	fixturesDir := filepath.Join(root, "fixtures")
	if err := os.MkdirAll(fixturesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "go.mod"), []byte("module outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(fixturesDir, "escape")); err != nil {
		t.Skipf("symlink unsupported on this platform: %v", err)
	}
	task := Task{ID: "escape-task", WorkspaceFixture: "fixtures/escape"}

	_, err := Materializer{}.MaterializeTask(context.Background(), suitePath, task, MaterializeInput{WorkRoot: t.TempDir()})
	if err == nil {
		t.Fatal("MaterializeTask returned nil error for a symlink-escaped fixture root")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "within") {
		t.Fatalf("error %q does not mention containment", err)
	}
}

func TestMaterializeTaskPreservesExecutableBit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix file mode bits are not preserved on windows")
	}
	root := t.TempDir()
	suitePath := filepath.Join(root, "suite.json")
	fixturePath := filepath.Join(root, "fixtures", "source")
	if err := os.MkdirAll(fixturePath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixturePath, "run.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	task := Task{ID: "mode-task", WorkspaceFixture: "fixtures/source"}

	workspace, err := Materializer{}.MaterializeTask(context.Background(), suitePath, task, MaterializeInput{WorkRoot: t.TempDir()})
	if err != nil {
		t.Fatalf("MaterializeTask: %v", err)
	}
	info, err := os.Stat(filepath.Join(workspace.Path, "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("executable bit not preserved: mode=%v", info.Mode())
	}
}

func TestMaterializeTaskSkipsGitDirectory(t *testing.T) {
	suitePath, task := writeMaterializerFixture(t, "fixtures/source", map[string]string{
		"keep.txt":          "keep",
		".git/config":       "do not copy",
		".git/objects/blob": "do not copy",
	})

	workspace, err := Materializer{}.MaterializeTask(context.Background(), suitePath, task, MaterializeInput{WorkRoot: t.TempDir()})
	if err != nil {
		t.Fatalf("MaterializeTask: %v", err)
	}

	if _, err := os.Stat(filepath.Join(workspace.Path, "keep.txt")); err != nil {
		t.Fatalf("fixture file was not copied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(workspace.Path, ".git", "objects", "blob")); !os.IsNotExist(err) {
		t.Fatalf("source .git directory was copied, stat err=%v", err)
	}
}

func TestMaterializerRejectsInvalidInputs(t *testing.T) {
	suitePath, task := writeMaterializerFixture(t, "fixtures/source", map[string]string{
		"keep.txt": "keep",
	})
	workRoot := t.TempDir()

	tests := []struct {
		name    string
		task    Task
		input   MaterializeInput
		wantErr string
	}{
		{
			name:    "empty work root",
			task:    task,
			input:   MaterializeInput{},
			wantErr: "work root",
		},
		{
			name:    "missing fixture",
			task:    Task{ID: "missing-fixture", WorkspaceFixture: "fixtures/missing"},
			input:   MaterializeInput{WorkRoot: workRoot},
			wantErr: "fixture",
		},
		{
			name:    "absolute fixture",
			task:    Task{ID: "absolute-fixture", WorkspaceFixture: absoluteFixturePath()},
			input:   MaterializeInput{WorkRoot: workRoot},
			wantErr: "relative",
		},
		{
			name:    "escaping fixture",
			task:    Task{ID: "escaping-fixture", WorkspaceFixture: "../outside"},
			input:   MaterializeInput{WorkRoot: workRoot},
			wantErr: "within",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Materializer{}.MaterializeTask(context.Background(), suitePath, tt.task, tt.input)
			if err == nil {
				t.Fatal("MaterializeTask returned nil error")
			}
			if !strings.Contains(strings.ToLower(err.Error()), tt.wantErr) {
				t.Fatalf("error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestMaterializerSanitizesWorkspacePrefix(t *testing.T) {
	suitePath, task := writeMaterializerFixture(t, "fixtures/source", map[string]string{
		"keep.txt": "keep",
	})
	task.ID = "Bad Task:../ID"

	workspace, err := Materializer{}.MaterializeTask(context.Background(), suitePath, task, MaterializeInput{WorkRoot: t.TempDir()})
	if err != nil {
		t.Fatalf("MaterializeTask: %v", err)
	}

	base := filepath.Base(workspace.Path)
	if strings.ContainsAny(base, ` :\/`) || !strings.HasPrefix(base, "Bad-Task") {
		t.Fatalf("workspace base = %q, want sanitized prefix", base)
	}
}

func writeMaterializerFixture(t *testing.T, fixture string, files map[string]string) (string, Task) {
	t.Helper()
	root := t.TempDir()
	suitePath := filepath.Join(root, "suite.json")
	fixturePath := filepath.Join(root, filepath.FromSlash(fixture))
	for name, content := range files {
		path := filepath.Join(fixturePath, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return suitePath, Task{ID: "copy-fixture", WorkspaceFixture: fixture}
}

func writeWorkspaceGitRepo(t *testing.T) (string, string) {
	t.Helper()
	repoPath := t.TempDir()
	runTestGit(t, repoPath, "init")
	runTestGit(t, repoPath, "config", "user.name", "QG Eval Test")
	runTestGit(t, repoPath, "config", "user.email", "qg-eval-test@example.invalid")
	writeWorkspaceGitRepoFile(t, repoPath, "src/app.txt", "first commit")
	runTestGit(t, repoPath, "add", ".")
	runTestGit(t, repoPath, "commit", "-m", "first")
	first := strings.TrimSpace(string(runTestGit(t, repoPath, "rev-parse", "HEAD")))
	writeWorkspaceGitRepoFile(t, repoPath, "src/app.txt", "second commit")
	runTestGit(t, repoPath, "add", ".")
	runTestGit(t, repoPath, "commit", "-m", "second")
	return repoPath, first
}

func writeWorkspaceGitRepoFile(t *testing.T, repoPath string, name string, content string) {
	t.Helper()
	path := filepath.Join(repoPath, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir repo file: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write repo file: %v", err)
	}
}

func runTestGit(t *testing.T, repoPath string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", repoPath}, args...)...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, output)
	}
	return output
}

func absoluteFixturePath() string {
	if runtime.GOOS == "windows" {
		return `C:\absolute\fixture`
	}
	return "/absolute/fixture"
}

func TestCleanGitArchivePathRejectsEscapesAndGitMetadata(t *testing.T) {
	for _, name := range []string{"../x", "/etc/passwd", `C:\x`, ".git/config", ".git/hooks/x"} {
		if _, err := cleanGitArchivePath(name); err == nil {
			t.Fatalf("cleanGitArchivePath(%q) succeeded", name)
		}
	}
}

func TestExtractGitTarArchiveRejectsLinksAndGitMetadata(t *testing.T) {
	tests := []struct {
		name, path string
		typeflag   byte
	}{
		{name: "symlink", path: "link", typeflag: tar.TypeSymlink},
		{name: "hardlink", path: "hard", typeflag: tar.TypeLink},
		{name: "git metadata", path: ".git/config", typeflag: tar.TypeReg},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			workspace := t.TempDir()
			var buf bytes.Buffer
			writer := tar.NewWriter(&buf)
			if err := writer.WriteHeader(&tar.Header{Name: tt.path, Typeflag: tt.typeflag, Mode: 0o644, Size: 1, Linkname: "target"}); err != nil {
				t.Fatal(err)
			}
			if tt.typeflag == tar.TypeReg {
				_, _ = writer.Write([]byte("x"))
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			if err := extractGitTarArchive(&buf, workspace); err == nil {
				t.Fatal("extractGitTarArchive succeeded")
			}
		})
	}
}

func TestExtractGitTarArchivePreservesExecutableMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix file mode bits are not preserved on windows")
	}
	workspace := t.TempDir()
	var buf bytes.Buffer
	writer := tar.NewWriter(&buf)
	content := []byte("#!/bin/sh\n")
	if err := writer.WriteHeader(&tar.Header{Name: "bin/run.sh", Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := extractGitTarArchive(&buf, workspace); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(workspace, "bin", "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("mode=%v", info.Mode())
	}
}

func TestCopyHiddenFilesRejectsSymlinkInSource(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on windows")
	}
	root := t.TempDir()
	hidden := filepath.Join(root, "hidden")
	workspace := filepath.Join(root, "workspace")
	for _, dir := range []string{hidden, workspace} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, "outside"), filepath.Join(hidden, "link")); err != nil {
		t.Fatal(err)
	}
	if err := copyHiddenFilesDir(hidden, workspace); err == nil {
		t.Fatal("copyHiddenFilesDir succeeded with source symlink")
	}
}

func TestMaterializeGitArchiveRejectsInvalidCommitBeforeGit(t *testing.T) {
	err := materializeGitArchive(context.Background(), t.TempDir(), "--upload-pack=echo x", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "hexadecimal commit SHA") {
		t.Fatalf("err=%v", err)
	}
}

func TestCopyHiddenFilesReplacesIntermediateSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on windows")
	}
	root := t.TempDir()
	hidden := filepath.Join(root, "hidden")
	workspace := filepath.Join(root, "workspace")
	outside := filepath.Join(root, "outside")
	for _, dir := range []string{filepath.Join(hidden, "sub"), workspace, outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(hidden, "sub", "test.txt"), []byte("hidden"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(workspace, "sub")); err != nil {
		t.Fatal(err)
	}
	if err := copyHiddenFilesDir(hidden, workspace); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "test.txt")); !os.IsNotExist(err) {
		t.Fatalf("outside write stat err=%v", err)
	}
	data, err := os.ReadFile(filepath.Join(workspace, "sub", "test.txt"))
	if err != nil || string(data) != "hidden" {
		t.Fatalf("data=%q err=%v", data, err)
	}
}
