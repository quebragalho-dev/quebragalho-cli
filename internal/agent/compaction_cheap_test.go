package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func compactableHistory() []qgruntime.Message {
	return []qgruntime.Message{
		{Role: qgruntime.MessageRoleSystem, Content: "sys"},
		{Role: qgruntime.MessageRoleUser, Content: strings.Repeat("u", 4000)},
		{Role: qgruntime.MessageRoleAssistant, Content: strings.Repeat("a", 4000)},
		{Role: qgruntime.MessageRoleUser, Content: "u2"},
		{Role: qgruntime.MessageRoleAssistant, Content: "a2"},
		{Role: qgruntime.MessageRoleUser, Content: "u3"},
	}
}

func TestMaybeCompactUsesDedicatedSummarizer(t *testing.T) {
	cheap := &mockProvider{turns: [][]qgruntime.StreamEvent{{
		{Type: qgruntime.StreamEventText, Content: "CHEAP SUMMARY"},
		{Type: qgruntime.StreamEventDone},
	}}}
	main := &mockProvider{}
	factoryCalls := 0
	state := newCompactionState(Options{
		ContextWindow:          1000,
		CompactionPreserveLast: 2,
		Summarizer: func(context.Context, string) (Provider, error) {
			factoryCalls++
			return cheap, nil
		},
	}, nil)

	compacted := state.maybeCompact(context.Background(), main, compactableHistory(), nil)

	if len(cheap.requests) == 0 {
		t.Fatal("dedicated summarizer never received the summarize call")
	}
	if len(main.requests) != 0 {
		t.Fatalf("main provider must see no summarize traffic, got %d requests", len(main.requests))
	}
	if factoryCalls != 1 {
		t.Fatalf("summarizer factory calls = %d, want 1 (lazy, memoized)", factoryCalls)
	}
	if estimateTokens(compacted) >= estimateTokens(compactableHistory()) {
		t.Fatal("compaction did not shrink the history")
	}
	found := false
	for _, message := range compacted {
		if strings.Contains(message.Content, "CHEAP SUMMARY") {
			found = true
		}
	}
	if !found {
		t.Fatal("cheap summarizer's summary missing from the compacted history")
	}
}

func TestSummarizerFailureFallsBackToMainAndSticks(t *testing.T) {
	broken := &mockProvider{turns: [][]qgruntime.StreamEvent{{
		{Type: qgruntime.StreamEventError, Error: "boom: model not found"},
	}}}
	main := &mockProvider{turns: [][]qgruntime.StreamEvent{
		{{Type: qgruntime.StreamEventText, Content: "MAIN SUMMARY"}, {Type: qgruntime.StreamEventDone}},
		{{Type: qgruntime.StreamEventText, Content: "MAIN SUMMARY 2"}, {Type: qgruntime.StreamEventDone}},
	}}
	state := newCompactionState(Options{
		ContextWindow:          1000,
		CompactionPreserveLast: 2,
		Summarizer:             func(context.Context, string) (Provider, error) { return broken, nil },
	}, nil)
	summarize := state.summarizeClosure(context.Background(), main)
	input := []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "history"}}

	summary, err := summarize(input)
	if err != nil {
		t.Fatalf("fallback must succeed via the main provider: %v", err)
	}
	if summary != "MAIN SUMMARY" {
		t.Fatalf("summary = %q, want the main provider's", summary)
	}
	if len(broken.requests) != 1 {
		t.Fatalf("broken summarizer requests = %d, want exactly 1", len(broken.requests))
	}
	if !state.summarizerBroken {
		t.Fatal("a failed summarizer must be marked broken for the run")
	}

	if _, err := summarize(input); err != nil {
		t.Fatal(err)
	}
	if len(broken.requests) != 1 {
		t.Fatalf("broken summarizer was retried (%d requests)", len(broken.requests))
	}
	if len(main.requests) != 2 {
		t.Fatalf("main provider requests = %d, want 2", len(main.requests))
	}
}

func TestSummarizerFactoryErrorFallsBack(t *testing.T) {
	main := &mockProvider{turns: [][]qgruntime.StreamEvent{{
		{Type: qgruntime.StreamEventText, Content: "MAIN SUMMARY"},
		{Type: qgruntime.StreamEventDone},
	}}}
	factoryCalls := 0
	state := newCompactionState(Options{
		ContextWindow:          1000,
		CompactionPreserveLast: 2,
		Summarizer: func(context.Context, string) (Provider, error) {
			factoryCalls++
			return nil, errors.New("unknown model")
		},
	}, nil)
	summarize := state.summarizeClosure(context.Background(), main)

	summary, err := summarize([]qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "history"}})
	if err != nil || summary != "MAIN SUMMARY" {
		t.Fatalf("summary = %q, err = %v; want main provider fallback", summary, err)
	}
	if factoryCalls != 1 {
		t.Fatalf("factory calls = %d, want 1 (sticky failure)", factoryCalls)
	}
	if _, dedicated := state.summarizeProvider(context.Background(), main); dedicated {
		t.Fatal("after a factory failure the run must stay on the main provider")
	}
	if factoryCalls != 1 {
		t.Fatalf("factory retried after failure (%d calls)", factoryCalls)
	}
}

func TestRenderTranscriptClampsToolPayloads(t *testing.T) {
	bigResult := strings.Repeat("r", 50_000)
	bigArgs := strings.Repeat("w", 20_000)
	transcript := renderTranscript([]qgruntime.Message{
		{Role: qgruntime.MessageRoleAssistant, Content: "editing", ToolCalls: []qgruntime.ToolCall{
			{ID: "c1", Name: "write_file", Arguments: bigArgs},
		}},
		{Role: qgruntime.MessageRoleTool, ToolCallID: "c1", Content: bigResult},
		{Role: qgruntime.MessageRoleUser, Content: "keep going"},
	})

	if len(transcript) > summaryToolResultClamp+summaryToolArgsClamp+1024 {
		t.Fatalf("transcript is %d bytes; clamps did not apply", len(transcript))
	}
	if !strings.Contains(transcript, "chars omitted for summarization") {
		t.Fatal("clamped transcript must carry the omission marker")
	}
	if !strings.Contains(transcript, "keep going") {
		t.Fatal("non-tool content must survive unclamped")
	}
	if !strings.HasPrefix(transcript[strings.Index(transcript, "tool result: ")+len("tool result: "):], "r") ||
		!strings.Contains(transcript, "rrr\n\nuser: keep going") {
		t.Fatalf("head/tail of the tool result lost:\n%s", transcript[:200])
	}
}

func bigToolHistory(n int) []qgruntime.Message {
	bigBody := strings.Repeat("x", 160_000)
	messages := []qgruntime.Message{{Role: qgruntime.MessageRoleSystem, Content: "sys"}}
	for i := 0; i < n; i++ {
		id := string(rune('a' + i))
		messages = append(messages,
			qgruntime.Message{Role: qgruntime.MessageRoleAssistant, ToolCalls: []qgruntime.ToolCall{{ID: id, Name: "read_file", Arguments: "{\"path\":\"" + id + "\"}"}}},
			qgruntime.Message{Role: qgruntime.MessageRoleTool, ToolCallID: id, Content: bigBody},
		)
	}
	return append(messages, qgruntime.Message{Role: qgruntime.MessageRoleUser, Content: "go"})
}

func summaryProvider(text string) *mockProvider {
	return &mockProvider{turns: [][]qgruntime.StreamEvent{
		{{Type: qgruntime.StreamEventText, Content: text}, {Type: qgruntime.StreamEventDone}},
		{{Type: qgruntime.StreamEventText, Content: text}, {Type: qgruntime.StreamEventDone}},
	}}
}

func TestRecoverPrunesBeforeSummarizing(t *testing.T) {
	provider := summaryProvider("SUMMARY")
	state := newCompactionState(Options{ContextWindow: 200_000, CompactionPreserveLast: 2}, nil)
	messages := bigToolHistory(5)

	pruned, retried, err := state.recover(context.Background(), provider, messages, nil, "maximum context length exceeded")
	if err != nil {
		t.Fatal(err)
	}
	if !retried {
		t.Fatal("prunable history that fits must produce a free retry")
	}
	if len(provider.requests) != 0 {
		t.Fatalf("free prune stage must not call the summarizer (%d requests)", len(provider.requests))
	}
	if state.reactiveAttempted {
		t.Fatal("a free prune retry must not consume the reactive budget")
	}
	if estimateTokens(pruned) >= estimateTokens(messages) {
		t.Fatal("prune did not shrink the history")
	}

	_, retried, err = state.recover(context.Background(), provider, pruned, nil, "maximum context length exceeded")
	if err != nil {
		t.Fatal(err)
	}
	if !retried {
		t.Fatal("second recover must compact and retry")
	}
	if len(provider.requests) == 0 {
		t.Fatal("second recover must reach the summarizer")
	}
	if !state.reactiveAttempted {
		t.Fatal("a paid recover must consume the reactive budget")
	}
}

func TestRecoverFallsThroughToSummarizerWhenPruneIsInsufficient(t *testing.T) {
	provider := summaryProvider("SUMMARY")
	state := newCompactionState(Options{ContextWindow: 1000, CompactionPreserveLast: 2}, nil)
	messages := bigToolHistory(5)

	compacted, retried, err := state.recover(context.Background(), provider, messages, nil, "maximum context length exceeded")
	if err != nil {
		t.Fatal(err)
	}
	if !retried {
		t.Fatal("insufficient prune must still end in a retry via summarization")
	}
	if len(provider.requests) == 0 {
		t.Fatal("insufficient prune must reach the summarizer in the same recover call")
	}
	if !state.reactiveAttempted {
		t.Fatal("the paid summarizer consumes the reactive budget")
	}
	if estimateTokens(compacted) >= estimateTokens(messages) {
		t.Fatal("recover did not shrink the history")
	}
}

func TestRecoverFreePruneRunsAfterBudgetIsSpent(t *testing.T) {
	provider := summaryProvider("SUMMARY")
	state := newCompactionState(Options{ContextWindow: 200_000, CompactionPreserveLast: 2}, nil)
	state.reactiveAttempted = true
	messages := bigToolHistory(5)

	pruned, retried, err := state.recover(context.Background(), provider, messages, nil, "maximum context length exceeded")
	if err != nil {
		t.Fatal(err)
	}
	if !retried || len(provider.requests) != 0 {
		t.Fatalf("free prune must retry without the summarizer even when the budget is spent (retried=%v, requests=%d)", retried, len(provider.requests))
	}
	if estimateTokens(pruned) >= estimateTokens(messages) {
		t.Fatal("prune did not shrink the history")
	}
	_, retried, err = state.recover(context.Background(), provider, pruned, nil, "maximum context length exceeded")
	if err != nil || retried || len(provider.requests) != 0 {
		t.Fatalf("spent budget must not summarize again (retried=%v, requests=%d, err=%v)", retried, len(provider.requests), err)
	}
}

func TestRecoverFreeRetryGateUsesWindowNotThreshold(t *testing.T) {
	provider := summaryProvider("SUMMARY")
	messages := bigToolHistory(5)
	pruned, _ := pruneStaleToolOutput(messages, 2)
	prunedTokens := estimateTokens(pruned)
	window := prunedTokens * 100 / 80
	state := newCompactionState(Options{ContextWindow: window, CompactionPreserveLast: 2}, nil)
	if prunedTokens <= state.threshold {
		t.Fatalf("test setup: pruned size %d must exceed the proactive threshold %d", prunedTokens, state.threshold)
	}

	_, retried, err := state.recover(context.Background(), provider, messages, nil, "maximum context length exceeded")
	if err != nil {
		t.Fatal(err)
	}
	if !retried || len(provider.requests) != 0 {
		t.Fatalf("a history that fits the window must take the free retry (retried=%v, requests=%d)", retried, len(provider.requests))
	}
}

func TestSwitchModelReresolvesSummarizer(t *testing.T) {
	cheap := summaryProvider("CHEAP SUMMARY")
	main := summaryProvider("MAIN SUMMARY")
	var factoryModels []string
	state := newCompactionState(Options{
		ContextWindow:          1000,
		CompactionPreserveLast: 2,
		Model:                  "cheap-model",
		Summarizer: func(_ context.Context, mainModelID string) (Provider, error) {
			factoryModels = append(factoryModels, mainModelID)
			if mainModelID == "cheap-model" {
				return nil, nil // main already is the cheap model
			}
			return cheap, nil
		},
	}, nil)

	if _, dedicated := state.summarizeProvider(context.Background(), main); dedicated {
		t.Fatal("on the cheap model the main provider must summarize")
	}
	if _, dedicated := state.summarizeProvider(context.Background(), main); dedicated || len(factoryModels) != 1 {
		t.Fatalf("factory must run once per main model, calls=%v", factoryModels)
	}

	state.switchModel("big-model", 400_000)
	if state.threshold != compactionThreshold(400_000) || state.window != 400_000 {
		t.Fatalf("switchModel must re-derive the window, got threshold=%d window=%d", state.threshold, state.window)
	}
	if got, dedicated := state.summarizeProvider(context.Background(), main); !dedicated || got != Provider(cheap) {
		t.Fatal("after escalating to an expensive model the dedicated cheap summarizer must be used")
	}
	if len(factoryModels) != 2 || factoryModels[1] != "big-model" {
		t.Fatalf("factory must be re-invoked with the new main model, calls=%v", factoryModels)
	}

	state.summarizerBroken = true
	if _, dedicated := state.summarizeProvider(context.Background(), main); dedicated {
		t.Fatal("a broken summarizer must fall back to main")
	}
	state.switchModel("other-model", 0)
	if got, dedicated := state.summarizeProvider(context.Background(), main); !dedicated || got != Provider(cheap) {
		t.Fatal("a model switch must clear the broken flag and rebuild the summarizer")
	}
}

func TestCompactionUpdateWindow(t *testing.T) {
	state := newCompactionState(Options{ContextWindow: 100_000, CompactionPreserveLast: 2}, nil)
	state.lowWaterMark = 50_000
	before := state.threshold

	state.updateWindow(0) // unknown model: unchanged
	if state.threshold != before || state.lowWaterMark != 50_000 {
		t.Fatal("updateWindow(0) must be a no-op")
	}

	state.updateWindow(10_000)
	if state.threshold >= before {
		t.Fatalf("threshold = %d, want re-derived below %d", state.threshold, before)
	}
	if state.lowWaterMark != 0 {
		t.Fatal("low-water mark must reset on a window change")
	}
	if !state.enabled {
		t.Fatal("a positive window must keep compaction enabled")
	}
}

func TestRunEscalationRederivesContextWindow(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(escalatingTool{target: "big-model"})
	switched := &mockProvider{turns: [][]qgruntime.StreamEvent{{
		{Type: qgruntime.StreamEventText, Content: "done"},
		{Type: qgruntime.StreamEventDone},
	}}}
	provider := &mockProvider{turns: [][]qgruntime.StreamEvent{{
		{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "call-1", ToolName: "escalate"},
		{Type: qgruntime.StreamEventToolCallDelta, ToolCallID: "call-1", ArgumentsFragment: `{}`},
		{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "call-1"},
		{Type: qgruntime.StreamEventDone},
	}}}

	var windows []int
	result, err := Run(context.Background(), "go", provider, Options{
		Registry:      registry,
		ContextWindow: 100_000,
		Model:         "small-model",
		ModelSwitcher: func(context.Context, string) (Provider, error) { return switched, nil },
		ContextWindowFor: func(modelID string) int {
			if modelID == "big-model" {
				return 400_000
			}
			return 0
		},
		OnContext: func(breakdown ContextBreakdown) { windows = append(windows, breakdown.ContextWindow) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.FinalAnswer != "done" {
		t.Fatalf("final answer = %q", result.FinalAnswer)
	}
	if len(windows) < 2 {
		t.Fatalf("expected at least 2 OnContext reports, got %d", len(windows))
	}
	if windows[0] != 100_000 {
		t.Fatalf("turn 1 window = %d, want the original 100000", windows[0])
	}
	if windows[len(windows)-1] != 400_000 {
		t.Fatalf("post-escalation window = %d, want 400000", windows[len(windows)-1])
	}
}

func TestRunEscalationPreservesCompactionOptOut(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(escalatingTool{target: "small-window-model"})
	switched := &mockProvider{turns: [][]qgruntime.StreamEvent{{
		{Type: qgruntime.StreamEventText, Content: "done"},
		{Type: qgruntime.StreamEventDone},
	}}}
	provider := &mockProvider{turns: [][]qgruntime.StreamEvent{{
		{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "call-1", ToolName: "escalate"},
		{Type: qgruntime.StreamEventToolCallDelta, ToolCallID: "call-1", ArgumentsFragment: `{}`},
		{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "call-1"},
		{Type: qgruntime.StreamEventDone},
	}}}

	var windows []int
	compacted := false
	result, err := Run(context.Background(), strings.Repeat("x", 8000), provider, Options{
		Registry:      registry,
		ContextWindow: 0, // explicit opt-out
		Model:         "initial-model",
		ModelSwitcher: func(context.Context, string) (Provider, error) { return switched, nil },
		ContextWindowFor: func(modelID string) int {
			if modelID == "small-window-model" {
				return 1000
			}
			return 0
		},
		OnContext:    func(breakdown ContextBreakdown) { windows = append(windows, breakdown.ContextWindow) },
		OnCompaction: func() { compacted = true },
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.FinalAnswer != "done" {
		t.Fatalf("final answer = %q", result.FinalAnswer)
	}
	if compacted {
		t.Fatal("opt-out run (ContextWindow=0) must not compact after model escalation")
	}
	for i, w := range windows {
		if w != 0 {
			t.Fatalf("turn %d reported ContextWindow = %d on opt-out run, want 0", i, w)
		}
	}
}

type nonComparableProvider struct {
	inner *mockProvider
	tags  []string
}

func (p nonComparableProvider) StreamCompletion(ctx context.Context, request qgruntime.CompletionRequest) (<-chan qgruntime.StreamEvent, error) {
	return p.inner.StreamCompletion(ctx, request)
}

func TestSummarizeClosureNeverComparesProviderValues(t *testing.T) {
	broken := &mockProvider{turns: [][]qgruntime.StreamEvent{{
		{Type: qgruntime.StreamEventError, Error: "boom: model not found"},
	}}}
	main := nonComparableProvider{inner: summaryProvider("MAIN SUMMARY"), tags: []string{"x"}}
	state := newCompactionState(Options{
		ContextWindow:          1000,
		CompactionPreserveLast: 2,
		Summarizer:             func(context.Context, string) (Provider, error) { return nonComparableProvider{inner: broken}, nil },
	}, nil)
	summary, err := state.summarizeClosure(context.Background(), main)([]qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "history"}})
	if err != nil || summary != "MAIN SUMMARY" {
		t.Fatalf("fallback with non-comparable providers must not panic and must use main, got %q err=%v", summary, err)
	}
	state = newCompactionState(Options{ContextWindow: 1000, CompactionPreserveLast: 2}, nil)
	if _, err := state.summarizeClosure(context.Background(), main)([]qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "history"}}); err != nil {
		t.Fatal(err)
	}
}
