//go:build !windows

package tools

import (
	"fmt"
	"os"
	"syscall"
)

func checkSpillDirOwner(info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	if int(stat.Uid) != os.Geteuid() {
		return fmt.Errorf("spill directory is owned by uid %d, not the current user", stat.Uid)
	}
	return nil
}
