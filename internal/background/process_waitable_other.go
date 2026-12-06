//go:build !windows && !linux && !darwin

package background

func leaderWaitableExited(pid int) bool {
	return false
}
