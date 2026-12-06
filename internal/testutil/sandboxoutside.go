package testutil

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TempDirOutsideDefaultTemp(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(".", ".qg-sandbox-outside-")
	if err != nil {
		t.Fatalf("MkdirTemp outside default temp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	abs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatalf("Abs(%q): %v", dir, err)
	}
	resolved := filepath.Clean(abs)
	if eval, err := filepath.EvalSymlinks(abs); err == nil {
		resolved = eval
	}
	if root, ok := enclosingTempRoot(resolved); ok {
		t.Skipf("qg: checkout %q is under the default temp write root %q: the sandbox grants writes there by default, so boundary tests are vacuous; rerun from a checkout outside the temp tree", resolved, root)
	}
	return resolved
}

func enclosingTempRoot(path string) (string, bool) {
	resolved := path
	if eval, err := filepath.EvalSymlinks(path); err == nil {
		resolved = eval
	}
	for _, root := range defaultTempWriteRoots() {
		if pathWithinRoot(root, resolved) {
			return root, true
		}
	}
	return "", false
}

func defaultTempWriteRoots() []string {
	var candidates []string
	if runtime.GOOS == "windows" {
		for _, key := range []string{"TEMP", "TMP"} {
			if root := strings.TrimSpace(os.Getenv(key)); root != "" {
				candidates = append(candidates, root)
			}
		}
	} else {
		candidates = append(candidates, "/tmp")
		if tmpdir := strings.TrimSpace(os.Getenv("TMPDIR")); tmpdir != "" {
			candidates = append(candidates, tmpdir)
		}
	}
	var roots []string
	for _, candidate := range candidates {
		resolved := resolveTempRoot(candidate)
		if resolved == "" {
			continue
		}
		roots = append(roots, resolved)
	}
	return roots
}

func resolveTempRoot(candidate string) string {
	trimmed := strings.TrimSpace(candidate)
	if trimmed == "" {
		return ""
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, "~"+string(filepath.Separator)) {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		trimmed = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(trimmed[1:], "/"), string(filepath.Separator)))
	}
	absolute, err := filepath.Abs(trimmed)
	if err != nil {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return ""
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return ""
	}
	if filepath.Dir(resolved) == resolved {
		return ""
	}
	return resolved
}

func pathWithinRoot(root string, candidate string) bool {
	if root == "" {
		return false
	}
	relative, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative))
}
