package tools

import (
	"runtime"
	"strings"
	"testing"
)

func TestExecCommandDescriptionMatchesReportedGuidance(t *testing.T) {
	for _, goos := range []string{"windows", "linux", "darwin"} {
		t.Run(goos, func(t *testing.T) {
			description := execCommandDescription(goos)
			guidance := hostExecCommandShellGuidance(goos)

			if goos == "windows" {
				if guidance == "" {
					t.Fatal("exec_command appends shell guidance on Windows, but the accessor reports none; the budget would charge it to the schemas")
				}
				if !strings.HasSuffix(description, guidance) {
					t.Fatalf("the guidance is not the tail of the description, so removing it from the schema total is wrong.\nguidance: %q\ndescription tail: %q",
						guidance, description[max(0, len(description)-len(guidance)-40):])
				}
			} else if guidance != "" {
				t.Fatalf("no shell guidance is appended off Windows, but the accessor reported %q", guidance)
			}

			platformGuidance := shellGuidanceForGOOS(goos)
			if platformGuidance == "" {
				t.Fatalf("SETUP INVALID: %s produces no shell guidance at all, so the check below cannot fail", goos)
			}
			if remainder := strings.TrimSuffix(description, guidance); strings.Contains(remainder, platformGuidance) {
				t.Fatalf("exec_command's description still carries %s shell guidance after removing the %d characters the accessor reports, so the ratchet charges the rest to the tool schemas.\nremainder: %q",
					goos, len(guidance), remainder)
			}
		})
	}
}

func TestHostExecCommandShellGuidanceMatchesTheDescription(t *testing.T) {
	tool := NewExecCommandTool(t.TempDir(), nil)
	if got, want := tool.Description(), execCommandDescription(runtime.GOOS); got != want {
		t.Fatalf("the constructed tool's description is not what the platform contract says.\ngot:  %q\nwant: %q", got, want)
	}
	if got, want := HostExecCommandShellGuidance(), hostExecCommandShellGuidance(runtime.GOOS); got != want {
		t.Fatalf("the exported accessor disagrees with the platform contract.\ngot:  %q\nwant: %q", got, want)
	}
}

func TestWindowsShellGuidanceIsNeverEmpty(t *testing.T) {
	for _, shell := range []shellRuntime{
		{GOOS: "windows", Executable: `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, Kind: shellKindPowerShell, Syntax: "PowerShell"},
		{GOOS: "windows", Executable: `C:\Program Files\PowerShell\7\pwsh.exe`, Kind: shellKindPowerShell, Syntax: "PowerShell"},
		{GOOS: "windows", Executable: `C:\Windows\System32\cmd.exe`, Kind: shellKindCmd, Syntax: "cmd.exe"},
	} {
		if guidance := shellGuidanceForRuntime(shell); strings.TrimSpace(guidance) == "" {
			t.Errorf("%s produced no shell guidance", shell.Executable)
		}
	}
}
