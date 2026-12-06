package sandbox

import (
	"path/filepath"
	"strings"
)

func windowsDriveRootsFromBitmask(mask uint32) []string {
	var out []string
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) != 0 {
			out = append(out, string(rune('A'+i))+`:\`)
		}
	}
	return out
}

func policyFilesystemReadRootsForGOOS(targetGOOS string) []string {
	if targetGOOS == "windows" {
		if drives := windowsLogicalDriveRoots(); len(drives) > 0 {
			return drives
		}
		return []string{`\`}
	}
	return []string{profileRootPath()}
}

func isFilesystemRootPath(path string) bool {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" || trimmed == "." {
		return false
	}
	if len(trimmed) == 2 && trimmed[1] == ':' && isASCIIDriveLetter(trimmed[0]) {
		return false
	}
	clean := filepath.Clean(trimmed)
	if filepath.Dir(clean) == clean {
		return true
	}
	return len(clean) == 3 && isASCIIDriveLetter(clean[0]) && clean[1] == ':' && (clean[2] == '\\' || clean[2] == '/')
}

func isASCIIDriveLetter(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}
