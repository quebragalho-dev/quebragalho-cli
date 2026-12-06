package sandbox

import (
	"encoding/json"
	"os"
	"testing"
)

func TestWindowsRuntimeTokenSIDs(t *testing.T) {
	caps := []string{"S-1-write-a", "S-1-write-b"}
	offline := "S-1-offline"

	deny := windowsRuntimeTokenSIDs(caps, offline, NetworkDeny)
	if !containsString(deny, offline) {
		t.Errorf("deny token must carry the offline-marker SID: %v", deny)
	}
	allow := windowsRuntimeTokenSIDs(caps, offline, NetworkAllow)
	if containsString(allow, offline) {
		t.Errorf("allow token must NOT carry the offline-marker SID: %v", allow)
	}
	for _, mode := range []NetworkMode{NetworkDeny, NetworkAllow} {
		got := windowsRuntimeTokenSIDs(caps, offline, mode)
		for _, c := range caps {
			if !containsString(got, c) {
				t.Errorf("mode %q dropped write-capability SID %q: %v", mode, c, got)
			}
		}
	}
}

func TestBuildWindowsNetworkInfraPlanIsModeIndependent(t *testing.T) {
	home := t.TempDir()
	mk := func(mode NetworkMode) WindowsSandboxCommandConfig {
		return WindowsSandboxCommandConfig{
			SandboxHome:    home,
			CommandCWD:     `C:\ws`,
			WorkspaceRoots: []string{`C:\ws`},
			PermissionProfile: PermissionProfile{
				FileSystem: FileSystemPolicy{Kind: FileSystemRestricted, WriteRoots: []WritableRoot{{Root: `C:\ws`}}},
				Network:    NetworkPolicy{Mode: mode},
			},
		}
	}
	denyPlan, err := BuildWindowsNetworkInfraPlan(mk(NetworkDeny))
	if err != nil {
		t.Fatalf("deny infra plan: %v", err)
	}
	allowPlan, err := BuildWindowsNetworkInfraPlan(mk(NetworkAllow))
	if err != nil {
		t.Fatalf("allow infra plan: %v", err)
	}
	if len(denyPlan.Filters) != 14 || len(denyPlan.IdentitySIDs) != 1 {
		t.Fatalf("infra plan should be 2 broad plus 12 targeted block filters scoped to 1 offline SID, got %#v", denyPlan)
	}
	denyHash, _ := WindowsNetworkInfraHash(denyPlan)
	allowHash, _ := WindowsNetworkInfraHash(allowPlan)
	if denyHash != allowHash || denyHash == "" {
		t.Fatalf("infra hash must be identical across modes: deny=%q allow=%q", denyHash, allowHash)
	}
	offline, err := WindowsOfflineMarkerSID(home)
	if err != nil {
		t.Fatalf("offline SID: %v", err)
	}
	if denyPlan.IdentitySIDs[0] != offline {
		t.Errorf("infra plan SID = %q, want offline-marker %q", denyPlan.IdentitySIDs[0], offline)
	}
}

func TestLoadOrCreateWindowsCapabilitySIDsUpgradesOffline(t *testing.T) {
	home := t.TempDir()
	legacy := WindowsCapabilitySIDs{SchemaVersion: 1, ReadOnly: "S-1-ro"}
	bytes, err := json.Marshal(legacy)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(WindowsCapabilitySIDPath(home), bytes, 0o600); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
	caps, err := LoadOrCreateWindowsCapabilitySIDs(home)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if caps.Offline == "" {
		t.Fatal("upgrade must mint an offline-marker SID for a legacy file")
	}
	if caps.ReadOnly != "S-1-ro" {
		t.Errorf("upgrade must preserve existing ReadOnly SID, got %q", caps.ReadOnly)
	}
	again, err := LoadOrCreateWindowsCapabilitySIDs(home)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if again.Offline != caps.Offline {
		t.Errorf("offline SID not stable across reload: %q vs %q", again.Offline, caps.Offline)
	}
}
