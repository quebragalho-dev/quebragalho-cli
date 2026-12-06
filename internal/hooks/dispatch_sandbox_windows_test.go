//go:build windows

package hooks

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
)

func TestDispatchTrivialHookThroughWindowsSandboxReturnsPromptly(t *testing.T) {
	helperExe := resolveOrBuildWindowsCommandRunner(t)

	root := t.TempDir()
	xdgConfig := filepath.Join(root, "xdg-config")
	xdgData := filepath.Join(root, "xdg-data")
	xdgCache := filepath.Join(root, "xdg-cache")
	homeDir := filepath.Join(root, "home")
	appData := filepath.Join(root, "appdata")
	localAppData := filepath.Join(root, "localappdata")
	hostTemp := filepath.Join(root, "host-temp")
	workspace := filepath.Join(root, "ws")
	for _, dir := range []string{xdgConfig, xdgData, xdgCache, homeDir, appData, localAppData, hostTemp, workspace} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	preExistingTempFile := filepath.Join(hostTemp, "unrelated-host-file.txt")
	if err := os.WriteFile(preExistingTempFile, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("XDG_CONFIG_HOME", xdgConfig)
	t.Setenv("XDG_DATA_HOME", xdgData)
	t.Setenv("XDG_CACHE_HOME", xdgCache)
	t.Setenv("HOME", homeDir)
	t.Setenv("USERPROFILE", homeDir)
	t.Setenv("APPDATA", appData)
	t.Setenv("LOCALAPPDATA", localAppData)
	t.Setenv("TEMP", hostTemp)
	t.Setenv("TMP", hostTemp)

	backend := sandbox.SelectBackend(sandbox.BackendOptions{
		LookupExecutable: func(name string) (string, error) {
			if name == sandbox.WindowsSandboxCommandRunnerName {
				return helperExe, nil
			}
			return "", os.ErrNotExist
		},
	})
	if !backend.Available || backend.Executable != helperExe {
		t.Fatalf("unexpected backend: %#v (want Executable=%q)", backend, helperExe)
	}

	engine := sandbox.NewEngine(sandbox.EngineOptions{
		WorkspaceRoot: workspace,
		Policy:        sandbox.DefaultPolicy(),
		Backend:       backend,
	})
	audit, err := NewAuditStore(AuditStoreOptions{})
	if err != nil {
		t.Fatalf("NewAuditStore: %v", err)
	}
	dispatcher := NewDispatcher(DispatcherOptions{
		Config: Config{Enabled: true, Hooks: []Definition{{
			ID:      "trivial",
			Event:   EventSessionStart,
			Command: "cmd.exe",
			Args:    []string{"/d", "/c", "exit 0"},
			Enabled: true,
		}}},
		Audit:     audit,
		Cwd:       workspace,
		Execution: execution.NewRunner(engine),
		Timeout:   10 * time.Second,
	})

	start := time.Now()
	outcome := dispatcher.Dispatch(context.Background(), DispatchInput{
		Event:   EventSessionStart,
		Payload: map[string]any{"event": "sessionStart"},
	})
	elapsed := time.Since(start)
	t.Logf("elapsed=%s outcome=%#v", elapsed, outcome)

	if outcome.Ran != 1 {
		t.Fatalf("outcome.Ran = %d, want 1", outcome.Ran)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("trivial hook took %s (timeout is 10s)", elapsed)
	}

	events, err := audit.ReadEvents()
	if err != nil {
		t.Fatalf("ReadEvents: %v", err)
	}
	if len(events) < 2 {
		t.Fatalf("audit events = %#v, want started + completed", events)
	}
	completed := events[len(events)-1]
	if completed.Status != AuditCompleted || len(completed.Results) != 1 || completed.Results[0].ExitCode != 0 {
		t.Fatalf("completed audit = %#v, want status=%q exitCode=0", completed, AuditCompleted)
	}

	resolvedHostTemp, err := filepath.EvalSymlinks(hostTemp)
	if err != nil {
		t.Fatalf("EvalSymlinks(%q): %v", hostTemp, err)
	}
	sidData, err := os.ReadFile(sandbox.WindowsCapabilitySIDPath(filepath.Join(xdgConfig, "qg")))
	if err != nil {
		t.Fatalf("read windows-cap-sids.json: %v", err)
	}
	var caps sandbox.WindowsCapabilitySIDs
	if err := json.Unmarshal(sidData, &caps); err != nil {
		t.Fatalf("parse windows-cap-sids.json: %v", err)
	}
	tempSID, err := sandbox.WindowsWritableRootCapabilitySID(filepath.Join(xdgConfig, "qg"), resolvedHostTemp)
	if err != nil || tempSID == "" {
		t.Fatalf("resolve TEMP capability SID: %q, %v (caps=%#v)", tempSID, err, caps)
	}
	if !pathDACLHasSID(t, resolvedHostTemp, tempSID) {
		t.Fatalf("hostTemp %q DACL missing TEMP capability SID %s", resolvedHostTemp, tempSID)
	}
	if pathDACLHasSID(t, preExistingTempFile, tempSID) {
		t.Fatalf("pre-existing TEMP file %q unexpectedly received propagated SID %s (retroactive TEMP propagation regressed)", preExistingTempFile, tempSID)
	}
}

func resolveOrBuildWindowsCommandRunner(t *testing.T) string {
	t.Helper()
	if exe, err := os.Executable(); err == nil {
		adjacent := filepath.Join(filepath.Dir(exe), sandbox.WindowsSandboxCommandRunnerName)
		if info, statErr := os.Stat(adjacent); statErr == nil && info.Mode().IsRegular() {
			return adjacent
		}
	}
	if testing.Short() {
		t.Skipf("skipping helper build in -short mode (%s not adjacent to test binary)", sandbox.WindowsSandboxCommandRunnerName)
	}
	goBin := filepath.Join(runtime.GOROOT(), "bin", "go.exe")
	if _, err := os.Stat(goBin); err != nil {
		t.Skipf("go binary not found at %s: %v", goBin, err)
	}
	outPath := filepath.Join(t.TempDir(), sandbox.WindowsSandboxCommandRunnerName)
	cmd := exec.Command(goBin, "build", "-o", outPath, "./cmd/qg-windows-command-runner")
	cmd.Dir = filepath.Join("..", "..")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", sandbox.WindowsSandboxCommandRunnerName, err, output)
	}
	return outPath
}

func pathDACLHasSID(t *testing.T, path, wantSID string) bool {
	t.Helper()
	want, err := windows.StringToSid(wantSID)
	if err != nil {
		t.Fatalf("StringToSid(%q): %v", wantSID, err)
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo(%q): %v", path, err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatalf("DACL(%q): %v", path, err)
	}
	if dacl == nil {
		return false
	}
	for i := uint16(0); i < dacl.AceCount; i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(i), &ace); err != nil {
			t.Fatalf("GetAce(%q, %d): %v", path, i, err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if sid.Equals(want) {
			return true
		}
	}
	return false
}
