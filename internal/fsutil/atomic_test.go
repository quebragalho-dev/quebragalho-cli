package fsutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWriteFileAtomicallySyncsBeforeRename(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "state.json")

	origCreate, origSync, origRename, origDir := atomicCreateTemp, atomicSyncFile, atomicRename, atomicSyncDir
	defer func() {
		atomicCreateTemp, atomicSyncFile, atomicRename, atomicSyncDir = origCreate, origSync, origRename, origDir
	}()

	synced := false
	atomicSyncFile = func(f *os.File) error {
		synced = true
		return f.Sync()
	}
	atomicRename = func(src, dst string, rename func(src, dst string) error) error {
		if !synced {
			t.Fatalf("rename %s -> %s ran before Sync; a crash would leave an empty file", src, dst)
		}
		return os.Rename(src, dst)
	}
	atomicSyncDir = func(string) error { return nil }

	if err := WriteFileAtomically(target, []byte("{\"v\":1}\n"), 0o600); err != nil {
		t.Fatalf("WriteFileAtomically: %v", err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "{\"v\":1}\n" {
		t.Fatalf("read back = %q err=%v", data, err)
	}
}

func TestWriteFileAtomicallySyncErrorFailsClosed(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "state.json")

	origSync, origDir := atomicSyncFile, atomicSyncDir
	defer func() { atomicSyncFile, atomicSyncDir = origSync, origDir }()
	atomicSyncFile = func(*os.File) error { return os.ErrInvalid }
	atomicSyncDir = func(string) error { return nil }

	if err := WriteFileAtomically(target, []byte("x"), 0o600); err == nil {
		t.Fatal("expected Sync error to fail the write")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("target must not exist after Sync failure, stat err=%v", err)
	}
}

func TestWriteFileAtomicallyPreservesPerm(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "secret")
	origDir := atomicSyncDir
	atomicSyncDir = func(string) error { return nil }
	defer func() { atomicSyncDir = origDir }()

	if err := WriteFileAtomically(target, []byte("s"), 0o600); err != nil {
		t.Fatalf("WriteFileAtomically: %v", err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("perm = %o, want 600", perm)
		}
	}
}

func PublishTempFile(tmp *os.File, target string) error {
	if tmp == nil {
		return fmt.Errorf("fsutil: publish nil temp file for %s", target)
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if err := atomicSyncFile(tmp); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := atomicRename(tmpPath, target, nil); err != nil {
		return err
	}
	_ = atomicSyncDir(filepath.Dir(target))
	return nil
}

func TestPublishTempFileSyncsBeforeRename(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "state.json")
	tmp, err := os.CreateTemp(dir, "src-*.tmp")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tmp.WriteString("payload"); err != nil {
		t.Fatal(err)
	}

	origSync, origRename, origDir := atomicSyncFile, atomicRename, atomicSyncDir
	defer func() { atomicSyncFile, atomicRename, atomicSyncDir = origSync, origRename, origDir }()
	synced := false
	atomicSyncFile = func(f *os.File) error {
		synced = true
		return f.Sync()
	}
	atomicRename = func(src, dst string, rename func(src, dst string) error) error {
		if !synced {
			t.Fatal("rename ran before Sync")
		}
		return os.Rename(src, dst)
	}
	atomicSyncDir = func(string) error { return nil }

	if err := PublishTempFile(tmp, target); err != nil {
		t.Fatalf("PublishTempFile: %v", err)
	}
	data, err := os.ReadFile(target)
	if err != nil || !strings.Contains(string(data), "payload") {
		t.Fatalf("read back = %q err=%v", data, err)
	}
}

func TestWriteFileAtomicallyIgnoresParentDirSyncError(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "state.json")

	origDir := atomicSyncDir
	defer func() { atomicSyncDir = origDir }()
	atomicSyncDir = func(string) error { return errors.New("ENOTSUP: dir sync not supported") }

	if err := WriteFileAtomically(target, []byte("new-content"), 0o600); err != nil {
		t.Fatalf("dir-sync failure must be best-effort, got: %v", err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "new-content" {
		t.Fatalf("read back = %q err=%v, want the published content", data, err)
	}
}

func TestPublishTempFileIgnoresParentDirSyncError(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "state.json")
	tmp, err := os.CreateTemp(dir, "src-*.tmp")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tmp.WriteString("payload"); err != nil {
		t.Fatal(err)
	}

	origDir := atomicSyncDir
	defer func() { atomicSyncDir = origDir }()
	atomicSyncDir = func(string) error { return errors.New("ENOTSUP: dir sync not supported") }

	if err := PublishTempFile(tmp, target); err != nil {
		t.Fatalf("dir-sync failure must be best-effort, got: %v", err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "payload" {
		t.Fatalf("read back = %q err=%v", data, err)
	}
}
