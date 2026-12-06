package fsutil

import (
	"os"
	"path/filepath"
	"runtime"
)

var (
	atomicCreateTemp = os.CreateTemp
	atomicSyncFile   = func(f *os.File) error { return f.Sync() }
	atomicRename     = RenameWithRetry
	atomicSyncDir    = syncParentDir
)

func WriteFileAtomically(path string, data []byte, perm os.FileMode) error {
	return WriteFileAtomicallyInDir(filepath.Dir(path), path, data, perm)
}

func WriteFileAtomicallyInDir(tempDir, path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(tempDir, 0o700); err != nil {
		return err
	}
	tmp, err := atomicCreateTemp(tempDir, ".qg-atomic-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if perm != 0 {
		if err := tmp.Chmod(perm); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := atomicSyncFile(tmp); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := atomicRename(tmpPath, path, nil); err != nil {
		return err
	}
	_ = atomicSyncDir(filepath.Dir(path))
	return nil
}

func syncParentDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return nil
	}
	syncErr := d.Sync()
	closeErr := d.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}
