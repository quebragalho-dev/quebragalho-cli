//go:build !windows

package tui

import (
	"errors"

	"golang.org/x/sys/unix"
)

func isSymlinkRefusal(err error) bool {
	return err != nil && (errors.Is(err, unix.ELOOP) || errors.Is(err, unix.EMLINK))
}
