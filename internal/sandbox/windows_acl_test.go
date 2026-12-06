package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildWindowsACLPlanForWorkspaceWriteProfile(t *testing.T) {
	home := t.TempDir()
	config := WindowsSandboxCommandConfig{
		SandboxHome:    home,
		WorkspaceRoots: []string{`C:\workspace`},
		SandboxLevel:   WindowsSandboxLevelRestrictedToken,
		PermissionProfile: PermissionProfile{
			FileSystem: FileSystemPolicy{
				Kind: FileSystemRestricted,
				WriteRoots: []WritableRoot{
					{
						Root:                   `C:\workspace`,
						ReadOnlySubpaths:       []string{`C:\workspace\vendor`},
						ProtectedMetadataNames: []string{".git", ".qg"},
					},
					{Root: `D:\cache`},
				},
				DenyRead:  []string{`C:\workspace\secret-read`},
				DenyWrite: []string{`C:\workspace\secret-write`},
			},
			Network: NetworkPolicy{Mode: NetworkDeny},
		},
	}

	plan, err := BuildWindowsACLPlan(config)
	if err != nil {
		t.Fatalf("BuildWindowsACLPlan: %v", err)
	}
	workspaceSID, err := WindowsWorkspaceCapabilitySID(home, `c:/workspace`)
	if err != nil {
		t.Fatalf("WindowsWorkspaceCapabilitySID: %v", err)
	}
	cacheSID, err := WindowsWritableRootCapabilitySID(home, `d:/cache`)
	if err != nil {
		t.Fatalf("WindowsWritableRootCapabilitySID: %v", err)
	}

	assertWindowsACLEntry(t, plan, WindowsACLAllowWrite, `C:\workspace`, workspaceSID, false)
	assertWindowsACLEntry(t, plan, WindowsACLAllowWrite, `D:\cache`, cacheSID, false)
	assertWindowsACLEntry(t, plan, WindowsACLDenyWrite, `C:\workspace\vendor`, workspaceSID, false)
	assertWindowsACLEntry(t, plan, WindowsACLDenyWrite, `C:\workspace\.git`, workspaceSID, false)
	assertWindowsACLEntry(t, plan, WindowsACLDenyWrite, `C:\workspace\.qg`, workspaceSID, true)
	assertWindowsACLEntry(t, plan, WindowsACLDenyWrite, `C:\workspace\secret-write`, workspaceSID, false)
	assertWindowsACLEntry(t, plan, WindowsACLDenyWrite, `C:\workspace\secret-write`, cacheSID, false)
	assertWindowsACLEntry(t, plan, WindowsACLDenyRead, `C:\workspace\secret-read`, workspaceSID, true)
	assertWindowsACLEntry(t, plan, WindowsACLDenyRead, `C:\workspace\secret-read`, cacheSID, true)

	assertNoSharedSystemDenyWrites(t, plan)
	assertNoWindowsACLRevokes(t, plan)
}

func TestBuildWindowsACLPlanOmitsSharedDenyPathsWithoutDenyRead(t *testing.T) {
	home := t.TempDir()
	plan, err := BuildWindowsACLPlan(WindowsSandboxCommandConfig{
		SandboxHome:    home,
		WorkspaceRoots: []string{`C:\workspace`},
		SandboxLevel:   WindowsSandboxLevelRestrictedToken,
		PermissionProfile: PermissionProfile{
			FileSystem: FileSystemPolicy{
				Kind:       FileSystemRestricted,
				WriteRoots: []WritableRoot{{Root: `C:\workspace`}},
			},
			Network: NetworkPolicy{Mode: NetworkDeny},
		},
	})
	if err != nil {
		t.Fatalf("BuildWindowsACLPlan: %v", err)
	}
	assertNoSharedSystemDenyWrites(t, plan)
	assertNoWindowsACLRevokes(t, plan)
}

func TestBuildWindowsACLPlanOmitsSharedDenyPathsWhenUnelevated(t *testing.T) {
	home := t.TempDir()
	plan, err := BuildWindowsACLPlan(WindowsSandboxCommandConfig{
		SandboxHome:    home,
		WorkspaceRoots: []string{`C:\workspace`},
		SandboxLevel:   WindowsSandboxLevelUnelevated,
		PermissionProfile: PermissionProfile{
			FileSystem: FileSystemPolicy{
				Kind:       FileSystemRestricted,
				WriteRoots: []WritableRoot{{Root: `C:\workspace`}},
				DenyRead:   []string{`C:\workspace\secret`},
			},
			Network: NetworkPolicy{Mode: NetworkDeny},
		},
	})
	if err != nil {
		t.Fatalf("BuildWindowsACLPlan: %v", err)
	}
	assertNoSharedSystemDenyWrites(t, plan)
	assertNoWindowsACLRevokes(t, plan)
}

func TestBuildWindowsACLPlanDoesNotRevokeLegacyGuards(t *testing.T) {
	home := t.TempDir()
	plan, err := BuildWindowsACLPlan(WindowsSandboxCommandConfig{
		SandboxHome:    home,
		WorkspaceRoots: []string{`C:\workspace`},
		SandboxLevel:   WindowsSandboxLevelRestrictedToken,
		PermissionProfile: PermissionProfile{
			FileSystem: FileSystemPolicy{
				Kind:       FileSystemRestricted,
				WriteRoots: []WritableRoot{{Root: `C:\workspace`}},
			},
			Network: NetworkPolicy{Mode: NetworkDeny},
		},
	})
	if err != nil {
		t.Fatalf("BuildWindowsACLPlan: %v", err)
	}
	assertNoWindowsACLRevokes(t, plan)
}

func assertNoSharedSystemDenyWrites(t *testing.T, plan WindowsACLPlan) {
	t.Helper()
	for _, path := range []string{`C:\`, `C:\ProgramData`, `C:\Windows\Temp`, `C:\Users\Public`} {
		for _, entry := range plan.Entries {
			if entry.Action == WindowsACLDenyWrite && windowsCapabilityPathKey(entry.Path) == windowsCapabilityPathKey(path) {
				t.Fatalf("plan stamps shared system DenyWrite on %q = %#v; SID broadening is disabled so shared denies must not be planned", path, entry)
			}
		}
	}
}

func assertNoWindowsACLRevokes(t *testing.T, plan WindowsACLPlan) {
	t.Helper()
	for _, entry := range plan.Entries {
		if entry.Action == WindowsACLRevokeCapability {
			t.Fatalf("plan = %#v, want no WindowsACLRevokeCapability entries", plan.Entries)
		}
	}
}

func TestBuildWindowsACLPlanRejectsUnrestrictedProfiles(t *testing.T) {
	_, err := BuildWindowsACLPlan(WindowsSandboxCommandConfig{
		SandboxHome: t.TempDir(),
		PermissionProfile: PermissionProfile{
			FileSystem: FileSystemPolicy{Kind: FileSystemUnrestricted},
			Network:    NetworkPolicy{Mode: NetworkAllow},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "restricted filesystem") {
		t.Fatalf("BuildWindowsACLPlan error = %v, want restricted filesystem error", err)
	}
}

func TestPlanWindowsDenyReadPathsIncludesCanonicalExistingPath(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	if err := os.Mkdir(realDir, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	wantRealDir, err := filepath.EvalSymlinks(realDir)
	if err != nil {
		t.Fatalf("EvalSymlinks real dir: %v", err)
	}
	linkDir := filepath.Join(root, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	paths := planWindowsDenyReadPaths([]string{linkDir})
	if !windowsPathListContains(paths, linkDir) {
		t.Fatalf("deny-read paths = %#v, want lexical path %q", paths, linkDir)
	}
	if !windowsPathListContains(paths, wantRealDir) {
		t.Fatalf("deny-read paths = %#v, want canonical path %q", paths, wantRealDir)
	}
}

func assertWindowsACLEntry(t *testing.T, plan WindowsACLPlan, action WindowsACLAction, path string, capability string, materialize bool) {
	t.Helper()
	assertWindowsACLEntryInheritance(t, plan, action, path, capability, materialize, false)
}

func assertWindowsACLEntryInheritance(t *testing.T, plan WindowsACLPlan, action WindowsACLAction, path string, capability string, materialize bool, noInherit bool) {
	t.Helper()
	for _, entry := range plan.Entries {
		if entry.Action == action &&
			windowsCapabilityPathKey(entry.Path) == windowsCapabilityPathKey(path) &&
			strings.EqualFold(entry.Capability, capability) &&
			entry.Materialize == materialize &&
			entry.NoInherit == noInherit {
			return
		}
	}
	t.Fatalf("ACL entries = %#v, want %s %q capability %q materialize=%v noInherit=%v", plan.Entries, action, path, capability, materialize, noInherit)
}

func windowsPathListContains(paths []string, want string) bool {
	wantKey := windowsCapabilityPathKey(want)
	for _, path := range paths {
		if windowsCapabilityPathKey(path) == wantKey {
			return true
		}
	}
	return false
}

func TestDedupeWindowsACLEntriesKeepsInheritanceVariants(t *testing.T) {
	entries := []WindowsACLEntry{
		{Action: WindowsACLDenyWrite, Path: `C:\shared`, Capability: "S-1-5-21-1", NoInherit: true},
		{Action: WindowsACLDenyWrite, Path: `C:\shared`, Capability: "S-1-5-21-1"},
		{Action: WindowsACLDenyWrite, Path: `C:\shared`, Capability: "S-1-5-21-1", NoInherit: true},
	}
	out := dedupeWindowsACLEntries(entries)
	if len(out) != 2 {
		t.Fatalf("dedupe = %#v, want the NoInherit and inheritable variants kept distinct", out)
	}
	if !out[0].NoInherit || out[1].NoInherit {
		t.Fatalf("dedupe order/shape = %#v, want first NoInherit then inheritable", out)
	}
}

func TestBuildWindowsACLPlanAnchorsDerivedCarveouts(t *testing.T) {
	home := t.TempDir()
	workspace := t.TempDir()
	carveout := filepath.Join(workspace, ".git", "hooks")
	metadata := filepath.Join(workspace, ".qg")
	named := filepath.Join(t.TempDir(), "named-by-the-operator")
	config := WindowsSandboxCommandConfig{
		SandboxHome:    home,
		WorkspaceRoots: []string{workspace},
		PermissionProfile: PermissionProfile{
			FileSystem: FileSystemPolicy{
				Kind: FileSystemRestricted,
				WriteRoots: []WritableRoot{{
					Root:                   workspace,
					ReadOnlySubpaths:       []string{carveout},
					ProtectedMetadataNames: []string{".qg"},
				}},
				DenyWrite: []string{named},
			},
			Network: NetworkPolicy{Mode: NetworkDeny},
		},
	}

	plan, err := BuildWindowsACLPlan(config)
	if err != nil {
		t.Fatalf("BuildWindowsACLPlan: %v", err)
	}

	anchors := map[string]string{}
	for _, entry := range plan.Entries {
		anchors[strings.ToLower(entry.Path)] = entry.Anchor
	}
	for _, derived := range []string{carveout, metadata} {
		anchor, present := anchors[strings.ToLower(derived)]
		if !present {
			t.Fatalf("SETUP INVALID: the plan has no entry for the derived carveout %s", derived)
		}
		if anchor != workspace {
			t.Errorf("derived carveout %s carries anchor %q, want the write root it came from", derived, anchor)
		}
	}
	operatorAnchor, present := anchors[strings.ToLower(named)]
	if !present {
		t.Fatal("SETUP INVALID: the plan has no entry for the operator-named deny path")
	}
	if operatorAnchor != "" {
		t.Errorf("operator-named path carries anchor %q, want none: its intermediates are not the sandbox's to police", operatorAnchor)
	}
}

func TestBuildWindowsACLPlanLeavesAnOutOfRootSubpathUnanchored(t *testing.T) {
	home := t.TempDir()
	workspace := t.TempDir()
	inside := filepath.Join(workspace, "vendor")
	outside := filepath.Join(t.TempDir(), "shared")
	plan, err := BuildWindowsACLPlan(WindowsSandboxCommandConfig{
		SandboxHome:    home,
		WorkspaceRoots: []string{workspace},
		PermissionProfile: PermissionProfile{
			FileSystem: FileSystemPolicy{
				Kind: FileSystemRestricted,
				WriteRoots: []WritableRoot{{
					Root:             workspace,
					ReadOnlySubpaths: []string{inside, outside},
				}},
			},
			Network: NetworkPolicy{Mode: NetworkDeny},
		},
	})
	if err != nil {
		t.Fatalf("BuildWindowsACLPlan: %v", err)
	}

	seen := map[string]string{}
	for _, entry := range plan.Entries {
		seen[strings.ToLower(entry.Path)] = entry.Anchor
	}
	insideAnchor, present := seen[strings.ToLower(inside)]
	if !present {
		t.Fatal("SETUP INVALID: the plan has no entry for the in-root subpath")
	}
	if insideAnchor != workspace {
		t.Errorf("in-root subpath carries anchor %q, want the write root", insideAnchor)
	}
	outsideAnchor, present := seen[strings.ToLower(outside)]
	if !present {
		t.Fatal("SETUP INVALID: the plan has no entry for the out-of-root subpath")
	}
	if outsideAnchor != "" {
		t.Errorf("out-of-root subpath carries anchor %q, want none: the apply would refuse a config that works today", outsideAnchor)
	}
}

func TestBuildWindowsACLPlanMaterializesProtectedMetadataWriteDenies(t *testing.T) {
	home := t.TempDir()
	workspace := t.TempDir()
	qgDir := filepath.Join(workspace, ".qg")
	agentsDir := filepath.Join(workspace, ".agents")
	vendorDir := filepath.Join(workspace, "vendor")
	plan, err := BuildWindowsACLPlan(WindowsSandboxCommandConfig{
		SandboxHome:    home,
		WorkspaceRoots: []string{workspace},
		PermissionProfile: PermissionProfile{
			FileSystem: FileSystemPolicy{
				Kind: FileSystemRestricted,
				WriteRoots: []WritableRoot{{
					Root:                   workspace,
					ReadOnlySubpaths:       []string{vendorDir},
					ProtectedMetadataNames: []string{".qg", ".agents"},
				}},
			},
			Network: NetworkPolicy{Mode: NetworkDeny},
		},
	})
	if err != nil {
		t.Fatalf("BuildWindowsACLPlan: %v", err)
	}

	byPath := map[string]WindowsACLEntry{}
	for _, entry := range plan.Entries {
		if entry.Action != WindowsACLDenyWrite {
			continue
		}
		byPath[strings.ToLower(entry.Path)] = entry
	}
	for _, metadata := range []string{qgDir, agentsDir} {
		entry, present := byPath[strings.ToLower(metadata)]
		if !present {
			t.Fatalf("SETUP INVALID: the plan has no deny-write entry for %s", metadata)
		}
		if !entry.Materialize {
			t.Errorf("deny-write for protected metadata %s must materialize its target, or an isolated command creates and owns it first", metadata)
		}
		if entry.Anchor != workspace {
			t.Errorf("deny-write for protected metadata %s carries anchor %q, want the write root it came from", metadata, entry.Anchor)
		}
	}
	vendor, present := byPath[strings.ToLower(vendorDir)]
	if !present {
		t.Fatal("SETUP INVALID: the plan has no deny-write entry for the operator-named subpath")
	}
	if vendor.Materialize {
		t.Errorf("operator-named subpath %s must not materialize: creating arbitrary operator paths during setup is host mutation", vendorDir)
	}
}

func TestDedupeWindowsACLEntriesMergesMaterializeOnDuplicateDenyPaths(t *testing.T) {
	entries := []WindowsACLEntry{
		{Action: WindowsACLDenyWrite, Path: `C:\workspace\.qg`, Capability: "S-1-5-21-1"},
		{Action: WindowsACLDenyWrite, Path: `C:\workspace\.qg`, Capability: "S-1-5-21-1", Materialize: true},
	}
	out := dedupeWindowsACLEntries(entries)
	if len(out) != 1 {
		t.Fatalf("dedupe = %#v, want a single merged entry", out)
	}
	if !out[0].Materialize {
		t.Fatalf("deduped entry = %#v, want Materialize kept: the operator-named duplicate must not disarm the metadata deny", out[0])
	}
}

func TestBuildWindowsACLPlanGrantsCapabilityReadOnWriteRoots(t *testing.T) {
	home := t.TempDir()
	workspace := t.TempDir()
	plan, err := BuildWindowsACLPlan(WindowsSandboxCommandConfig{
		SandboxHome:    home,
		WorkspaceRoots: []string{workspace},
		PermissionProfile: PermissionProfile{
			FileSystem: FileSystemPolicy{
				Kind:       FileSystemRestricted,
				WriteRoots: []WritableRoot{{Root: workspace}},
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
	assertWindowsACLEntry(t, plan, WindowsACLAllowRead, workspace, sid, false)
}

func mustResolveWindowsCredentialPath(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("EvalSymlinks %s: %v", path, err)
	}
	return resolved
}

func TestBuildWindowsACLPlanDeniesCredentialPathsWithoutMaterializing(t *testing.T) {
	home := t.TempDir()
	workspace := t.TempDir()
	present := t.TempDir()
	absent := filepath.Join(t.TempDir(), "not-created-yet")
	plan, err := BuildWindowsACLPlan(WindowsSandboxCommandConfig{
		SandboxHome:    home,
		WorkspaceRoots: []string{workspace},
		PermissionProfile: PermissionProfile{
			FileSystem: FileSystemPolicy{
				Kind:             FileSystemRestricted,
				WriteRoots:       []WritableRoot{{Root: workspace}},
				DenyReadIfExists: []string{present, absent},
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
	resolvedPresent := mustResolveWindowsCredentialPath(t, present)
	assertWindowsACLEntry(t, plan, WindowsACLDenyWrite, resolvedPresent, sid, false)
	assertWindowsACLEntry(t, plan, WindowsACLDenyRead, resolvedPresent, sid, false)
	for _, entry := range plan.Entries {
		if windowsCapabilityPathKey(entry.Path) == windowsCapabilityPathKey(absent) {
			t.Fatalf("plan entry for absent credential path %s: the plan must not plant host directories", absent)
		}
	}
}

func TestBuildWindowsACLPlanKeepsCredentialCarveoutsReadable(t *testing.T) {
	home := t.TempDir()
	workspace := t.TempDir()
	parent := t.TempDir()
	carveout := filepath.Join(parent, "plugins")
	if err := os.Mkdir(carveout, 0o700); err != nil {
		t.Fatalf("mkdir carveout: %v", err)
	}
	plan, err := BuildWindowsACLPlan(WindowsSandboxCommandConfig{
		SandboxHome:    home,
		WorkspaceRoots: []string{workspace},
		PermissionProfile: PermissionProfile{
			FileSystem: FileSystemPolicy{
				Kind:              FileSystemRestricted,
				WriteRoots:        []WritableRoot{{Root: workspace}},
				DenyReadIfExists:  []string{parent},
				DenyReadCarveouts: []string{carveout},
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
	resolvedParent := mustResolveWindowsCredentialPath(t, parent)
	resolvedCarveout := mustResolveWindowsCredentialPath(t, carveout)
	assertWindowsACLEntry(t, plan, WindowsACLDenyRead, resolvedParent, sid, false)
	assertWindowsACLEntry(t, plan, WindowsACLAllowRead, resolvedCarveout, sid, false)
}

func TestBuildWindowsACLPlanMarksNoPropagateExistingOnHostTempRoots(t *testing.T) {
	home := t.TempDir()
	workspace := filepath.Join(t.TempDir(), "ws")
	hostTemp := filepath.Join(t.TempDir(), "host-temp")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(hostTemp, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEMP", hostTemp)
	t.Setenv("TMP", hostTemp)
	t.Setenv("TMPDIR", hostTemp)

	profile := PermissionProfileFromPolicyForGOOS(workspace, DefaultPolicy(), nil, "windows")
	resolvedWorkspace := normalizeProfilePath(workspace)
	resolvedTemp := normalizeProfilePath(hostTemp)
	var sawWorkspace, sawTemp bool
	for _, root := range profile.FileSystem.WriteRoots {
		switch windowsCapabilityPathKey(normalizeProfilePath(root.Root)) {
		case windowsCapabilityPathKey(resolvedWorkspace):
			sawWorkspace = true
			if root.NoPropagateExisting {
				t.Fatalf("workspace write root %q has NoPropagateExisting=true, want false", root.Root)
			}
		case windowsCapabilityPathKey(resolvedTemp):
			sawTemp = true
			if !root.NoPropagateExisting {
				t.Fatalf("host temp write root %q has NoPropagateExisting=false, want true", root.Root)
			}
		}
	}
	if !sawWorkspace || !sawTemp {
		t.Fatalf("expected both workspace (%v) and host temp (%v) in WriteRoots: %#v", sawWorkspace, sawTemp, profile.FileSystem.WriteRoots)
	}

	plan, err := BuildWindowsACLPlan(WindowsSandboxCommandConfig{
		SandboxHome:    home,
		WorkspaceRoots: []string{workspace},
		PermissionProfile: PermissionProfile{
			FileSystem: FileSystemPolicy{
				Kind: FileSystemRestricted,
				WriteRoots: []WritableRoot{
					{Root: workspace, ProtectedMetadataNames: []string{".qg"}},
					{Root: hostTemp},
				},
			},
			Network: NetworkPolicy{Mode: NetworkDeny},
		},
	})
	if err != nil {
		t.Fatalf("BuildWindowsACLPlan: %v", err)
	}
	for _, entry := range plan.Entries {
		key := windowsCapabilityPathKey(entry.Path)
		if key == windowsCapabilityPathKey(hostTemp) && (entry.Action == WindowsACLAllowWrite || entry.Action == WindowsACLAllowRead) {
			if !entry.NoPropagateExisting {
				t.Fatalf("host temp ACL entry %#v has NoPropagateExisting=false, want true", entry)
			}
		}
		if key == windowsCapabilityPathKey(workspace) && entry.NoPropagateExisting {
			t.Fatalf("workspace ACL entry %#v has NoPropagateExisting=true, want false", entry)
		}
	}

	sameRootProfile := PermissionProfileFromPolicyForGOOS(hostTemp, DefaultPolicy(), nil, "windows")
	for _, root := range sameRootProfile.FileSystem.WriteRoots {
		if windowsCapabilityPathKey(normalizeProfilePath(root.Root)) == windowsCapabilityPathKey(resolvedTemp) && root.NoPropagateExisting {
			t.Fatalf("workspace == TEMP root %q has NoPropagateExisting=true, want false", root.Root)
		}
	}

	deduped := dedupeWindowsACLEntries([]WindowsACLEntry{
		{Action: WindowsACLAllowWrite, Path: hostTemp, Capability: "S-1-5-21-1-2-3-4", NoPropagateExisting: true},
		{Action: WindowsACLAllowWrite, Path: hostTemp, Capability: "S-1-5-21-1-2-3-4", NoPropagateExisting: false},
	})
	if len(deduped) != 1 || deduped[0].NoPropagateExisting {
		t.Fatalf("dedupeWindowsACLEntries = %#v, want 1 entry with NoPropagateExisting=false", deduped)
	}
}
