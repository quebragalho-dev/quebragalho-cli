package acp

import (
	"encoding/json"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
)

func buildPermissionOptions(req agent.PermissionRequest) []PermissionOption {
	actions := offeredDecisions(req)
	options := make([]PermissionOption, 0, len(actions))
	for _, action := range actions {
		kind, name := optionKindFor(action, req.PrefixApprovalEscalates)
		if kind == "" {
			continue
		}
		options = append(options, PermissionOption{
			OptionID: string(action),
			Name:     name,
			Kind:     kind,
		})
	}
	return options
}

func offeredDecisions(req agent.PermissionRequest) []agent.PermissionDecisionAction {
	if len(req.AvailableDecisions) > 0 {
		return req.AvailableDecisions
	}
	return []agent.PermissionDecisionAction{
		agent.PermissionDecisionAllow,
		agent.PermissionDecisionDeny,
	}
}

func optionKindFor(action agent.PermissionDecisionAction, escalates bool) (kind, name string) {
	switch action {
	case agent.PermissionDecisionAllow:
		return PermAllowOnce, "Allow"
	case agent.PermissionDecisionAllowStrict:
		return PermAllowOnce, "Allow with strict review"
	case agent.PermissionDecisionAllowForSession:
		return PermAllowAlways, "Allow for this session"
	case agent.PermissionDecisionAllowPrefix:
		return PermAllowAlways, withSandboxEscalationNote("Allow this command for the session", escalates)
	case agent.PermissionDecisionAlwaysAllow:
		return PermAllowAlways, "Always allow"
	case agent.PermissionDecisionAlwaysAllowPrefix:
		return PermAllowAlways, withSandboxEscalationNote("Always allow this command", escalates)
	case agent.PermissionDecisionDeny:
		return PermRejectOnce, "Reject"
	case agent.PermissionDecisionCancel:
		return "", ""
	default:
		return "", ""
	}
}

func decisionFromOutcome(outcome RequestPermissionOutcome, offered []PermissionOption) agent.PermissionDecision {
	switch outcome.Outcome {
	case OutcomeCancelled:
		return agent.PermissionDecision{Action: agent.PermissionDecisionCancel, Reason: "client cancelled"}
	case OutcomeSelected:
		if actionOffered(outcome.OptionID, offered) {
			return agent.PermissionDecision{Action: agent.PermissionDecisionAction(outcome.OptionID)}
		}
		return agent.PermissionDecision{Action: agent.PermissionDecisionDeny, Reason: "permission option was not offered"}
	default:
		return agent.PermissionDecision{Action: agent.PermissionDecisionDeny, Reason: "no permission outcome"}
	}
}

func actionOffered(optionID string, offered []PermissionOption) bool {
	for _, option := range offered {
		if option.OptionID == optionID {
			return true
		}
	}
	return false
}

func permissionToolCall(req agent.PermissionRequest) ToolCallUpdate {
	args := marshalArgs(req.Args)
	upd := ToolCallUpdate{
		ToolCallID: req.ToolCallID,
		Title:      toolTitle(req.ToolName, string(args)),
		Kind:       toolKindFor(req.ToolName),
		Status:     ToolStatusPending,
		RawInput:   rawInputBytes(args),
	}
	attachBrowserToolDetails(&upd, req.ToolName)
	return upd
}

func marshalArgs(args map[string]any) []byte {
	if len(args) == 0 {
		return nil
	}
	data, err := json.Marshal(args)
	if err != nil {
		return nil
	}
	return data
}

func rawInputBytes(data []byte) json.RawMessage {
	if len(data) == 0 || !json.Valid(data) {
		return nil
	}
	return json.RawMessage(data)
}

func withSandboxEscalationNote(name string, escalates bool) string {
	if !escalates {
		return name
	}
	return name + " (runs outside the sandbox)"
}
