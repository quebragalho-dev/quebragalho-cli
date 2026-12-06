package sandbox

import "strings"

type WSLInfo struct {
	IsWSL  bool
	IsWSL2 bool
	Kernel string
}

func parseWSL(procVersion string) WSLInfo {
	lower := strings.ToLower(procVersion)
	isWSL := strings.Contains(lower, "microsoft") || strings.Contains(lower, "wsl")
	info := WSLInfo{IsWSL: isWSL, Kernel: strings.TrimSpace(procVersion)}
	if isWSL {
		info.IsWSL2 = strings.Contains(lower, "microsoft") && !strings.Contains(lower, "wsl1")
	}
	return info
}
