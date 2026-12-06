//go:build !windows && !plan9

package providerio

import (
	"errors"
	"syscall"
)

var dialPreSendErrnos = []error{
	syscall.ECONNREFUSED,
	syscall.ENETUNREACH,
	syscall.EHOSTUNREACH,
	syscall.ETIMEDOUT,
}

func isConnResetErrno(err error) bool {
	return errors.Is(err, syscall.ECONNRESET)
}
