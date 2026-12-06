package tools

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

const ToolSearchToolName = "tool_search"

const toolSearchMaxKeywordMatches = 10

type toolSearchTool struct {
	baseTool
	registry *Registry
}

func NewToolSearchTool(registry *Registry) Tool {
	return toolSearchTool{
		baseTool: baseTool{
			name:        ToolSearchToolName,
			description: BuildToolSearchDescription(nil),
			parameters: Schema{
				Type: "object",
				Properties: map[string]PropertySchema{
					"query": {
						Type:        "string",
						Description: "Either \"select:Name1,Name2\" for exact tool names, or space-separated keywords to match tool names and descriptions.",
					},
				},
				Required:             []string{"query"},
				AdditionalProperties: false,
			},
			safety: Safety{
				SideEffect:      SideEffectNone,
				Permission:      PermissionAllow,
				Reason:          "Lists and loads already-registered tool schemas; performs no side effects.",
				AdvertiseInAuto: true,
			},
			capabilities: ToolCapabilities{Effect: EffectReadOnly, ThreadSafe: false},
		},
		registry: registry,
	}
}

func (tool toolSearchTool) cloneForRegistry(registry *Registry) Tool {
	tool.registry = registry
	return tool
}

func (tool toolSearchTool) Run(ctx context.Context, args map[string]any) Result {
	return tool.RunWithOptions(ctx, args, RunOptions{})
}

func (tool toolSearchTool) RunWithOptions(_ context.Context, args map[string]any, options RunOptions) Result {
	query, err := stringArg(args, "query", "", true)
	if err != nil {
		return errorResult("Error: Invalid arguments for tool_search: " + err.Error())
	}
	query = strings.TrimSpace(query)

	deferred := tool.visibleDeferredTools(options.EnabledTools, options.DisabledTools, options.PermissionMode)

	var matches []Tool
	if rest, ok := strings.CutPrefix(query, "select:"); ok {
		matches = tool.resolveExact(rest, deferred)
	} else {
		matches = tool.rankByKeyword(query, deferred)
	}

	alreadyAvailable := tool.eagerToolsForQuery(query, options.EnabledTools, options.DisabledTools, options.PermissionMode)

	if len(matches) == 0 {
		if len(alreadyAvailable) > 0 {
			return okResult(alreadyAvailableMessage(alreadyAvailable))
		}
		return okResult(tool.noMatchMessage(query, deferred))
	}

	names := make([]string, 0, len(matches))
	for _, match := range matches {
		names = append(names, match.Name())
	}
	output := renderLoadedTools(matches)
	if len(alreadyAvailable) > 0 {
		output += "\n\n" + alreadyAvailableMessage(alreadyAvailable)
	}
	return Result{
		Status: StatusOK,
		Output: output,
		Meta:   map[string]string{"load_tools": strings.Join(names, ",")},
	}
}

func (tool toolSearchTool) visibleDeferredTools(enabled []string, disabled []string, permissionMode string) []Tool {
	var deferred []Tool
	if tool.registry != nil {
		for _, candidate := range tool.registry.All() {
			if !ModelVisible(candidate) {
				continue
			}
			if !IsDeferred(candidate) {
				continue
			}
			if !toolAllowedByFilters(candidate.Name(), enabled, disabled) {
				continue
			}
			if !toolAdvertisedForPermissionMode(candidate, permissionMode) {
				continue
			}
			deferred = append(deferred, candidate)
		}
	}
	sort.Slice(deferred, func(left, right int) bool {
		return deferred[left].Name() < deferred[right].Name()
	})
	return deferred
}

func (tool toolSearchTool) visibleEagerToolNames(enabled []string, disabled []string, permissionMode string) map[string]bool {
	names := map[string]bool{}
	if tool.registry == nil {
		return names
	}
	for _, candidate := range tool.registry.All() {
		if !ModelVisible(candidate) {
			continue
		}
		if IsDeferred(candidate) || candidate.Name() == ToolSearchToolName {
			continue
		}
		if !toolAllowedByFilters(candidate.Name(), enabled, disabled) {
			continue
		}
		if !toolAdvertisedForPermissionMode(candidate, permissionMode) {
			continue
		}
		names[candidate.Name()] = true
	}
	return names
}

func (tool toolSearchTool) eagerToolsForQuery(query string, enabled []string, disabled []string, permissionMode string) []string {
	eager := tool.visibleEagerToolNames(enabled, disabled, permissionMode)
	if len(eager) == 0 {
		return nil
	}
	hit := map[string]bool{}
	if rest, ok := strings.CutPrefix(query, "select:"); ok {
		for _, raw := range strings.Split(rest, ",") {
			if name := strings.TrimSpace(raw); name != "" && eager[name] {
				hit[name] = true
			}
		}
	} else {
		keywords := strings.Fields(strings.ToLower(query))
		for name := range eager {
			lower := strings.ToLower(name)
			for _, keyword := range keywords {
				if strings.Contains(lower, keyword) {
					hit[name] = true
					break
				}
			}
		}
	}
	out := make([]string, 0, len(hit))
	for name := range hit {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func alreadyAvailableMessage(names []string) string {
	subject, verb := names[0], "is"
	if len(names) > 1 {
		subject, verb = strings.Join(names, ", "), "are"
	}
	return subject + " " + verb + " already in your tool list — call " +
		map[bool]string{true: "them", false: "it"}[len(names) > 1] +
		" directly. tool_search only loads deferred tools, not tools you already have."
}

func toolAllowedByFilters(name string, enabled []string, disabled []string) bool {
	if len(enabled) > 0 && !containsName(enabled, name) {
		return false
	}
	return !containsName(disabled, name)
}

const (
	PlanMode      = "plan"
	SpecDraftMode = "spec-draft"
)

func ToolAdvertisedForPermissionMode(tool Tool, permissionMode string) bool {
	if tool.Safety().Permission == PermissionDeny {
		return false
	}
	switch permissionMode {
	case PlanMode:
		if tool.Name() == "lsp_navigate" {
			return false
		}
		safety := tool.Safety()
		return safety.SideEffect == SideEffectRead && safety.Permission == PermissionAllow
	case SpecDraftMode:
		safety := tool.Safety()
		switch tool.Name() {
		case "update_plan":
			return false
		case "ask_user":
			return safety.SideEffect == SideEffectRead && safety.Permission == PermissionAllow
		case "submit_spec":
			return safety.SideEffect == SideEffectWrite && safety.Permission == PermissionAllow
		}
		return safety.SideEffect == SideEffectRead && safety.Permission == PermissionAllow
	default:
		return true
	}
}

func toolAdvertisedForPermissionMode(tool Tool, permissionMode string) bool {
	return ToolAdvertisedForPermissionMode(tool, permissionMode)
}

func containsName(names []string, name string) bool {
	for _, candidate := range names {
		if candidate == name {
			return true
		}
	}
	return false
}

func (tool toolSearchTool) resolveExact(list string, deferred []Tool) []Tool {
	byName := make(map[string]Tool, len(deferred))
	for _, candidate := range deferred {
		byName[candidate.Name()] = candidate
	}
	var matches []Tool
	seen := make(map[string]bool)
	for _, raw := range strings.Split(list, ",") {
		name := strings.TrimSpace(raw)
		if name == "" || seen[name] {
			continue
		}
		if candidate, ok := byName[name]; ok {
			seen[name] = true
			matches = append(matches, candidate)
		}
	}
	return matches
}

func (tool toolSearchTool) rankByKeyword(query string, deferred []Tool) []Tool {
	keywords := strings.Fields(strings.ToLower(query))
	if len(keywords) == 0 {
		return nil
	}
	type scored struct {
		tool  Tool
		score int
		order int
	}
	var ranked []scored
	for index, candidate := range deferred {
		name := strings.ToLower(candidate.Name())
		desc := strings.ToLower(candidate.Description())
		nameSquashed := squashSeparators(name)
		score := 0
		for _, keyword := range keywords {
			switch {
			case strings.Contains(name, keyword):
				score += 2
			case strings.Contains(nameSquashed, squashSeparators(keyword)):
				score++
			}
			if strings.Contains(desc, keyword) {
				score++
			}
		}
		if score > 0 {
			ranked = append(ranked, scored{tool: candidate, score: score, order: index})
		}
	}
	sort.SliceStable(ranked, func(left, right int) bool {
		if ranked[left].score != ranked[right].score {
			return ranked[left].score > ranked[right].score
		}
		return ranked[left].order < ranked[right].order
	})
	if len(ranked) > toolSearchMaxKeywordMatches {
		ranked = ranked[:toolSearchMaxKeywordMatches]
	}
	matches := make([]Tool, 0, len(ranked))
	for _, entry := range ranked {
		matches = append(matches, entry.tool)
	}
	return matches
}

func squashSeparators(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '_', '-', ' ', '.':
			return -1
		}
		return r
	}, s)
}

func (tool toolSearchTool) noMatchMessage(query string, deferred []Tool) string {
	if len(deferred) == 0 {
		return "No deferred tools are available to load."
	}
	names := make([]string, 0, len(deferred))
	for _, candidate := range deferred {
		names = append(names, candidate.Name())
	}
	return "No tools matched \"" + query + "\". Available tools: " + strings.Join(names, ", ") +
		`. Retry with query "select:Name1,Name2" using exact names.`
}

func renderLoadedTools(matches []Tool) string {
	var builder strings.Builder
	builder.WriteString("Loaded ")
	if len(matches) == 1 {
		builder.WriteString("1 tool")
	} else {
		builder.WriteString(strconv.Itoa(len(matches)))
		builder.WriteString(" tools")
	}
	builder.WriteString(". Full schemas follow; call them on the next turn.\n")
	for _, match := range matches {
		builder.WriteString("\n## ")
		builder.WriteString(match.Name())
		builder.WriteString("\n")
		builder.WriteString(match.Description())
		builder.WriteString("\n")
		schemaJSON, err := json.MarshalIndent(match.Parameters(), "", "  ")
		if err != nil {
			builder.WriteString("(schema unavailable)\n")
			continue
		}
		builder.WriteString("input schema:\n")
		builder.Write(schemaJSON)
		builder.WriteString("\n")
	}
	return builder.String()
}
