//go:build windows

package worktrees

import (
	"errors"

	"golang.org/x/sys/windows"
)

func osProcessAlive(pid int) bool {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return openProcessErrorMeansAlive(err)
	}
	defer windows.CloseHandle(handle)
	var code uint32
	if err := windows.GetExitCodeProcess(handle, &code); err != nil {
		return true
	}
	const stillActive = 259
	return code == stillActive
}

func openProcessErrorMeansAlive(err error) bool {
	return !errors.Is(err, windows.ERROR_INVALID_PARAMETER)
}
