package agent

import (
	"context"
	"reflect"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

type cacheWarmupProbeTool struct{}

func (cacheWarmupProbeTool) Name() string { return "probe_tool" }
func (cacheWarmupProbeTool) Description() string {
	return "probe tool"
}
func (cacheWarmupProbeTool) Parameters() tools.Schema {
	return tools.Schema{Type: "object", AdditionalProperties: false}
}
func (cacheWarmupProbeTool) Safety() tools.Safety {
	return tools.Safety{SideEffect: tools.SideEffectRead, Permission: tools.PermissionAllow}
}
func (cacheWarmupProbeTool) Run(context.Context, map[string]any) tools.Result {
	return tools.Result{Status: tools.StatusOK, Output: "ok"}
}

func TestCacheWarmupRequestUsesSameConstructorAndExactPrefix(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(cacheWarmupProbeTool{})
	provider := &mockProvider{turns: [][]qgruntime.StreamEvent{
		{{Type: qgruntime.StreamEventText, Content: "first"}, {Type: qgruntime.StreamEventDone}},
		{{Type: qgruntime.StreamEventText, Content: "second"}, {Type: qgruntime.StreamEventDone}},
	}}
	options := Options{
		SessionID:      "session-warm",
		Cwd:            t.TempDir(),
		ProviderName:   "test-provider",
		Model:          "test-model",
		SystemPrompt:   "fixed system prompt",
		Registry:       registry,
		PermissionMode: PermissionModeAuto,
	}
	first, err := Run(context.Background(), "first question", provider, options)
	if err != nil {
		t.Fatal(err)
	}
	nextOptions := options
	nextOptions.Continuation = first.Messages
	nextOptions.LoadedDeferredTools = first.LoadedDeferredTools
	_, err = Run(context.Background(), "next real question", provider, nextOptions)
	if err != nil {
		t.Fatal(err)
	}
	if len(provider.requests) != 2 {
		t.Fatalf("provider requests = %d, want 2", len(provider.requests))
	}

	warm, err := CacheWarmupRequest(options, first.Messages, first.LoadedDeferredTools, "")
	if err != nil {
		t.Fatal(err)
	}
	real := provider.requests[1]
	if warm.MaxTokens != CacheWarmupMaxTokens {
		t.Fatalf("warm MaxTokens = %d, want %d", warm.MaxTokens, CacheWarmupMaxTokens)
	}
	if real.MaxTokens != 0 {
		t.Fatalf("real MaxTokens = %d, want provider default", real.MaxTokens)
	}
	if warm.PromptCacheKey != real.PromptCacheKey || warm.PromptCacheKey == "" {
		t.Fatalf("cache keys differ: warm=%q real=%q", warm.PromptCacheKey, real.PromptCacheKey)
	}
	if !reflect.DeepEqual(warm.Tools, real.Tools) {
		t.Fatalf("warm tools differ:\nwarm=%#v\nreal=%#v", warm.Tools, real.Tools)
	}
	if len(warm.Messages) != len(first.Messages)+1 {
		t.Fatalf("warm messages = %d, want continuation prefix plus minimal user", len(warm.Messages))
	}
	if !reflect.DeepEqual(warm.Messages[:len(first.Messages)], real.Messages[:len(first.Messages)]) {
		t.Fatalf("warm prefix differs from next real request:\nwarm=%#v\nreal=%#v", warm.Messages[:len(first.Messages)], real.Messages[:len(first.Messages)])
	}
	last := warm.Messages[len(warm.Messages)-1]
	if last.Role != qgruntime.MessageRoleUser || last.Content != "." {
		t.Fatalf("warm final message = %#v, want minimal synthetic user", last)
	}
}
