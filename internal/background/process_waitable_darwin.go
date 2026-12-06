//go:build darwin

package background

import "golang.org/x/sys/unix"

// szomb is sys/proc.h SZOMB: the process has exited and is waiting to be reaped.
const szomb int8 = 5

// Probe is kern.proc.pid via sysctl, not ps (the #862 failure mode).
func leaderWaitableExited(pid int) bool {
	if pid <= 1 {
		return false
	}
	kinfo, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return false
	}
	return kinfo.Proc.P_stat == szomb
}
