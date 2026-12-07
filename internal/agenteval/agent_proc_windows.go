//go:build windows

package agenteval

import (
	"os/exec"

	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
)

type agentProcessHandle struct {
	job *execution.WindowsProcessJob
}

func prepareAgentProcess(cmd *exec.Cmd) *agentProcessHandle {
	execution.PrepareWindowsSuspendedProcess(cmd)
	job := execution.NewWindowsProcessJob(cmd)
	cmd.WaitDelay = defaultAgentWaitDelay
	cmd.Cancel = func() error {
		return job.Terminate()
	}
	return &agentProcessHandle{job: job}
}

func (handle *agentProcessHandle) afterStart() {
	handle.job.Attach(execution.WindowsJobOptions{KillOnJobClose: true})
}

func (handle *agentProcessHandle) cleanup() {
	_ = handle.job.Terminate()
	handle.job.Close()
}
