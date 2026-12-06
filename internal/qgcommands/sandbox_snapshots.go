package qgcommands

import (
	"sort"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
)

type SandboxPolicySnapshot struct {
	Mode             string `json:"mode"`
	Network          string `json:"network"`
	EnforceWorkspace bool   `json:"enforceWorkspace"`
	EffectiveMode    string `json:"effectiveMode,omitempty"`
}

type SandboxRiskSnapshot struct {
	Level      string   `json:"level"`
	Categories []string `json:"categories"`
	Reason     string   `json:"reason"`
}

type SandboxBlockSnapshot struct {
	Code        string `json:"code"`
	ToolName    string `json:"toolName,omitempty"`
	Action      string `json:"action"`
	Path        string `json:"path,omitempty"`
	Reason      string `json:"reason"`
	Recoverable bool   `json:"recoverable"`
}

type SandboxBackendSnapshot struct {
	Name            string `json:"name"`
	Available       bool   `json:"available"`
	Platform        string `json:"platform,omitempty"`
	Fallback        bool   `json:"fallback"`
	CommandWrapping bool   `json:"commandWrapping"`
	NativeIsolation bool   `json:"nativeIsolation"`
	Executable      string `json:"executable,omitempty"`
	Message         string `json:"message,omitempty"`
}

type SandboxPlanSnapshot struct {
	Policy        SandboxPolicySnapshot  `json:"policy"`
	Backend       SandboxBackendSnapshot `json:"backend"`
	Restrictions  []string               `json:"restrictions"`
	WorkspaceRoot string                 `json:"workspaceRoot,omitempty"`
	WriteRoots    []string               `json:"writeRoots,omitempty"`
}

type SandboxDecisionSnapshot struct {
	Action       string                `json:"action"`
	Reason       string                `json:"reason,omitempty"`
	Risk         SandboxRiskSnapshot   `json:"risk"`
	GrantMatched bool                  `json:"grantMatched"`
	Grant        *SandboxGrantSnapshot `json:"grant,omitempty"`
	Block        *SandboxBlockSnapshot `json:"block,omitempty"`
}

func SandboxPolicySnapshotFromPolicy(policy sandbox.Policy) SandboxPolicySnapshot {
	mode := strings.TrimSpace(string(policy.Mode))
	if mode == "" {
		mode = string(sandbox.ModeEnforce)
	}
	return SandboxPolicySnapshot{
		Mode:             string(policy.Mode),
		Network:          string(policy.Network),
		EnforceWorkspace: policy.EnforceWorkspace,
		EffectiveMode:    mode,
	}
}

func SandboxRiskSnapshotFromRisk(risk sandbox.Risk) SandboxRiskSnapshot {
	categories := append([]string(nil), risk.Categories...)
	sort.Strings(categories)
	return SandboxRiskSnapshot{
		Level:      string(risk.Level),
		Categories: categories,
		Reason:     strings.TrimSpace(risk.Reason),
	}
}

func SandboxBlockSnapshotFromBlock(block *sandbox.Block) *SandboxBlockSnapshot {
	if block == nil {
		return nil
	}
	return &SandboxBlockSnapshot{
		Code:        string(block.Code),
		ToolName:    strings.TrimSpace(block.ToolName),
		Action:      string(block.Action),
		Path:        strings.TrimSpace(block.Path),
		Reason:      strings.TrimSpace(block.Reason),
		Recoverable: block.Recoverable,
	}
}

func SandboxBackendSnapshotFromBackend(backend sandbox.Backend) SandboxBackendSnapshot {
	return SandboxBackendSnapshot{
		Name:            string(backend.Name),
		Available:       backend.Available,
		Platform:        strings.TrimSpace(backend.Platform),
		Fallback:        backend.Fallback,
		CommandWrapping: backend.CommandWrapping,
		NativeIsolation: backend.NativeIsolation,
		Executable:      strings.TrimSpace(backend.Executable),
		Message:         strings.TrimSpace(backend.Message),
	}
}

func SandboxPlanSnapshotFromPlan(plan sandbox.BackendPlan) SandboxPlanSnapshot {
	restrictions := make([]string, 0, len(plan.Restrictions))
	for _, restriction := range plan.Restrictions {
		if trimmed := strings.TrimSpace(restriction); trimmed != "" {
			restrictions = append(restrictions, trimmed)
		}
	}
	sort.Strings(restrictions)
	return SandboxPlanSnapshot{
		Policy:        SandboxPolicySnapshotFromPolicy(plan.Policy),
		Backend:       SandboxBackendSnapshotFromBackend(plan.Backend),
		Restrictions:  restrictions,
		WorkspaceRoot: strings.TrimSpace(plan.WorkspaceRoot),
	}
}

func SandboxDecisionSnapshotFromDecision(decision sandbox.Decision) SandboxDecisionSnapshot {
	snapshot := SandboxDecisionSnapshot{
		Action:       string(decision.Action),
		Reason:       strings.TrimSpace(decision.Reason),
		Risk:         SandboxRiskSnapshotFromRisk(decision.Risk),
		GrantMatched: decision.GrantMatched,
	}
	if decision.Grant != nil {
		grant := SandboxGrantSnapshotFromGrant(*decision.Grant)
		snapshot.Grant = &grant
	}
	snapshot.Block = SandboxBlockSnapshotFromBlock(decision.Block)
	return snapshot
}
