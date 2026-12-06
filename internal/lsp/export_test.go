package lsp

import "os/exec"

func Available(path string) bool {
	cmd, ok := ServerFor(path)
	if !ok {
		return false
	}
	_, err := exec.LookPath(cmd[0])
	return err == nil
}
