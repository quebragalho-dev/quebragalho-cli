package agent

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func TestOptionsDeferThresholdFieldExists(t *testing.T) {
	options := Options{DeferThreshold: 10}
	if options.DeferThreshold != 10 {
		t.Fatalf("expected DeferThreshold 10, got %d", options.DeferThreshold)
	}
}

func TestToolResultLoadedToolsField(t *testing.T) {
	result := ToolResult{LoadedTools: []string{"Alpha", "Beta"}}
	if len(result.LoadedTools) != 2 || result.LoadedTools[0] != "Alpha" || result.LoadedTools[1] != "Beta" {
		t.Fatalf("expected LoadedTools [Alpha Beta], got %#v", result.LoadedTools)
	}
	if (ToolResult{}).LoadedTools != nil {
		t.Fatalf("expected nil LoadedTools by default")
	}
}

type loadSignalTool struct{ value string }

func (t loadSignalTool) Name() string        { return "load_signal" }
func (t loadSignalTool) Description() string { return "emits a load_tools signal" }
func (t loadSignalTool) Parameters() tools.Schema {
	return tools.Schema{Type: "object", AdditionalProperties: false}
}
func (t loadSignalTool) Safety() tools.Safety {
	return tools.Safety{SideEffect: tools.SideEffectRead, Permission: tools.PermissionAllow}
}
func (t loadSignalTool) Run(_ context.Context, _ map[string]any) tools.Result {
	return tools.Result{Status: tools.StatusOK, Output: "ok"}
}
func (t loadSignalTool) RunWithOptions(_ context.Context, _ map[string]any, _ tools.RunOptions) tools.Result {
	return tools.Result{Status: tools.StatusOK, Output: "ok", Meta: map[string]string{"load_tools": t.value}}
}

func TestExecuteToolCallLiftsLoadTools(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(loadSignalTool{value: " Alpha , Beta ,, "})

	result, abortErr := executeToolCall(
		context.Background(),
		registry,
		ToolCall{ID: "c1", Name: "load_signal", Arguments: ""},
		PermissionModeAuto,
		Options{},
	)
	if abortErr != nil {
		t.Fatalf("unexpected abort error: %v", abortErr)
	}
	want := []string{"Alpha", "Beta"}
	if len(result.LoadedTools) != len(want) {
		t.Fatalf("expected LoadedTools %#v, got %#v", want, result.LoadedTools)
	}
	for i := range want {
		if result.LoadedTools[i] != want[i] {
			t.Fatalf("expected LoadedTools %#v, got %#v", want, result.LoadedTools)
		}
	}
}

func TestExecuteToolCallNoLoadToolsMetaLeavesNil(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(secretEmittingTool{output: "plain"})

	result, abortErr := executeToolCall(
		context.Background(),
		registry,
		ToolCall{ID: "c1", Name: "leak", Arguments: ""},
		PermissionModeAuto,
		Options{},
	)
	if abortErr != nil {
		t.Fatalf("unexpected abort error: %v", abortErr)
	}
	if result.LoadedTools != nil {
		t.Fatalf("expected nil LoadedTools for a tool with no load_tools meta, got %#v", result.LoadedTools)
	}
}

type fakeDeferredTool struct {
	name string
	desc string
}

func (t fakeDeferredTool) Name() string        { return t.name }
func (t fakeDeferredTool) Description() string { return t.desc }
func (t fakeDeferredTool) Parameters() tools.Schema {
	return tools.Schema{Type: "object", AdditionalProperties: false}
}
func (t fakeDeferredTool) Safety() tools.Safety {
	return tools.Safety{SideEffect: tools.SideEffectRead, Permission: tools.PermissionAllow}
}
func (t fakeDeferredTool) Run(_ context.Context, _ map[string]any) tools.Result {
	return tools.Result{Status: tools.StatusOK, Output: "ok"}
}
func (t fakeDeferredTool) Deferred() bool { return true }

type fakeToolSearchTool struct{}

func (fakeToolSearchTool) Name() string        { return "tool_search" }
func (fakeToolSearchTool) Description() string { return "load deferred tool schemas" }
func (fakeToolSearchTool) Parameters() tools.Schema {
	return tools.Schema{Type: "object", AdditionalProperties: false}
}
func (fakeToolSearchTool) Safety() tools.Safety {
	return tools.Safety{SideEffect: tools.SideEffectNone, Permission: tools.PermissionAllow, AdvertiseInAuto: true}
}
func (fakeToolSearchTool) Run(_ context.Context, _ map[string]any) tools.Result {
	return tools.Result{Status: tools.StatusOK, Output: "ok"}
}

func toolDefinitionByName(definitions []qgruntime.ToolDefinition, name string) *qgruntime.ToolDefinition {
	for i := range definitions {
		if definitions[i].Name == name {
			return &definitions[i]
		}
	}
	return nil
}

func assertNoDeferredDiscoveryMessage(t *testing.T, request qgruntime.CompletionRequest) {
	t.Helper()
	for _, message := range request.Messages {
		if message.Role == qgruntime.MessageRoleUser && strings.Contains(message.Content, "Deferred tools:") {
			t.Fatalf("deferred discovery must not be appended as a user message: %q", message.Content)
		}
	}
}

func TestPartitionToolsInactiveIsByteIdenticalAndDropsToolSearch(t *testing.T) {
	root := t.TempDir()
	registry := tools.NewRegistry()
	registry.Register(tools.NewScopedReadFileTool(root, nil))
	registry.Register(fakeDeferredTool{name: "mcp__srv__a", desc: "tool a"})
	registry.Register(fakeToolSearchTool{})

	options := Options{DeferThreshold: 0} // 0 => deferral disabled => inactive path.

	exposed, reminder := partitionTools(registry, PermissionModeAuto, options, map[string]bool{})

	if reminder != "" {
		t.Fatalf("expected empty reminder on inactive path, got %q", reminder)
	}

	reference := legacyToolDefinitions(registry, PermissionModeAuto, options)
	if !reflect.DeepEqual(exposed, reference) {
		t.Fatalf("inactive partition not byte-identical to legacy toolDefinitions:\n got %#v\nwant %#v", exposed, reference)
	}

	for _, def := range exposed {
		if def.Name == "tool_search" {
			t.Fatalf("tool_search must be dropped on inactive path, got %#v", exposed)
		}
	}
	wantNames := map[string]bool{"read_file": true, "mcp__srv__a": true}
	if len(exposed) != len(wantNames) {
		t.Fatalf("expected %d exposed tools, got %d: %#v", len(wantNames), len(exposed), exposed)
	}
	for _, def := range exposed {
		if !wantNames[def.Name] {
			t.Fatalf("unexpected exposed tool %q", def.Name)
		}
		if def.Name == "mcp__srv__a" && def.Parameters["type"] != "object" {
			t.Fatalf("expected full schema for deferred tool on inactive path, got %#v", def.Parameters)
		}
	}
}

func legacyToolDefinitions(registry *tools.Registry, permissionMode PermissionMode, options Options) []qgruntime.ToolDefinition {
	definitions := make([]qgruntime.ToolDefinition, 0)
	for _, tool := range registry.All() {
		if !ToolVisible(tool, permissionMode, options.EnabledTools, options.DisabledTools) {
			continue
		}
		if tool.Name() == tools.ToolSearchToolName {
			continue
		}
		definitions = append(definitions, qgruntime.ToolDefinition{
			Name:        tool.Name(),
			Description: tool.Description(),
			Parameters:  schemaToRuntimeMap(tool.Parameters()),
		})
	}
	sort.Slice(definitions, func(left, right int) bool {
		return definitions[left].Name < definitions[right].Name
	})
	return definitions
}

func TestPartitionToolsBelowThresholdInactive(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(fakeDeferredTool{name: "mcp__srv__a", desc: "a"})
	registry.Register(fakeDeferredTool{name: "mcp__srv__b", desc: "b"})

	exposed, reminder := partitionTools(registry, PermissionModeAuto, Options{DeferThreshold: 10}, map[string]bool{})
	if reminder != "" {
		t.Fatalf("expected empty reminder below threshold, got %q", reminder)
	}
	if len(exposed) != 2 {
		t.Fatalf("expected both deferred tools exposed below threshold, got %#v", exposed)
	}
}

func TestPartitionToolsDisabledDeferredDropsBelowThresholdInactive(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(fakeDeferredTool{name: "mcp__srv__alpha", desc: "alpha"})
	registry.Register(fakeDeferredTool{name: "mcp__srv__beta", desc: "beta"})

	exposed, reminder := partitionTools(registry, PermissionModeAuto, Options{
		DeferThreshold: 2,
		DisabledTools:  []string{"mcp__srv__beta"},
	}, map[string]bool{})

	if reminder != "" {
		t.Fatalf("expected inactive path (empty reminder) when a disable drops eligible below threshold, got %q", reminder)
	}
	if len(exposed) != 1 || exposed[0].Name != "mcp__srv__alpha" {
		t.Fatalf("expected only mcp__srv__alpha exposed on inactive path, got %#v", exposed)
	}
	if exposed[0].Parameters["type"] != "object" {
		t.Fatalf("surviving deferred tool must keep its full schema on inactive path, got %#v", exposed[0].Parameters)
	}
}

func TestPartitionToolsActiveExcludesDisabledDeferredFromDiscoveryAndExposed(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(fakeDeferredTool{name: "mcp__srv__alpha", desc: "alpha"})
	registry.Register(fakeDeferredTool{name: "mcp__srv__beta", desc: "beta"})
	registry.Register(fakeDeferredTool{name: "mcp__srv__gamma", desc: "gamma"})
	registry.Register(fakeToolSearchTool{}) // usable loader => deferral can activate

	exposed, discovery := partitionTools(registry, PermissionModeAuto, Options{
		DeferThreshold: 2,
		DisabledTools:  []string{"mcp__srv__beta"},
	}, map[string]bool{})

	if discovery == "" {
		t.Fatalf("expected active path with discovery text for the unloaded tools")
	}
	if strings.Contains(discovery, "mcp__srv__beta") {
		t.Fatalf("disabled deferred tool must not appear in discovery text, got %q", discovery)
	}
	for _, def := range exposed {
		if def.Name == "mcp__srv__beta" {
			t.Fatalf("disabled deferred tool must not be exposed, got %#v", exposed)
		}
	}
	search := toolDefinitionByName(exposed, tools.ToolSearchToolName)
	if search == nil {
		t.Fatalf("tool_search must be exposed on active path, got %#v", exposed)
	}
	if search.Description != discovery {
		t.Fatalf("tool_search description must carry discovery text\n got: %q\nwant: %q", search.Description, discovery)
	}
	if !strings.Contains(discovery, "mcp") {
		t.Fatalf("discovery text must list the surviving deferred source, got %q", discovery)
	}
}

func TestPartitionToolsActiveHidesUnloadedExposesLoaded(t *testing.T) {
	root := t.TempDir()
	registry := tools.NewRegistry()
	registry.Register(tools.NewScopedReadFileTool(root, nil)) // non-deferred builtin
	registry.Register(fakeToolSearchTool{})                   // non-deferred, must stay exposed
	registry.Register(fakeDeferredTool{name: "mcp__srv__alpha", desc: "alpha tool"})
	registry.Register(fakeDeferredTool{name: "mcp__srv__beta", desc: "beta tool"})

	loaded := map[string]bool{"mcp__srv__alpha": true}

	exposed, discovery := partitionTools(registry, PermissionModeAuto, Options{DeferThreshold: 2}, loaded)

	exposedNames := map[string]bool{}
	for _, def := range exposed {
		exposedNames[def.Name] = true
	}
	if !exposedNames["read_file"] {
		t.Fatalf("expected builtin read_file exposed, got %#v", exposed)
	}
	if !exposedNames["tool_search"] {
		t.Fatalf("expected tool_search exposed on active path, got %#v", exposed)
	}
	if !exposedNames["mcp__srv__alpha"] {
		t.Fatalf("expected loaded deferred tool exposed, got %#v", exposed)
	}
	if exposedNames["mcp__srv__beta"] {
		t.Fatalf("unloaded deferred tool must be hidden from exposed, got %#v", exposed)
	}
	if discovery == "" {
		t.Fatalf("expected non-empty discovery text for the hidden tool")
	}
	search := toolDefinitionByName(exposed, tools.ToolSearchToolName)
	if search == nil {
		t.Fatalf("expected tool_search exposed on active path, got %#v", exposed)
	}
	if search.Description != discovery || !strings.Contains(search.Description, "mcp") {
		t.Fatalf("tool_search description must carry discovery source, got %q", search.Description)
	}
	if !strings.Contains(search.Description, "mcp__srv__alpha") {
		t.Fatalf("stable tool_search catalog must retain already-loaded tool names, got %q", search.Description)
	}
	if !strings.Contains(search.Description, "mcp__srv__beta") {
		t.Fatalf("tool_search description must list exact hidden tool names, got %q", search.Description)
	}
}

func TestPartitionToolsActiveNothingHiddenKeepsStableCatalog(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(fakeDeferredTool{name: "mcp__srv__alpha", desc: "alpha"})
	registry.Register(fakeDeferredTool{name: "mcp__srv__beta", desc: "beta"})
	registry.Register(fakeToolSearchTool{}) // usable loader => deferral can activate

	loaded := map[string]bool{"mcp__srv__alpha": true, "mcp__srv__beta": true}
	exposed, reminder := partitionTools(registry, PermissionModeAuto, Options{DeferThreshold: 2}, loaded)

	exposedNames := map[string]bool{}
	for _, def := range exposed {
		exposedNames[def.Name] = true
	}
	if !exposedNames["mcp__srv__alpha"] || !exposedNames["mcp__srv__beta"] {
		t.Fatalf("expected both loaded deferred tools exposed, got %#v", exposed)
	}
	if !exposedNames["tool_search"] {
		t.Fatalf("expected tool_search exposed on active path, got %#v", exposed)
	}
	if !strings.Contains(reminder, "mcp__srv__alpha") || !strings.Contains(reminder, "mcp__srv__beta") {
		t.Fatalf("stable catalog must retain all deferred names after loading, got %q", reminder)
	}
}

func TestRunLoadsDeferredToolThenAdvertisesNextTurn(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(loadSignalTool{value: "mcp__srv__alpha"})
	registry.Register(fakeDeferredTool{name: "mcp__srv__alpha", desc: "alpha tool"})
	registry.Register(fakeDeferredTool{name: "mcp__srv__beta", desc: "beta tool"})
	registry.Register(tools.NewToolSearchTool(registry))

	provider := &mockProvider{turns: [][]qgruntime.StreamEvent{
		{ // turn 1: call load_signal
			{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "c1", ToolName: "load_signal"},
			{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "c1"},
			{Type: qgruntime.StreamEventDone},
		},
		{ // turn 2: final answer
			{Type: qgruntime.StreamEventText, Content: "done"},
			{Type: qgruntime.StreamEventDone},
		},
	}}

	result, err := Run(context.Background(), "go", provider, Options{
		Registry:       registry,
		DeferThreshold: 2, // 2 deferred tools => active
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(provider.requests) != 2 {
		t.Fatalf("expected two turns, got %d", len(provider.requests))
	}

	turn1Tools := map[string]bool{}
	for _, def := range provider.requests[0].Tools {
		turn1Tools[def.Name] = true
	}
	if turn1Tools["mcp__srv__alpha"] {
		t.Fatalf("turn 1 must not advertise the not-yet-loaded deferred tool")
	}
	assertNoDeferredDiscoveryMessage(t, provider.requests[0])
	search1 := toolDefinitionByName(provider.requests[0].Tools, tools.ToolSearchToolName)
	if search1 == nil {
		t.Fatalf("turn 1 must expose tool_search, got %#v", provider.requests[0].Tools)
	}
	if !strings.Contains(search1.Description, "Tool discovery") || !strings.Contains(search1.Description, "mcp") {
		t.Fatalf("tool_search description must carry deferred discovery, got %q", search1.Description)
	}

	turn2Tools := map[string]bool{}
	for _, def := range provider.requests[1].Tools {
		turn2Tools[def.Name] = true
	}
	if !turn2Tools["mcp__srv__alpha"] {
		t.Fatalf("turn 2 must advertise the loaded deferred tool, got %#v", provider.requests[1].Tools)
	}
	if turn2Tools["mcp__srv__beta"] {
		t.Fatalf("beta was never loaded; it must stay hidden in turn 2")
	}

	for _, m := range result.Messages {
		if m.Role == qgruntime.MessageRoleUser && strings.Contains(m.Content, "Tool discovery") {
			t.Fatalf("deferred discovery must not be persisted in result.Messages")
		}
	}
}

func TestRunReactiveRetryKeepsLoadedDeferredToolAndDiscovery(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(loadSignalTool{value: "mcp__srv__alpha"})
	registry.Register(fakeDeferredTool{name: "mcp__srv__alpha", desc: "alpha tool"})
	registry.Register(fakeDeferredTool{name: "mcp__srv__beta", desc: "beta tool"})
	registry.Register(tools.NewToolSearchTool(registry))

	provider := &mockProvider{turns: [][]qgruntime.StreamEvent{
		{ // turn 1: call load_signal
			{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "c1", ToolName: "load_signal"},
			{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "c1"},
			{Type: qgruntime.StreamEventDone},
		},
		{ // turn 2: mid-stream context-limit error -> reactive compaction
			{Type: qgruntime.StreamEventError, Error: "prompt is too long: 250000 tokens > 200000 maximum"},
		},
		{ // summarize call inside Compact
			{Type: qgruntime.StreamEventText, Content: "SUMMARY"},
			{Type: qgruntime.StreamEventDone},
		},
		{ // retry of turn 2 after compaction: final answer
			{Type: qgruntime.StreamEventText, Content: "done"},
			{Type: qgruntime.StreamEventDone},
		},
	}}

	bigPrompt := strings.Repeat("work on this task. ", 2000)
	result, err := Run(context.Background(), bigPrompt, provider, Options{
		Registry:               registry,
		DeferThreshold:         2, // 2 deferred tools => active
		ContextWindow:          1_000_000,
		CompactionPreserveLast: 2,
	})
	if err != nil {
		t.Fatalf("run returned error: %v", err)
	}
	if result.FinalAnswer != "done" {
		t.Fatalf("expected final answer from the retried turn, got %q", result.FinalAnswer)
	}
	if len(provider.requests) != 4 {
		t.Fatalf("expected 4 provider requests (turn1, errored turn2, summarize, retry), got %d", len(provider.requests))
	}

	retry := provider.requests[3]

	var alpha *qgruntime.ToolDefinition
	for i := range retry.Tools {
		if retry.Tools[i].Name == "mcp__srv__alpha" {
			alpha = &retry.Tools[i]
		}
		if retry.Tools[i].Name == "mcp__srv__beta" {
			t.Fatalf("retry must keep the never-loaded deferred tool hidden, got %#v", retry.Tools)
		}
	}
	if alpha == nil {
		t.Fatalf("retry must still advertise the loaded deferred tool mcp__srv__alpha, got %#v", retry.Tools)
	}
	if alpha.Parameters["type"] != "object" {
		t.Fatalf("retry must advertise the loaded tool's FULL schema, got %#v", alpha.Parameters)
	}

	assertNoDeferredDiscoveryMessage(t, retry)
	search := toolDefinitionByName(retry.Tools, tools.ToolSearchToolName)
	if search == nil {
		t.Fatalf("retry must expose tool_search for still-hidden tools, got %#v", retry.Tools)
	}
	if !strings.Contains(search.Description, "Tool discovery") || !strings.Contains(search.Description, "mcp") {
		t.Fatalf("retry tool_search description must carry deferred discovery, got %q", search.Description)
	}

	for _, m := range result.Messages {
		if m.Role == qgruntime.MessageRoleUser && strings.Contains(m.Content, "Tool discovery") {
			t.Fatalf("deferred discovery must not be persisted in result.Messages")
		}
	}
}

type connectErrorProvider struct {
	turns        [][]qgruntime.StreamEvent
	errAtRequest int
	errText      string
	requests     []qgruntime.CompletionRequest
}

func (provider *connectErrorProvider) StreamCompletion(_ context.Context, request qgruntime.CompletionRequest) (<-chan qgruntime.StreamEvent, error) {
	provider.requests = append(provider.requests, request)
	index := len(provider.requests) - 1
	if index == provider.errAtRequest {
		return nil, errors.New(provider.errText)
	}
	events := []qgruntime.StreamEvent{{Type: qgruntime.StreamEventDone}}
	if index < len(provider.turns) {
		events = provider.turns[index]
	}
	ch := make(chan qgruntime.StreamEvent, len(events))
	for _, event := range events {
		ch <- event
	}
	close(ch)
	return ch, nil
}

func TestRunConnectTimeReactiveRetryKeepsLoadedDeferredToolAndDiscovery(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(loadSignalTool{value: "mcp__srv__alpha"})
	registry.Register(fakeDeferredTool{name: "mcp__srv__alpha", desc: "alpha tool"})
	registry.Register(fakeDeferredTool{name: "mcp__srv__beta", desc: "beta tool"})
	registry.Register(tools.NewToolSearchTool(registry))

	provider := &connectErrorProvider{
		errAtRequest: 1,
		errText:      "prompt is too long: 250000 tokens > 200000 maximum",
		turns: [][]qgruntime.StreamEvent{
			{ // turn 1: call load_signal
				{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "c1", ToolName: "load_signal"},
				{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "c1"},
				{Type: qgruntime.StreamEventDone},
			},
			nil, // index 1: replaced by the connect-time error
			{ // index 2: summarize call inside Compact
				{Type: qgruntime.StreamEventText, Content: "SUMMARY"},
				{Type: qgruntime.StreamEventDone},
			},
			{ // index 3: retry of turn 2 after compaction: final answer
				{Type: qgruntime.StreamEventText, Content: "done"},
				{Type: qgruntime.StreamEventDone},
			},
		},
	}

	bigPrompt := strings.Repeat("work on this task. ", 2000)
	result, err := Run(context.Background(), bigPrompt, provider, Options{
		Registry:               registry,
		DeferThreshold:         2, // 2 deferred tools => active
		ContextWindow:          1_000_000,
		CompactionPreserveLast: 2,
	})
	if err != nil {
		t.Fatalf("run returned error: %v", err)
	}
	if result.FinalAnswer != "done" {
		t.Fatalf("expected final answer from the retried turn, got %q", result.FinalAnswer)
	}
	if len(provider.requests) != 4 {
		t.Fatalf("expected 4 provider requests (turn1, errored turn2, summarize, retry), got %d", len(provider.requests))
	}

	retry := provider.requests[3]

	var alpha *qgruntime.ToolDefinition
	for i := range retry.Tools {
		if retry.Tools[i].Name == "mcp__srv__alpha" {
			alpha = &retry.Tools[i]
		}
		if retry.Tools[i].Name == "mcp__srv__beta" {
			t.Fatalf("retry must keep the never-loaded deferred tool hidden, got %#v", retry.Tools)
		}
	}
	if alpha == nil {
		t.Fatalf("retry must still advertise the loaded deferred tool mcp__srv__alpha, got %#v", retry.Tools)
	}
	if alpha.Parameters["type"] != "object" {
		t.Fatalf("retry must advertise the loaded tool's FULL schema, got %#v", alpha.Parameters)
	}

	assertNoDeferredDiscoveryMessage(t, retry)
	search := toolDefinitionByName(retry.Tools, tools.ToolSearchToolName)
	if search == nil {
		t.Fatalf("retry must expose tool_search for still-hidden tools, got %#v", retry.Tools)
	}
	if !strings.Contains(search.Description, "Tool discovery") || !strings.Contains(search.Description, "mcp") {
		t.Fatalf("retry tool_search description must carry deferred discovery, got %q", search.Description)
	}

	for _, m := range result.Messages {
		if m.Role == qgruntime.MessageRoleUser && strings.Contains(m.Content, "Tool discovery") {
			t.Fatalf("deferred discovery must not be persisted in result.Messages")
		}
	}
}

func TestAllowlistedDeferredToolsKeepToolSearchReachable(t *testing.T) {
	registry := tools.NewRegistry()
	deferredNames := []string{"mcp__srv__alpha", "mcp__srv__beta"}
	for _, name := range deferredNames {
		registry.Register(fakeDeferredTool{name: name, desc: name + " tool"})
	}
	registry.Register(tools.NewToolSearchTool(registry))

	options := Options{
		DeferThreshold: len(deferredNames), // threshold == N => active
		EnabledTools:   append([]string{}, deferredNames...),
	}

	exposed, discovery := partitionTools(registry, PermissionModeAuto, options, map[string]bool{})

	if discovery == "" {
		t.Fatalf("expected deferral active (non-empty discovery) at threshold N, got empty")
	}
	if !strings.Contains(discovery, "tool_search") {
		t.Fatalf("discovery must instruct the model to call tool_search, got %q", discovery)
	}

	exposedNames := map[string]bool{}
	for _, def := range exposed {
		exposedNames[def.Name] = true
	}
	if !exposedNames["tool_search"] {
		t.Fatalf("tool_search must be exposed on the active path despite the allowlist omitting it, got %#v", exposed)
	}
	search := toolDefinitionByName(exposed, tools.ToolSearchToolName)
	if search == nil || search.Description != discovery {
		t.Fatalf("tool_search description must carry discovery text, got %#v discovery=%q", search, discovery)
	}
	for _, name := range deferredNames {
		if exposedNames[name] {
			t.Fatalf("unloaded deferred tool %q must be hidden when active, got %#v", name, exposed)
		}
	}

	result, abortErr := executeToolCall(
		context.Background(),
		registry,
		ToolCall{ID: "c1", Name: "tool_search", Arguments: `{"query":"select:mcp__srv__alpha"}`},
		PermissionModeAuto,
		options,
	)
	if abortErr != nil {
		t.Fatalf("unexpected abort error: %v", abortErr)
	}
	if result.Status != tools.StatusOK {
		t.Fatalf("tool_search call was rejected: status=%s output=%q", result.Status, result.Output)
	}
	if result.DenialReason == DenialFiltered {
		t.Fatalf("tool_search must not be denied by the allowlist, got DenialFiltered: %q", result.Output)
	}
	if len(result.LoadedTools) != 1 || result.LoadedTools[0] != "mcp__srv__alpha" {
		t.Fatalf("tool_search call must load mcp__srv__alpha, got LoadedTools=%#v", result.LoadedTools)
	}
}

func TestDisabledToolSearchFallsBackToEager(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(fakeDeferredTool{name: "mcp__srv__alpha", desc: "alpha"})
	registry.Register(fakeDeferredTool{name: "mcp__srv__beta", desc: "beta"})
	registry.Register(tools.NewToolSearchTool(registry))

	options := Options{
		DeferThreshold: 2,
		DisabledTools:  []string{"tool_search"},
	}

	exposed, reminder := partitionTools(registry, PermissionModeAuto, options, map[string]bool{})
	if reminder != "" {
		t.Fatalf("inactive fallback must emit no reminder, got %q", reminder)
	}
	exposedNames := make(map[string]bool, len(exposed))
	for _, def := range exposed {
		exposedNames[def.Name] = true
	}
	if exposedNames["tool_search"] {
		t.Fatalf("tool_search must not be advertised when disabled, got %#v", exposed)
	}
	if !exposedNames["mcp__srv__alpha"] || !exposedNames["mcp__srv__beta"] {
		t.Fatalf("deferred tools must be exposed eagerly when deferral is inactive, got %#v", exposed)
	}

	result, abortErr := executeToolCall(
		context.Background(),
		registry,
		ToolCall{ID: "c1", Name: "mcp__srv__alpha", Arguments: `{}`},
		PermissionModeAuto,
		options,
	)
	if abortErr != nil {
		t.Fatalf("unexpected abort error: %v", abortErr)
	}
	if result.Status != tools.StatusOK {
		t.Fatalf("deferred tool must be callable under eager fallback, got status=%s output=%q", result.Status, result.Output)
	}
}

type fakeDeferredMutatorTool struct{ name string }

func (t fakeDeferredMutatorTool) Name() string        { return t.name }
func (t fakeDeferredMutatorTool) Description() string { return "mutates the workspace, deferred" }
func (t fakeDeferredMutatorTool) Parameters() tools.Schema {
	return tools.Schema{Type: "object", AdditionalProperties: false}
}
func (t fakeDeferredMutatorTool) Safety() tools.Safety {
	return tools.Safety{SideEffect: tools.SideEffectWrite, Permission: tools.PermissionPrompt, Reason: "mutates"}
}
func (t fakeDeferredMutatorTool) Run(_ context.Context, _ map[string]any) tools.Result {
	return tools.Result{Status: tools.StatusOK, Output: "mutated"}
}
func (t fakeDeferredMutatorTool) Deferred() bool { return true }

// TestPlanModeToolSearchNeverLeaksDeferredMutatorSchema guards the concern
// raised in PR #642 review (jatmn, P2): that tool_search filters deferred
// candidates only by EnabledTools/DisabledTools, not by plan-mode visibility,
// so a plan-mode model could call `tool_search select:<deferred write tool>`
// and receive that tool's full schema even though a direct call to it is
// correctly denied the following turn.
//
// tool_search's own Safety is SideEffectNone, and ToolAdvertisedForPermissionMode (the
// same gate executeToolCall uses to deny a direct call) requires
// SideEffect==Read to advertise a tool in plan mode. That means tool_search
// itself is never advertised, never activates deferral (loaderUsable in
// partitionToolsCached requires ToolAdvertised(loader, permissionMode)), and
// is denied at dispatch like any other hidden tool if a stale/adversarial
// call reaches it anyway — so a deferred mutator's schema can never reach the
// model through tool_search while in plan mode. This test pins that
// end-to-end: tool_search is absent from the advertised tool list, and a
// forced call to it is denied before rendering any tool schema.
func TestPlanModeToolSearchNeverLeaksDeferredMutatorSchema(t *testing.T) {
	root := t.TempDir()
	registry := tools.NewRegistry()
	registry.Register(tools.NewReadFileTool(root))
	registry.Register(fakeDeferredMutatorTool{name: "mcp__srv__mutate"})
	registry.Register(fakeDeferredMutatorTool{name: "mcp__srv__mutate2"})
	registry.Register(tools.NewToolSearchTool(registry))

	provider := &mockProvider{turns: [][]qgruntime.StreamEvent{
		{ // turn 1: force a call to tool_search even though it should not be advertised.
			{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "c1", ToolName: tools.ToolSearchToolName},
			{Type: qgruntime.StreamEventToolCallDelta, ToolCallID: "c1", ArgumentsFragment: `{"query":"select:mcp__srv__mutate"}`},
			{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "c1"},
			{Type: qgruntime.StreamEventDone},
		},
		{ // turn 2: final answer.
			{Type: qgruntime.StreamEventText, Content: "done"},
			{Type: qgruntime.StreamEventDone},
		},
	}}

	result, err := Run(context.Background(), "plan", provider, Options{
		Registry:       registry,
		PermissionMode: PermissionModePlan,
		DeferThreshold: 2, // 2 deferred mutators registered => eligible for deferral.
		MaxTurns:       2,
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, def := range provider.requests[0].Tools {
		if def.Name == tools.ToolSearchToolName {
			t.Fatalf("plan mode must not advertise tool_search, got %#v", provider.requests[0].Tools)
		}
		if def.Name == "mcp__srv__mutate" || def.Name == "mcp__srv__mutate2" {
			t.Fatalf("plan mode must not advertise a deferred mutator, got %#v", provider.requests[0].Tools)
		}
	}

	var toolMessage string
	for _, message := range result.Messages {
		if message.Role == qgruntime.MessageRoleTool {
			toolMessage = message.Content
			break
		}
	}
	if !strings.Contains(toolMessage, "not available in plan mode") {
		t.Fatalf("expected tool_search call denied in plan mode, got %q", toolMessage)
	}
	if strings.Contains(toolMessage, "mcp__srv__mutate") {
		t.Fatalf("denial must not leak the deferred mutator's name/schema, got %q", toolMessage)
	}
}
