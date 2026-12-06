//go:build windows

package daemon

import "os"

func hardenSocketFile(string) error { return nil }

func hardenSocketFileRoot(*os.Root, string) error { return nil }
