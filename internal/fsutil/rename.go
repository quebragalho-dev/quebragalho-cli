package fsutil

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"time"
)

type CommittedReplacementCleanupError struct {
	BackupPath string
	Cause      error
}

func (err *CommittedReplacementCleanupError) Error() string {
	return fmt.Sprintf("replacement committed, but backup %s could not be removed: %v", err.BackupPath, err.Cause)
}

func (err *CommittedReplacementCleanupError) Unwrap() error {
	return err.Cause
}

func ReplaceWithRetry(src, dst string, replace func(src, dst string) error) error {
	if replace == nil {
		replace = replaceExisting
	}
	return RenameWithRetry(src, dst, replace)
}

func RenameWithLongRetry(src, dst string, rename func(src, dst string) error) error {
	return renameWithLongRetry(runtime.GOOS, src, dst, rename, time.Sleep)
}

func renameWithLongRetry(goos string, src, dst string, rename func(src, dst string) error, sleep func(time.Duration)) error {
	if rename == nil {
		rename = os.Rename
	}
	if sleep == nil {
		sleep = time.Sleep
	}
	var slept time.Duration
	delay := readRetryInitialDelay
	for {
		err := rename(src, dst)
		if err == nil {
			return nil
		}
		var committed *CommittedReplacementCleanupError
		if errors.As(err, &committed) {
			return err
		}
		if goos != "windows" || (!os.IsPermission(err) && !isWindowsSharingOrLockViolation(err)) {
			return err
		}
		if slept+delay > windowsTransientLockRetryBudget {
			return err
		}
		sleep(delay)
		slept += delay
		delay *= 2
		if delay > readRetryMaxDelay {
			delay = readRetryMaxDelay
		}
	}
}

func RenameWithRetry(src, dst string, rename func(src, dst string) error) error {
	if rename == nil {
		rename = os.Rename
	}
	var err error
	for i := 0; i < 10; i++ {
		err = rename(src, dst)
		if err == nil {
			return nil
		}
		var committed *CommittedReplacementCleanupError
		if errors.As(err, &committed) {
			break
		}
		if runtime.GOOS == "windows" {
			if os.IsPermission(err) || isWindowsSharingOrLockViolation(err) {
				time.Sleep(10 * time.Millisecond)
				continue
			}
		}
		break
	}
	return err
}

func isWindowsSharingOrLockViolation(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		const ERROR_SHARING_VIOLATION syscall.Errno = 32
		const ERROR_LOCK_VIOLATION syscall.Errno = 33
		return errno == ERROR_SHARING_VIOLATION || errno == ERROR_LOCK_VIOLATION
	}
	return false
}
