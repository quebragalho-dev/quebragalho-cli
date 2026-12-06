package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func TestOptionsModelSwitcherFieldExists(t *testing.T) {
	var options Options
	if options.ModelSwitcher != nil {
		t.Fatalf("expected ModelSwitcher to default to nil, got non-nil")
	}
	options.ModelSwitcher = func(_ context.Context, modelID string) (Provider, error) {
		return &mockProvider{}, nil
	}
	provider, err := options.ModelSwitcher(context.Background(), "claude-sonnet-4.5")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := provider.(*mockProvider); !ok {
		t.Fatalf("expected ModelSwitcher to return a Provider, got %T", provider)
	}
}

func TestToolResultRequestedModelFieldExists(t *testing.T) {
	var result ToolResult
	if result.RequestedModel != "" {
		t.Fatalf("expected RequestedModel to default to empty, got %q", result.RequestedModel)
	}
	result.RequestedModel = "claude-opus-4.1"
	if result.RequestedModel != "claude-opus-4.1" {
		t.Fatalf("expected RequestedModel to round-trip, got %q", result.RequestedModel)
	}
	_ = qgruntime.MessageRoleAssistant
}

type escalatingTool struct {
	target string
}

func (t escalatingTool) Name() string        { return "escalate" }
func (t escalatingTool) Description() string { return "requests a model switch for testing" }
func (t escalatingTool) Parameters() tools.Schema {
	return tools.Schema{Type: "object", AdditionalProperties: false}
}
func (t escalatingTool) Safety() tools.Safety {
	return tools.Safety{SideEffect: tools.SideEffectRead, Permission: tools.PermissionAllow}
}
func (t escalatingTool) Run(_ context.Context, _ map[string]any) tools.Result {
	meta := map[string]string{}
	if t.target != "" {
		meta["escalate_to_model"] = t.target
	}
	return tools.Result{Status: tools.StatusOK, Output: "escalating", Meta: meta}
}

func TestExecuteToolCallLiftsEscalationMeta(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(escalatingTool{target: "claude-opus-4.1"})

	result, abortErr := executeToolCall(
		context.Background(),
		registry,
		ToolCall{ID: "c1", Name: "escalate"},
		PermissionModeAuto,
		Options{},
	)
	if abortErr != nil {
		t.Fatal(abortErr)
	}
	if result.RequestedModel != "claude-opus-4.1" {
		t.Fatalf("expected RequestedModel lifted from meta, got %q", result.RequestedModel)
	}
}

func TestExecuteToolCallNoEscalationMetaLeavesRequestedModelEmpty(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(escalatingTool{target: ""})

	result, abortErr := executeToolCall(
		context.Background(),
		registry,
		ToolCall{ID: "c1", Name: "escalate"},
		PermissionModeAuto,
		Options{},
	)
	if abortErr != nil {
		t.Fatal(abortErr)
	}
	if result.RequestedModel != "" {
		t.Fatalf("expected empty RequestedModel without escalation meta, got %q", result.RequestedModel)
	}
}

func escalateThenAnswerTurns(answer string) [][]qgruntime.StreamEvent {
	return [][]qgruntime.StreamEvent{
		{
			{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "c1", ToolName: "escalate"},
			{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "c1"},
			{Type: qgruntime.StreamEventDone},
		},
		{
			{Type: qgruntime.StreamEventText, Content: answer},
			{Type: qgruntime.StreamEventDone},
		},
	}
}

func TestRunSwitchesProviderOnEscalationRequest(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(escalatingTool{target: "claude-opus-4.1"})

	firstProvider := &mockProvider{turns: escalateThenAnswerTurns("done")}
	secondProvider := &mockProvider{turns: [][]qgruntime.StreamEvent{
		{
			{Type: qgruntime.StreamEventText, Content: "answered on the upgraded model"},
			{Type: qgruntime.StreamEventDone},
		},
	}}

	var switchedTo string
	switchCount := 0
	result, err := Run(context.Background(), "go", firstProvider, Options{
		Registry: registry,
		Model:    "claude-sonnet-4.5",
		MaxTurns: 4,
		ModelSwitcher: func(_ context.Context, modelID string) (Provider, error) {
			switchCount++
			switchedTo = modelID
			return secondProvider, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if switchCount != 1 {
		t.Fatalf("expected exactly one switch, got %d", switchCount)
	}
	if switchedTo != "claude-opus-4.1" {
		t.Fatalf("expected switch to claude-opus-4.1, got %q", switchedTo)
	}
	if len(firstProvider.requests) != 1 {
		t.Fatalf("expected first provider to handle exactly the escalation turn, got %d requests", len(firstProvider.requests))
	}
	if len(secondProvider.requests) != 1 {
		t.Fatalf("expected second provider to handle the post-switch turn, got %d requests", len(secondProvider.requests))
	}
	if result.FinalAnswer != "answered on the upgraded model" {
		t.Fatalf("expected final answer from the swapped provider, got %q", result.FinalAnswer)
	}
}

func TestRunIgnoresEscalationWhenSwitcherNil(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(escalatingTool{target: "claude-opus-4.1"})

	provider := &mockProvider{turns: escalateThenAnswerTurns("done on original")}

	result, err := Run(context.Background(), "go", provider, Options{
		Registry: registry,
		Model:    "claude-sonnet-4.5",
		MaxTurns: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(provider.requests) != 2 {
		t.Fatalf("expected the original provider to serve both turns, got %d requests", len(provider.requests))
	}
	if result.FinalAnswer != "done on original" {
		t.Fatalf("expected final answer from the original provider, got %q", result.FinalAnswer)
	}
}

func TestRunEscalationSwitcherErrorIsNonFatal(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(escalatingTool{target: "claude-opus-4.1"})

	provider := &mockProvider{turns: escalateThenAnswerTurns("recovered")}

	result, err := Run(context.Background(), "go", provider, Options{
		Registry: registry,
		Model:    "claude-sonnet-4.5",
		MaxTurns: 4,
		ModelSwitcher: func(_ context.Context, _ string) (Provider, error) {
			return nil, errors.New("provider build blew up")
		},
	})
	if err != nil {
		t.Fatalf("expected escalation error to be non-fatal, got %v", err)
	}
	if len(provider.requests) != 2 {
		t.Fatalf("expected the run to continue on the original provider, got %d requests", len(provider.requests))
	}
	if result.FinalAnswer != "recovered" {
		t.Fatalf("expected final answer after non-fatal switch error, got %q", result.FinalAnswer)
	}
	var sawNote bool
	for _, m := range provider.requests[1].Messages {
		if m.Role == qgruntime.MessageRoleUser && strings.Contains(strings.ToLower(m.Content), "could not switch") {
			sawNote = true
		}
	}
	if !sawNote {
		t.Fatalf("expected a non-fatal switch-failure note on the next turn, messages: %+v", provider.requests[1].Messages)
	}
}

func TestRunEscalationSwitcherNilProviderKeepsOriginal(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(escalatingTool{target: "claude-opus-4.1"})

	provider := &mockProvider{turns: escalateThenAnswerTurns("answered on original")}

	switchCount := 0
	result, err := Run(context.Background(), "go", provider, Options{
		Registry: registry,
		Model:    "claude-sonnet-4.5",
		MaxTurns: 4,
		ModelSwitcher: func(_ context.Context, _ string) (Provider, error) {
			switchCount++
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("expected (nil,nil) switch to be non-fatal, got %v", err)
	}
	if switchCount != 1 {
		t.Fatalf("expected exactly one switch attempt, got %d", switchCount)
	}
	if len(provider.requests) != 2 {
		t.Fatalf("expected the original provider to serve both turns, got %d requests", len(provider.requests))
	}
	if result.FinalAnswer != "answered on original" {
		t.Fatalf("expected final answer from the original provider, got %q", result.FinalAnswer)
	}
}

func TestRunSwitchesAtMostOncePerTurn(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(escalatingTool{target: "claude-opus-4.1"})

	firstProvider := &mockProvider{turns: [][]qgruntime.StreamEvent{
		{
			{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "c1", ToolName: "escalate"},
			{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "c1"},
			{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "c2", ToolName: "escalate"},
			{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "c2"},
			{Type: qgruntime.StreamEventDone},
		},
	}}
	secondProvider := &mockProvider{turns: [][]qgruntime.StreamEvent{
		{
			{Type: qgruntime.StreamEventText, Content: "done"},
			{Type: qgruntime.StreamEventDone},
		},
	}}

	switchCount := 0
	if _, err := Run(context.Background(), "go", firstProvider, Options{
		Registry: registry,
		Model:    "claude-sonnet-4.5",
		MaxTurns: 4,
		ModelSwitcher: func(_ context.Context, _ string) (Provider, error) {
			switchCount++
			return secondProvider, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	if switchCount != 1 {
		t.Fatalf("expected at most one switch per turn, got %d", switchCount)
	}
}
