//go:build !windows

package fsutil

import "os"

func replaceExisting(src, dst string) error {
	return os.Rename(src, dst)
}
