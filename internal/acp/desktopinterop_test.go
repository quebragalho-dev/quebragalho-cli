package acp

// Cases where QG and a desktop ACP client disagreed about the wire; session/load history restore is fixed by #914, not here.

import (
	"errors"
	"fmt"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
)

func TestAnOfferedOptionIsAccepted(t *testing.T) {
	req := agent.PermissionRequest{ToolName: "bash"}

	options := buildPermissionOptions(req)
	if len(options) == 0 {
		t.Fatal("no options were offered")
	}

	for _, option := range options {
		decision := decisionFromOutcome(
			RequestPermissionOutcome{Outcome: OutcomeSelected, OptionID: option.OptionID},
			buildPermissionOptions(req),
		)
		if string(decision.Action) != option.OptionID {
			t.Fatalf("option %q was answered with %q (%s) — an offered option must be accepted",
				option.OptionID, decision.Action, decision.Reason)
		}
	}
}

func TestAnOptionThatWasNotOfferedIsStillRefused(t *testing.T) {
	req := agent.PermissionRequest{ToolName: "bash"}

	decision := decisionFromOutcome(
		RequestPermissionOutcome{Outcome: OutcomeSelected, OptionID: string(agent.PermissionDecisionAlwaysAllow)},
		buildPermissionOptions(req),
	)
	if decision.Action != agent.PermissionDecisionDeny {
		t.Fatalf("an unoffered broader grant was accepted as %q", decision.Action)
	}
}

func TestOfferedDecisionsMatchWhatWasSent(t *testing.T) {
	for _, req := range []agent.PermissionRequest{
		{ToolName: "bash"},
		{ToolName: "bash", AvailableDecisions: []agent.PermissionDecisionAction{
			agent.PermissionDecisionAllow,
			agent.PermissionDecisionAllowForSession,
			agent.PermissionDecisionDeny,
		}},
	} {
		offered := buildPermissionOptions(req)
		for _, option := range buildPermissionOptions(req) {
			if !actionOffered(option.OptionID, offered) {
				t.Fatalf("option %q was sent but is not in the offered set %v", option.OptionID, offered)
			}
		}
	}
}

func TestEveryOfferedOptionHasADistinctLabel(t *testing.T) {
	req := agent.PermissionRequest{
		ToolName: "request_permissions",
		AvailableDecisions: []agent.PermissionDecisionAction{
			agent.PermissionDecisionAllow,
			agent.PermissionDecisionAllowStrict,
			agent.PermissionDecisionAllowForSession,
			agent.PermissionDecisionDeny,
		},
	}

	seen := map[string]string{}
	for _, option := range buildPermissionOptions(req) {
		if previous, clash := seen[option.Name]; clash {
			t.Fatalf("options %q and %q share the label %q — a user cannot tell them apart",
				previous, option.OptionID, option.Name)
		}
		seen[option.Name] = option.OptionID
	}
}

func TestStrictAllowStillRoundTrips(t *testing.T) {
	req := agent.PermissionRequest{
		ToolName: "request_permissions",
		AvailableDecisions: []agent.PermissionDecisionAction{
			agent.PermissionDecisionAllow,
			agent.PermissionDecisionAllowStrict,
		},
	}
	decision := decisionFromOutcome(
		RequestPermissionOutcome{Outcome: OutcomeSelected, OptionID: string(agent.PermissionDecisionAllowStrict)},
		buildPermissionOptions(req),
	)
	if decision.Action != agent.PermissionDecisionAllowStrict {
		t.Fatalf("strict allow round-tripped as %q", decision.Action)
	}
}

func TestCancellingAPermissionEndsTheTurnAsCancelled(t *testing.T) {
	canceled := fmt.Errorf("%w for apply_patch", agent.ErrPermissionApprovalCanceled)

	reason, err := stopReasonFor(agent.Result{}, canceled)
	if err != nil {
		t.Fatalf("stopReasonFor returned an error for a cancellation: %v", err)
	}
	if reason != StopCancelled {
		t.Fatalf("stop reason = %q, want %q", reason, StopCancelled)
	}
}

func TestARealFailureIsStillAnError(t *testing.T) {
	failure := errors.New("provider exploded")

	if _, err := stopReasonFor(agent.Result{}, failure); !errors.Is(err, failure) {
		t.Fatalf("stopReasonFor(%v) = %v, want the failure preserved", failure, err)
	}
}

func TestPermissionCancellationSurvivesWrapping(t *testing.T) {
	if !errors.Is(fmt.Errorf("%w for bash", agent.ErrPermissionApprovalCanceled), agent.ErrPermissionApprovalCanceled) {
		t.Fatal("a wrapped permission cancellation was not recognised")
	}
	if errors.Is(errors.New("something else"), agent.ErrPermissionApprovalCanceled) {
		t.Fatal("an unrelated error was reported as a permission cancellation")
	}
}

func TestADecisionThatIsNotAnOptionCannotBeSelected(t *testing.T) {
	for _, toolName := range []string{"bash", "apply_patch"} {
		req := agent.PermissionRequest{
			ToolName: toolName,
			AvailableDecisions: []agent.PermissionDecisionAction{
				agent.PermissionDecisionAllow,
				agent.PermissionDecisionDeny,
				agent.PermissionDecisionCancel,
			},
		}
		options := buildPermissionOptions(req)

		for _, action := range req.AvailableDecisions {
			if actionOffered(string(action), options) {
				continue
			}
			decision := decisionFromOutcome(
				RequestPermissionOutcome{Outcome: OutcomeSelected, OptionID: string(action)},
				options,
			)
			if decision.Action != agent.PermissionDecisionDeny {
				t.Fatalf("%s: %q was never sent as an option but was accepted as %q",
					toolName, action, decision.Action)
			}
		}
	}
}

func TestCancellingThroughTheOutcomeStillWorks(t *testing.T) {
	options := buildPermissionOptions(agent.PermissionRequest{ToolName: "apply_patch"})

	decision := decisionFromOutcome(RequestPermissionOutcome{Outcome: OutcomeCancelled}, options)
	if decision.Action != agent.PermissionDecisionCancel {
		t.Fatalf("outcome=cancelled gave %q, want cancel", decision.Action)
	}
}
