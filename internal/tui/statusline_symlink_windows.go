//go:build windows

package tui

func isSymlinkRefusal(err error) bool {
	return false
}
