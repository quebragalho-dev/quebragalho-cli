//go:build linux

package sandbox

import "os"

func detectWSL() WSLInfo {
	data, err := os.ReadFile("/proc/version")
	if err != nil {
		return WSLInfo{}
	}
	return parseWSL(string(data))
}
