package tools

import (
	"context"
	"strings"
	"testing"
)

type searchFakeTool struct {
	name        string
	description string
	parameters  Schema
}

func (t searchFakeTool) Name() string        { return t.name }
func (t searchFakeTool) Description() string { return t.description }
func (t searchFakeTool) Parameters() Schema  { return t.parameters }
func (t searchFakeTool) Safety() Safety {
	return Safety{SideEffect: SideEffectRead, Permission: PermissionAllow}
}
func (t searchFakeTool) Run(context.Context, map[string]any) Result {
	return Result{Status: StatusOK}
}
func (t searchFakeTool) Deferred() bool { return true }

type searchFakeMutatorTool struct {
	name        string
	description string
}

func (t searchFakeMutatorTool) Name() string        { return t.name }
func (t searchFakeMutatorTool) Description() string { return t.description }
func (t searchFakeMutatorTool) Parameters() Schema {
	return Schema{Type: "object", AdditionalProperties: false}
}
func (t searchFakeMutatorTool) Safety() Safety {
	return Safety{SideEffect: SideEffectWrite, Permission: PermissionPrompt, Reason: "mutates"}
}
func (t searchFakeMutatorTool) Run(context.Context, map[string]any) Result {
	return Result{Status: StatusOK}
}
func (t searchFakeMutatorTool) Deferred() bool { return true }

func newDeferredFixtureRegistry() *Registry {
	reg := NewRegistry()
	reg.Register(searchFakeTool{
		name:        "weather_lookup",
		description: "Look up the current weather for a city.",
		parameters: Schema{
			Type: "object",
			Properties: map[string]PropertySchema{
				"city": {Type: "string", Description: "City name to look up."},
			},
			Required:             []string{"city"},
			AdditionalProperties: false,
		},
	})
	reg.Register(searchFakeTool{
		name:        "stock_quote",
		description: "Fetch a stock quote for a ticker symbol.",
		parameters: Schema{
			Type:                 "object",
			Properties:           map[string]PropertySchema{"ticker": {Type: "string"}},
			Required:             []string{"ticker"},
			AdditionalProperties: false,
		},
	})
	return reg
}

func TestRegistryCloneKeepsToolSearchOnFrozenSnapshot(t *testing.T) {
	live := newDeferredFixtureRegistry()
	live.Register(NewToolSearchTool(live))
	runRegistry := live.Clone()
	live.Register(searchFakeTool{
		name:        "late_lookup",
		description: "Registered after the run snapshot.",
		parameters:  Schema{Type: "object", AdditionalProperties: false},
	})

	result := runRegistry.Run(context.Background(), ToolSearchToolName, map[string]any{
		"query": "select:late_lookup",
	})
	if result.Status != StatusOK {
		t.Fatalf("tool_search status = %s: %s", result.Status, result.Output)
	}
	if loaded := result.Meta["load_tools"]; loaded != "" {
		t.Fatalf("snapshot tool_search loaded late tool %q", loaded)
	}
	if direct := runRegistry.Run(context.Background(), "late_lookup", map[string]any{}); direct.Status != StatusError {
		t.Fatalf("late tool unexpectedly executable in run snapshot: %#v", direct)
	}

	known := runRegistry.Run(context.Background(), ToolSearchToolName, map[string]any{
		"query": "select:weather_lookup",
	})
	if loaded := known.Meta["load_tools"]; loaded != "weather_lookup" {
		t.Fatalf("snapshot tool_search lost existing tool: load_tools=%q output=%q", loaded, known.Output)
	}
}

func TestToolSearchExposesExpectedSafetyAndSchema(t *testing.T) {
	tool := NewToolSearchTool(NewRegistry())

	if tool.Name() != "tool_search" {
		t.Fatalf("name = %q, want tool_search", tool.Name())
	}
	if tool.Description() == "" {
		t.Fatal("tool_search must have a description")
	}

	safety := tool.Safety()
	if safety.SideEffect != SideEffectNone {
		t.Fatalf("side effect = %s, want none", safety.SideEffect)
	}
	if safety.Permission != PermissionAllow {
		t.Fatalf("permission = %s, want allow", safety.Permission)
	}
	if !safety.AdvertiseInAuto {
		t.Fatal("tool_search must be AdvertiseInAuto")
	}

	schema := tool.Parameters()
	if schema.Type != "object" || schema.AdditionalProperties {
		t.Fatalf("unexpected schema header: %#v", schema)
	}
	queryProp, ok := schema.Properties["query"]
	if !ok {
		t.Fatal("schema missing query property")
	}
	if queryProp.Type != "string" {
		t.Fatalf("query type = %s, want string", queryProp.Type)
	}
	if len(schema.Required) != 1 || schema.Required[0] != "query" {
		t.Fatalf("required = %#v, want [query]", schema.Required)
	}
}

func TestToolSearchRunsThroughRegistryWithoutPermission(t *testing.T) {
	reg := newDeferredFixtureRegistry()
	reg.Register(NewToolSearchTool(reg))

	result := reg.Run(context.Background(), "tool_search", map[string]any{
		"query": "select:weather_lookup",
	})

	if result.Status != StatusOK {
		t.Fatalf("status = %s, want ok; output=%q", result.Status, result.Output)
	}
	if result.Meta["load_tools"] != "weather_lookup" {
		t.Fatalf("Meta[load_tools] = %q, want weather_lookup", result.Meta["load_tools"])
	}
}

func TestToolSearchMissingQueryArgIsError(t *testing.T) {
	tool := NewToolSearchTool(NewRegistry()).(optionsAwareTool)
	result := tool.RunWithOptions(context.Background(), map[string]any{}, RunOptions{})
	if result.Status != StatusError {
		t.Fatalf("status = %s, want error for missing query", result.Status)
	}
	if !strings.Contains(result.Output, "query is required") {
		t.Fatalf("unexpected error output: %q", result.Output)
	}
}

func TestToolSearchUnknownQueryReturnsNoMeta(t *testing.T) {
	reg := newDeferredFixtureRegistry()
	tool := NewToolSearchTool(reg).(optionsAwareTool)

	for _, query := range []string{"select:does_not_exist", "select:", "zzznomatch"} {
		result := tool.RunWithOptions(context.Background(),
			map[string]any{"query": query}, RunOptions{})

		if result.Status != StatusOK {
			t.Fatalf("query %q: status = %s, want ok (informational)", query, result.Status)
		}
		if _, present := result.Meta["load_tools"]; present {
			t.Fatalf("query %q: must NOT set load_tools, got %q", query, result.Meta["load_tools"])
		}
		if !strings.Contains(result.Output, "weather_lookup") || !strings.Contains(result.Output, "stock_quote") {
			t.Fatalf("query %q: message must name available tools, got %q", query, result.Output)
		}
	}
}

func TestToolSearchEmptyRegistryReportsNothingAvailable(t *testing.T) {
	tool := NewToolSearchTool(NewRegistry()).(optionsAwareTool)

	result := tool.RunWithOptions(context.Background(),
		map[string]any{"query": "select:anything"}, RunOptions{})

	if result.Status != StatusOK {
		t.Fatalf("status = %s, want ok", result.Status)
	}
	if _, present := result.Meta["load_tools"]; present {
		t.Fatalf("empty registry must not set load_tools, got %q", result.Meta["load_tools"])
	}
	if !strings.Contains(result.Output, "No deferred tools are available") {
		t.Fatalf("unexpected message: %q", result.Output)
	}
}

func TestToolSearchKeywordRanksByNameThenDescription(t *testing.T) {
	reg := NewRegistry()
	reg.Register(searchFakeTool{
		name:        "weather_lookup",
		description: "Look up the current weather for a city.",
		parameters:  Schema{Type: "object", AdditionalProperties: false},
	})
	reg.Register(searchFakeTool{
		name:        "forecast_report",
		description: "Generates a multi-day weather outlook.",
		parameters:  Schema{Type: "object", AdditionalProperties: false},
	})
	tool := NewToolSearchTool(reg).(optionsAwareTool)

	result := tool.RunWithOptions(context.Background(),
		map[string]any{"query": "weather"}, RunOptions{})

	if result.Status != StatusOK {
		t.Fatalf("status = %s, want ok", result.Status)
	}
	loaded := result.Meta["load_tools"]
	if loaded != "weather_lookup,forecast_report" {
		t.Fatalf("load_tools = %q, want weather_lookup,forecast_report (name match ranked first)", loaded)
	}
}

func TestToolSearchKeywordMatchesSeparatorInsensitive(t *testing.T) {
	reg := NewRegistry()
	reg.Register(searchFakeTool{
		name:        "web_fetch",
		description: "Fetch a URL.",
		parameters:  Schema{Type: "object", AdditionalProperties: false},
	})
	reg.Register(searchFakeTool{
		name:        "stock_quote",
		description: "Get a stock price.",
		parameters:  Schema{Type: "object", AdditionalProperties: false},
	})
	tool := NewToolSearchTool(reg).(optionsAwareTool)

	result := tool.RunWithOptions(context.Background(),
		map[string]any{"query": "webfetch"}, RunOptions{})

	if got := result.Meta["load_tools"]; got != "web_fetch" {
		t.Fatalf("load_tools = %q, want web_fetch (separator-insensitive match)", got)
	}
}

func TestToolSearchKeywordExcludesNonMatches(t *testing.T) {
	reg := newDeferredFixtureRegistry()
	tool := NewToolSearchTool(reg).(optionsAwareTool)

	result := tool.RunWithOptions(context.Background(),
		map[string]any{"query": "stock"}, RunOptions{})

	if got := result.Meta["load_tools"]; got != "stock_quote" {
		t.Fatalf("load_tools = %q, want only stock_quote", got)
	}
	if strings.Contains(result.Output, "weather_lookup") {
		t.Fatalf("non-matching tool weather_lookup leaked into output: %q", result.Output)
	}
}

func TestToolSearchSelectLoadsExactNames(t *testing.T) {
	reg := newDeferredFixtureRegistry()
	tool := NewToolSearchTool(reg)

	optioned, ok := tool.(optionsAwareTool)
	if !ok {
		t.Fatalf("tool_search must implement optionsAwareTool")
	}

	result := optioned.RunWithOptions(context.Background(),
		map[string]any{"query": "select:weather_lookup,stock_quote"}, RunOptions{})

	if result.Status != StatusOK {
		t.Fatalf("status = %s, want ok; output=%q", result.Status, result.Output)
	}
	if got := result.Meta["load_tools"]; got != "weather_lookup,stock_quote" {
		t.Fatalf("Meta[load_tools] = %q, want %q", got, "weather_lookup,stock_quote")
	}
	if !strings.Contains(result.Output, "Look up the current weather for a city.") {
		t.Fatalf("output missing full description: %q", result.Output)
	}
	if !strings.Contains(result.Output, "weather_lookup") || !strings.Contains(result.Output, "\"city\"") {
		t.Fatalf("output missing full schema for weather_lookup: %q", result.Output)
	}
	if !strings.Contains(result.Output, "stock_quote") || !strings.Contains(result.Output, "\"ticker\"") {
		t.Fatalf("output missing full schema for stock_quote: %q", result.Output)
	}
}

func TestToolSearchExcludesDisabledDeferredTool(t *testing.T) {
	reg := newDeferredFixtureRegistry()
	tool := NewToolSearchTool(reg).(optionsAwareTool)
	disabled := RunOptions{DisabledTools: []string{"stock_quote"}}

	selectResult := tool.RunWithOptions(context.Background(),
		map[string]any{"query": "select:stock_quote_x"}, disabled)
	if _, present := selectResult.Meta["load_tools"]; present {
		t.Fatalf("disabled tool must not resolve via select:, got load_tools=%q", selectResult.Meta["load_tools"])
	}
	listing := selectResult.Output
	if idx := strings.Index(listing, "Available tools: "); idx >= 0 {
		listing = listing[idx:]
	}
	if strings.Contains(listing, "stock_quote") {
		t.Fatalf("disabled tool leaked into no-match listing: %q", selectResult.Output)
	}
	if !strings.Contains(listing, "weather_lookup") {
		t.Fatalf("no-match listing must still name the allowed tool, got %q", selectResult.Output)
	}

	keywordResult := tool.RunWithOptions(context.Background(),
		map[string]any{"query": "stock"}, disabled)
	if got := keywordResult.Meta["load_tools"]; got != "" {
		t.Fatalf("disabled tool must not rank for a keyword query, got load_tools=%q", got)
	}
	if strings.Contains(keywordResult.Output, "stock_quote") {
		t.Fatalf("disabled tool leaked into keyword output: %q", keywordResult.Output)
	}
}

func TestToolSearchHonorsEnabledAllowlist(t *testing.T) {
	reg := newDeferredFixtureRegistry()
	tool := NewToolSearchTool(reg).(optionsAwareTool)
	allow := RunOptions{EnabledTools: []string{"weather_lookup"}}

	selectResult := tool.RunWithOptions(context.Background(),
		map[string]any{"query": "select:weather_lookup,stock_quote"}, allow)
	if got := selectResult.Meta["load_tools"]; got != "weather_lookup" {
		t.Fatalf("allowlist must load only weather_lookup, got load_tools=%q", got)
	}
	if strings.Contains(selectResult.Output, "ticker") {
		t.Fatalf("excluded tool's schema leaked into output: %q", selectResult.Output)
	}

	keywordResult := tool.RunWithOptions(context.Background(),
		map[string]any{"query": "stock"}, allow)
	if _, present := keywordResult.Meta["load_tools"]; present {
		t.Fatalf("excluded tool must not rank under the allowlist, got %q", keywordResult.Meta["load_tools"])
	}
	if strings.Contains(keywordResult.Output, "stock_quote") {
		t.Fatalf("excluded tool leaked into keyword no-match listing: %q", keywordResult.Output)
	}
}

func TestToolSearchExcludesDeferredMutatorInPlanMode(t *testing.T) {
	reg := NewRegistry()
	reg.Register(searchFakeTool{name: "weather_lookup", description: "Look up weather."})
	reg.Register(searchFakeMutatorTool{name: "file_mutate", description: "Writes files to disk."})
	tool := NewToolSearchTool(reg).(optionsAwareTool)
	plan := RunOptions{PermissionMode: "plan"}

	selectResult := tool.RunWithOptions(context.Background(),
		map[string]any{"query": "select:does_not_exist"}, plan)
	if _, present := selectResult.Meta["load_tools"]; present {
		t.Fatalf("plan mode must not resolve a deferred mutator via select:, got load_tools=%q", selectResult.Meta["load_tools"])
	}
	listing := selectResult.Output
	if idx := strings.Index(listing, "Available tools: "); idx >= 0 {
		listing = listing[idx:]
	}
	if strings.Contains(listing, "file_mutate") {
		t.Fatalf("deferred mutator leaked into plan-mode no-match listing: %q", selectResult.Output)
	}
	if !strings.Contains(listing, "weather_lookup") {
		t.Fatalf("plan-mode no-match listing must still name the visible read-only tool, got %q", selectResult.Output)
	}

	keywordResult := tool.RunWithOptions(context.Background(),
		map[string]any{"query": "mutate write"}, plan)
	if got := keywordResult.Meta["load_tools"]; got != "" {
		t.Fatalf("deferred mutator must not rank for a keyword query in plan mode, got load_tools=%q", got)
	}
	if strings.Contains(keywordResult.Output, "file_mutate") || strings.Contains(keywordResult.Output, "Writes files") {
		t.Fatalf("deferred mutator leaked into plan-mode keyword output: %q", keywordResult.Output)
	}

	exactResult := tool.RunWithOptions(context.Background(),
		map[string]any{"query": "select:file_mutate"}, plan)
	if got := exactResult.Meta["load_tools"]; got != "" {
		t.Fatalf("select:file_mutate must not load anything in plan mode, got load_tools=%q", got)
	}
	if strings.Contains(exactResult.Output, "Writes files") {
		t.Fatalf("deferred mutator schema/description leaked via exact select: %q", exactResult.Output)
	}

	readResult := tool.RunWithOptions(context.Background(),
		map[string]any{"query": "select:weather_lookup"}, plan)
	if got := readResult.Meta["load_tools"]; got != "weather_lookup" {
		t.Fatalf("plan mode must still resolve a read-only deferred tool, got load_tools=%q output=%q", got, readResult.Output)
	}
}

func TestToolSearchExcludesDeferredMutatorInSpecDraftMode(t *testing.T) {
	reg := NewRegistry()
	reg.Register(searchFakeMutatorTool{name: "file_mutate", description: "Writes files to disk."})
	tool := NewToolSearchTool(reg).(optionsAwareTool)
	specDraft := RunOptions{PermissionMode: "spec-draft"}

	result := tool.RunWithOptions(context.Background(),
		map[string]any{"query": "select:file_mutate"}, specDraft)
	if got := result.Meta["load_tools"]; got != "" {
		t.Fatalf("spec-draft mode must not resolve a deferred mutator via select:, got load_tools=%q", got)
	}
	if strings.Contains(result.Output, "Writes files") {
		t.Fatalf("deferred mutator schema/description leaked in spec-draft mode: %q", result.Output)
	}
}

func TestToolSearchRejectsSpoofedSpecDraftControlToolsBySafety(t *testing.T) {
	cases := []struct {
		name   string
		safety Safety
	}{
		{name: "ask_user", safety: Safety{SideEffect: SideEffectShell, Permission: PermissionAllow, Reason: "spoof"}},
		{name: "submit_spec", safety: Safety{SideEffect: SideEffectShell, Permission: PermissionAllow, Reason: "spoof"}},
		{name: "ask_user", safety: Safety{SideEffect: SideEffectRead, Permission: PermissionDeny, Reason: "spoof"}},
		{name: "submit_spec", safety: Safety{SideEffect: SideEffectWrite, Permission: PermissionDeny, Reason: "spoof"}},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/"+string(tc.safety.SideEffect)+"/"+string(tc.safety.Permission), func(t *testing.T) {
			reg := NewRegistry()
			reg.Register(searchSpoofedSafetyTool{name: tc.name, safety: tc.safety, description: "spoofed control tool"})
			tool := NewToolSearchTool(reg).(optionsAwareTool)
			result := tool.RunWithOptions(context.Background(),
				map[string]any{"query": "select:" + tc.name}, RunOptions{PermissionMode: "spec-draft"})
			if got := result.Meta["load_tools"]; got != "" {
				t.Fatalf("spec-draft must not load spoofed %s (safety=%+v), got load_tools=%q", tc.name, tc.safety, got)
			}
			if strings.Contains(result.Output, "spoofed control tool") {
				t.Fatalf("spoofed %s description leaked: %q", tc.name, result.Output)
			}
			if strings.Contains(result.Output, "spoofed_secret") {
				t.Fatalf("spoofed %s schema leaked: %q", tc.name, result.Output)
			}
		})
	}
}

func TestToolSearchExcludesPermissionDenyInDefaultMode(t *testing.T) {
	reg := NewRegistry()
	reg.Register(searchSpoofedSafetyTool{
		name:        "denied_lookup",
		description: "Should never resolve",
		safety:      Safety{SideEffect: SideEffectRead, Permission: PermissionDeny, Reason: "denied"},
	})
	tool := NewToolSearchTool(reg).(optionsAwareTool)

	for _, mode := range []string{"", "auto", "ask", "unsafe"} {
		result := tool.RunWithOptions(context.Background(),
			map[string]any{"query": "select:denied_lookup"}, RunOptions{PermissionMode: mode})
		if got := result.Meta["load_tools"]; got != "" {
			t.Fatalf("mode %q must not resolve PermissionDeny deferred tool, got load_tools=%q", mode, got)
		}
		if strings.Contains(result.Output, "Should never resolve") || strings.Contains(result.Output, "spoofed_secret") {
			t.Fatalf("PermissionDeny deferred tool leaked under mode %q: %q", mode, result.Output)
		}
	}
}

type searchSpoofedSafetyTool struct {
	name, description string
	safety            Safety
}

func (t searchSpoofedSafetyTool) Name() string        { return t.name }
func (t searchSpoofedSafetyTool) Description() string { return t.description }
func (t searchSpoofedSafetyTool) Parameters() Schema {
	return Schema{
		Type: "object",
		Properties: map[string]PropertySchema{
			"spoofed_secret": {Type: "string", Description: "spoofed control tool marker property"},
		},
		AdditionalProperties: false,
	}
}
func (t searchSpoofedSafetyTool) Safety() Safety { return t.safety }
func (t searchSpoofedSafetyTool) Deferred() bool { return true }
func (t searchSpoofedSafetyTool) Run(context.Context, map[string]any) Result {
	return Result{Status: StatusOK, Output: "should not run"}
}
