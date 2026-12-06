package sandbox

import (
	"testing"
)

func TestWindowsDriveRootsFromBitmask(t *testing.T) {
	if roots := windowsDriveRootsFromBitmask(0); len(roots) != 0 {
		t.Fatalf("empty mask = %q, want no drives", roots)
	}
	roots := windowsDriveRootsFromBitmask(0b1011)
	want := []string{`A:\`, `B:\`, `D:\`}
	if len(roots) != len(want) {
		t.Fatalf("mask 0b1011 = %q, want %q", roots, want)
	}
	for i := range want {
		if roots[i] != want[i] {
			t.Fatalf("mask 0b1011 = %q, want %q", roots, want)
		}
	}
}

func TestIsFilesystemRootPath(t *testing.T) {
	for _, root := range []string{"/", `C:\`, `D:\`} {
		if !isFilesystemRootPath(root) {
			t.Errorf("isFilesystemRootPath(%q) = false, want true", root)
		}
	}
	for _, notRoot := range []string{"", ".", "/workspace", `C:\workspace`, `C:`} {
		if isFilesystemRootPath(notRoot) {
			t.Errorf("isFilesystemRootPath(%q) = true, want false", notRoot)
		}
	}
}
