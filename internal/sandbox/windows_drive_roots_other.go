//go:build !windows

package sandbox

func windowsLogicalDriveRoots() []string {
	return nil
}
