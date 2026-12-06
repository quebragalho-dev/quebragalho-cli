//go:build windows

package tui

import (
	"os"
)

func openStatuslineFileNoFollow(path string, write bool) (*os.File, error) {
	if write {
		return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	}
	return os.Open(path)
}
