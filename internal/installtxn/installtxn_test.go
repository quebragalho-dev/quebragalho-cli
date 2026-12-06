package installtxn

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCommitDirRestoresPreviousInstallWhenPublishFails(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "demo")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "version"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	staged, cleanup, err := StageDir(root)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if err := os.MkdirAll(staged, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staged, "version"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	publishErr := errors.New("publish failed")
	err = CommitDir(target, staged, func() error { return publishErr })
	if !errors.Is(err, publishErr) {
		t.Fatalf("CommitDir error = %v, want publish failure", err)
	}
	data, err := os.ReadFile(filepath.Join(target, "version"))
	if err != nil {
		t.Fatalf("read restored install: %v", err)
	}
	if string(data) != "old" {
		t.Fatalf("restored content = %q, want old", data)
	}
}

func TestCommitDirRemovesFirstInstallWhenPublishFails(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "demo")
	staged, cleanup, err := StageDir(root)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if err := os.MkdirAll(staged, 0o755); err != nil {
		t.Fatal(err)
	}

	err = CommitDir(target, staged, func() error { return errors.New("publish failed") })
	if err == nil {
		t.Fatal("CommitDir unexpectedly succeeded")
	}
	if _, statErr := os.Stat(target); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("failed first install remains at target: %v", statErr)
	}
}

func TestCleanupWorkspacePreservesRetainedPreviousInstall(t *testing.T) {
	workspace := t.TempDir()
	previous := filepath.Join(workspace, "previous")
	if err := os.MkdirAll(previous, 0o755); err != nil {
		t.Fatal(err)
	}

	cleanupWorkspace(workspace)

	if _, err := os.Stat(previous); err != nil {
		t.Fatalf("cleanup removed retained previous install: %v", err)
	}
}

func TestCommitDirRecordsItsTargetForRecovery(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "demo")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	staged, cleanup, err := StageDir(root)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if err := os.MkdirAll(staged, 0o755); err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Dir(staged)

	var marker string
	var markerErr error
	if err := CommitDir(target, staged, func() error {
		data, err := os.ReadFile(filepath.Join(workspace, markerFileName))
		marker, markerErr = string(data), err
		return nil
	}); err != nil {
		t.Fatalf("CommitDir: %v", err)
	}

	if markerErr != nil {
		t.Fatalf("CommitDir left no way to attribute its backup: %v", markerErr)
	}
	if want := "qg-install-txn v1\ntarget demo\n"; marker != want {
		t.Fatalf("recorded marker = %q, want %q", marker, want)
	}
}

func writeMarker(t *testing.T, workspace string, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(workspace, markerFileName), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func plantInterruptedCommit(t *testing.T, dir, name, recorded, content string) string {
	t.Helper()
	target := filepath.Join(dir, name)
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "version"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	staged, _, err := StageDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Dir(staged)
	writeMarker(t, workspace, "qg-install-txn v1\ntarget "+recorded+"\n")
	if err := os.Rename(target, filepath.Join(workspace, "previous")); err != nil {
		t.Fatal(err)
	}
	return workspace
}

func TestRecoverPutsBackAnInterruptedCommit(t *testing.T) {
	dir := t.TempDir()
	workspace := plantInterruptedCommit(t, dir, "demo", "demo", "old")

	if err := Recover(dir, nil); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, "demo", "version"))
	if err != nil || string(data) != "old" {
		t.Fatalf("the interrupted install was not put back: got %q err %v", data, err)
	}
	if _, err := os.Stat(workspace); !os.IsNotExist(err) {
		t.Errorf("the recovered workspace should be cleared, got %v", err)
	}
}

func TestRecoverTreatsALiveInstallAsCommittedWithoutAReconciler(t *testing.T) {
	for _, tc := range []struct{ name, live string }{
		{"empty install", ""},
		{"populated install", "live"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			workspace := plantInterruptedCommit(t, dir, "demo", "demo", "old")
			live := filepath.Join(dir, "demo")
			if err := os.MkdirAll(live, 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.live != "" {
				if err := os.WriteFile(filepath.Join(live, "version"), []byte(tc.live), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			if err := Recover(dir, nil); err != nil {
				t.Fatalf("Recover: %v", err)
			}

			data, err := os.ReadFile(filepath.Join(live, "version"))
			if tc.live == "" {
				if err == nil {
					t.Fatalf("an existing install was replaced by a backup: version = %q", data)
				}
			} else if err != nil || string(data) != tc.live {
				t.Fatalf("the live install must win: got %q err %v", data, err)
			}
			if _, err := os.Stat(workspace); !os.IsNotExist(err) {
				t.Errorf("the superseded workspace should be retired, got %v", err)
			}
		})
	}
}

func TestRecoverRefusesATargetOutsideTheInstallRoot(t *testing.T) {
	for _, recorded := range []string{"..", ".", "", "  ", "../escape", "a/b", string(filepath.Separator) + "etc"} {
		t.Run(recorded, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "installs")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(root, "escape")
			workspace := plantInterruptedCommit(t, dir, "demo", recorded, "old")

			if err := Recover(dir, nil); err != nil {
				t.Fatalf("Recover: %v", err)
			}

			if _, err := os.Stat(outside); !os.IsNotExist(err) {
				t.Errorf("recovery wrote outside the install root: %v", err)
			}
			if _, err := os.Stat(filepath.Join(workspace, "previous", "version")); err != nil {
				t.Errorf("an unattributable backup must be left intact: %v", err)
			}
		})
	}
}

func TestRecoverSkipsWorkspacesItCannotActOn(t *testing.T) {
	dir := t.TempDir()
	noBackup, _, err := StageDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(noBackup, 0o755); err != nil {
		t.Fatal(err)
	}
	noMarker := plantInterruptedCommit(t, dir, "demo", "demo", "old")
	if err := os.Remove(filepath.Join(noMarker, markerFileName)); err != nil {
		t.Fatal(err)
	}

	if err := Recover(dir, nil); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	if _, err := os.Stat(noBackup); err != nil {
		t.Errorf("a workspace with no backup must be left alone: %v", err)
	}
	if _, err := os.Stat(filepath.Join(noMarker, "previous", "version")); err != nil {
		t.Errorf("a backup with no marker must be left intact: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "demo")); !os.IsNotExist(err) {
		t.Errorf("nothing should have been restored, got %v", err)
	}
}

func TestRecoverIgnoresAnInstallThatLooksLikeAWorkspace(t *testing.T) {
	dir := t.TempDir()
	lookalike := filepath.Join(dir, workspacePrefix+"notes")
	if err := os.MkdirAll(filepath.Join(lookalike, "previous"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lookalike, "previous", "version"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lookalike, "target"), []byte("elsewhere"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := Recover(dir, nil); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	if _, err := os.Stat(filepath.Join(lookalike, "previous", "version")); err != nil {
		t.Fatalf("recovery consumed installed content: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "elsewhere")); !os.IsNotExist(err) {
		t.Errorf("recovery published from a directory that is not its workspace: %v", err)
	}
}

func plantPublishedCommit(t *testing.T, dir, name, recorded, published, superseded string) string {
	t.Helper()
	workspace := plantInterruptedCommit(t, dir, name, recorded, superseded)
	target := filepath.Join(dir, name)
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "version"), []byte(published), 0o644); err != nil {
		t.Fatal(err)
	}
	return workspace
}

func TestRecoverRetiresABackupASuccessfulPublishSuperseded(t *testing.T) {
	dir := t.TempDir()
	workspace := plantPublishedCommit(t, dir, "demo", "demo", "new", "old")
	target := filepath.Join(dir, "demo")

	if err := Recover(dir, nil); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(target, "version"))
	if err != nil || string(data) != "new" {
		t.Fatalf("the published install must be left alone: got %q err %v", data, err)
	}
	if _, err := os.Stat(workspace); !os.IsNotExist(err) {
		t.Fatalf("the superseded workspace should be retired, got %v", err)
	}

	if err := RemoveDir(target, func() error { return nil }); err != nil {
		t.Fatalf("RemoveDir: %v", err)
	}
	if err := Recover(dir, nil); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("a removed install was resurrected by recovery: %v", err)
	}
}

func TestCommitDirRollbackNeverLeavesAPartialTargetTree(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not block removal on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores the directory permissions this test relies on")
	}
	root := t.TempDir()
	target := filepath.Join(root, "demo")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "version"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	staged, cleanup, err := StageDir(root)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	locked := filepath.Join(staged, "locked")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "held"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				_ = os.Chmod(path, 0o755)
			}
			return nil
		})
	})

	publishErr := errors.New("publish failed")
	if err := CommitDir(target, staged, func() error { return publishErr }); !errors.Is(err, publishErr) {
		t.Fatalf("CommitDir error = %v, want publish failure", err)
	}

	data, err := os.ReadFile(filepath.Join(target, "version"))
	if err != nil || string(data) != "old" {
		t.Fatalf("the previous install must be back at the target: got %q err %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(target, "locked")); !os.IsNotExist(err) {
		t.Fatalf("part of the failed install was left at the target: %v", err)
	}
}

func TestRecoverPutsBackAnInterruptedRollback(t *testing.T) {
	dir := t.TempDir()
	workspace := plantInterruptedCommit(t, dir, "demo", "demo", "old")
	failed := filepath.Join(workspace, "failed")
	if err := os.MkdirAll(failed, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(failed, "version"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Recover(dir, nil); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, "demo", "version"))
	if err != nil || string(data) != "old" {
		t.Fatalf("the interrupted rollback was not put back: got %q err %v", data, err)
	}
}

func TestRollbackKeepsABackupItCouldNotRestore(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not block renames on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores the directory permissions this test relies on")
	}
	root := t.TempDir()
	target := filepath.Join(root, "demo")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "version"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	staged, cleanup, err := StageDir(root)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if err := os.MkdirAll(staged, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staged, "version"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Dir(staged)
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })

	publishErr := errors.New("publish failed")
	err = CommitDir(target, staged, func() error {
		if err := os.Chmod(root, 0o555); err != nil {
			t.Fatal(err)
		}
		return publishErr
	})
	if !errors.Is(err, publishErr) {
		t.Fatalf("CommitDir error = %v, want publish failure", err)
	}
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := Recover(root, nil); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(workspace, "previous", "version"))
	if err != nil || string(data) != "old" {
		t.Fatalf("a backup rollback could not restore must be kept: got %q err %v", data, err)
	}
	data, err = os.ReadFile(filepath.Join(target, "version"))
	if err != nil || string(data) != "new" {
		t.Fatalf("recovery must leave the tree at the target alone: got %q err %v", data, err)
	}
}

func TestRecoverSkipsAWorkspaceWithoutAValidMarker(t *testing.T) {
	for _, tc := range []struct{ name, marker string }{
		{"wrong magic", "install-txn v1\ntarget demo\n"},
		{"wrong version", "qg-install-txn v2\ntarget demo\n"},
		{"magic not first", "target demo\nzero-install-txn v1\n"},
		{"no target line", "qg-install-txn v1\n"},
		{"legacy plain name", "demo"},
		{"multi element name", "qg-install-txn v1\ntarget nested/demo\n"},
		{"empty", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			workspace := plantInterruptedCommit(t, dir, "demo", "demo", "old")
			writeMarker(t, workspace, tc.marker)

			if err := Recover(dir, nil); err != nil {
				t.Fatalf("Recover: %v", err)
			}

			if _, err := os.Stat(filepath.Join(workspace, "previous", "version")); err != nil {
				t.Errorf("an unattributable backup must be left intact: %v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, "demo")); !os.IsNotExist(err) {
				t.Errorf("nothing should have been restored, got %v", err)
			}
		})
	}
}

func TestRecoverSkipsAWorkspaceWhoseMarkerIsNotARegularFile(t *testing.T) {
	dir := t.TempDir()
	workspace := plantInterruptedCommit(t, dir, "demo", "demo", "old")
	marker := filepath.Join(workspace, markerFileName)
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(marker, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := Recover(dir, nil); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	if _, err := os.Stat(filepath.Join(workspace, "previous", "version")); err != nil {
		t.Errorf("an unattributable backup must be left intact: %v", err)
	}
}

func TestRecoverRefusesATargetThatNamesAnotherWorkspace(t *testing.T) {
	dir := t.TempDir()
	inflight, _, err := StageDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(inflight, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inflight, "version"), []byte("staging"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := filepath.Dir(inflight)
	workspace := plantInterruptedCommit(t, dir, "demo", filepath.Base(other), "old")

	if err := Recover(dir, nil); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(inflight, "version"))
	if err != nil || string(data) != "staging" {
		t.Fatalf("recovery wrote over an in-flight transaction: got %q err %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(workspace, "previous", "version")); err != nil {
		t.Errorf("an unattributable backup must be left intact: %v", err)
	}
}

type recordingReconciler struct {
	phase  Phase
	err    error
	calls  int
	name   string
	target string
	backup string
}

func (r *recordingReconciler) reconcile(name string, target string, backup string) (Phase, error) {
	r.calls++
	r.name, r.target, r.backup = name, target, backup
	return r.phase, r.err
}

func TestRecoverRestoresTheBackupTheMetadataStillRecords(t *testing.T) {
	dir := t.TempDir()
	workspace := plantPublishedCommit(t, dir, "demo", "demo", "new", "old")
	target := filepath.Join(dir, "demo")
	reconciler := &recordingReconciler{phase: PhasePrePublish}

	if err := Recover(dir, reconciler.reconcile); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(target, "version"))
	if err != nil || string(data) != "old" {
		t.Fatalf("the recorded tree must be back at the target: got %q err %v", data, err)
	}
	if reconciler.calls != 1 {
		t.Fatalf("reconciler calls = %d, want 1", reconciler.calls)
	}
	if reconciler.name != "demo" || reconciler.target != target || reconciler.backup != filepath.Join(workspace, "previous") {
		t.Fatalf("reconciler asked about (%q, %q, %q)", reconciler.name, reconciler.target, reconciler.backup)
	}
	if _, err := os.Stat(workspace); !os.IsNotExist(err) {
		t.Errorf("the resolved workspace should be cleared, got %v", err)
	}
}

func TestRecoverRetiresTheBackupWhenTheMetadataRecordsTheTarget(t *testing.T) {
	dir := t.TempDir()
	workspace := plantPublishedCommit(t, dir, "demo", "demo", "new", "old")
	reconciler := &recordingReconciler{phase: PhaseCommitted}

	if err := Recover(dir, reconciler.reconcile); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, "demo", "version"))
	if err != nil || string(data) != "new" {
		t.Fatalf("the committed install must be left alone: got %q err %v", data, err)
	}
	if _, err := os.Stat(workspace); !os.IsNotExist(err) {
		t.Errorf("the superseded workspace should be retired, got %v", err)
	}
}

func TestRecoverReportsAWorkspaceItCannotClassify(t *testing.T) {
	dir := t.TempDir()
	workspace := plantPublishedCommit(t, dir, "demo", "demo", "new", "old")
	reconciler := &recordingReconciler{phase: PhaseUnknown}

	err := Recover(dir, reconciler.reconcile)

	if err == nil {
		t.Fatal("an unclassifiable workspace must be reported, not skipped silently")
	}
	data, readErr := os.ReadFile(filepath.Join(dir, "demo", "version"))
	if readErr != nil || string(data) != "new" {
		t.Fatalf("nothing should have moved: got %q err %v", data, readErr)
	}
	data, readErr = os.ReadFile(filepath.Join(workspace, "previous", "version"))
	if readErr != nil || string(data) != "old" {
		t.Fatalf("the backup must be left intact: got %q err %v", data, readErr)
	}
}

func TestRecoverReportsAReconcilerFailure(t *testing.T) {
	dir := t.TempDir()
	workspace := plantPublishedCommit(t, dir, "demo", "demo", "new", "old")
	classifyErr := errors.New("lockfile unreadable")
	reconciler := &recordingReconciler{err: classifyErr}

	err := Recover(dir, reconciler.reconcile)

	if !errors.Is(err, classifyErr) {
		t.Fatalf("Recover error = %v, want the reconciler failure", err)
	}
	if _, statErr := os.Stat(filepath.Join(workspace, "previous", "version")); statErr != nil {
		t.Errorf("the backup must be left intact: %v", statErr)
	}
}

func TestRecoverDoesNotConsultTheReconcilerWithNothingAtTheTarget(t *testing.T) {
	dir := t.TempDir()
	plantInterruptedCommit(t, dir, "demo", "demo", "old")
	reconciler := &recordingReconciler{phase: PhaseCommitted}

	if err := Recover(dir, reconciler.reconcile); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	if reconciler.calls != 0 {
		t.Errorf("reconciler calls = %d, want 0", reconciler.calls)
	}
	data, err := os.ReadFile(filepath.Join(dir, "demo", "version"))
	if err != nil || string(data) != "old" {
		t.Fatalf("the only copy of the install was not put back: got %q err %v", data, err)
	}
}

func TestRecoverReportsAnInstallRootItCannotRead(t *testing.T) {
	if err := Recover(filepath.Join(t.TempDir(), "missing"), nil); err == nil {
		t.Fatal("an unreadable install root must be reported, not read as nothing to do")
	}
}

func TestRecoverReportsAFailedRestore(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not block renames on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores the directory permissions this test relies on")
	}
	dir := t.TempDir()
	workspace := plantPublishedCommit(t, dir, "demo", "demo", "new", "old")
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	reconciler := &recordingReconciler{phase: PhasePrePublish}

	err := Recover(dir, reconciler.reconcile)

	if err == nil {
		t.Fatal("a restore that could not be made must be reported")
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, readErr := os.ReadFile(filepath.Join(workspace, "previous", "version"))
	if readErr != nil || string(data) != "old" {
		t.Fatalf("a backup that could not be restored must be kept: got %q err %v", data, readErr)
	}
}

func TestRecoverReportsAFailedRetirement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not block removal on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores the directory permissions this test relies on")
	}
	dir := t.TempDir()
	workspace := plantPublishedCommit(t, dir, "demo", "demo", "new", "old")
	t.Cleanup(func() { _ = os.Chmod(workspace, 0o755) })
	if err := os.Chmod(workspace, 0o555); err != nil {
		t.Fatal(err)
	}
	reconciler := &recordingReconciler{phase: PhaseCommitted}

	err := Recover(dir, reconciler.reconcile)

	if err == nil {
		t.Fatal("a retirement that could not be made must be reported")
	}
	data, readErr := os.ReadFile(filepath.Join(dir, "demo", "version"))
	if readErr != nil || string(data) != "new" {
		t.Fatalf("the committed install must be left alone: got %q err %v", data, readErr)
	}
}

func TestRecoverReportsABackupItCannotStat(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on windows")
	}
	dir := t.TempDir()
	staged, _, err := StageDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Dir(staged)
	writeMarker(t, workspace, "qg-install-txn v1\ntarget demo\n")
	if err := os.Symlink("previous", filepath.Join(workspace, "previous")); err != nil {
		t.Fatal(err)
	}

	if err := Recover(dir, nil); err == nil {
		t.Fatal("a backup that could not be inspected must be reported")
	}
}

func TestRecoverProcessesEveryWorkspaceAndReportsThemTogether(t *testing.T) {
	dir := t.TempDir()
	unresolved := plantPublishedCommit(t, dir, "unknown", "unknown", "new", "old")
	plantInterruptedCommit(t, dir, "demo", "demo", "old")
	reconciler := &recordingReconciler{phase: PhaseUnknown}

	err := Recover(dir, reconciler.reconcile)

	if err == nil {
		t.Fatal("the unresolved workspace must be reported")
	}
	data, readErr := os.ReadFile(filepath.Join(dir, "demo", "version"))
	if readErr != nil || string(data) != "old" {
		t.Fatalf("the resolvable workspace must still be recovered: got %q err %v", data, readErr)
	}
	if _, statErr := os.Stat(filepath.Join(unresolved, "previous")); statErr != nil {
		t.Errorf("the unresolved backup must be left intact: %v", statErr)
	}
}

func TestRecoverSkipsAWorkspaceInterruptedBeforeTheFirstRename(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "demo")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "version"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	staged, _, err := StageDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(staged, 0o755); err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Dir(staged)
	writeMarker(t, workspace, "qg-install-txn v1\ntarget demo\n")
	reconciler := &recordingReconciler{phase: PhaseUnknown}

	if err := Recover(dir, reconciler.reconcile); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	if reconciler.calls != 0 {
		t.Errorf("reconciler calls = %d, want 0", reconciler.calls)
	}
	data, err := os.ReadFile(filepath.Join(target, "version"))
	if err != nil || string(data) != "old" {
		t.Fatalf("the live install must be left alone: got %q err %v", data, err)
	}
	if _, err := os.Stat(staged); err != nil {
		t.Errorf("a workspace with no backup must be left alone: %v", err)
	}
}

func TestRecoverIsANoOpOnAResolvedState(t *testing.T) {
	for _, tc := range []struct {
		name  string
		plant func(t *testing.T, dir string)
		phase Phase
		want  string
	}{
		{"restored backup", func(t *testing.T, dir string) { plantInterruptedCommit(t, dir, "demo", "demo", "old") }, PhaseCommitted, "old"},
		{"restored over the target", func(t *testing.T, dir string) {
			plantPublishedCommit(t, dir, "demo", "demo", "new", "old")
		}, PhasePrePublish, "old"},
		{"retired backup", func(t *testing.T, dir string) {
			plantPublishedCommit(t, dir, "demo", "demo", "new", "old")
		}, PhaseCommitted, "new"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tc.plant(t, dir)
			reconciler := &recordingReconciler{phase: tc.phase}
			if err := Recover(dir, reconciler.reconcile); err != nil {
				t.Fatalf("first Recover: %v", err)
			}
			before := reconciler.calls

			if err := Recover(dir, reconciler.reconcile); err != nil {
				t.Fatalf("second Recover: %v", err)
			}

			if reconciler.calls != before {
				t.Errorf("the second pass found another transaction to classify: calls %d then %d", before, reconciler.calls)
			}
			data, err := os.ReadFile(filepath.Join(dir, "demo", "version"))
			if err != nil || string(data) != tc.want {
				t.Fatalf("the second pass changed the install: got %q err %v", data, err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), workspacePrefix) {
					t.Errorf("a resolved workspace was left behind: %s", entry.Name())
				}
			}
		})
	}
}

func TestRecoverKeepsAttributionWhenRetirementFailsPartway(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not block removal on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores the directory permissions this test relies on")
	}
	dir := t.TempDir()
	workspace := plantPublishedCommit(t, dir, "demo", "demo", "new", "old")
	backup := filepath.Join(workspace, "previous")
	t.Cleanup(func() { _ = os.Chmod(backup, 0o755) })
	if err := os.Chmod(backup, 0o555); err != nil {
		t.Fatal(err)
	}
	reconciler := &recordingReconciler{phase: PhaseCommitted}

	if err := Recover(dir, reconciler.reconcile); err == nil {
		t.Fatal("a retirement that could not be made must be reported")
	}

	if _, err := os.Stat(filepath.Join(workspace, markerFileName)); err != nil {
		t.Fatalf("a failed retirement dropped the marker that attributes the workspace: %v", err)
	}
	if err := Recover(dir, reconciler.reconcile); err == nil {
		t.Fatal("the second pass went silent on a workspace still holding a backup")
	}
}

func TestRecoverAsksTheReconcilerAboutTheNormalizedName(t *testing.T) {
	dir := t.TempDir()
	workspace := plantPublishedCommit(t, dir, "demo", "demo", "new", "old")
	writeMarker(t, workspace, markerMagic+"\ntarget demo \n")
	var asked string
	reconcile := func(name string, target string, backup string) (Phase, error) {
		asked = name
		if name != "demo" {
			return PhasePrePublish, nil
		}
		return PhaseCommitted, nil
	}

	if err := Recover(dir, reconcile); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	if asked != "demo" {
		t.Errorf("reconciler asked about %q, want the normalized %q", asked, "demo")
	}
	data, err := os.ReadFile(filepath.Join(dir, "demo", "version"))
	if err != nil {
		t.Fatalf("read the live install: %v", err)
	}
	if string(data) != "new" {
		t.Fatalf("the committed install was replaced with %q", data)
	}
}

func TestRecoverReportsAMarkerItCannotRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file permissions do not block reads on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores the file permissions this test relies on")
	}
	dir := t.TempDir()
	workspace := plantInterruptedCommit(t, dir, "demo", "demo", "old")
	marker := filepath.Join(workspace, markerFileName)
	t.Cleanup(func() { _ = os.Chmod(marker, 0o600) })
	if err := os.Chmod(marker, 0o000); err != nil {
		t.Fatal(err)
	}

	err := Recover(dir, nil)

	if err == nil {
		t.Fatal("a marker that could not be read must be reported, not skipped")
	}
	if _, statErr := os.Stat(filepath.Join(workspace, "previous")); statErr != nil {
		t.Fatalf("the stranded copy must be left alone: %v", statErr)
	}
}

func TestRecoverRefusesABackupThatIsNotADirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on windows")
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "payload"), []byte("elsewhere"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, plant := range []struct {
		name string
		make func(t *testing.T, backup string)
	}{
		{"symlink to a directory outside the root", func(t *testing.T, backup string) {
			if err := os.Symlink(outside, backup); err != nil {
				t.Fatal(err)
			}
		}},
		{"regular file", func(t *testing.T, backup string) {
			if err := os.WriteFile(backup, []byte("not a tree"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(plant.name, func(t *testing.T) {
			dir := t.TempDir()
			staged, _, err := StageDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			workspace := filepath.Dir(staged)
			writeMarker(t, workspace, markerMagic+"\ntarget demo\n")
			plant.make(t, filepath.Join(workspace, "previous"))

			if err := Recover(dir, nil); err == nil {
				t.Fatal("a backup that is not a directory must be reported, not published")
			}
			if _, err := os.Lstat(filepath.Join(dir, "demo")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("nothing may be published at the target: %v", err)
			}
		})
	}
}

func TestRecoverRefusesATargetThatIsNotADirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on windows")
	}
	dir := t.TempDir()
	workspace := plantInterruptedCommit(t, dir, "demo", "demo", "old")
	if err := os.Symlink(filepath.Join(dir, "gone"), filepath.Join(dir, "demo")); err != nil {
		t.Fatal(err)
	}

	err := Recover(dir, nil)

	if err == nil {
		t.Fatal("a target that is not a directory must be reported")
	}
	data, readErr := os.ReadFile(filepath.Join(workspace, "previous", "version"))
	if readErr != nil {
		t.Fatalf("the retained copy must survive: %v", readErr)
	}
	if string(data) != "old" {
		t.Fatalf("retained copy = %q, want old", data)
	}
}

func TestRecoverClearsAStaleFailedTreeBeforeRestoring(t *testing.T) {
	dir := t.TempDir()
	workspace := plantPublishedCommit(t, dir, "demo", "demo", "new", "old")
	failed := filepath.Join(workspace, "failed")
	if err := os.MkdirAll(failed, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(failed, "leftover"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	reconciler := &recordingReconciler{phase: PhasePrePublish}

	if err := Recover(dir, reconciler.reconcile); err != nil {
		t.Fatalf("a stale failed tree must not wedge recovery: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, "demo", "version"))
	if err != nil {
		t.Fatalf("read the restored install: %v", err)
	}
	if string(data) != "old" {
		t.Fatalf("restored content = %q, want old", data)
	}
}

func TestRecoverSkipsAMarkerNamingAnImpossibleTarget(t *testing.T) {
	for _, name := range []string{"de\x00mo", strings.Repeat("a", 300)} {
		t.Run(fmt.Sprintf("%q", name), func(t *testing.T) {
			dir := t.TempDir()
			workspace := plantInterruptedCommit(t, dir, "demo", name, "old")

			if err := Recover(dir, nil); err != nil {
				t.Fatalf("an unusable recorded name must be skipped, not reported forever: %v", err)
			}
			if _, err := os.Stat(filepath.Join(workspace, "previous")); err != nil {
				t.Fatalf("the workspace must be left intact: %v", err)
			}
		})
	}
}

func TestRecoverRefusesTwoWorkspacesNamingOneTarget(t *testing.T) {
	dir := t.TempDir()
	first := plantInterruptedCommit(t, dir, "demo", "demo", "first")
	second := plantInterruptedCommit(t, dir, "demo", "demo", "second")

	err := Recover(dir, nil)

	if err == nil {
		t.Fatal("two workspaces naming one target must be reported")
	}
	for _, workspace := range []string{first, second} {
		if _, statErr := os.Stat(filepath.Join(workspace, "previous")); statErr != nil {
			t.Errorf("every retained copy must survive: %v", statErr)
		}
	}
	if _, statErr := os.Lstat(filepath.Join(dir, "demo")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("nothing may be published while the claim is ambiguous: %v", statErr)
	}
}

func killedRemoval(t *testing.T, target string) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatal("the publish was expected to die")
		}
	}()
	_ = RemoveDir(target, func() error { panic("killed mid-removal") })
}

func TestRecoverPutsBackARemovalKilledBeforeItsPublish(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "demo")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "version"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	killedRemoval(t, target)

	if err := Recover(dir, nil); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(target, "version"))
	if err != nil || string(data) != "old" {
		t.Fatalf("the removal that never published was not put back: got %q err %v", data, err)
	}
	leftovers, err := filepath.Glob(filepath.Join(dir, workspacePrefix+"*"))
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("the recovered workspace should be cleared, got %v err %v", leftovers, err)
	}
}

func TestRemoveDirDisownsTheBackupBeforeDeletingIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not block removal on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores the directory permissions this test relies on")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "demo")
	sealed := filepath.Join(target, "sealed")
	if err := os.MkdirAll(sealed, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "a-first"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sealed, "kept"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sealed, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		matches, _ := filepath.Glob(filepath.Join(dir, workspacePrefix+"*", "previous", "sealed"))
		for _, m := range matches {
			_ = os.Chmod(m, 0o755)
		}
		_ = os.Chmod(sealed, 0o755)
	})

	if err := RemoveDir(target, func() error { return nil }); err != nil {
		t.Fatalf("RemoveDir: %v", err)
	}
	if err := Recover(dir, nil); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("a published removal was resurrected from a half deleted backup: %v", err)
	}
}

func TestRemoveDirKeepsTheBackupWholeWhileItIsStillAttributed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not block unlinking on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores the directory permissions this test relies on")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "demo")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "version"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	var workspace string
	t.Cleanup(func() {
		if workspace != "" {
			_ = os.Chmod(workspace, 0o755)
		}
	})

	err := RemoveDir(target, func() error {
		matches, globErr := filepath.Glob(filepath.Join(dir, workspacePrefix+"*"))
		if globErr != nil || len(matches) != 1 {
			return fmt.Errorf("expected one removal workspace, got %v err %v", matches, globErr)
		}
		workspace = matches[0]
		return os.Chmod(workspace, 0o555)
	})
	if err == nil {
		t.Fatal("a removal that could not release its marker must be reported")
	}
	if workspace == "" {
		t.Fatalf("the publish never ran: %v", err)
	}
	if chmodErr := os.Chmod(workspace, 0o755); chmodErr != nil {
		t.Fatal(chmodErr)
	}

	data, readErr := os.ReadFile(filepath.Join(workspace, "previous", "version"))
	if readErr != nil || string(data) != "old" {
		t.Fatalf("the backup was deleted while its marker still attributed it: got %q err %v", data, readErr)
	}
	if err := Recover(dir, nil); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	data, readErr = os.ReadFile(filepath.Join(target, "version"))
	if readErr != nil || string(data) != "old" {
		t.Fatalf("recovery did not put the whole tree back: got %q err %v", data, readErr)
	}
}
