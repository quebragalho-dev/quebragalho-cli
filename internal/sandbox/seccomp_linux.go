//go:build linux

package sandbox

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

func ApplyUnixSocketBlock() error {
	return applySeccompFilter(unixSocketBlockFilter(), "unix socket block")
}

func ApplyLinuxNetworkDeny() error {
	return applySeccompFilter(networkDenySeccompFilter(), "network deny")
}

func ApplyLinuxIsolatedNetworkGuard() error {
	return applySeccompFilter(isolatedNetworkGuardFilter(), "isolated network guard")
}

func applySeccompFilter(filters []sockFilter, name string) error {
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("seccomp: set no_new_privs: %w", err)
	}
	kernelFilters := make([]unix.SockFilter, len(filters))
	for i, f := range filters {
		kernelFilters[i] = unix.SockFilter{Code: f.Code, Jt: f.Jt, Jf: f.Jf, K: f.K}
	}
	if len(kernelFilters) == 0 {
		return fmt.Errorf("seccomp: empty filter for %s", name)
	}
	prog := unix.SockFprog{
		Len:    uint16(len(kernelFilters)),
		Filter: &kernelFilters[0],
	}
	if err := unix.Prctl(unix.PR_SET_SECCOMP, uintptr(unix.SECCOMP_MODE_FILTER), uintptr(unsafe.Pointer(&prog)), 0, 0); err != nil {
		return fmt.Errorf("seccomp: load %s filter: %w", name, err)
	}
	return nil
}
