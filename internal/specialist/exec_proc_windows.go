//go:build windows

package specialist

import (
	"os/exec"
	"time"
)

var specialistWaitDelay = 2 * time.Second

func hardenSpecialistChild(command *exec.Cmd) {
	command.WaitDelay = specialistWaitDelay
}
