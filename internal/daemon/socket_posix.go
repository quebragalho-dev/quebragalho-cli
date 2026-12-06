//go:build !windows

package daemon

import "os"

func hardenSocketFile(path string) error {
	return os.Chmod(path, 0o600)
}

func hardenSocketFileRoot(root *os.Root, name string) error {
	return root.Chmod(name, 0o600)
}
