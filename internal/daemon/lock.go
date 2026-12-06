package daemon

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/lockutil"
)

var ErrAlreadyRunning = errors.New("daemon: já há outra instância em execução")

type fileLock struct {
	lock *lockutil.FileLock
}

var processAlive = osProcessAlive

func acquireLock(path string, isAlive func(pid int) bool) (*fileLock, error) {
	return acquireLockWith(isAlive, func() (*lockutil.FileLock, error) {
		return lockutil.TryAcquireFileLock(path)
	}, func() (int, error) {
		return readPidFile(path)
	})
}

func acquireLockRoot(root *os.Root, name, displayPath string, isAlive func(pid int) bool) (*fileLock, error) {
	return acquireLockWith(isAlive, func() (*lockutil.FileLock, error) {
		return lockutil.TryAcquireFileLockRoot(root, name, displayPath)
	}, func() (int, error) {
		return readPidFileRoot(root, name)
	})
}

func acquireLockWith(
	isAlive func(pid int) bool,
	acquire func() (*lockutil.FileLock, error),
	readPID func() (int, error),
) (*fileLock, error) {
	if isAlive == nil {
		isAlive = processAlive
	}
	lock, err := acquire()
	if err != nil {
		if !errors.Is(err, lockutil.ErrLockHeld) {
			return nil, err
		}
		pid, perr := readPID()
		if perr == nil && pid > 0 && isAlive(pid) {
			return nil, fmt.Errorf("%w (pid %d)", ErrAlreadyRunning, pid)
		}
		return nil, ErrAlreadyRunning
	}
	if err := lock.WriteMetadata([]byte(fmt.Sprintf("%d\n", os.Getpid()))); err != nil {
		return nil, errors.Join(err, lock.Release())
	}
	return &fileLock{lock: lock}, nil
}

func (l *fileLock) release() error {
	if l == nil || l.lock == nil {
		return nil
	}
	return l.lock.Release()
}

func readPidFile(path string) (int, error) {
	data, err := os.ReadFile(path)
	return parsePidFile(data, err)
}

func readPidFileRoot(root *os.Root, name string) (int, error) {
	data, err := root.ReadFile(name)
	return parsePidFile(data, err)
}

func parsePidFile(data []byte, err error) (int, error) {
	if err != nil {
		return 0, err
	}
	metadata := strings.TrimSpace(string(data))
	if pid, err := strconv.Atoi(metadata); err == nil {
		return pid, nil
	}
	pidText, sequenceText, ok := strings.Cut(metadata, "-")
	if !ok || pidText == "" || sequenceText == "" || strings.Contains(sequenceText, "-") {
		return 0, fmt.Errorf("daemon: parse lock PID metadata %q", metadata)
	}
	if _, err := strconv.ParseUint(sequenceText, 10, 64); err != nil {
		return 0, fmt.Errorf("daemon: parse lock holder sequence: %w", err)
	}
	pid, err := strconv.Atoi(pidText)
	if err != nil {
		return 0, fmt.Errorf("daemon: parse lock PID: %w", err)
	}
	return pid, nil
}
