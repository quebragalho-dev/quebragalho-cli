package sandbox

import (
	"path/filepath"
	"testing"
)

func TestAReadGrantIsReadableButNotWritable(t *testing.T) {
	scope, granted := grantOutsideDefaults(t)
	root, err := scope.AddRead(granted)
	if err != nil {
		t.Fatalf("AddRead: %v", err)
	}
	target := filepath.Join(root, "audit-me.go")

	if block := scope.validateRead(target); block != nil {
		t.Fatalf("a read grant did not allow READING %q: %v — the audit would fail 'outside the workspace'", target, block)
	}
	if block := scope.validate(target); block == nil {
		t.Fatalf("a read grant ALLOWED WRITING %q — a read grant escalated to write", target)
	}
}

func grantOutsideDefaults(t *testing.T) (*Scope, string) {
	t.Helper()
	workspace := resolvedFixturePath(t, t.TempDir())
	granted := resolvedFixturePath(t, t.TempDir())
	scope := &Scope{workspaceRoot: workspace}
	if scope.validate(filepath.Join(granted, "probe.txt")) == nil {
		t.Fatalf("%s is writable before any grant exists; the assertions below would prove nothing", granted)
	}
	return scope, granted
}
