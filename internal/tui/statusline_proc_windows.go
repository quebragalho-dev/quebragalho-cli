//go:build windows

package tui

import (
	"os/exec"

	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
)

type statuslineProcessHandle struct {
	job *execution.WindowsProcessJob
}

func statuslineHardenCmd(cmd *exec.Cmd) *statuslineProcessHandle {
	execution.PrepareWindowsSuspendedProcess(cmd)
	job := execution.NewWindowsProcessJob(cmd)
	cmd.WaitDelay = statuslineTreeKillGrace
	cmd.Cancel = func() error {
		return job.Terminate()
	}
	return &statuslineProcessHandle{job: job}
}

func (h *statuslineProcessHandle) afterStart() {
	h.job.Attach(execution.WindowsJobOptions{KillOnJobClose: true})
}

func (h *statuslineProcessHandle) killOnFailure() {
	_ = h.job.Terminate()
}

func (h *statuslineProcessHandle) close() {
	_ = h.job.Terminate()
	h.job.Close()
}
