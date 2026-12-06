package agent

import (
	"context"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

type promptShellTool struct{}

func (promptShellTool) Name() string        { return "bash" }
func (promptShellTool) Description() string { return "run a shell command" }
func (promptShellTool) Parameters() tools.Schema {
	return tools.Schema{Type: "object", AdditionalProperties: false}
}
func (promptShellTool) Safety() tools.Safety {
	return tools.Safety{SideEffect: tools.SideEffectShell, Permission: tools.PermissionPrompt, Reason: "runs a shell command"}
}
func (promptShellTool) Run(context.Context, map[string]any) tools.Result {
	return tools.Result{Status: tools.StatusOK}
}

func TestBuildPermissionEventPromptsForAdditionalPermissions(t *testing.T) {
	call := ToolCall{ID: "call_1", Name: "bash", Arguments: `{}`}
	args := map[string]any{
		"command":             "mkdir foo && cd foo && go mod init foo",
		"sandbox_permissions": string(tools.SandboxPermissionsWithAdditionalPermissions),
	}
	decision := &sandbox.Decision{Action: sandbox.ActionAllow}

	event, ok := buildPermissionEvent(call, promptShellTool{}, args, false, PermissionModeAsk, Options{}, decision)
	if !ok {
		t.Fatal("buildPermissionEvent returned ok=false; the elevation request must produce an event")
	}
	if event.Action != PermissionActionPrompt {
		t.Fatalf("Action = %q, want prompt — an additional-permissions elevation must ask the user, not auto-allow", event.Action)
	}
	if !shouldRequestPermission(promptShellTool{}, args, false, decision) {
		t.Fatal("shouldRequestPermission must be true for an additional-permissions request")
	}
}

func TestBuildPermissionEventKeepsAllowForOrdinaryAllowedCommand(t *testing.T) {
	call := ToolCall{ID: "call_2", Name: "bash", Arguments: `{}`}
	args := map[string]any{"command": "ls"}
	decision := &sandbox.Decision{Action: sandbox.ActionAllow}

	event, _ := buildPermissionEvent(call, promptShellTool{}, args, false, PermissionModeAsk, Options{}, decision)
	if event.Action == PermissionActionPrompt {
		t.Fatalf("Action = prompt for an ordinary allowed command; want allow (no spurious prompt)")
	}
	if shouldRequestPermission(promptShellTool{}, args, false, decision) {
		t.Fatal("shouldRequestPermission must be false for an ordinary sandbox-allowed command")
	}
}

func TestBuildPermissionEventReusesCoveredAdditionalPermissions(t *testing.T) {
	call := ToolCall{ID: "call_3", Name: "bash", Arguments: `{}`}
	args := map[string]any{
		"command":             "npm install",
		"sandbox_permissions": string(tools.SandboxPermissionsWithAdditionalPermissions),
		"additional_permissions": map[string]any{
			"network": map[string]any{"enabled": true},
		},
	}
	decision := &sandbox.Decision{Action: sandbox.ActionAllow, AutoAllowed: true}

	if shouldRequestPermission(promptShellTool{}, args, true, decision) {
		t.Fatal("an already-covered capability must not trigger another prompt")
	}
	event, ok := buildPermissionEvent(call, promptShellTool{}, args, true, PermissionModeAsk, Options{}, decision)
	if !ok {
		t.Fatal("covered capability should still produce an auditable allow event")
	}
	if event.Action != PermissionActionAllow {
		t.Fatalf("Action = %q, want allow for an already-covered capability", event.Action)
	}
}

func TestBuildPermissionEventOmitsGenericShellReasonFromPrompt(t *testing.T) {
	call := ToolCall{ID: "call_4", Name: "bash", Arguments: `{}`}
	args := map[string]any{"command": "make test"}
	decision := &sandbox.Decision{Action: sandbox.ActionPrompt, Reason: "runs a shell command"}

	event, ok := buildPermissionEvent(call, promptShellTool{}, args, false, PermissionModeAsk, Options{}, decision)
	if !ok {
		t.Fatal("generic shell approval must produce an event")
	}
	if event.Reason != "" {
		t.Fatalf("user-facing reason = %q, want omitted generic tool text", event.Reason)
	}
	if event.DecisionReason != "runs a shell command" {
		t.Fatalf("decision reason = %q, want raw audit reason retained", event.DecisionReason)
	}
}

func TestBuildPermissionEventPrefersPolicyReasonOverModelJustification(t *testing.T) {
	call := ToolCall{ID: "call_5", Name: "bash", Arguments: `{}`}
	args := map[string]any{
		"command":             "curl https://example.test",
		"sandbox_permissions": string(tools.SandboxPermissionsRequireEscalated),
		"justification":       "Run without sandboxing.",
	}
	decision := &sandbox.Decision{Action: sandbox.ActionPrompt, Reason: sandbox.ReasonNetworkBlocked}

	event, ok := buildPermissionEvent(call, promptShellTool{}, args, false, PermissionModeAsk, Options{}, decision)
	if !ok {
		t.Fatal("policy approval must produce an event")
	}
	if event.Reason != sandbox.ReasonNetworkBlocked {
		t.Fatalf("user-facing reason = %q, want policy reason %q", event.Reason, sandbox.ReasonNetworkBlocked)
	}
}
