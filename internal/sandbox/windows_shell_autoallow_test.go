package sandbox

import (
	"context"
	"testing"
)

func TestEngineWindowsShellAutoAllowTracksSetup(t *testing.T) {
	restore := windowsSandboxInitialized
	t.Cleanup(func() { windowsSandboxInitialized = restore })

	eng := NewEngine(EngineOptions{
		WorkspaceRoot: `C:\ws`,
		Policy:        DefaultPolicy(),
		Backend: Backend{
			Name: BackendWindowsRestrictedToken, Available: true, Executable: "qg.exe",
			Platform: "windows", CommandWrapping: true, NativeIsolation: true,
		},
	})
	req := Request{
		ToolName: "bash", SideEffect: SideEffectShell,
		Permission: PermissionPrompt, PermissionMode: PermissionModeAsk,
		Args: map[string]any{"command": "echo hi"},
	}

	windowsSandboxInitialized = func() bool { return false }
	if eng.shellSandboxActive(DefaultPolicy()) {
		t.Fatal("degraded: shellSandboxActive must be false (command runs unwrapped)")
	}
	if d := eng.Evaluate(context.Background(), req); d.Action != ActionPrompt {
		t.Fatalf("degraded ordinary shell command must PROMPT, got action=%q reason=%q", d.Action, d.Reason)
	}

	windowsSandboxInitialized = func() bool { return true }
	if !eng.shellSandboxActive(DefaultPolicy()) {
		t.Fatal("native: shellSandboxActive must be true")
	}
	if d := eng.Evaluate(context.Background(), req); d.Action != ActionAllow || !d.AutoAllowed {
		t.Fatalf("native ordinary shell command must AUTO-ALLOW, got action=%q autoAllowed=%v", d.Action, d.AutoAllowed)
	}
}
