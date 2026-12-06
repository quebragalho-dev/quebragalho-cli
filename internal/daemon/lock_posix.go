//go:build !windows

package daemon

import (
	"errors"
	"syscall"
)

// Signal 0 delivers nothing; it only checks existence/permission: ESRCH means dead, EPERM means alive-but-unsignallable.
func osProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	if err == nil {
		return true
	}
	return errors.Is(err, syscall.EPERM)
}
