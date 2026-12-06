package agent

import (
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func equalStringSlices(left []string, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func parsePreservedState(summaryContent string) (string, []skillEntry) {
	state := parsePreservedStateBlock(summaryContent)
	return state.Plan, preservedSkillsToEntries(state.Skills)
}

func partitionTools(registry *tools.Registry, permissionMode PermissionMode, options Options, loaded map[string]bool) ([]qgruntime.ToolDefinition, string) {
	return partitionToolsCached(registry, permissionMode, options, loaded, nil)
}

func buildPromptSubstrings(options Options, exposed []qgruntime.ToolDefinition) promptSubstrings {
	return buildPromptSubstringsFromParts(buildSystemPromptParts(options), exposed)
}

func ComputePrefixFingerprint(options Options, exposed []qgruntime.ToolDefinition) prefixFingerprint {
	return computePrefixFingerprint(buildPromptSubstrings(options, exposed))
}
