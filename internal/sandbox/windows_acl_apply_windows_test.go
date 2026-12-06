//go:build windows

package sandbox

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// See #728.
func TestApplyWindowsACLPathGroupHandleBasedRoundTrip(t *testing.T) {
	dir := t.TempDir()
	group := windowsACLPathGroup{
		Path: dir,
		Entries: []WindowsACLEntry{{
			Action:     WindowsACLAllowWrite,
			Path:       dir,
			Capability: "S-1-1-0",
		}},
	}

	snapshot, applied, err := applyWindowsACLPathGroup(group)
	if err != nil {
		t.Fatalf("applyWindowsACLPathGroup: %v", err)
	}
	if !applied {
		t.Fatal("applied = false, want true for an existing directory target")
	}
	if snapshot.Path != dir || snapshot.Materialized {
		t.Fatalf("snapshot = %#v, want Path=%q Materialized=false", snapshot, dir)
	}
	if snapshot.Descriptor == nil {
		t.Fatal("snapshot has no captured descriptor to roll back to")
	}
	if err := rollbackWindowsACLSnapshots([]windowsACLSnapshot{snapshot}); err != nil {
		t.Fatalf("rollbackWindowsACLSnapshots: %v", err)
	}
}

func dirDeniesReadSID(t *testing.T, path, wantSID string) bool {
	t.Helper()
	want, err := windows.StringToSid(wantSID)
	if err != nil {
		t.Fatalf("StringToSid %q: %v", wantSID, err)
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo %s: %v", path, err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatalf("DACL %s: %v", path, err)
	}
	if dacl == nil {
		return false
	}
	_, readMask, err := windowsACLAccess(WindowsACLDenyRead)
	if err != nil {
		t.Fatalf("windowsACLAccess DenyRead: %v", err)
	}
	for index := uint16(0); index < dacl.AceCount; index++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(index), &ace); err != nil {
			t.Fatalf("GetAce %d of %s: %v", index, path, err)
		}
		if ace.Header.AceType != windows.ACCESS_DENIED_ACE_TYPE && ace.Header.AceType != windowsAccessDeniedObjectAceType {
			continue
		}
		sid, ok := windowsAceSID(ace)
		if !ok || !sid.Equals(want) {
			continue
		}
		if ace.Mask&readMask == readMask && !windowsIsExperimentalWriteDenyMask(ace.Mask) {
			return true
		}
	}
	return false
}

func TestApplyWindowsACLPathGroupMaterializes(t *testing.T) {
	target := filepath.Join(t.TempDir(), "created")
	group := windowsACLPathGroup{
		Path:        target,
		Materialize: true,
		Entries: []WindowsACLEntry{{
			Action:      WindowsACLDenyRead,
			Path:        target,
			Capability:  "S-1-1-0",
			Materialize: true,
		}},
	}

	snapshot, applied, err := applyWindowsACLPathGroup(group)
	if err != nil {
		t.Fatalf("applyWindowsACLPathGroup: %v", err)
	}
	if !applied || !snapshot.Materialized {
		t.Fatalf("applied=%v materialized=%v, want both true", applied, snapshot.Materialized)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("materialized target not created: %v", err)
	}
	if err := rollbackWindowsACLSnapshots([]windowsACLSnapshot{snapshot}); err != nil {
		t.Fatalf("rollbackWindowsACLSnapshots: %v", err)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("materialized target still present after rollback: stat err = %v", err)
	}
}

// See #728.
func TestOpenWindowsACLTargetRejectsReparsePoint(t *testing.T) {
	realDir := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, realDir).CombinedOutput(); err != nil {
		if serr := os.Symlink(realDir, link); serr != nil {
			t.Skipf("cannot create a reparse point (junction: %v %q; symlink: %v)", err, strings.TrimSpace(string(out)), serr)
		}
	}
	handle, _, err := openWindowsACLTarget(link)
	if err == nil {
		_ = windows.CloseHandle(handle)
		t.Fatal("openWindowsACLTarget followed a reparse point, want rejection")
	}
	if !strings.Contains(err.Error(), "reparse-point") {
		t.Fatalf("openWindowsACLTarget(symlink) err = %v, want a reparse-point rejection", err)
	}
}

func TestOpenWindowsACLTargetMissingIsNotExist(t *testing.T) {
	_, _, err := openWindowsACLTarget(filepath.Join(t.TempDir(), "does-not-exist"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("openWindowsACLTarget(missing) err = %v, want os.ErrNotExist", err)
	}
}

func TestOpenWindowsACLTargetReportsIsDir(t *testing.T) {
	dir := t.TempDir()
	handle, isDir, err := openWindowsACLTarget(dir)
	if err != nil {
		t.Fatalf("openWindowsACLTarget(dir): %v", err)
	}
	_ = windows.CloseHandle(handle)
	if !isDir {
		t.Fatal("isDir = false for a directory target, want true")
	}

	file := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	handle, isDir, err = openWindowsACLTarget(file)
	if err != nil {
		t.Fatalf("openWindowsACLTarget(file): %v", err)
	}
	_ = windows.CloseHandle(handle)
	if isDir {
		t.Fatal("isDir = true for a regular file, want false")
	}
}

func TestWindowsACLDenyWriteMigratesLegacySynchronizeMask(t *testing.T) {
	dir := t.TempDir()
	childDir := filepath.Join(dir, "sub")
	if err := os.Mkdir(childDir, 0o755); err != nil {
		t.Fatalf("mkdir childDir: %v", err)
	}
	childFile := filepath.Join(childDir, "child.txt")
	if err := os.WriteFile(childFile, []byte("data"), 0o644); err != nil {
		t.Fatalf("write childFile: %v", err)
	}

	caps, err := LoadOrCreateWindowsCapabilitySIDs(t.TempDir())
	if err != nil {
		t.Fatalf("LoadOrCreateWindowsCapabilitySIDs: %v", err)
	}
	sidStr := caps.ReadOnly
	sid, err := windows.StringToSid(sidStr)
	if err != nil {
		t.Fatalf("StringToSid: %v", err)
	}

	legacyWriteMask := (windows.FILE_GENERIC_WRITE | windows.DELETE | windowsFileDeleteChild | windows.WRITE_DAC | windows.WRITE_OWNER | windows.SYNCHRONIZE)
	_, readMask, err := windowsACLAccess(WindowsACLDenyRead)
	if err != nil {
		t.Fatalf("windowsACLAccess DenyRead: %v", err)
	}
	seedEntries := []windows.EXPLICIT_ACCESS{
		{
			AccessPermissions: legacyWriteMask,
			AccessMode:        windows.DENY_ACCESS,
			Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_GROUP,
				TrusteeValue: windows.TrusteeValueFromSID(sid),
			},
		},
		{
			AccessPermissions: readMask,
			AccessMode:        windows.DENY_ACCESS,
			Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_GROUP,
				TrusteeValue: windows.TrusteeValueFromSID(sid),
			},
		},
	}
	handle, _, err := openWindowsACLTarget(dir)
	if err != nil {
		t.Fatalf("openWindowsACLTarget: %v", err)
	}
	seededDACL, err := windows.ACLFromEntries(seedEntries, nil)
	if err != nil {
		_ = windows.CloseHandle(handle)
		t.Fatalf("ACLFromEntries: %v", err)
	}
	if err := windows.SetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, seededDACL, nil); err != nil {
		_ = windows.CloseHandle(handle)
		t.Fatalf("SetSecurityInfo: %v", err)
	}
	_ = windows.CloseHandle(handle)

	plan := WindowsACLPlan{
		Entries: []WindowsACLEntry{{
			Action:     WindowsACLDenyWrite,
			Path:       dir,
			Capability: sidStr,
		}},
	}
	rollback, err := applyWindowsACLPlan(plan)
	if err != nil {
		t.Fatalf("applyWindowsACLPlan: %v", err)
	}
	t.Cleanup(func() { _ = rollback() })

	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo: %v", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatalf("DACL: %v", err)
	}

	var hasNarrowWriteDeny, hasSynchronizeDeny, hasReadDeny bool
	_, narrowWriteMask, err := windowsACLAccess(WindowsACLDenyWrite)
	if err != nil {
		t.Fatalf("windowsACLAccess: %v", err)
	}
	for i := uint16(0); i < dacl.AceCount; i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(i), &ace); err != nil {
			t.Fatalf("GetAce: %v", err)
		}
		if ace.Header.AceType != windows.ACCESS_DENIED_ACE_TYPE && ace.Header.AceType != windowsAccessDeniedObjectAceType {
			continue
		}
		aceSID, ok := windowsAceSID(ace)
		if !ok || !aceSID.Equals(sid) {
			continue
		}
		if ace.Mask&windows.SYNCHRONIZE != 0 && windowsIsExperimentalWriteDenyMask(ace.Mask) {
			hasSynchronizeDeny = true
		}
		if ace.Mask&narrowWriteMask == narrowWriteMask {
			hasNarrowWriteDeny = true
		}
		if ace.Mask&readMask == readMask && !windowsIsExperimentalWriteDenyMask(ace.Mask) {
			hasReadDeny = true
		}
	}

	if hasSynchronizeDeny {
		t.Fatal("resulting DACL still denies SYNCHRONIZE for trustee; migration failed to narrow mask")
	}
	if !hasNarrowWriteDeny {
		t.Fatal("resulting DACL is missing narrow DenyWrite ACE")
	}
	if !hasReadDeny {
		t.Fatal("resulting DACL lost co-resident DenyRead ACE during migration")
	}

	if entries, err := os.ReadDir(dir); err != nil || len(entries) == 0 {
		t.Fatalf("os.ReadDir failed on migrated directory: entries=%v, err=%v", entries, err)
	}

	if _, err := applyWindowsACLPlan(plan); err != nil {
		t.Fatalf("second applyWindowsACLPlan failed: %v", err)
	}
	sd2, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo 2: %v", err)
	}
	dacl2, _, err := sd2.DACL()
	if err != nil {
		t.Fatalf("DACL 2: %v", err)
	}
	if dacl2.AceCount != dacl.AceCount {
		t.Fatalf("second apply changed ACE count: %d vs %d", dacl2.AceCount, dacl.AceCount)
	}
}

func TestWindowsACLDenyWriteMigratesLegacyNoInherit(t *testing.T) {
	dir := t.TempDir()
	childDir := filepath.Join(dir, "sub")
	if err := os.Mkdir(childDir, 0o755); err != nil {
		t.Fatalf("mkdir childDir: %v", err)
	}
	childFile := filepath.Join(childDir, "child.txt")
	if err := os.WriteFile(childFile, []byte("data"), 0o644); err != nil {
		t.Fatalf("write childFile: %v", err)
	}

	caps, err := LoadOrCreateWindowsCapabilitySIDs(t.TempDir())
	if err != nil {
		t.Fatalf("LoadOrCreateWindowsCapabilitySIDs: %v", err)
	}
	sidStr := caps.ReadOnly
	sid, err := windows.StringToSid(sidStr)
	if err != nil {
		t.Fatalf("StringToSid: %v", err)
	}

	legacyWriteMask := (windows.FILE_GENERIC_WRITE | windows.DELETE | windowsFileDeleteChild | windows.WRITE_DAC | windows.WRITE_OWNER | windows.SYNCHRONIZE)
	seedEntries := []windows.EXPLICIT_ACCESS{
		{
			AccessPermissions: legacyWriteMask,
			AccessMode:        windows.DENY_ACCESS,
			Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_GROUP,
				TrusteeValue: windows.TrusteeValueFromSID(sid),
			},
		},
	}
	handle, _, err := openWindowsACLTarget(dir)
	if err != nil {
		t.Fatalf("openWindowsACLTarget: %v", err)
	}
	seededDACL, err := windows.ACLFromEntries(seedEntries, nil)
	if err != nil {
		_ = windows.CloseHandle(handle)
		t.Fatalf("ACLFromEntries: %v", err)
	}
	if err := windows.SetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, seededDACL, nil); err != nil {
		_ = windows.CloseHandle(handle)
		t.Fatalf("SetSecurityInfo: %v", err)
	}
	_ = windows.CloseHandle(handle)

	plan := WindowsACLPlan{
		Entries: []WindowsACLEntry{{
			Action:     WindowsACLDenyWrite,
			Path:       dir,
			Capability: sidStr,
			NoInherit:  true,
		}},
	}
	rollback, err := applyWindowsACLPlan(plan)
	if err != nil {
		t.Fatalf("applyWindowsACLPlan: %v", err)
	}
	t.Cleanup(func() { _ = rollback() })

	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo: %v", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatalf("DACL: %v", err)
	}

	const inheritFlags = windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE | windows.INHERIT_ONLY_ACE
	for i := uint16(0); i < dacl.AceCount; i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(i), &ace); err != nil {
			t.Fatalf("GetAce: %v", err)
		}
		if ace.Header.AceType != windows.ACCESS_DENIED_ACE_TYPE && ace.Header.AceType != windowsAccessDeniedObjectAceType {
			continue
		}
		aceSID, ok := windowsAceSID(ace)
		if !ok || !aceSID.Equals(sid) {
			continue
		}
		if ace.Header.AceFlags&inheritFlags != 0 {
			t.Fatalf("migrated ACE for NoInherit entry retained inheritance flags: 0x%x", ace.Header.AceFlags)
		}
	}
}

func TestWindowsACLDenyWriteMigratesCombinedLegacyReadWriteDeny(t *testing.T) {
	dir := t.TempDir()
	probeFile := filepath.Join(dir, "probe.txt")
	if err := os.WriteFile(probeFile, []byte("content"), 0o644); err != nil {
		t.Fatalf("write probeFile: %v", err)
	}

	caps, err := LoadOrCreateWindowsCapabilitySIDs(t.TempDir())
	if err != nil {
		t.Fatalf("LoadOrCreateWindowsCapabilitySIDs: %v", err)
	}
	sidStr := caps.ReadOnly
	sid, err := windows.StringToSid(sidStr)
	if err != nil {
		t.Fatalf("StringToSid: %v", err)
	}

	_, readMask, err := windowsACLAccess(WindowsACLDenyRead)
	if err != nil {
		t.Fatalf("windowsACLAccess DenyRead: %v", err)
	}
	_, narrowWriteMask, err := windowsACLAccess(WindowsACLDenyWrite)
	if err != nil {
		t.Fatalf("windowsACLAccess DenyWrite: %v", err)
	}

	legacyWriteMask := windows.FILE_GENERIC_WRITE | windows.DELETE | windowsFileDeleteChild | windows.WRITE_DAC | windows.WRITE_OWNER | windows.SYNCHRONIZE
	combinedMask := readMask | legacyWriteMask
	seedEntries := []windows.EXPLICIT_ACCESS{
		{
			AccessPermissions: combinedMask,
			AccessMode:        windows.DENY_ACCESS,
			Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_GROUP,
				TrusteeValue: windows.TrusteeValueFromSID(sid),
			},
		},
	}
	handle, _, err := openWindowsACLTarget(dir)
	if err != nil {
		t.Fatalf("openWindowsACLTarget: %v", err)
	}
	seededDACL, err := windows.ACLFromEntries(seedEntries, nil)
	if err != nil {
		_ = windows.CloseHandle(handle)
		t.Fatalf("ACLFromEntries: %v", err)
	}
	if err := windows.SetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, seededDACL, nil); err != nil {
		_ = windows.CloseHandle(handle)
		t.Fatalf("SetSecurityInfo: %v", err)
	}
	_ = windows.CloseHandle(handle)

	plan := WindowsACLPlan{
		Entries: []WindowsACLEntry{{
			Action:     WindowsACLDenyWrite,
			Path:       dir,
			Capability: sidStr,
		}},
	}
	rollback, err := applyWindowsACLPlan(plan)
	if err != nil {
		t.Fatalf("applyWindowsACLPlan: %v", err)
	}
	t.Cleanup(func() { _ = rollback() })

	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo: %v", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatalf("DACL: %v", err)
	}

	foundCombinedMigrated := false
	for i := uint16(0); i < dacl.AceCount; i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(i), &ace); err != nil {
			t.Fatalf("GetAce: %v", err)
		}
		if ace.Header.AceType != windows.ACCESS_DENIED_ACE_TYPE && ace.Header.AceType != windowsAccessDeniedObjectAceType {
			continue
		}
		aceSID, ok := windowsAceSID(ace)
		if !ok || !aceSID.Equals(sid) {
			continue
		}
		if ace.Mask&readMask == readMask && ace.Mask&narrowWriteMask == narrowWriteMask {
			foundCombinedMigrated = true
		}
	}

	if !foundCombinedMigrated {
		t.Fatal("resulting DACL lost DenyRead bits or failed to narrow DenyWrite in combined ACE")
	}

	if !dirDeniesReadSID(t, dir, sidStr) {
		t.Fatal("dirDeniesReadSID failed to recognize DenyRead on migrated combined ACE")
	}

	if _, err := applyWindowsACLPlan(plan); err != nil {
		t.Fatalf("second applyWindowsACLPlan failed: %v", err)
	}
	sd2, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo 2: %v", err)
	}
	dacl2, _, err := sd2.DACL()
	if err != nil {
		t.Fatalf("DACL 2: %v", err)
	}
	if dacl2.AceCount != dacl.AceCount {
		t.Fatalf("second apply changed ACE count: %d vs %d", dacl2.AceCount, dacl.AceCount)
	}
}

func dirDeniesWriteSID(t *testing.T, path, wantSID string) bool {
	t.Helper()
	want, err := windows.StringToSid(wantSID)
	if err != nil {
		t.Fatalf("StringToSid %q: %v", wantSID, err)
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo %s: %v", path, err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatalf("DACL %s: %v", path, err)
	}
	if dacl == nil {
		return false
	}
	_, writeMask, err := windowsACLAccess(WindowsACLDenyWrite)
	if err != nil {
		t.Fatalf("windowsACLAccess DenyWrite: %v", err)
	}
	for index := uint16(0); index < dacl.AceCount; index++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(index), &ace); err != nil {
			t.Fatalf("GetAce %d of %s: %v", index, path, err)
		}
		if ace.Header.AceType != windows.ACCESS_DENIED_ACE_TYPE && ace.Header.AceType != windowsAccessDeniedObjectAceType {
			continue
		}
		sid, ok := windowsAceSID(ace)
		if !ok || !sid.Equals(want) {
			continue
		}
		if ace.Mask&writeMask != writeMask {
			continue
		}
		if ace.Header.AceFlags&(windows.OBJECT_INHERIT_ACE|windows.CONTAINER_INHERIT_ACE) != windows.OBJECT_INHERIT_ACE|windows.CONTAINER_INHERIT_ACE {
			t.Fatalf("deny-write ACE on %s is not inheritable (flags %#x): children created later would escape the deny", path, ace.Header.AceFlags)
		}
		return true
	}
	return false
}

func TestWindowsApplyDeniesWriteToMissingProtectedMetadataDirs(t *testing.T) {
	home := t.TempDir()
	workspace := t.TempDir()
	plan, err := BuildWindowsACLPlan(WindowsSandboxCommandConfig{
		SandboxHome:    home,
		WorkspaceRoots: []string{workspace},
		PermissionProfile: PermissionProfile{
			FileSystem: FileSystemPolicy{
				Kind: FileSystemRestricted,
				WriteRoots: []WritableRoot{{
					Root:                   workspace,
					ProtectedMetadataNames: []string{".qg", ".agents"},
				}},
			},
			Network: NetworkPolicy{Mode: NetworkDeny},
		},
	})
	if err != nil {
		t.Fatalf("BuildWindowsACLPlan: %v", err)
	}
	sid, err := WindowsWorkspaceCapabilitySID(home, workspace)
	if err != nil {
		t.Fatalf("WindowsWorkspaceCapabilitySID: %v", err)
	}
	rollback, err := applyWindowsACLPlan(plan)
	if err != nil {
		t.Fatalf("applyWindowsACLPlan: %v", err)
	}
	t.Cleanup(func() { _ = rollback() })
	for _, name := range []string{".qg", ".agents"} {
		dir := filepath.Join(workspace, name)
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Fatalf("protected metadata dir %s was not materialized: %v", dir, err)
		}
		if !dirDeniesWriteSID(t, dir, sid) {
			t.Errorf("materialized %s carries no inheritable deny-write ACE for the workspace capability SID: an isolated command could write inside it", dir)
		}
	}
}

func TestWindowsApplyKeepsDenyOnExistingProtectedMetadataDir(t *testing.T) {
	home := t.TempDir()
	workspace := t.TempDir()
	existing := filepath.Join(workspace, ".qg")
	if err := os.Mkdir(existing, 0o700); err != nil {
		t.Fatalf("mkdir .qg: %v", err)
	}
	sentinel := filepath.Join(workspace, "sentinel.txt")
	if err := os.WriteFile(sentinel, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write sentinel: %v", err)
	}
	plan, err := BuildWindowsACLPlan(WindowsSandboxCommandConfig{
		SandboxHome:    home,
		WorkspaceRoots: []string{workspace},
		PermissionProfile: PermissionProfile{
			FileSystem: FileSystemPolicy{
				Kind: FileSystemRestricted,
				WriteRoots: []WritableRoot{{
					Root:                   workspace,
					ProtectedMetadataNames: []string{".qg"},
				}},
			},
			Network: NetworkPolicy{Mode: NetworkDeny},
		},
	})
	if err != nil {
		t.Fatalf("BuildWindowsACLPlan: %v", err)
	}
	sid, err := WindowsWorkspaceCapabilitySID(home, workspace)
	if err != nil {
		t.Fatalf("WindowsWorkspaceCapabilitySID: %v", err)
	}
	rollback, err := applyWindowsACLPlan(plan)
	if err != nil {
		t.Fatalf("applyWindowsACLPlan: %v", err)
	}
	defer func() { _ = rollback() }()
	if !dirDeniesWriteSID(t, existing, sid) {
		t.Fatalf("existing .qg carries no deny-write ACE for the workspace capability SID")
	}
	if err := rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if _, err := os.Stat(existing); err != nil {
		t.Errorf("rollback removed a pre-existing .qg directory: %v", err)
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Errorf("rollback disturbed the workspace: %v", err)
	}
}

func TestApplyWindowsACLPathGroupNoPropagateExistingSkipsPreExistingDescendants(t *testing.T) {
	dir := t.TempDir()
	preDir := filepath.Join(dir, "preexisting")
	if err := os.MkdirAll(preDir, 0o755); err != nil {
		t.Fatal(err)
	}
	preFile := filepath.Join(preDir, "host-file.txt")
	if err := os.WriteFile(preFile, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}

	beforeDesc, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("read initial descriptor: %v", err)
	}
	beforeCtrl, _, err := beforeDesc.Control()
	if err != nil {
		t.Fatalf("read initial control bits: %v", err)
	}

	sid := randomWindowsCapabilitySID()
	group := windowsACLPathGroup{
		Path:                dir,
		NoPropagateExisting: true,
		Entries: []WindowsACLEntry{
			{Action: WindowsACLAllowWrite, Path: dir, Capability: sid, NoPropagateExisting: true},
			{Action: WindowsACLAllowRead, Path: dir, Capability: sid, NoPropagateExisting: true},
		},
	}
	snapshot, applied, err := applyWindowsACLPathGroup(group)
	if err != nil || !applied {
		t.Fatalf("applyWindowsACLPathGroup: applied=%v err=%v", applied, err)
	}
	t.Cleanup(func() { _ = rollbackWindowsACLSnapshots([]windowsACLSnapshot{snapshot}) })

	if !snapshot.NoPropagateExisting {
		t.Fatal("snapshot.NoPropagateExisting = false, want true")
	}

	afterDesc, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("read updated descriptor: %v", err)
	}
	afterCtrl, _, err := afterDesc.Control()
	if err != nil {
		t.Fatalf("read updated control bits: %v", err)
	}
	const preserveMask = windows.SE_DACL_PROTECTED | windows.SE_DACL_AUTO_INHERITED
	if beforeCtrl&preserveMask != afterCtrl&preserveMask {
		t.Fatalf("DACL control bits changed: before=0x%04x after=0x%04x", beforeCtrl, afterCtrl)
	}

	if granted, err := windowsDACLGrantsWriteSID(dir, sid); err != nil || !granted {
		t.Fatalf("dir grant = %v, err = %v; want true", granted, err)
	}
	if granted, err := windowsDACLGrantsWriteSID(preFile, sid); err != nil || granted {
		t.Fatalf("pre-existing file grant = %v, err = %v; want false (must not propagate to existing descendants)", granted, err)
	}

	newFile := filepath.Join(dir, "created.txt")
	if err := os.WriteFile(newFile, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if granted, err := windowsDACLGrantsWriteSID(newFile, sid); err != nil || !granted {
		t.Fatalf("new file grant = %v, err = %v; want true (NTFS must inherit OI|CI)", granted, err)
	}

	nestedFile := filepath.Join(dir, "newsub", "nested.txt")
	if err := os.MkdirAll(filepath.Dir(nestedFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nestedFile, []byte("nested"), 0o644); err != nil {
		t.Fatal(err)
	}
	if granted, err := windowsDACLGrantsWriteSID(nestedFile, sid); err != nil || !granted {
		t.Fatalf("nested new file grant = %v, err = %v; want true", granted, err)
	}

	token, err := createWindowsRestrictedTokenForCapabilitySIDs([]string{sid}, true)
	if err != nil {
		t.Fatalf("create restricted token: %v", err)
	}
	defer token.Close()
	probeFile := filepath.Join(dir, "sandbox-created.txt")
	childEnv := map[string]string{
		"SystemRoot": os.Getenv("SystemRoot"),
		"PATH":       os.Getenv("PATH"),
		"TEMP":       dir,
		"TMP":        dir,
	}
	code, err := runWindowsCommandAsUser(token, WindowsSandboxCommandConfig{
		CommandCWD: dir,
		Env:        childEnv,
		Command:    []string{"cmd.exe", "/d", "/c", fmt.Sprintf(`echo ok > "%s" && type "%s" >nul && del "%s"`, probeFile, probeFile, probeFile)},
	})
	if err != nil || code != 0 {
		t.Fatalf("restricted token create/write/delete in NoPropagateExisting dir: code=%d err=%v, want 0", code, err)
	}
	denyCode, err := runWindowsCommandAsUser(token, WindowsSandboxCommandConfig{
		CommandCWD: dir,
		Env:        childEnv,
		Command:    []string{"cmd.exe", "/d", "/c", fmt.Sprintf(`(echo clobber > "%s") 2>nul`, preFile)},
	})
	if err != nil {
		t.Fatalf("restricted token pre-existing file write probe error: %v", err)
	}
	if denyCode == 0 {
		t.Fatal("restricted token unexpectedly overwrote pre-existing file outside propagation scope")
	}

	if err := rollbackWindowsACLSnapshots([]windowsACLSnapshot{snapshot}); err != nil {
		t.Fatalf("rollbackWindowsACLSnapshots: %v", err)
	}
	if granted, err := windowsDACLGrantsWriteSID(dir, sid); err != nil || granted {
		t.Fatalf("dir grant after rollback = %v, err = %v; want false", granted, err)
	}
}

func TestGroupWindowsACLPlanByPathMixedNoPropagateFailsSafe(t *testing.T) {
	plan := WindowsACLPlan{
		Entries: []WindowsACLEntry{
			{Action: WindowsACLAllowWrite, Path: `C:\shared`, Capability: "S-1-5-21-1-2-3-4", NoPropagateExisting: true},
			{Action: WindowsACLDenyWrite, Path: `C:\shared`, Capability: "S-1-5-21-5-6-7-8", NoPropagateExisting: false},
		},
	}
	groups := groupWindowsACLPlanByPath(plan)
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want 1", len(groups))
	}
	if groups[0].NoPropagateExisting {
		t.Fatal("mixed group set NoPropagateExisting=true, want false")
	}
}

func TestApplyWindowsACLPathGroupSkipsRewriteWhenDACLUnchanged(t *testing.T) {
	dir := t.TempDir()
	group := windowsACLPathGroup{
		Path: dir,
		Entries: []WindowsACLEntry{{
			Action:     WindowsACLAllowWrite,
			Path:       dir,
			Capability: "S-1-1-0",
		}},
	}
	snapshot, applied, err := applyWindowsACLPathGroup(group)
	if err != nil || !applied {
		t.Fatalf("first apply: applied=%v err=%v, want applied=true", applied, err)
	}
	t.Cleanup(func() { _ = rollbackWindowsACLSnapshots([]windowsACLSnapshot{snapshot}) })

	if _, applied, err := applyWindowsACLPathGroup(group); err != nil || applied {
		t.Fatalf("second apply: applied=%v err=%v, want applied=false", applied, err)
	}

	changed := group
	changed.Entries = []WindowsACLEntry{{Action: WindowsACLAllowWrite, Path: dir, Capability: "S-1-5-32-545"}}
	snapshot2, applied, err := applyWindowsACLPathGroup(changed)
	if err != nil || !applied {
		t.Fatalf("changed apply: applied=%v err=%v, want applied=true", applied, err)
	}
	t.Cleanup(func() { _ = rollbackWindowsACLSnapshots([]windowsACLSnapshot{snapshot2}) })
}
