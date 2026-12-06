package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
	"github.com/quebragalho-dev/quebragalho-cli/internal/secrets"
)

const spillRetention = 7 * 24 * time.Hour

func spillRootPath() string {
	name := "qg-tool-output"
	if uid := os.Getuid(); uid >= 0 {
		name = fmt.Sprintf("qg-tool-output-%d", uid)
	}
	return filepath.Join(os.TempDir(), name)
}

func resolveSpillReadPath(requestedPath string) (string, bool) {
	if requestedPath == "" || !filepath.IsAbs(requestedPath) {
		return "", false
	}
	root := spillRootPath()
	cleaned := filepath.Clean(requestedPath)
	if cleaned == root || !strings.HasPrefix(cleaned, root+string(filepath.Separator)) {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(cleaned)
	if err != nil {
		return "", false
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false
	}
	if !strings.HasPrefix(resolved, resolvedRoot+string(filepath.Separator)) {
		return "", false
	}
	return resolved, true
}

func spillDir() (string, error) {
	dir := spillRootPath()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("spill path %s is not a directory", dir)
	}
	if err := checkSpillDirOwner(info); err != nil {
		return "", err
	}
	return dir, nil
}

func spillTruncatedOutput(toolName, output string) string {
	return spillRedactedOutput(toolName, redaction.RedactString(output, redaction.Options{}))
}

func spillRedactedOutput(toolName, output string) string {
	dir, err := spillDir()
	if err != nil {
		return ""
	}
	sweepSpillDir(dir)
	prefix := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '-'
	}, toolName)
	file, err := os.CreateTemp(dir, prefix+"-*.txt")
	if err != nil {
		return ""
	}
	defer file.Close()
	scrubbed, _ := secrets.Redact(output)
	if _, err := file.WriteString(scrubbed); err != nil {
		_ = os.Remove(file.Name())
		return ""
	}
	return file.Name()
}

func sweepSpillDir(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-spillRetention)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}
