//go:build windows

package fsutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

const replaceFileFlags = 0

const replaceBackupPattern = ".qg-replace-*.backup"

const (
	errorInvalidFunction = syscall.Errno(1)
	errorNotSupported    = syscall.Errno(50)

	errorUnableToRemoveReplaced   = syscall.Errno(1175)
	errorUnableToMoveReplacement  = syscall.Errno(1176)
	errorUnableToMoveReplacement2 = syscall.Errno(1177)
)

var (
	replaceKernel32       = syscall.NewLazyDLL("kernel32.dll")
	replaceProcReplaceFil = replaceKernel32.NewProc("ReplaceFileW")
)

// ReplaceFileW (not MoveFileEx/os.Rename) preserves the destination's DACL and metadata.
// ReplaceFileW is not observer-atomic: readers can briefly see dst absent.
func replaceExisting(src, dst string) error {
	return replaceExistingWith(src, dst, callReplaceFile, nil)
}

func replaceExistingWith(src, dst string, replace func(string, string, string) error, restore func(string, string) error) error {
	return replaceExistingWithCleanup(src, dst, replace, restore, removeReplaceBackup)
}

func replaceExistingWithCleanup(src, dst string, replace func(string, string, string) error, restore func(string, string) error, removeBackup func(string) error) error {
	info, err := os.Lstat(dst)
	if err != nil {
		if os.IsNotExist(err) {
			return os.Rename(src, dst)
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to replace symlink destination: %s", dst)
	}

	backup, err := prepareReplaceBackup(dst)
	if err != nil {
		return fmt.Errorf("prepare replacement backup: %w", err)
	}
	callErr := replace(dst, src, backup)
	if callErr == nil {
		if err := removeBackup(backup); err != nil {
			return &CommittedReplacementCleanupError{BackupPath: backup, Cause: err}
		}
		return nil
	}
	if errors.Is(callErr, errorInvalidFunction) || errors.Is(callErr, errorNotSupported) {
		callErr = fmt.Errorf("DACL-preserving replacement is not supported for %s: %w", dst, callErr)
	}
	return recoverPartialReplace(callErr, dst, backup, restore)
}

func callReplaceFile(replacedPath, replacementPath, backupPath string) error {
	replaced, err := syscall.UTF16PtrFromString(replacedPath)
	if err != nil {
		return err
	}
	replacement, err := syscall.UTF16PtrFromString(replacementPath)
	if err != nil {
		return err
	}
	backup, err := syscall.UTF16PtrFromString(backupPath)
	if err != nil {
		return err
	}
	result, _, callErr := replaceProcReplaceFil.Call(
		uintptr(unsafe.Pointer(replaced)),
		uintptr(unsafe.Pointer(replacement)),
		uintptr(unsafe.Pointer(backup)),
		uintptr(replaceFileFlags),
		0,
		0,
	)
	if result != 0 {
		return nil
	}
	if callErr == nil || errors.Is(callErr, syscall.Errno(0)) {
		return fmt.Errorf("replace %s: ReplaceFileW failed", replacedPath)
	}
	return callErr
}

func prepareReplaceBackup(dst string) (string, error) {
	file, err := os.CreateTemp(filepath.Dir(dst), replaceBackupPattern)
	if err != nil {
		return "", err
	}
	path := file.Name()
	if err := file.Close(); err != nil {
		cleanupErr := removeReplaceBackup(path)
		return "", fmt.Errorf("close backup placeholder %s: %w (cleanup error: %v)", path, err, cleanupErr)
	}
	if err := removeReplaceBackup(path); err != nil {
		return "", fmt.Errorf("release backup path %s: %w", path, err)
	}
	return path, nil
}

func removeReplaceBackup(path string) error {
	var err error
	for i := 0; i < 10; i++ {
		err = os.Remove(path)
		if err == nil || os.IsNotExist(err) {
			return nil
		}
		if os.IsPermission(err) {
			// ReplaceFileW can leave the original's read-only attribute on the
			// backup. Chmod clears that bit on Windows without changing its DACL.
			_ = os.Chmod(path, 0o600)
		}
		if os.IsPermission(err) || isWindowsSharingOrLockViolation(err) {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		break
	}
	return err
}

func cleanupReplaceBackup(callErr error, backup string) error {
	if err := removeReplaceBackup(backup); err != nil {
		return fmt.Errorf("%w (backup %s could not be removed: %v)", callErr, backup, err)
	}
	return callErr
}

//   - ERROR_UNABLE_TO_MOVE_REPLACEMENT (1176) leaves both files under their
//     original names, so the failed write can discard src normally.
//   - ERROR_UNABLE_TO_MOVE_REPLACEMENT_2 (1177) leaves src in place and moves the
//     original destination to backup. Moving backup back to dst rolls the failed
//     overwrite back without losing the original content or its DACL.
func recoverPartialReplace(callErr error, dst, backup string, restore func(string, string) error) error {
	if !errors.Is(callErr, errorUnableToMoveReplacement2) {
		if _, err := os.Lstat(dst); err == nil {
			return cleanupReplaceBackup(callErr, backup)
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("replace %s: %w (inspect destination during recovery: %v)", dst, callErr, err)
		}
	}

	if _, err := os.Lstat(backup); err != nil {
		return fmt.Errorf("replace %s: %w (original backup expected at %s is unavailable: %v)", dst, callErr, backup, err)
	}
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("replace %s: %w (destination unexpectedly exists; the original also remains at backup %s)", dst, callErr, backup)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("replace %s: %w (inspect destination before restoring backup %s: %v)", dst, callErr, backup, err)
	}
	if err := RenameWithRetry(backup, dst, restore); err != nil {
		return fmt.Errorf(
			"replace %s: %w (rolling the original back failed: %v; %s no longer exists and the original survives only as %s, which must be moved back by hand to restore it)",
			dst, callErr, err, dst, backup,
		)
	}
	return fmt.Errorf("replace %s: %w (the original was restored)", dst, callErr)
}
