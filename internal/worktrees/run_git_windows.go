//go:build windows

package worktrees

import (
	"os/exec"
	"time"
)

var worktreeWaitDelay = 2 * time.Second

func hardenWorktreeGit(command *exec.Cmd) {
	command.WaitDelay = worktreeWaitDelay
}
