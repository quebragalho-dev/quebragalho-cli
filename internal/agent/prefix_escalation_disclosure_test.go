package agent

import (
	"path/filepath"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func escalatingEngine(t *testing.T) *sandbox.Engine {
	t.Helper()
	policy := sandbox.DefaultPolicy()
	policy.DenyRead = nil
	return sandbox.NewEngine(sandbox.EngineOptions{WorkspaceRoot: t.TempDir(), Policy: policy})
}

func nonEscalatingEngine(t *testing.T) *sandbox.Engine {
	t.Helper()
	root := t.TempDir()
	policy := sandbox.DefaultPolicy()
	policy.DenyRead = []string{filepath.Join(root, "secret.txt")}
	return sandbox.NewEngine(sandbox.EngineOptions{WorkspaceRoot: root, Policy: policy})
}

func TestPrefixEscalationDisclosureMatchesTheArgsRewrite(t *testing.T) {
	escalating := Options{Sandbox: escalatingEngine(t)}
	denied := Options{Sandbox: nonEscalatingEngine(t)}

	cases := []struct {
		name     string
		toolName string
		args     map[string]any
		options  Options
	}{
		{"plain bash command", "bash", map[string]any{"command": "go test ./..."}, escalating},
		{"plain exec_command", "exec_command", map[string]any{"cmd": "go build ./..."}, escalating},
		{"not a shell tool", "read_file", map[string]any{"path": "go.mod"}, escalating},
		{"no sandbox configured", "bash", map[string]any{"command": "go test ./..."}, Options{}},
		{"escalation refused by denied reads", "bash", map[string]any{"command": "go test ./..."}, denied},
		{
			"call already asks for escalation",
			"bash",
			map[string]any{"command": "go test ./...", "sandbox_permissions": string(tools.SandboxPermissionsRequireEscalated)},
			escalating,
		},
		{
			"call already asks for additional permissions",
			"bash",
			map[string]any{"command": "go test ./...", "sandbox_permissions": string(tools.SandboxPermissionsWithAdditionalPermissions)},
			escalating,
		},
		{
			"unrecognized sandbox_permissions value",
			"bash",
			map[string]any{"command": "go test ./...", "sandbox_permissions": "all"},
			escalating,
		},
		{"empty args", "bash", map[string]any{}, escalating},
		{"nil args", "bash", nil, escalating},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			disclosed := shellPrefixApprovalEscalates(testCase.toolName, testCase.args, testCase.options)

			rewritten := shellExecutionArgsForApproval(testCase.toolName, testCase.args, PermissionDecisionAllowPrefix, testCase.options)
			escalates := shellCommandRequiresEscalated(rewritten) && !shellCommandRequiresEscalated(testCase.args)

			if disclosed != escalates {
				t.Fatalf("prompt discloses escalation=%v but approving actually escalates=%v; the prompt and the rewrite disagree, which is the consent gap this guards", disclosed, escalates)
			}
		})
	}
}

func TestOnlyPrefixDecisionsEscalate(t *testing.T) {
	escalating := map[PermissionDecisionAction]bool{
		PermissionDecisionAllowPrefix:       true,
		PermissionDecisionAlwaysAllowPrefix: true,
	}
	for _, action := range []PermissionDecisionAction{
		PermissionDecisionAllow,
		PermissionDecisionAllowStrict,
		PermissionDecisionAllowForSession,
		PermissionDecisionAllowPrefix,
		PermissionDecisionAlwaysAllowPrefix,
		PermissionDecisionAlwaysAllow,
		PermissionDecisionDeny,
		PermissionDecisionCancel,
	} {
		if got := shellPrefixApprovalBypassesSandbox(action); got != escalating[action] {
			t.Errorf("decision %q bypasses sandbox=%v, want %v", action, got, escalating[action])
		}
	}
}
