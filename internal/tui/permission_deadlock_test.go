package tui

import (
	"context"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
)

func permissionModel(t *testing.T) model {
	t.Helper()
	m := newModel(context.Background(), Options{})
	m.pending = true
	m.activeRunID = 7
	m.width = 96
	return m
}

func TestPermissionRequestNonPromptResolvesFailClosed(t *testing.T) {
	m := permissionModel(t)
	var got *agent.PermissionDecision
	decide := func(d agent.PermissionDecision) { got = &d }

	updated, _ := m.Update(permissionRequestMsg{
		runID:   7,
		request: agent.PermissionRequest{ToolCallID: "c1", ToolName: "bash", Action: agent.PermissionActionAllow},
		decide:  decide,
	})
	next := updated.(model)

	if got == nil {
		t.Fatal("DEADLOCK: decide was never called for a non-prompt request — the agent goroutine would park forever")
	}
	if got.Action != agent.PermissionDecisionDeny {
		t.Fatalf("decision = %q, want deny (fail closed — never silently grant an unsurfaced permission)", got.Action)
	}
	if next.pendingPermission != nil {
		t.Fatal("a non-prompt request must not open a pending prompt")
	}
}

func TestPermissionRequestStaleRunResolvesCancel(t *testing.T) {
	m := permissionModel(t)
	var got *agent.PermissionDecision
	decide := func(d agent.PermissionDecision) { got = &d }

	m.Update(permissionRequestMsg{
		runID:   3,
		request: agent.PermissionRequest{ToolCallID: "c1", ToolName: "bash", Action: agent.PermissionActionPrompt},
		decide:  decide,
	})

	if got == nil {
		t.Fatal("stale-run request was dropped without resolving — its agent goroutine would park")
	}
	if got.Action != agent.PermissionDecisionCancel {
		t.Fatalf("decision = %q, want cancel for a superseded run", got.Action)
	}
}

func TestPermissionRequestCancelActionResolvesCancel(t *testing.T) {
	m := permissionModel(t)
	var got *agent.PermissionDecision
	decide := func(d agent.PermissionDecision) { got = &d }

	m.Update(permissionRequestMsg{
		runID:   7,
		request: agent.PermissionRequest{ToolCallID: "c1", ToolName: "bash", Action: agent.PermissionActionCancel},
		decide:  decide,
	})
	if got == nil || got.Action != agent.PermissionDecisionCancel {
		t.Fatalf("cancel action must resolve as cancel, got %#v", got)
	}
}

func TestPermissionRequestPromptDefersToUser(t *testing.T) {
	m := permissionModel(t)
	resolved := false
	decide := func(agent.PermissionDecision) { resolved = true }

	updated, _ := m.Update(permissionRequestMsg{
		runID: 7,
		request: agent.PermissionRequest{
			ToolCallID: "c1", ToolName: "bash", Action: agent.PermissionActionPrompt,
			Reason: "runs a shell command", AvailableDecisions: []agent.PermissionDecisionAction{agent.PermissionDecisionAllow},
		},
		decide: decide,
	})
	next := updated.(model)

	if resolved {
		t.Fatal("a real prompt must not be auto-resolved; it awaits the user")
	}
	if next.pendingPermission == nil {
		t.Fatal("a prompt request must open a pending permission prompt")
	}
}
