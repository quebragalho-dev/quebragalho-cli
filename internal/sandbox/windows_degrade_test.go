package sandbox

import (
	"errors"
	"strings"
	"testing"
)

func TestWindowsFallsBackUnelevatedWhenSandboxNotInitialized(t *testing.T) {
	restore := windowsSandboxInitialized
	t.Cleanup(func() { windowsSandboxInitialized = restore })

	mgr := NewSandboxManager(SandboxManagerOptions{
		GOOS:    "windows",
		Backend: Backend{Name: BackendWindowsRestrictedToken, Available: true, Executable: "qg.exe", Platform: "windows"},
	})
	base := SandboxManagerRequest{
		WorkspaceRoot:     `C:\ws`,
		Command:           CommandSpec{Name: "bash", Args: []string{"-c", "echo hi"}},
		Policy:            DefaultPolicy(),
		ValidateExecution: true,
	}

	windowsSandboxInitialized = func() bool { return false }
	auto := base
	auto.Preference = SandboxPreferenceAuto
	req, err := mgr.BuildExecutionRequest(auto)
	if err != nil {
		t.Fatalf("auto must fall back, not error: %v", err)
	}
	if req.EnforcementLevel != EnforcementUnelevated {
		t.Fatalf("enforcement = %v, want unelevated", req.EnforcementLevel)
	}
	if !req.CommandWrapped {
		t.Fatal("unelevated command must still be wrapped through the sandbox runner")
	}
	if req.DowngradeReason == "" || !strings.Contains(req.DowngradeReason, "network") {
		t.Fatalf("downgrade reason = %q, want an explanation of the missing network enforcement", req.DowngradeReason)
	}

	require := base
	require.Preference = SandboxPreferenceRequire
	if _, err := mgr.BuildExecutionRequest(require); !errors.Is(err, errWindowsSandboxNotInitialized) {
		t.Fatalf("require must error with the setup hint, got %v", err)
	}

	windowsSandboxInitialized = func() bool { return true }
	req, err = mgr.BuildExecutionRequest(auto)
	if err != nil {
		t.Fatalf("initialized auto: %v", err)
	}
	if req.EnforcementLevel != EnforcementNative || !req.CommandWrapped {
		t.Fatalf("initialized -> native wrapped, got enforcement=%v wrapped=%v", req.EnforcementLevel, req.CommandWrapped)
	}
	if req.DowngradeReason != "" {
		t.Fatalf("native downgrade reason = %q, want empty", req.DowngradeReason)
	}
}

func TestWindowsNetworkOnlyProfileStillDegradesWhenNotInitialized(t *testing.T) {
	restore := windowsSandboxInitialized
	t.Cleanup(func() { windowsSandboxInitialized = restore })
	windowsSandboxInitialized = func() bool { return false }

	mgr := NewSandboxManager(SandboxManagerOptions{
		GOOS:    "windows",
		Backend: Backend{Name: BackendWindowsRestrictedToken, Available: true, Executable: "qg.exe", Platform: "windows"},
	})
	req, err := mgr.BuildExecutionRequest(SandboxManagerRequest{
		WorkspaceRoot: `C:\ws`,
		Command:       CommandSpec{Name: "bash", Args: []string{"-c", "echo hi"}},
		Policy:        DefaultPolicy(),
		Profile: PermissionProfile{
			FileSystem: FileSystemPolicy{Kind: FileSystemUnrestricted, IncludePlatformRoots: true, AllowTemp: true},
			Network:    NetworkPolicy{Mode: NetworkDeny},
		},
		Preference: SandboxPreferenceAuto,
	})
	if err != nil {
		t.Fatalf("network-only profile must degrade, not error: %v", err)
	}
	if req.EnforcementLevel != EnforcementDegraded {
		t.Fatalf("enforcement = %v, want degraded", req.EnforcementLevel)
	}
	if req.CommandWrapped {
		t.Fatal("degraded command must NOT be wrapped through the sandbox runner")
	}
	if req.DowngradeReason == "" {
		t.Fatal("expected a downgrade reason explaining the missing setup")
	}
}
