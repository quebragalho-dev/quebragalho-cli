//go:build windows

package tools

import "os"

func checkSpillDirOwner(os.FileInfo) error {
	return nil
}
