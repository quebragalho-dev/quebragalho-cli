package doctor

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
)

func validProvider() config.ProviderProfile {
	return config.ProviderProfile{
		Name:         "qg",
		CatalogID:    "qg",
		ProviderKind: config.ProviderKindOpenAICompatible,
		BaseURL:      "https://api.quebragalho.dev/v1",
		APIKey:       "sk-test",
		Model:        "muse-spark-1.3-contributor",
	}
}

func stubLookup(present ...string) func(string) (string, error) {
	set := map[string]bool{}
	for _, name := range present {
		set[name] = true
	}
	return func(name string) (string, error) {
		if set[name] {
			return "/usr/bin/" + name, nil
		}
		return "", errors.New("executable file not found in $PATH")
	}
}

func TestSandboxCheckPassesWhenBackendPresent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake bwrap is a shell script; the Linux probe cannot run on Windows")
	}
	report := Run(Options{
		Now:              fixedDoctorClock("2026-06-12T10:00:00Z"),
		Runtime:          "go",
		GOOS:             "linux",
		LookupExecutable: stubLookupWithWorkingBwrap(t),
	})

	check := report.Check("sandbox.backend")
	if check == nil || check.Status != StatusPass {
		t.Fatalf("expected sandbox.backend pass, got %#v", report.Checks)
	}
	if !strings.Contains(check.Message, string(sandbox.BackendLinuxBwrap)) {
		t.Fatalf("expected Linux sandbox backend named in message, got %q", check.Message)
	}
}

func TestSandboxCheckWarnsWithRemedyWhenBackendMissing(t *testing.T) {
	report := Run(Options{
		Now:              fixedDoctorClock("2026-06-12T10:05:00Z"),
		Runtime:          "go",
		GOOS:             "linux",
		Provider:         validProvider(),
		LookupExecutable: stubLookup("gopls", "typescript-language-server", "pyright-langserver", "rust-analyzer"),
	})

	check := report.Check("sandbox.backend")
	if check == nil || check.Status != StatusWarn {
		t.Fatalf("expected sandbox.backend warn, got %#v", report.Checks)
	}
	remedy, _ := check.Details["remedy"].(string)
	if !strings.Contains(remedy, "bwrap") && !strings.Contains(remedy, "bubblewrap") {
		t.Fatalf("expected actionable bubblewrap remedy, got %q (details %#v)", remedy, check.Details)
	}
	if !report.OK {
		t.Fatalf("missing sandbox backend should warn, not fail the report: %#v", report.Checks)
	}
}

func stubLookupWithWorkingBwrap(t *testing.T) func(string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	helper := filepath.Join(dir, sandbox.LinuxSandboxHelperName)
	if err := os.WriteFile(helper, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write fake helper: %v", err)
	}
	bwrap := filepath.Join(dir, "bwrap")
	if err := os.WriteFile(bwrap, []byte("#!/bin/sh\nwhile [ $# -gt 0 ]; do if [ \"$1\" = \"--\" ]; then shift; break; fi; shift; done\nexec \"$@\"\n"), 0o755); err != nil {
		t.Fatalf("write fake bwrap: %v", err)
	}
	return func(name string) (string, error) {
		switch name {
		case sandbox.LinuxSandboxHelperName:
			return helper, nil
		case "bwrap":
			return bwrap, nil
		}
		return "", errors.New("executable file not found in $PATH")
	}
}

func stubLookupWithBrokenBwrap(t *testing.T) func(string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	helper := filepath.Join(dir, sandbox.LinuxSandboxHelperName)
	if err := os.WriteFile(helper, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write fake helper: %v", err)
	}
	bwrap := filepath.Join(dir, "bwrap")
	if err := os.WriteFile(bwrap, []byte("#!/bin/sh\necho 'bwrap: loopback: Failed RTM_NEWADDR: Operation not permitted' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("write fake bwrap: %v", err)
	}
	return func(name string) (string, error) {
		switch name {
		case sandbox.LinuxSandboxHelperName:
			return helper, nil
		case "bwrap":
			return bwrap, nil
		}
		return "", errors.New("executable file not found in $PATH")
	}
}

func TestSandboxCheckRemedyIsPlatformSpecific(t *testing.T) {
	darwin := Run(Options{
		Now:              fixedDoctorClock("2026-06-12T10:06:00Z"),
		Runtime:          "go",
		GOOS:             "darwin",
		LookupExecutable: stubLookup(),
	}).Check("sandbox.backend")
	if darwin == nil || darwin.Status != StatusWarn {
		t.Fatalf("expected darwin sandbox warn, got %#v", darwin)
	}
	remedy, _ := darwin.Details["remedy"].(string)
	if !strings.Contains(remedy, "sandbox-exec") {
		t.Fatalf("darwin remedy should mention sandbox-exec, got %q", remedy)
	}

	macPresent := Run(Options{
		Now:              fixedDoctorClock("2026-06-12T10:07:00Z"),
		Runtime:          "go",
		GOOS:             "darwin",
		LookupExecutable: stubLookup("sandbox-exec"),
	}).Check("sandbox.backend")
	if macPresent == nil || macPresent.Status != StatusPass {
		t.Fatalf("expected darwin sandbox pass when sandbox-exec present, got %#v", macPresent)
	}
}

func TestSandboxCheckReportsWindowsNativeSetupStates(t *testing.T) {
	native := Run(Options{
		Now:     fixedDoctorClock("2026-06-12T10:08:00Z"),
		Runtime: "go",
		GOOS:    "windows",
		LookupExecutable: stubLookup(
			sandbox.WindowsSandboxCommandRunnerName,
			sandbox.WindowsSandboxSetupName,
		),
	}).Check("sandbox.backend")
	if native == nil || native.Status != StatusPass {
		t.Fatalf("expected windows native sandbox pass when helpers are present, got %#v", native)
	}
	if !strings.Contains(native.Message, string(sandbox.BackendWindowsRestrictedToken)) {
		t.Fatalf("expected native Windows backend in message, got %q", native.Message)
	}

	t.Setenv("QG_WINDOWS_SANDBOX_HOME", t.TempDir())
	needsSetup := Run(Options{
		Now:           fixedDoctorClock("2026-06-12T10:08:30Z"),
		Runtime:       "go",
		GOOS:          "windows",
		WorkspaceRoot: t.TempDir(),
		LookupExecutable: stubLookup(
			sandbox.WindowsSandboxCommandRunnerName,
			sandbox.WindowsSandboxSetupName,
		),
	}).Check("sandbox.backend")
	if needsSetup == nil || needsSetup.Status != StatusWarn {
		t.Fatalf("expected setup-missing warning when marker is absent, got %#v", needsSetup)
	}
	setupStatus, _ := needsSetup.Details["setupStatus"].(string)
	setupRemedy, _ := needsSetup.Details["remedy"].(string)
	if setupStatus != "missing-or-out-of-date" || !strings.Contains(setupRemedy, "qg sandbox setup") {
		t.Fatalf("setup warning details = %#v, want missing/out-of-date with setup remedy", needsSetup.Details)
	}

	home := t.TempDir()
	t.Setenv("QG_WINDOWS_SANDBOX_HOME", home)
	workspaceA := t.TempDir()
	workspaceB := t.TempDir()
	profileA := sandbox.PermissionProfileFromPolicy(workspaceA, sandbox.DefaultPolicy(), nil)
	if _, err := sandbox.WriteWindowsSandboxSetupMarker(sandbox.WindowsSandboxSetupConfig{
		SandboxHome:       home,
		CommandCWD:        workspaceA,
		WorkspaceRoots:    []string{workspaceA},
		PermissionProfile: profileA,
	}); err != nil {
		t.Fatalf("WriteWindowsSandboxSetupMarker A: %v", err)
	}
	healed := Run(Options{
		Now:           fixedDoctorClock("2026-06-12T10:08:45Z"),
		Runtime:       "go",
		GOOS:          "windows",
		WorkspaceRoot: workspaceB,
		LookupExecutable: stubLookup(
			sandbox.WindowsSandboxCommandRunnerName,
			sandbox.WindowsSandboxSetupName,
		),
	}).Check("sandbox.backend")
	if healed != nil && healed.Status != StatusPass {
		t.Fatalf("expected no warning for a healable plan-mismatch, got %#v", healed)
	}

	noPathHelpers := Run(Options{
		Now:              fixedDoctorClock("2026-06-12T10:09:00Z"),
		Runtime:          "go",
		GOOS:             "windows",
		LookupExecutable: stubLookup(),
	}).Check("sandbox.backend")
	if noPathHelpers == nil || noPathHelpers.Status != StatusPass {
		t.Fatalf("expected available windows backend via self-dispatch when no PATH helpers, got %#v", noPathHelpers)
	}
	if !strings.Contains(noPathHelpers.Message, string(sandbox.BackendWindowsRestrictedToken)) {
		t.Fatalf("expected native Windows backend in message, got %q", noPathHelpers.Message)
	}
}

func TestLSPCheckWarnsForMissingServersWithRemedy(t *testing.T) {
	report := Run(Options{
		Now:              fixedDoctorClock("2026-06-12T10:10:00Z"),
		Runtime:          "go",
		GOOS:             "linux",
		Provider:         validProvider(),
		LookupExecutable: stubLookup("gopls", "bwrap"),
	})

	check := report.Check("lsp.servers")
	if check == nil || check.Status != StatusWarn {
		t.Fatalf("expected lsp.servers warn, got %#v", report.Checks)
	}
	missing, ok := check.Details["missing"].(map[string]any)
	if !ok || len(missing) == 0 {
		t.Fatalf("expected a non-empty missing-server map, got %#v", check.Details)
	}
	if _, present := missing["gopls"]; present {
		t.Fatalf("gopls is on PATH and must not be listed as missing: %#v", missing)
	}
	tsRemedy, _ := missing["typescript-language-server"].(string)
	if !strings.Contains(tsRemedy, "install") && !strings.Contains(tsRemedy, "npm") {
		t.Fatalf("expected an actionable install remedy for the TS server, got %q", tsRemedy)
	}
	if !report.OK {
		t.Fatalf("missing optional LSP servers should warn, not fail: %#v", report.Checks)
	}
}

func TestLSPCheckPassesWhenAllServersPresent(t *testing.T) {
	report := Run(Options{
		Now:              fixedDoctorClock("2026-06-12T10:15:00Z"),
		Runtime:          "go",
		LookupExecutable: stubLookup("gopls", "typescript-language-server", "pyright-langserver", "rust-analyzer"),
	})

	check := report.Check("lsp.servers")
	if check == nil || check.Status != StatusPass {
		t.Fatalf("expected lsp.servers pass, got %#v", report.Checks)
	}
}

func TestSandboxCheckLinuxWarningNamesMissingPiece(t *testing.T) {
	for _, tc := range []struct {
		name       string
		present    []string
		wantSubstr []string
	}{
		{
			name:       "missing helper says reinstall qg",
			present:    []string{"gopls", "typescript-language-server", "pyright-langserver", "rust-analyzer"},
			wantSubstr: []string{"qg-linux-sandbox", "reinstale o qg"},
		},
		{
			name:       "missing bwrap says install bubblewrap",
			present:    []string{sandbox.LinuxSandboxHelperName},
			wantSubstr: []string{"bwrap", "sudo apt install bubblewrap"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := Run(Options{
				Now:              fixedDoctorClock("2026-06-12T10:11:00Z"),
				Runtime:          "go",
				GOOS:             "linux",
				Provider:         validProvider(),
				LookupExecutable: stubLookup(tc.present...),
			}).Check("sandbox.backend")
			if check == nil || check.Status != StatusWarn {
				t.Fatalf("expected sandbox.backend warn, got %#v", check)
			}
			for _, want := range tc.wantSubstr {
				if !strings.Contains(check.Message, want) {
					t.Fatalf("message = %q, want it to contain %q", check.Message, want)
				}
			}
			for _, key := range []string{"backend", "platform", "supportLevel", "downgradeReason", "remedy"} {
				if _, ok := check.Details[key]; !ok {
					t.Fatalf("details = %#v, want key %q to keep its name", check.Details, key)
				}
			}
			remedy, _ := check.Details["remedy"].(string)
			if !strings.Contains(remedy, "bubblewrap") {
				t.Fatalf("remedy = %q, want the unchanged English machine remedy", remedy)
			}
		})
	}
}

func TestSandboxCheckLinuxWarningNamesBrokenBwrap(t *testing.T) {
	check := Run(Options{
		Now:              fixedDoctorClock("2026-06-12T10:11:30Z"),
		Runtime:          "go",
		GOOS:             "linux",
		Provider:         validProvider(),
		LookupExecutable: stubLookupWithBrokenBwrap(t),
	}).Check("sandbox.backend")
	if check == nil || check.Status != StatusWarn {
		t.Fatalf("expected sandbox.backend warn, got %#v", check)
	}
	for _, want := range []string{"bwrap", "AppArmor", "apparmor_restrict_unprivileged_userns", "sysctl"} {
		if !strings.Contains(check.Message, want) {
			t.Fatalf("message = %q, want it to contain %q", check.Message, want)
		}
	}
	for _, key := range []string{"backend", "platform", "supportLevel", "downgradeReason", "remedy"} {
		if _, ok := check.Details[key]; !ok {
			t.Fatalf("details = %#v, want key %q to keep its name", check.Details, key)
		}
	}
}

func TestHardeningChecksSkipWhenNoLookupProvided(t *testing.T) {
	report := Run(Options{Now: fixedDoctorClock("2026-06-12T10:20:00Z"), Runtime: "go"})
	for _, id := range []string{"sandbox.backend", "lsp.servers"} {
		check := report.Check(id)
		if check == nil {
			t.Fatalf("expected %s check to be present, got %#v", id, report.Checks)
		}
		if check.Status == StatusFail {
			t.Fatalf("%s must never hard-fail the report, got %#v", id, check)
		}
	}
}
