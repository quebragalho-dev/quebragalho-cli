package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

type imageTool struct {
	media string
	data  []byte
}

func (imageTool) Name() string        { return "capture" }
func (imageTool) Description() string { return "Captures an image." }
func (imageTool) Parameters() tools.Schema {
	return tools.Schema{Type: "object", Properties: map[string]tools.PropertySchema{}}
}
func (imageTool) Safety() tools.Safety {
	return tools.Safety{Permission: tools.PermissionAllow}
}
func (t imageTool) Run(context.Context, map[string]any) tools.Result {
	return tools.Result{
		Status: tools.StatusOK,
		Output: "Captured a screenshot.",
		Images: []qgruntime.ImageBlock{{MediaType: t.media, Data: t.data}},
	}
}

func TestRunDeliversToolResultImagesToTheModel(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(imageTool{media: "image/png", data: []byte("\x89PNG\r\n\x1a\nfake")})

	provider := &mockProvider{
		turns: [][]qgruntime.StreamEvent{
			{
				{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "call_1", ToolName: "capture"},
				{Type: qgruntime.StreamEventToolCallDelta, ToolCallID: "call_1", ArgumentsFragment: `{}`},
				{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "call_1"},
				{Type: qgruntime.StreamEventDone},
			},
			{
				{Type: qgruntime.StreamEventText, Content: "I can see it."},
				{Type: qgruntime.StreamEventDone},
			},
		},
	}

	result, err := Run(context.Background(), "screenshot please", provider, Options{
		Registry: registry,
		MaxTurns: 2,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	var carrier *qgruntime.Message
	for index := range result.Messages {
		if len(result.Messages[index].Images) > 0 {
			carrier = &result.Messages[index]
			break
		}
	}
	if carrier == nil {
		t.Fatal("no message carried the tool's image; the model never saw it")
	}
	if carrier.Role != qgruntime.MessageRoleUser {
		t.Errorf("image rode a %q message; every provider only serializes images on the user role", carrier.Role)
	}
	if got := carrier.Images[0].MediaType; got != "image/png" {
		t.Errorf("media type = %q, want image/png", got)
	}

	toolResults := 0
	for _, message := range result.Messages {
		if message.Role == qgruntime.MessageRoleTool {
			toolResults++
		}
	}
	if toolResults != 1 {
		t.Errorf("got %d tool-result messages for 1 tool call", toolResults)
	}
}

type textTool struct{}

func (textTool) Name() string        { return "note" }
func (textTool) Description() string { return "Notes something." }
func (textTool) Parameters() tools.Schema {
	return tools.Schema{Type: "object", Properties: map[string]tools.PropertySchema{}}
}
func (textTool) Safety() tools.Safety { return tools.Safety{Permission: tools.PermissionAllow} }
func (textTool) Run(context.Context, map[string]any) tools.Result {
	return tools.Result{Status: tools.StatusOK, Output: "noted"}
}

func TestRunKeepsToolResultsContiguousWhenAToolReturnsAnImage(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(imageTool{media: "image/png", data: []byte("\x89PNG\r\n\x1a\nfake")})
	registry.Register(textTool{})

	provider := &mockProvider{turns: [][]qgruntime.StreamEvent{
		{
			{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "c1", ToolName: "capture"},
			{Type: qgruntime.StreamEventToolCallDelta, ToolCallID: "c1", ArgumentsFragment: `{}`},
			{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "c1"},
			{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "c2", ToolName: "note"},
			{Type: qgruntime.StreamEventToolCallDelta, ToolCallID: "c2", ArgumentsFragment: `{}`},
			{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "c2"},
			{Type: qgruntime.StreamEventDone},
		},
		{{Type: qgruntime.StreamEventText, Content: "done"}, {Type: qgruntime.StreamEventDone}},
	}}

	result, err := Run(context.Background(), "two calls", provider, Options{Registry: registry, MaxTurns: 2})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	type toolResult struct {
		index int
		id    string
	}
	var toolResults []toolResult
	imageIndex := -1
	for index, message := range result.Messages {
		if message.Role == qgruntime.MessageRoleTool {
			toolResults = append(toolResults, toolResult{index: index, id: message.ToolCallID})
		}
		if len(message.Images) > 0 {
			if imageIndex >= 0 {
				t.Fatalf("image delivered twice, at %d and %d; recorded %s", imageIndex, index, messageShape(result.Messages))
			}
			imageIndex = index
		}
	}
	if imageIndex < 0 {
		t.Fatalf("the image never reached the model; recorded %s", messageShape(result.Messages))
	}
	if len(toolResults) != 2 {
		t.Fatalf("got %d tool-result messages for 2 tool calls; recorded %s", len(toolResults), messageShape(result.Messages))
	}
	if toolResults[0].id != "c1" || toolResults[1].id != "c2" {
		t.Errorf("tool results answered %q then %q, want c1 then c2", toolResults[0].id, toolResults[1].id)
	}
	if toolResults[1].index != toolResults[0].index+1 {
		t.Errorf("tool results at %d and %d are not adjacent; %q message at %d splits them; recorded %s",
			toolResults[0].index, toolResults[1].index, result.Messages[toolResults[0].index+1].Role,
			toolResults[0].index+1, messageShape(result.Messages))
	}
	if imageIndex <= toolResults[1].index {
		t.Errorf("image message at %d does not follow the last tool result at %d; recorded %s",
			imageIndex, toolResults[1].index, messageShape(result.Messages))
	}
}

func messageShape(messages []qgruntime.Message) string {
	parts := make([]string, 0, len(messages))
	for index, message := range messages {
		part := fmt.Sprintf("%d:%s", index, message.Role)
		if message.ToolCallID != "" {
			part += "(" + message.ToolCallID + ")"
		}
		if len(message.Images) > 0 {
			part += "+image"
		}
		parts = append(parts, part)
	}
	return "[" + strings.Join(parts, " ") + "]"
}
