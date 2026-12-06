package qgcommands

import (
	"sort"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
)

type SandboxGrantSnapshot struct {
	ToolName   string `json:"toolName"`
	Decision   string `json:"decision"`
	ApprovedAt string `json:"approvedAt,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

type SandboxGrantMatchSnapshot struct {
	ToolName string                `json:"toolName"`
	Matched  bool                  `json:"matched"`
	Grant    *SandboxGrantSnapshot `json:"grant,omitempty"`
}

func SandboxGrantSnapshotFromGrant(grant sandbox.Grant) SandboxGrantSnapshot {
	return SandboxGrantSnapshot{
		ToolName:   strings.TrimSpace(grant.ToolName),
		Decision:   string(grant.Decision),
		ApprovedAt: strings.TrimSpace(grant.ApprovedAt),
		Reason:     redaction.RedactString(strings.TrimSpace(grant.Reason), redaction.Options{}),
	}
}

func SandboxGrantSnapshots(grants []sandbox.Grant) []SandboxGrantSnapshot {
	snapshots := make([]SandboxGrantSnapshot, 0, len(grants))
	for _, grant := range grants {
		snapshots = append(snapshots, SandboxGrantSnapshotFromGrant(grant))
	}
	sort.SliceStable(snapshots, func(left, right int) bool {
		return snapshots[left].ToolName < snapshots[right].ToolName
	})
	return snapshots
}

func SandboxGrantMatchSnapshotFromLookup(toolName string, lookup sandbox.GrantLookup) SandboxGrantMatchSnapshot {
	match := SandboxGrantMatchSnapshot{
		ToolName: strings.TrimSpace(toolName),
		Matched:  lookup.Matched,
	}
	if !lookup.Matched {
		return match
	}
	snapshot := SandboxGrantSnapshotFromGrant(lookup.Grant)
	match.Grant = &snapshot
	return match
}
