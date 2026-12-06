package skills

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/installtxn"
)

func initGitSkillRepo(t *testing.T, content string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	repo := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "-q")
	writeSourceSkill(t, repo, content)
	run("add", "-A")
	run("commit", "-qm", "init")
	return "file://" + repo
}

func TestInstallFromRealLocalGitRepo(t *testing.T) {
	destDir := t.TempDir()
	url := initGitSkillRepo(t, "---\nname: from-git\ndescription: cloned\n---\nbody from git\n")

	result, err := Install(context.Background(), InstallOptions{Source: url, Dir: destDir})
	if err != nil {
		t.Fatalf("Install from git: %v", err)
	}
	if result.Name != "from-git" {
		t.Fatalf("Name = %q, want from-git", result.Name)
	}
	got, ok := Get(destDir, "from-git")
	if !ok || !strings.Contains(got.Content, "body from git") {
		t.Fatalf("installed git skill not discoverable: ok=%v skill=%+v", ok, got)
	}
	if _, err := os.Stat(filepath.Join(destDir, "from-git", ".git")); err == nil {
		t.Fatalf(".git metadata must not be installed into the skills dir")
	}
}

func writeSourceSkill(t *testing.T, dir string, content string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, skillFileName), []byte(content), 0o644); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}
	return dir
}

func writeWorkspaceMarker(t *testing.T, workspace string, name string) {
	t.Helper()
	marker := []byte("qg-install-txn v1\ntarget " + name + "\n")
	if err := os.WriteFile(filepath.Join(workspace, ".qg-install-txn"), marker, 0o600); err != nil {
		t.Fatalf("write workspace marker: %v", err)
	}
}

func TestInstallCopiesLocalSkillAndRecordsHash(t *testing.T) {
	destDir := t.TempDir()
	source := writeSourceSkill(t, filepath.Join(t.TempDir(), "src"),
		"---\nname: confirmation-policy\ndescription: Ask first.\n---\nAsk before risky actions.\n")

	result, err := Install(context.Background(), InstallOptions{Source: source, Dir: destDir})
	if err != nil {
		t.Fatalf("Install returned error: %v", err)
	}
	if result.Name != "confirmation-policy" {
		t.Fatalf("Name = %q, want confirmation-policy", result.Name)
	}
	if result.Hash == "" {
		t.Fatalf("expected a recorded content hash")
	}
	if result.Updated {
		t.Fatalf("first install should not be flagged as an update")
	}

	got, ok := Get(destDir, "confirmation-policy")
	if !ok {
		t.Fatalf("installed skill not discoverable via Get")
	}
	if !strings.Contains(got.Content, "Ask before risky actions.") {
		t.Fatalf("installed content unexpected: %q", got.Content)
	}

	entries, err := ReadLock(destDir)
	if err != nil {
		t.Fatalf("ReadLock: %v", err)
	}
	entry, ok := entries["confirmation-policy"]
	if !ok {
		t.Fatalf("lockfile missing entry for confirmation-policy: %#v", entries)
	}
	if entry.Hash != result.Hash {
		t.Fatalf("lockfile hash %q != install hash %q", entry.Hash, result.Hash)
	}
	if entry.Source != canonicalSource(source) {
		t.Fatalf("lockfile source = %q, want %q", entry.Source, canonicalSource(source))
	}
}

func TestInstallRejectsInvalidSkill(t *testing.T) {
	destDir := t.TempDir()
	src := filepath.Join(t.TempDir(), "empty")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := Install(context.Background(), InstallOptions{Source: src, Dir: destDir})
	if err == nil {
		t.Fatalf("expected an error for a source without SKILL.md")
	}
	if entries, _ := os.ReadDir(destDir); len(entries) != 0 {
		t.Fatalf("invalid source must not write into dest, found: %#v", entries)
	}
}

func TestInstallRejectsSkillWithBlankFrontmatterName(t *testing.T) {
	destDir := t.TempDir()
	src := writeSourceSkill(t, filepath.Join(t.TempDir(), "no..usable..name"),
		"---\nname:    \n---\nbody\n")

	if _, err := Install(context.Background(), InstallOptions{Source: src, Dir: destDir}); err == nil {
		t.Fatalf("expected rejection of a skill with no usable name")
	}
}

func TestInstallReinstallShowsHashChange(t *testing.T) {
	destDir := t.TempDir()
	srcRoot := t.TempDir()
	src := writeSourceSkill(t, filepath.Join(srcRoot, "src"),
		"---\nname: demo\ndescription: v1\n---\nfirst body\n")

	first, err := Install(context.Background(), InstallOptions{Source: src, Dir: destDir})
	if err != nil {
		t.Fatalf("first Install: %v", err)
	}

	writeSourceSkill(t, src, "---\nname: demo\ndescription: v2\n---\nsecond body\n")
	second, err := Install(context.Background(), InstallOptions{Source: src, Dir: destDir})
	if err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	if !second.Updated {
		t.Fatalf("reinstall with changed content should be flagged as an update")
	}
	if second.PreviousHash != first.Hash {
		t.Fatalf("PreviousHash = %q, want %q", second.PreviousHash, first.Hash)
	}
	if second.Hash == first.Hash {
		t.Fatalf("hash should change when content changes")
	}

	entries, err := ReadLock(destDir)
	if err != nil {
		t.Fatalf("ReadLock: %v", err)
	}
	if entries["demo"].Hash != second.Hash {
		t.Fatalf("lockfile not updated: %q != %q", entries["demo"].Hash, second.Hash)
	}

	got, _ := Get(destDir, "demo")
	if !strings.Contains(got.Content, "second body") {
		t.Fatalf("reinstall did not overwrite content: %q", got.Content)
	}
}

func TestConcurrentInstallsPreserveEveryLockEntry(t *testing.T) {
	destDir := t.TempDir()
	const count = 12
	sources := make([]string, count)
	for index := range count {
		content := fmt.Sprintf("---\nname: concurrent-%02d\ndescription: test\n---\nbody\n", index)
		sources[index] = writeSourceSkill(t, filepath.Join(t.TempDir(), "src"), content)
	}

	errs := make(chan error, count)
	for _, source := range sources {
		go func() {
			_, err := Install(context.Background(), InstallOptions{Source: source, Dir: destDir})
			errs <- err
		}()
	}
	for range count {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent Install: %v", err)
		}
	}

	entries, err := ReadLock(destDir)
	if err != nil {
		t.Fatalf("ReadLock: %v", err)
	}
	if len(entries) != count {
		t.Fatalf("lockfile has %d entries, want %d: %#v", len(entries), count, entries)
	}
}

func TestInstallSameLocalSourceDifferentSpellingIsNotAClash(t *testing.T) {
	destDir := t.TempDir()
	srcRoot := t.TempDir()
	abs := writeSourceSkill(t, filepath.Join(srcRoot, "src"),
		"---\nname: demo\ndescription: v1\n---\nbody\n")

	if _, err := Install(context.Background(), InstallOptions{Source: abs, Dir: destDir}); err != nil {
		t.Fatalf("first install: %v", err)
	}

	messy := filepath.Dir(abs) + string(filepath.Separator) + "." + string(filepath.Separator) + filepath.Base(abs)
	if _, err := Install(context.Background(), InstallOptions{Source: messy, Dir: destDir}); err != nil {
		t.Fatalf("reinstall with an equivalent spelling should not clash: %v", err)
	}

	want := canonicalSource(abs)
	entries, err := ReadLock(destDir)
	if err != nil {
		t.Fatalf("ReadLock: %v", err)
	}
	if entries["demo"].Source != want {
		t.Fatalf("lockfile should record the canonical source %q, got %q", want, entries["demo"].Source)
	}
}

func TestInstallNameClashWarnsAndDoesNotOverwriteWithoutForce(t *testing.T) {
	destDir := t.TempDir()
	srcA := writeSourceSkill(t, filepath.Join(t.TempDir(), "a"),
		"---\nname: shared\ndescription: original\n---\noriginal body\n")
	if _, err := Install(context.Background(), InstallOptions{Source: srcA, Dir: destDir}); err != nil {
		t.Fatalf("seed install: %v", err)
	}

	srcB := writeSourceSkill(t, filepath.Join(t.TempDir(), "b"),
		"---\nname: shared\ndescription: replacement\n---\nreplacement body\n")
	_, err := Install(context.Background(), InstallOptions{Source: srcB, Dir: destDir})
	if !errors.Is(err, ErrNameClash) {
		t.Fatalf("expected ErrNameClash without Force, got %v", err)
	}

	got, _ := Get(destDir, "shared")
	if !strings.Contains(got.Content, "original body") {
		t.Fatalf("clash should not overwrite: %q", got.Content)
	}

	result, err := Install(context.Background(), InstallOptions{Source: srcB, Dir: destDir, Force: true})
	if err != nil {
		t.Fatalf("forced reinstall: %v", err)
	}
	if !result.Updated {
		t.Fatalf("forced overwrite should be flagged as an update")
	}
	got, _ = Get(destDir, "shared")
	if !strings.Contains(got.Content, "replacement body") {
		t.Fatalf("forced overwrite did not replace content: %q", got.Content)
	}
}

func TestInstallReinstallSameSourceUnchangedIsNotAClash(t *testing.T) {
	destDir := t.TempDir()
	src := writeSourceSkill(t, filepath.Join(t.TempDir(), "src"),
		"---\nname: demo\ndescription: v1\n---\nbody\n")
	if _, err := Install(context.Background(), InstallOptions{Source: src, Dir: destDir}); err != nil {
		t.Fatalf("first install: %v", err)
	}
	result, err := Install(context.Background(), InstallOptions{Source: src, Dir: destDir})
	if err != nil {
		t.Fatalf("idempotent reinstall from same source should succeed, got %v", err)
	}
	if result.Updated {
		t.Fatalf("reinstall of identical content from same source is not an update")
	}
}

func TestInstallGitSourceUsesRunnerAndDoesNotExecuteContent(t *testing.T) {
	destDir := t.TempDir()
	cloneRoot := t.TempDir()

	executed := false
	runner := func(ctx context.Context, destination string, source string) error {
		writeSourceSkill(t, destination, "---\nname: remote\ndescription: fetched\n---\nremote body\n")
		script := filepath.Join(destination, "install.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch "+filepath.Join(cloneRoot, "PWNED")+"\n"), 0o755); err != nil {
			return err
		}
		executed = true
		return nil
	}

	result, err := Install(context.Background(), InstallOptions{
		Source:    "https://example.com/remote-skill.git",
		Dir:       destDir,
		GitRunner: runner,
	})
	if err != nil {
		t.Fatalf("Install via git runner: %v", err)
	}
	if !executed {
		t.Fatalf("git runner was not invoked for a URL source")
	}
	if result.Name != "remote" {
		t.Fatalf("Name = %q, want remote", result.Name)
	}
	if _, err := os.Stat(filepath.Join(cloneRoot, "PWNED")); err == nil {
		t.Fatalf("install must never execute fetched content")
	}
	if _, err := os.Stat(filepath.Join(destDir, "remote", "install.sh")); err == nil {
		t.Fatalf("install must not copy fetched executable into the skills dir")
	}
}

func TestRemoveDeletesSkillAndLockEntry(t *testing.T) {
	destDir := t.TempDir()
	src := writeSourceSkill(t, filepath.Join(t.TempDir(), "src"),
		"---\nname: demo\ndescription: d\n---\nbody\n")
	if _, err := Install(context.Background(), InstallOptions{Source: src, Dir: destDir}); err != nil {
		t.Fatalf("install: %v", err)
	}

	if err := Remove(destDir, "demo"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, ok := Get(destDir, "demo"); ok {
		t.Fatalf("skill still present after Remove")
	}
	entries, err := ReadLock(destDir)
	if err != nil {
		t.Fatalf("ReadLock: %v", err)
	}
	if _, ok := entries["demo"]; ok {
		t.Fatalf("lockfile entry survived Remove: %#v", entries)
	}
}

func TestRemoveUnknownSkillErrors(t *testing.T) {
	if err := Remove(t.TempDir(), "nope"); err == nil {
		t.Fatalf("expected an error removing an unknown skill")
	}
}

func TestInfoReturnsFrontmatterSourceAndHash(t *testing.T) {
	destDir := t.TempDir()
	src := writeSourceSkill(t, filepath.Join(t.TempDir(), "src"),
		"---\nname: demo\ndescription: described\n---\nbody text\n")
	installed, err := Install(context.Background(), InstallOptions{Source: src, Dir: destDir})
	if err != nil {
		t.Fatalf("install: %v", err)
	}

	info, ok := Info(destDir, "demo")
	if !ok {
		t.Fatalf("Info(demo) not found")
	}
	if info.Skill.Description != "described" {
		t.Fatalf("Info description = %q", info.Skill.Description)
	}
	if info.Source != installed.Source {
		t.Fatalf("Info source = %q, want %q", info.Source, installed.Source)
	}
	if info.Hash != installed.Hash {
		t.Fatalf("Info hash = %q, want %q", info.Hash, installed.Hash)
	}
	if info.HashDrift {
		t.Fatal("expected no hash drift immediately after install")
	}

	if err := os.WriteFile(info.Skill.Path, []byte("---\nname: demo\ndescription: described\n---\nedited body\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, ok = Info(destDir, "demo")
	if !ok {
		t.Fatal("Info(demo) not found after edit")
	}
	if !info.HashDrift {
		t.Fatal("expected hash drift after SKILL.md edit")
	}
}

func TestSkillHashDriftUnreadableLockedPath(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing", "SKILL.md")
	if !skillHashDrift(Skill{Path: missing}, "sha256:deadbeef") {
		t.Fatal("expected drift when locked SKILL.md cannot be read")
	}
	if skillHashDrift(Skill{Path: missing}, "") {
		t.Fatal("missing lock hash must not count as drift")
	}
}

func TestInstallRecoversASkillLeftByAnInterruptedCommit(t *testing.T) {
	dir := t.TempDir()
	src := writeSourceSkill(t, filepath.Join(t.TempDir(), "src"),
		"---\nname: alpha\ndescription: first.\n---\nalpha body\n")
	if _, err := Install(context.Background(), InstallOptions{Source: src, Dir: dir}); err != nil {
		t.Fatalf("seeding the install: %v", err)
	}

	staged, _, err := installtxn.StageDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Dir(staged)
	writeWorkspaceMarker(t, workspace, "alpha")
	if err := os.Rename(filepath.Join(dir, "alpha"), filepath.Join(workspace, "previous")); err != nil {
		t.Fatal(err)
	}

	src2 := writeSourceSkill(t, filepath.Join(t.TempDir(), "src2"),
		"---\nname: beta\ndescription: second.\n---\nbeta body\n")
	if _, err := Install(context.Background(), InstallOptions{Source: src2, Dir: dir}); err != nil {
		t.Fatalf("later install: %v", err)
	}

	got, ok := Get(dir, "alpha")
	if !ok || !strings.Contains(got.Content, "alpha body") {
		t.Fatalf("the interrupted skill install was not put back: ok=%v skill=%+v", ok, got)
	}
	if _, err := os.Stat(workspace); !os.IsNotExist(err) {
		t.Errorf("the recovered workspace should be cleared, got %v", err)
	}
}

func TestRemoveLeavesNoSupersededBackupARecoveryCanResurrect(t *testing.T) {
	dir := t.TempDir()
	src := writeSourceSkill(t, filepath.Join(t.TempDir(), "src"),
		"---\nname: alpha\ndescription: first.\n---\nalpha body\n")
	if _, err := Install(context.Background(), InstallOptions{Source: src, Dir: dir}); err != nil {
		t.Fatalf("seeding the install: %v", err)
	}

	staged, _, err := installtxn.StageDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Dir(staged)
	writeWorkspaceMarker(t, workspace, "alpha")
	previous := filepath.Join(workspace, "previous")
	if err := os.MkdirAll(previous, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(previous, skillFileName),
		[]byte("---\nname: alpha\ndescription: superseded.\n---\nold alpha body\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Remove(dir, "alpha"); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	src2 := writeSourceSkill(t, filepath.Join(t.TempDir(), "src2"),
		"---\nname: beta\ndescription: second.\n---\nbeta body\n")
	if _, err := Install(context.Background(), InstallOptions{Source: src2, Dir: dir}); err != nil {
		t.Fatalf("later install: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, "alpha")); !os.IsNotExist(err) {
		t.Errorf("a removed skill was put back on disk: %v", err)
	}
	if _, ok := Get(dir, "alpha"); ok {
		t.Errorf("a removed skill is loadable again")
	}
	lock, err := ReadLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := lock["alpha"]; ok {
		t.Errorf("the lockfile still names a removed skill")
	}
}

const (
	oldAlphaSkill = "---\nname: alpha\ndescription: old.\n---\nold alpha body\n"
	newAlphaSkill = "---\nname: alpha\ndescription: new.\n---\nnew alpha body\n"
	gammaSkill    = "---\nname: gamma\ndescription: unrelated.\n---\ngamma body\n"
	betaSkill     = "---\nname: beta\ndescription: later.\n---\nbeta body\n"
	deltaSkill    = "---\nname: delta\ndescription: later still.\n---\ndelta body\n"
)

type interruptedUpdate struct {
	dir       string
	workspace string
	oldSource string
	newSource string
}

func plantInterruptedAlphaUpdate(t *testing.T, step string) interruptedUpdate {
	t.Helper()
	dir := t.TempDir()
	oldSource := writeSourceSkill(t, filepath.Join(t.TempDir(), "old-alpha"), oldAlphaSkill)
	if _, err := Install(context.Background(), InstallOptions{Source: oldSource, Dir: dir}); err != nil {
		t.Fatalf("seed alpha: %v", err)
	}
	gammaSource := writeSourceSkill(t, filepath.Join(t.TempDir(), "gamma"), gammaSkill)
	if _, err := Install(context.Background(), InstallOptions{Source: gammaSource, Dir: dir}); err != nil {
		t.Fatalf("seed gamma: %v", err)
	}
	newSource := writeSourceSkill(t, filepath.Join(t.TempDir(), "new-alpha"), newAlphaSkill)

	staged, _, err := installtxn.StageDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Dir(staged)
	writeWorkspaceMarker(t, workspace, "alpha")
	writeSourceSkill(t, staged, newAlphaSkill)

	target := filepath.Join(dir, "alpha")
	previous := filepath.Join(workspace, "previous")
	rename := func(from string, to string) {
		if err := os.Rename(from, to); err != nil {
			t.Fatalf("plant %s: %v", step, err)
		}
	}
	switch step {
	case "S1":
	case "S2":
		rename(target, previous)
	case "S3":
		rename(target, previous)
		rename(staged, target)
	case "S4":
		rename(target, previous)
		rename(staged, target)
		publishLockEntry(t, dir, "alpha", LockEntry{Source: canonicalSource(newSource), Hash: hashContent([]byte(newAlphaSkill))})
	case "S5":
		rename(target, previous)
		writeSourceSkill(t, filepath.Join(workspace, "failed"), newAlphaSkill)
		if err := os.RemoveAll(staged); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unknown step %q", step)
	}
	return interruptedUpdate{dir: dir, workspace: workspace, oldSource: canonicalSource(oldSource), newSource: canonicalSource(newSource)}
}

func publishLockEntry(t *testing.T, dir string, name string, entry LockEntry) {
	t.Helper()
	lock, err := ReadLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	lock[name] = entry
	if err := writeLock(dir, lock); err != nil {
		t.Fatal(err)
	}
}

type recoveredAlpha struct {
	content           string
	description       string
	fromNewSource     bool
	workspaceRetained bool
}

func assertRecoveredAlpha(t *testing.T, update interruptedUpdate, want recoveredAlpha) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(update.dir, "alpha", skillFileName))
	if err != nil {
		t.Fatalf("read recovered alpha: %v", err)
	}
	if string(data) != want.content {
		t.Errorf("recovered tree is the wrong one: got %q want %q", data, want.content)
	}
	lock, err := ReadLock(update.dir)
	if err != nil {
		t.Fatal(err)
	}
	entry, locked := lock["alpha"]
	if !locked {
		t.Fatal("the lockfile no longer records the recovered skill")
	}
	wantSource := update.oldSource
	if want.fromNewSource {
		wantSource = update.newSource
	}
	if entry.Source != wantSource {
		t.Errorf("lock source: got %q want %q", entry.Source, wantSource)
	}
	if wantHash := hashContent([]byte(want.content)); entry.Hash != wantHash {
		t.Errorf("lock hash: got %q want %q (the recorded hash must describe the tree on disk)", entry.Hash, wantHash)
	}
	skill, ok := Get(update.dir, "alpha")
	if !ok {
		t.Fatal("the recovered skill does not load")
	}
	if skill.Description != want.description {
		t.Errorf("loaded skill is the wrong tree: got description %q want %q", skill.Description, want.description)
	}
	_, statErr := os.Stat(update.workspace)
	if want.workspaceRetained && statErr != nil {
		t.Errorf("a workspace recovery cannot attribute must be left alone: %v", statErr)
	}
	if !want.workspaceRetained && !os.IsNotExist(statErr) {
		t.Errorf("a resolved workspace must be cleared, got %v", statErr)
	}
}

func installDriver(t *testing.T, dir string) error {
	return installSkill(t, dir, betaSkill)
}

func installSkill(t *testing.T, dir string, content string) error {
	t.Helper()
	source := writeSourceSkill(t, filepath.Join(t.TempDir(), "source"), content)
	_, err := Install(context.Background(), InstallOptions{Source: source, Dir: dir})
	return err
}

func removeDriver(t *testing.T, dir string) error {
	t.Helper()
	return Remove(dir, "gamma")
}

var recoveryDrivers = []struct {
	name string
	run  func(t *testing.T, dir string) error
}{
	{"install", installDriver},
	{"remove", removeDriver},
}

func treeSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	snapshot := map[string]string{}
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		return snapshot
	}
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			return relErr
		}
		if entry.IsDir() {
			snapshot[rel] = "<dir>"
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		snapshot[rel] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %s: %v", dir, err)
	}
	return snapshot
}

func assertSnapshotUnchanged(t *testing.T, before map[string]string, after map[string]string) {
	t.Helper()
	for path, content := range before {
		got, present := after[path]
		if !present {
			t.Errorf("%s was removed by a caller that must have aborted", path)
			continue
		}
		if got != content {
			t.Errorf("%s was rewritten by a caller that must have aborted: got %q want %q", path, got, content)
		}
	}
	for path := range after {
		if _, present := before[path]; !present {
			t.Errorf("%s was created by a caller that must have aborted", path)
		}
	}
}

func readLockBytes(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, LockFileName))
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatal(err)
	}
	return string(data)
}

func TestRecoveryResolvesEveryInterruptedUpdateStep(t *testing.T) {
	steps := []struct {
		step string
		want recoveredAlpha
	}{
		{"S1", recoveredAlpha{content: oldAlphaSkill, description: "old.", workspaceRetained: true}},
		{"S2", recoveredAlpha{content: oldAlphaSkill, description: "old."}},
		{"S3", recoveredAlpha{content: oldAlphaSkill, description: "old."}},
		{"S4", recoveredAlpha{content: newAlphaSkill, description: "new.", fromNewSource: true}},
		{"S5", recoveredAlpha{content: oldAlphaSkill, description: "old."}},
	}
	for _, step := range steps {
		for _, driver := range recoveryDrivers {
			t.Run(step.step+"/"+driver.name, func(t *testing.T) {
				update := plantInterruptedAlphaUpdate(t, step.step)

				if err := driver.run(t, update.dir); err != nil {
					t.Fatalf("%s over a recoverable state: %v", driver.name, err)
				}

				assertRecoveredAlpha(t, update, step.want)
				if err := installSkill(t, update.dir, deltaSkill); err != nil {
					t.Fatalf("second recovery pass: %v", err)
				}
				assertRecoveredAlpha(t, update, step.want)
			})
			t.Run(step.step+"/"+driver.name+"/removal-is-final", func(t *testing.T) {
				update := plantInterruptedAlphaUpdate(t, step.step)
				if err := driver.run(t, update.dir); err != nil {
					t.Fatalf("%s over a recoverable state: %v", driver.name, err)
				}

				if err := Remove(update.dir, "alpha"); err != nil {
					t.Fatalf("remove alpha: %v", err)
				}
				if err := installSkill(t, update.dir, deltaSkill); err != nil {
					t.Fatalf("install after removal: %v", err)
				}

				if _, err := os.Stat(filepath.Join(update.dir, "alpha")); !os.IsNotExist(err) {
					t.Errorf("a removed skill came back on disk: %v", err)
				}
				if _, ok := Get(update.dir, "alpha"); ok {
					t.Error("a removed skill is loadable again")
				}
				lock, err := ReadLock(update.dir)
				if err != nil {
					t.Fatal(err)
				}
				if _, ok := lock["alpha"]; ok {
					t.Error("the lockfile still names a removed skill")
				}
			})
		}
	}
}

func TestCallersAbortWhenRecoveryCannotResolveAWorkspace(t *testing.T) {
	injections := []struct {
		name              string
		step              string
		breakState        func(t *testing.T, update interruptedUpdate)
		skipOnRoot        bool
		wholeDirUntouched bool
	}{
		{
			name:              "neither tree matches the recorded hash",
			step:              "S3",
			wholeDirUntouched: true,
			breakState: func(t *testing.T, update interruptedUpdate) {
				t.Helper()
				writeSourceSkill(t, filepath.Join(update.workspace, "previous"),
					"---\nname: alpha\ndescription: drifted.\n---\ndrifted alpha body\n")
			},
		},
		{
			name:              "the backup cannot be restored",
			step:              "S2",
			wholeDirUntouched: true,
			breakState: func(t *testing.T, update interruptedUpdate) {
				t.Helper()
				t.Cleanup(func() { _ = os.Chmod(update.workspace, 0o755) })
				if err := os.Chmod(update.workspace, 0o555); err != nil {
					t.Fatal(err)
				}
			},
			skipOnRoot: true,
		},
		{
			name: "the superseded workspace cannot be retired",
			step: "S4",
			breakState: func(t *testing.T, update interruptedUpdate) {
				t.Helper()
				t.Cleanup(func() { _ = os.Chmod(update.workspace, 0o755) })
				if err := os.Chmod(update.workspace, 0o555); err != nil {
					t.Fatal(err)
				}
			},
			skipOnRoot: true,
		},
	}
	for _, injection := range injections {
		for _, driver := range recoveryDrivers {
			t.Run(injection.name+"/"+driver.name, func(t *testing.T) {
				if injection.skipOnRoot {
					if runtime.GOOS == "windows" {
						t.Skip("directory permissions do not block renames on windows")
					}
					if os.Geteuid() == 0 {
						t.Skip("root ignores the directory permissions this test relies on")
					}
				}
				update := plantInterruptedAlphaUpdate(t, injection.step)
				injection.breakState(t, update)
				target := filepath.Join(update.dir, "alpha")
				lockBefore := readLockBytes(t, update.dir)
				targetBefore := treeSnapshot(t, target)
				dirBefore := treeSnapshot(t, update.dir)

				err := driver.run(t, update.dir)

				if err == nil {
					t.Fatalf("%s continued over a transaction recovery could not resolve", driver.name)
				}
				assertSnapshotUnchanged(t, targetBefore, treeSnapshot(t, target))
				if got := readLockBytes(t, update.dir); got != lockBefore {
					t.Errorf("the lockfile was republished by a caller that must have aborted: got %q want %q", got, lockBefore)
				}
				if injection.wholeDirUntouched {
					assertSnapshotUnchanged(t, dirBefore, treeSnapshot(t, update.dir))
				}
			})
		}
	}
}

func TestRecoveryLeavesAUserSkillNamedLikeAWorkspaceAlone(t *testing.T) {
	for _, driver := range recoveryDrivers {
		t.Run(driver.name, func(t *testing.T) {
			dir := t.TempDir()
			gammaSource := writeSourceSkill(t, filepath.Join(t.TempDir(), "gamma"), gammaSkill)
			if _, err := Install(context.Background(), InstallOptions{Source: gammaSource, Dir: dir}); err != nil {
				t.Fatalf("seed gamma: %v", err)
			}
			notes := writeSourceSkill(t, filepath.Join(dir, ".qg-install-txn-notes"),
				"---\nname: notes\ndescription: user authored.\n---\nnotes body\n")
			if err := os.MkdirAll(filepath.Join(notes, "previous"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(notes, "target"), []byte("gamma"), 0o600); err != nil {
				t.Fatal(err)
			}
			before := treeSnapshot(t, notes)

			if err := driver.run(t, dir); err != nil {
				t.Fatalf("%s over a prefix colliding user skill: %v", driver.name, err)
			}

			assertSnapshotUnchanged(t, before, treeSnapshot(t, notes))
			skill, ok := Get(dir, "notes")
			if !ok {
				t.Fatal("a user authored skill was made unloadable by recovery")
			}
			if skill.Description != "user authored." {
				t.Errorf("the wrong tree loads as notes: %q", skill.Description)
			}
		})
	}
}

func TestAnUnrelatedSkillAtTheTargetIsNeverReplaced(t *testing.T) {
	dir := t.TempDir()
	workspace, err := os.MkdirTemp(dir, ".qg-install-txn-")
	if err != nil {
		t.Fatal(err)
	}
	marker := []byte("qg-install-txn v1\ntarget notes\n")
	if err := os.WriteFile(filepath.Join(workspace, ".qg-install-txn"), marker, 0o600); err != nil {
		t.Fatal(err)
	}
	writeSourceSkill(t, filepath.Join(workspace, "previous"),
		"---\nname: notes\ndescription: stale backup.\n---\nstale\n")
	mine := filepath.Join(dir, "notes")
	writeSourceSkill(t, mine, "---\nname: notes\ndescription: my own.\n---\nmy careful notes\n")
	if err := os.WriteFile(filepath.Join(mine, "research.md"), []byte("my research"), 0o644); err != nil {
		t.Fatal(err)
	}

	err = installSkill(t, dir, deltaSkill)

	if err == nil {
		t.Fatal("recovery must not act on a tree the lockfile does not describe")
	}
	if _, statErr := os.Stat(filepath.Join(mine, "research.md")); statErr != nil {
		t.Fatalf("the user's own skill was destroyed: %v", statErr)
	}
	data, readErr := os.ReadFile(filepath.Join(mine, skillFileName))
	if readErr != nil || !strings.Contains(string(data), "my own") {
		t.Fatalf("the user's own SKILL.md was replaced: %q %v", data, readErr)
	}
}
