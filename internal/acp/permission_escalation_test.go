package acp

import (
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
)

func escalationRequest(escalates bool) agent.PermissionRequest {
	return agent.PermissionRequest{
		ToolName: "bash",
		AvailableDecisions: []agent.PermissionDecisionAction{
			agent.PermissionDecisionAllow,
			agent.PermissionDecisionAllowPrefix,
			agent.PermissionDecisionAlwaysAllowPrefix,
			agent.PermissionDecisionDeny,
		},
		PrefixApprovalEscalates: escalates,
	}
}

func TestACPPrefixOptionsDiscloseLeavingTheSandbox(t *testing.T) {
	found := 0
	for _, option := range buildPermissionOptions(escalationRequest(true)) {
		action := agent.PermissionDecisionAction(option.OptionID)
		if action != agent.PermissionDecisionAllowPrefix && action != agent.PermissionDecisionAlwaysAllowPrefix {
			if strings.Contains(option.Name, "sandbox") {
				t.Errorf("option %q carries the disclosure but does not escalate", option.Name)
			}
			continue
		}
		found++
		if !strings.Contains(option.Name, "outside the sandbox") {
			t.Errorf("prefix option %q does not say the command leaves the sandbox", option.Name)
		}
	}
	if found != 2 {
		t.Fatalf("expected both prefix options, saw %d", found)
	}
}

func TestACPPrefixOptionsStaySilentWithoutEscalation(t *testing.T) {
	for _, option := range buildPermissionOptions(escalationRequest(false)) {
		if strings.Contains(option.Name, "sandbox") {
			t.Errorf("option %q warns about the sandbox when approving would not leave it", option.Name)
		}
	}
}

func TestACPDisclosureDoesNotDisturbTheOptionIDRoundTrip(t *testing.T) {
	request := escalationRequest(true)
	options := buildPermissionOptions(request)
	for _, option := range options {
		decision := decisionFromOutcome(
			RequestPermissionOutcome{Outcome: OutcomeSelected, OptionID: option.OptionID},
			options,
		)
		if string(decision.Action) != option.OptionID {
			t.Errorf("option id %q round-tripped to %q (%s)", option.OptionID, decision.Action, decision.Reason)
		}
	}
}
