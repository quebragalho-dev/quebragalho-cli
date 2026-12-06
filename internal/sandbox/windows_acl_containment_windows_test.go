//go:build windows

package sandbox

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const windowsACLTestDenySID = "S-1-5-32-546"

func makeACLJunction(t *testing.T, link, target string) {
	t.Helper()
	output, err := exec.Command("cmd.exe", "/c", "mklink", "/J", link, target).CombinedOutput()
	if err != nil {
		t.Skipf("mklink /J unavailable here: %v (%s)", err, output)
	}
}

func TestApplyWindowsACLRefusesACarveoutRedirectedByAJunction(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.MkdirAll(filepath.Join(outside, "hooks"), 0o700); err != nil {
		t.Fatal(err)
	}
	makeACLJunction(t, filepath.Join(root, ".git"), outside)

	carveout := filepath.Join(root, ".git", "hooks")
	group := windowsACLPathGroup{
		Path:   carveout,
		Anchor: root,
		Entries: []WindowsACLEntry{{
			Action:     WindowsACLDenyWrite,
			Path:       carveout,
			Capability: windowsACLTestDenySID,
			Anchor:     root,
		}},
	}

	_, applied, err := applyWindowsACLPathGroup(group)
	if applied {
		t.Error("applied a deny-write ACE through a junction, so an elevated setup rewrote the DACL of an object outside the workspace")
	}
	var containment windowsACLContainmentError
	if !errors.As(err, &containment) {
		t.Fatalf("err = %v, want a containment refusal", err)
	}
	if !strings.Contains(containment.Actual, "elsewhere") {
		t.Errorf("the refusal does not name where the target actually resolved: %v", containment)
	}
}

func TestApplyWindowsACLStillAppliesAnOrdinaryCarveout(t *testing.T) {
	root := t.TempDir()
	carveout := filepath.Join(root, ".git", "hooks")
	if err := os.MkdirAll(carveout, 0o700); err != nil {
		t.Fatal(err)
	}
	group := windowsACLPathGroup{
		Path:   carveout,
		Anchor: root,
		Entries: []WindowsACLEntry{{
			Action:     WindowsACLDenyWrite,
			Path:       carveout,
			Capability: windowsACLTestDenySID,
			Anchor:     root,
		}},
	}

	snapshot, applied, err := applyWindowsACLPathGroup(group)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if applied {
		t.Cleanup(func() {
			if err := rollbackWindowsACLSnapshots([]windowsACLSnapshot{snapshot}); err != nil {
				t.Errorf("rollback: %v", err)
			}
		})
	}
	if !applied {
		t.Fatal("an ordinary carveout inside the write root was not applied")
	}
	if snapshot.Path != carveout {
		t.Fatalf("snapshot path = %q, want %q", snapshot.Path, carveout)
	}
}

func TestApplyWindowsACLRefusesToMaterializeThroughAJunction(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	makeACLJunction(t, filepath.Join(root, ".git"), outside)

	carveout := filepath.Join(root, ".git", "hooks")
	if _, err := os.Lstat(filepath.Join(outside, "hooks")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("SETUP INVALID: the target already holds hooks: %v", err)
	}
	group := windowsACLPathGroup{
		Path:        carveout,
		Anchor:      root,
		Materialize: true,
		Entries: []WindowsACLEntry{{
			Action:      WindowsACLDenyRead,
			Path:        carveout,
			Capability:  windowsACLTestDenySID,
			Anchor:      root,
			Materialize: true,
		}},
	}

	if _, applied, err := applyWindowsACLPathGroup(group); applied || err == nil {
		t.Errorf("materialized through a junction: applied=%v err=%v", applied, err)
	}
	if _, err := os.Lstat(filepath.Join(outside, "hooks")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an elevated create landed outside the write root: %v", err)
	}
}

func TestApplyWindowsACLLeavesAnUnanchoredPathAlone(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.MkdirAll(filepath.Join(outside, "leaf"), 0o700); err != nil {
		t.Fatal(err)
	}
	makeACLJunction(t, filepath.Join(base, "link"), outside)

	named := filepath.Join(base, "link", "leaf")
	group := windowsACLPathGroup{
		Path: named,
		Entries: []WindowsACLEntry{{
			Action:     WindowsACLDenyWrite,
			Path:       named,
			Capability: windowsACLTestDenySID,
		}},
	}

	snapshot, applied, err := applyWindowsACLPathGroup(group)
	if err != nil {
		t.Fatalf("an operator-named path below a junction was refused: %v", err)
	}
	if applied {
		t.Cleanup(func() {
			if err := rollbackWindowsACLSnapshots([]windowsACLSnapshot{snapshot}); err != nil {
				t.Errorf("rollback: %v", err)
			}
		})
	}
	if !applied {
		t.Fatal("an operator-named path below a junction was not applied")
	}
}

func TestVerifyWindowsACLPathUnderAnchorRefusesAMissingTargetBehindAJunction(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	makeACLJunction(t, filepath.Join(root, ".git"), outside)

	carveout := filepath.Join(root, ".git", "hooks")
	if _, err := os.Lstat(carveout); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("SETUP INVALID: the carveout already exists, so nothing would be created: %v", err)
	}

	err := verifyWindowsACLPathUnderAnchor(root, carveout)
	var containment windowsACLContainmentError
	if !errors.As(err, &containment) {
		t.Fatalf("err = %v, want a containment refusal before anything is created", err)
	}

	ordinary := t.TempDir()
	if err := verifyWindowsACLPathUnderAnchor(ordinary, filepath.Join(ordinary, ".git", "hooks")); err != nil {
		t.Errorf("an ordinary missing carveout was refused: %v", err)
	}
	if err := verifyWindowsACLPathUnderAnchor("", carveout); err != nil {
		t.Errorf("an unanchored path was refused: %v", err)
	}
}
