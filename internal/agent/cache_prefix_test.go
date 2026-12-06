package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

func cacheFixtureMessages() []qgruntime.Message {
	return []qgruntime.Message{
		{Role: qgruntime.MessageRoleSystem, Content: "system stable"},
		{Role: qgruntime.MessageRoleUser, Content: "first task"},
		{Role: qgruntime.MessageRoleAssistant, Content: "working", ToolCalls: []qgruntime.ToolCall{{ID: "call-1", Name: "read_file", Arguments: `{"path":"a.txt"}`}}},
		{Role: qgruntime.MessageRoleTool, ToolCallID: "call-1", Content: "tool output"},
	}
}

func TestCachePrefixSnapshotAppendIsNotABreak(t *testing.T) {
	messages := cacheFixtureMessages()
	before := BuildCachePrefixSnapshot(messages, nil, "system", "tools")
	afterMessages := append(append([]qgruntime.Message(nil), messages...), qgruntime.Message{Role: qgruntime.MessageRoleUser, Content: "next"})
	after := BuildCachePrefixSnapshot(afterMessages, nil, "system", "tools")

	diff := DiffCachePrefixSnapshots(before, after)
	if diff.CacheBreak || diff.State != "appended" || diff.Index != len(messages) || diff.Role != "user" {
		t.Fatalf("append diff = %#v, want non-breaking appended user at %d", diff, len(messages))
	}
	if before.ChainHash == "" || len(before.Messages) != len(messages) {
		t.Fatalf("snapshot incomplete: %#v", before)
	}
}

func TestCachePrefixDiffFindsOldMessageAndField(t *testing.T) {
	messages := cacheFixtureMessages()
	before := BuildCachePrefixSnapshot(messages, nil, "system", "tools")
	changed := append([]qgruntime.Message(nil), messages...)
	changed[2].ToolCalls[0].Arguments = `{"path":"b.txt"}`
	after := BuildCachePrefixSnapshot(changed, nil, "system", "tools")

	diff := DiffCachePrefixSnapshots(before, after)
	if !diff.CacheBreak || diff.State != "changed" || diff.Part != "message" || diff.Index != 2 || diff.Role != "assistant" || diff.Field != "tool_calls" {
		t.Fatalf("message diff = %#v, want assistant tool_calls at index 2", diff)
	}
}

func TestCachePrefixDiffFindsSystemAndToolsBeforeMessages(t *testing.T) {
	messages := cacheFixtureMessages()
	before := BuildCachePrefixSnapshot(messages, nil, "system", "tools")
	systemAfter := BuildCachePrefixSnapshot(messages, nil, "system2", "tools")
	if diff := DiffCachePrefixSnapshots(before, systemAfter); diff.Part != "system" || diff.Field != "content" || !diff.CacheBreak {
		t.Fatalf("system diff = %#v", diff)
	}
	toolsAfter := BuildCachePrefixSnapshot(messages, nil, "system", "tools2")
	if diff := DiffCachePrefixSnapshots(before, toolsAfter); diff.Part != "tools" || diff.Field != "definition" || !diff.CacheBreak {
		t.Fatalf("tools diff = %#v", diff)
	}
}

func TestCachePrefixDiffTruncationAndUnchanged(t *testing.T) {
	messages := cacheFixtureMessages()
	before := BuildCachePrefixSnapshot(messages, nil, "system", "tools")
	if diff := DiffCachePrefixSnapshots(before, before); diff.State != "unchanged" || diff.CacheBreak {
		t.Fatalf("unchanged diff = %#v", diff)
	}
	shorter := BuildCachePrefixSnapshot(messages[:2], nil, "system", "tools")
	if diff := DiffCachePrefixSnapshots(before, shorter); diff.State != "truncated" || diff.Index != 2 || !diff.CacheBreak {
		t.Fatalf("truncated diff = %#v", diff)
	}
}

func TestCachePrefixSnapshotJSONContainsNoContent(t *testing.T) {
	messages := cacheFixtureMessages()
	snapshot := BuildCachePrefixSnapshot(messages, nil, "system", "tools")
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"system stable", "first task", "tool output", "a.txt"} {
		if strings.Contains(string(data), forbidden) {
			t.Fatalf("snapshot JSON leaked %q: %s", forbidden, data)
		}
	}
}

func TestContextPlannerExposesCachePrefixDiff(t *testing.T) {
	planner := newContextPlanner(contextPlannerConfig{})
	messages := []qgruntime.Message{{Role: qgruntime.MessageRoleSystem, Content: "system"}, {Role: qgruntime.MessageRoleUser, Content: "one"}}
	first := planner.Plan(messages, nil, "")
	if first.Breakdown.CachePrefixDiff.State != "initial" || first.Breakdown.CachePrefix.ChainHash == "" {
		t.Fatalf("initial cache prefix missing: %#v", first.Breakdown)
	}
	second := planner.Plan(append(append([]qgruntime.Message(nil), messages...), qgruntime.Message{Role: qgruntime.MessageRoleAssistant, Content: "answer"}), nil, "")
	if second.Breakdown.CachePrefixDiff.State != "appended" || second.Breakdown.CachePrefixDiff.CacheBreak {
		t.Fatalf("append should be visible without a break: %#v", second.Breakdown.CachePrefixDiff)
	}
	messages[1].Content = "mutated"
	third := planner.Plan(messages, nil, "")
	if third.Breakdown.CachePrefixDiff.Part != "message" || third.Breakdown.CachePrefixDiff.Index != 1 || third.Breakdown.CachePrefixDiff.Field != "content" {
		t.Fatalf("mutation diff = %#v", third.Breakdown.CachePrefixDiff)
	}
}

func TestContextPlannerComparesInitialCachePrefixFromResumedSession(t *testing.T) {
	messages := []qgruntime.Message{{Role: qgruntime.MessageRoleSystem, Content: "system"}, {Role: qgruntime.MessageRoleUser, Content: "one"}}
	seedPlanner := newContextPlanner(contextPlannerConfig{})
	previous := seedPlanner.Plan(messages, nil, "").Breakdown.CachePrefix
	planner := newContextPlanner(contextPlannerConfig{initialCachePrefix: previous})
	resumed := append(append([]qgruntime.Message(nil), messages...), qgruntime.Message{Role: qgruntime.MessageRoleAssistant, Content: "answer"})
	plan := planner.Plan(resumed, nil, "")
	if plan.Breakdown.CachePrefixDiff.State != "appended" || plan.Breakdown.CachePrefixDiff.Index != len(messages) {
		t.Fatalf("resume initial diff = %#v, want appended at %d", plan.Breakdown.CachePrefixDiff, len(messages))
	}
	mutated := append([]qgruntime.Message(nil), messages...)
	mutated[1].Content = "changed"
	planner = newContextPlanner(contextPlannerConfig{initialCachePrefix: previous})
	plan = planner.Plan(mutated, nil, "")
	if plan.Breakdown.CachePrefixDiff.State != "changed" || plan.Breakdown.CachePrefixDiff.Index != 1 || plan.Breakdown.CachePrefixDiff.Field != "content" {
		t.Fatalf("resume mutation diff = %#v", plan.Breakdown.CachePrefixDiff)
	}
}

func TestCachePrefixUsageSummaryOmitsMessageEntries(t *testing.T) {
	messages := make([]qgruntime.Message, 0, 500)
	for i := 0; i < 500; i++ {
		messages = append(messages, qgruntime.Message{Role: qgruntime.MessageRoleUser, Content: "message"})
	}
	snapshot := BuildCachePrefixSnapshot(messages, nil, "system", "tools")
	messageEntriesStored := 0
	for call := 0; call < 1000; call++ {
		summary := SummarizeCachePrefixSnapshot(snapshot)
		data, err := json.Marshal(summary)
		if err != nil {
			t.Fatal(err)
		}
		messageEntriesStored += strings.Count(string(data), `"chainHash"`) - 1
		if strings.Contains(string(data), `"messages"`) || len(data) > 512 {
			t.Fatalf("summary duplicated message data on call %d: %s", call, data)
		}
	}
	if messageEntriesStored > len(messages) {
		t.Fatalf("1000 calls stored %d message entries for %d messages", messageEntriesStored, len(messages))
	}
	if summary := SummarizeCachePrefixSnapshot(snapshot); summary.MessageCount != len(messages) || summary.ChainHash != snapshot.ChainHash {
		t.Fatalf("summary = %#v", summary)
	}
}
