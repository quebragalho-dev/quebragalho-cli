//go:build windows

package sandbox

import (
	"path/filepath"
	"testing"
)

// See PR #162: volume-root mishandling fails OPEN, so this pins both directions.
func TestScopeValidateHandlesVolumePathsOnWindows(t *testing.T) {
	workspace := t.TempDir()
	extra := t.TempDir()
	scope, err := NewScope(workspace, []string{extra})
	if err != nil {
		t.Fatalf("NewScope: %v", err)
	}

	if block := scope.validate(filepath.Join(extra, "ok.txt")); block != nil {
		t.Fatalf("validate(extra-root path) = %v, want nil", block)
	}
	if block := scope.validate(filepath.Join(workspace, "in.txt")); block != nil {
		t.Fatalf("validate(workspace path) = %v, want nil", block)
	}

	outside := outsideDefaultTempPath(workspace, "escape.txt")
	block := scope.validate(outside)
	if block == nil {
		t.Fatal("validate(outside all roots) = nil, want block (fail-open regression)")
	}
	if block.Code != BlockOutsideWorkspace {
		t.Fatalf("block.Code=%q want %q", block.Code, BlockOutsideWorkspace)
	}
}
