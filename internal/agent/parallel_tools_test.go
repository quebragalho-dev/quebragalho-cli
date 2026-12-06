package agent

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

type probeTool struct {
	name       string
	sideEffect tools.SideEffect
	delay      time.Duration
	shared     *probeLog

	mu        sync.Mutex
	active    int
	maxActive int
	log       []string
}

type probeLog struct {
	mu      sync.Mutex
	entries []string
}

func (log *probeLog) append(entry string) {
	log.mu.Lock()
	defer log.mu.Unlock()
	log.entries = append(log.entries, entry)
}

func (log *probeLog) snapshot() []string {
	log.mu.Lock()
	defer log.mu.Unlock()
	return append([]string(nil), log.entries...)
}

func (tool *probeTool) Name() string        { return tool.name }
func (tool *probeTool) Description() string { return "test probe tool" }
func (tool *probeTool) Parameters() tools.Schema {
	return tools.Schema{
		Type:                 "object",
		Properties:           map[string]tools.PropertySchema{"id": {Type: "string"}},
		AdditionalProperties: false,
	}
}
func (tool *probeTool) Safety() tools.Safety {
	return tools.Safety{SideEffect: tool.sideEffect, Permission: tools.PermissionAllow, Reason: "test"}
}

func (tool *probeTool) Capabilities() tools.ToolCapabilities {
	switch tool.sideEffect {
	case tools.SideEffectRead:
		return tools.ToolCapabilities{Effect: tools.EffectReadOnly, ThreadSafe: true}
	case tools.SideEffectWrite:
		return tools.ToolCapabilities{Effect: tools.EffectWorkspaceWrite, ThreadSafe: false}
	default:
		return tools.UnknownCapabilities()
	}
}
func (tool *probeTool) Run(_ context.Context, args map[string]any) tools.Result {
	id, _ := args["id"].(string)
	tool.mu.Lock()
	tool.active++
	if tool.active > tool.maxActive {
		tool.maxActive = tool.active
	}
	tool.log = append(tool.log, "start:"+id)
	tool.mu.Unlock()
	if tool.shared != nil {
		tool.shared.append("start:" + id)
	}
	time.Sleep(tool.delay)
	if tool.shared != nil {
		tool.shared.append("end:" + id)
	}
	tool.mu.Lock()
	tool.active--
	tool.log = append(tool.log, "end:"+id)
	tool.mu.Unlock()
	return tools.Result{Status: tools.StatusOK, Output: "probe " + id}
}

func probeCallEvents(callID, toolName, id string) []qgruntime.StreamEvent {
	return []qgruntime.StreamEvent{
		{Type: qgruntime.StreamEventToolCallStart, ToolCallID: callID, ToolName: toolName},
		{Type: qgruntime.StreamEventToolCallDelta, ToolCallID: callID, ArgumentsFragment: fmt.Sprintf(`{"id":%q}`, id)},
		{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: callID},
	}
}

func TestParallelSafeToolCall(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(&probeTool{name: "probe_read", sideEffect: tools.SideEffectRead})
	registry.Register(&probeTool{name: "probe_write", sideEffect: tools.SideEffectWrite})
	registry.Register(&keyedProbeTool{
		probeTool:  probeTool{name: "probe_read_serial", sideEffect: tools.SideEffectRead},
		threadSafe: false,
	})

	call := func(name, args string) ToolCall { return ToolCall{ID: "c", Name: name, Arguments: args} }
	if !isParallelReadEligible(registry, call("probe_read", `{"id":"a"}`), Options{}) {
		t.Fatal("auto-allowed read tool must be parallel-safe")
	}
	if isParallelReadEligible(registry, call("probe_write", `{"id":"a"}`), Options{}) {
		t.Fatal("mutating tool must not be parallel-safe")
	}
	if isParallelReadEligible(registry, call("unknown_tool", `{}`), Options{}) {
		t.Fatal("unknown tool must not be parallel-safe")
	}
	if isParallelReadEligible(registry, call("probe_read", `{"id":`), Options{}) {
		t.Fatal("undecodable arguments must not be parallel-safe")
	}
	if isParallelReadEligible(registry, call("ask_user", `{}`), Options{}) {
		t.Fatal("loop-intercepted tools must stay sequential")
	}
	if isParallelReadEligible(registry, call("probe_read_serial", `{"id":"a"}`), Options{}) {
		t.Fatal("ReadOnly without ThreadSafe must not be parallel-safe")
	}
}

func TestResourceKeysConflict(t *testing.T) {
	if resourceKeysConflict(nil, []string{"file:a"}) {
		t.Fatal("empty vs non-empty must not conflict")
	}
	if resourceKeysConflict([]string{"file:a"}, nil) {
		t.Fatal("non-empty vs empty must not conflict")
	}
	if resourceKeysConflict([]string{"file:a"}, []string{"file:b"}) {
		t.Fatal("distinct keys must not conflict")
	}
	if !resourceKeysConflict([]string{"file:a", "file:b"}, []string{"file:b"}) {
		t.Fatal("shared key must conflict")
	}
	if resourceKeysConflict([]string{"", "file:a"}, []string{""}) {
		t.Fatal("empty-string keys must be ignored")
	}
}

func TestExtendParallelRunResourceKeyBoundary(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(&keyedProbeTool{
		probeTool:  probeTool{name: "keyed_read", sideEffect: tools.SideEffectRead},
		threadSafe: true,
		keys: func(args map[string]any) []string {
			id, _ := args["id"].(string)
			if id == "" {
				return nil
			}
			return []string{"file:" + id}
		},
	})
	calls := []ToolCall{
		{ID: "1", Name: "keyed_read", Arguments: `{"id":"a"}`},
		{ID: "2", Name: "keyed_read", Arguments: `{"id":"b"}`},
		{ID: "3", Name: "keyed_read", Arguments: `{"id":"a"}`}, // conflicts with call 0
	}
	if end := scanParallelReadEndExclusive(registry, calls, 0, Options{}); end != 2 {
		t.Fatalf("extend from 0 = %d, want 2 (stop before second file:a)", end)
	}
	if end := scanParallelReadEndExclusive(registry, calls, 2, Options{}); end != 3 {
		t.Fatalf("extend from 2 = %d, want 3", end)
	}
	registry.Register(&probeTool{name: "keyless_read", sideEffect: tools.SideEffectRead})
	keyless := []ToolCall{
		{ID: "1", Name: "keyless_read", Arguments: `{"id":"x"}`},
		{ID: "2", Name: "keyless_read", Arguments: `{"id":"y"}`},
		{ID: "3", Name: "keyless_read", Arguments: `{"id":"z"}`},
	}
	if end := scanParallelReadEndExclusive(registry, keyless, 0, Options{}); end != 3 {
		t.Fatalf("keyless extend = %d, want 3", end)
	}
}

type keyedProbeTool struct {
	probeTool
	threadSafe bool
	keys       func(args map[string]any) []string
}

func (tool *keyedProbeTool) Capabilities() tools.ToolCapabilities {
	caps := tools.ToolCapabilities{
		Effect:     tools.EffectReadOnly,
		ThreadSafe: tool.threadSafe,
	}
	if tool.keys != nil {
		caps.ResourceKeys = tool.keys
	}
	if tool.sideEffect == tools.SideEffectWrite {
		caps.Effect = tools.EffectWorkspaceWrite
		caps.ThreadSafe = false
	}
	return caps
}

func TestRunExecutesConsecutiveReadsConcurrently(t *testing.T) {
	probe := &probeTool{name: "probe_read", sideEffect: tools.SideEffectRead, delay: 60 * time.Millisecond}
	registry := tools.NewRegistry()
	registry.Register(probe)

	turnOne := append(probeCallEvents("call-1", "probe_read", "a"), probeCallEvents("call-2", "probe_read", "b")...)
	turnOne = append(turnOne, probeCallEvents("call-3", "probe_read", "c")...)
	turnOne = append(turnOne, qgruntime.StreamEvent{Type: qgruntime.StreamEventDone})
	provider := &mockProvider{
		turns: [][]qgruntime.StreamEvent{
			turnOne,
			{{Type: qgruntime.StreamEventText, Content: "done"}, {Type: qgruntime.StreamEventDone}},
		},
	}

	var results []ToolResult
	_, err := Run(context.Background(), "probe", provider, Options{
		Registry:     registry,
		OnToolResult: func(result ToolResult) { results = append(results, result) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if probe.maxActive < 2 {
		t.Fatalf("consecutive read-only calls must overlap, max concurrency was %d", probe.maxActive)
	}
	if len(results) != 3 || results[0].ToolCallID != "call-1" || results[1].ToolCallID != "call-2" || results[2].ToolCallID != "call-3" {
		t.Fatalf("tool results out of order: %#v", results)
	}
	messages := provider.requests[1].Messages
	var toolOrder []string
	for _, message := range messages {
		if message.Role == qgruntime.MessageRoleTool {
			toolOrder = append(toolOrder, message.ToolCallID)
		}
	}
	if len(toolOrder) != 3 || toolOrder[0] != "call-1" || toolOrder[1] != "call-2" || toolOrder[2] != "call-3" {
		t.Fatalf("recorded tool messages out of order: %v", toolOrder)
	}
}

func TestRunParallelReadsNeverSpanMutatingCall(t *testing.T) {
	shared := &probeLog{}
	read := &probeTool{name: "probe_read", sideEffect: tools.SideEffectRead, delay: 30 * time.Millisecond, shared: shared}
	write := &probeTool{name: "probe_write", sideEffect: tools.SideEffectWrite, shared: shared}
	registry := tools.NewRegistry()
	registry.Register(read)
	registry.Register(write)

	turnOne := append(probeCallEvents("call-1", "probe_read", "r1"), probeCallEvents("call-2", "probe_read", "r2")...)
	turnOne = append(turnOne, probeCallEvents("call-3", "probe_write", "w")...)
	turnOne = append(turnOne, probeCallEvents("call-4", "probe_read", "r3")...)
	turnOne = append(turnOne, probeCallEvents("call-5", "probe_read", "r4")...)
	turnOne = append(turnOne, qgruntime.StreamEvent{Type: qgruntime.StreamEventDone})
	provider := &mockProvider{
		turns: [][]qgruntime.StreamEvent{
			turnOne,
			{{Type: qgruntime.StreamEventText, Content: "done"}, {Type: qgruntime.StreamEventDone}},
		},
	}

	_, err := Run(context.Background(), "probe", provider, Options{Registry: registry})
	if err != nil {
		t.Fatal(err)
	}

	log := shared.snapshot()
	index := func(entry string) int {
		for i, e := range log {
			if e == entry {
				return i
			}
		}
		t.Fatalf("entry %q missing from shared log: %v", entry, log)
		return -1
	}
	writeStart, writeEnd := index("start:w"), index("end:w")
	if firstBatchMaxEnd := max(index("end:r1"), index("end:r2")); writeStart < firstBatchMaxEnd {
		t.Fatalf("write started before the first read batch finished: %v", log)
	}
	if secondBatchMinStart := min(index("start:r3"), index("start:r4")); secondBatchMinStart < writeEnd {
		t.Fatalf("second read batch started before the write finished: %v", log)
	}
	if read.maxActive < 2 {
		t.Fatalf("reads within a batch must overlap, max concurrency was %d", read.maxActive)
	}
}
