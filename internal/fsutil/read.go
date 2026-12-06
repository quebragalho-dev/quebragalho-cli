package fsutil

import (
	"os"
	"runtime"
	"time"
)

const windowsTransientLockRetryBudget = 2 * time.Second

const (
	readRetryInitialDelay = 5 * time.Millisecond
	readRetryMaxDelay     = 100 * time.Millisecond
)

func ReadFileWithRetry(path string, read func(string) ([]byte, error)) ([]byte, error) {
	return readFileWithRetry(runtime.GOOS, path, read, time.Sleep)
}

func readFileWithRetry(goos string, path string, read func(string) ([]byte, error), sleep func(time.Duration)) ([]byte, error) {
	if read == nil {
		read = os.ReadFile
	}
	if sleep == nil {
		sleep = time.Sleep
	}
	var slept time.Duration
	delay := readRetryInitialDelay
	for {
		data, err := read(path)
		if err == nil {
			return data, nil
		}
		if !isRetryableReadError(goos, err) {
			return nil, err
		}
		if slept+delay > windowsTransientLockRetryBudget {
			return nil, err
		}
		sleep(delay)
		slept += delay
		delay *= 2
		if delay > readRetryMaxDelay {
			delay = readRetryMaxDelay
		}
	}
}

func isRetryableReadError(goos string, err error) bool {
	if goos != "windows" {
		return false
	}
	return os.IsPermission(err) || isWindowsSharingOrLockViolation(err)
}
