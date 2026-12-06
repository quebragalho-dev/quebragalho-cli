//go:build windows

package sandbox

import (
	"golang.org/x/sys/windows"
)

func windowsLogicalDriveRoots() []string {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	return windowsDriveRootsFromBitmask(mask)
}
