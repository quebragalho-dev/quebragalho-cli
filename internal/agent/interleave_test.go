package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func TestRunInjectsInterleavedMessagesBeforeNextRequest(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(stepEchoTool{})
	provider := &mockProvider{turns: [][]qgruntime.StreamEvent{
		{
			{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "c1", ToolName: "step_echo"},
			{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "c1"},
			{Type: qgruntime.StreamEventDone},
		},
		{
			{Type: qgruntime.StreamEventText, Content: "done"},
			{Type: qgruntime.StreamEventDone},
		},
	}}
	called := 0
	result, err := Run(context.Background(), "start", provider, Options{
		Registry: registry,
		Cwd:      t.TempDir(),
		InterleaveMessages: func() []qgruntime.Message {
			called++
			if called == 1 {
				return []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "operator interleaves now"}}
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if called == 0 {
		t.Fatal("InterleaveMessages was never called")
	}
	found := false
	for _, message := range result.Messages {
		if message.Role == qgruntime.MessageRoleUser && strings.Contains(message.Content, "operator interleaves now") {
			found = true
		}
	}
	if !found {
		t.Fatalf("interleaved message must ride the run's wire: %#v", result.Messages)
	}
	var withInterleave *qgruntime.CompletionRequest
	for index := range provider.requests {
		req := &provider.requests[index]
		for _, message := range req.Messages {
			if message.Role == qgruntime.MessageRoleUser && strings.Contains(message.Content, "operator interleaves now") {
				withInterleave = req
				break
			}
		}
		if withInterleave != nil {
			break
		}
	}
	if withInterleave == nil {
		t.Fatal("the next request after the tool result must include the interleaved message")
	}
	lastTool := -1
	interleaveIndex := -1
	for index, message := range result.Messages {
		switch message.Role {
		case qgruntime.MessageRoleTool:
			lastTool = index
		case qgruntime.MessageRoleUser:
			if strings.Contains(message.Content, "operator interleaves now") {
				interleaveIndex = index
			}
		}
	}
	if lastTool < 0 || interleaveIndex < lastTool {
		t.Fatalf("interleaved message must land after this step's tool result, got messages %#v", result.Messages)
	}
}

func TestRunDropsNonUserAndBlankInterleavedMessages(t *testing.T) {
	for _, interleaved := range []qgruntime.Message{
		{Role: qgruntime.MessageRoleAssistant, Content: "not an operator message"},
		{Role: qgruntime.MessageRoleUser, Content: "   "},
	} {
		registry := tools.NewRegistry()
		registry.Register(stepEchoTool{})
		provider := &mockProvider{turns: [][]qgruntime.StreamEvent{
			{
				{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "c1", ToolName: "step_echo"},
				{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "c1"},
				{Type: qgruntime.StreamEventDone},
			},
			{
				{Type: qgruntime.StreamEventText, Content: "done"},
				{Type: qgruntime.StreamEventDone},
			},
		}}
		result, err := Run(context.Background(), "start", provider, Options{
			Registry: registry,
			Cwd:      t.TempDir(),
			InterleaveMessages: func() []qgruntime.Message {
				return []qgruntime.Message{interleaved}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, message := range result.Messages {
			if message.Role == interleaved.Role && message.Content == interleaved.Content {
				t.Fatalf("loop must discard interleave with role %q content %q, wire: %#v",
					interleaved.Role, interleaved.Content, result.Messages)
			}
		}
		for _, req := range provider.requests {
			for _, message := range req.Messages {
				if message.Role == interleaved.Role && message.Content == interleaved.Content {
					t.Fatalf("loop must not send interleave with role %q content %q to the provider",
						interleaved.Role, interleaved.Content)
				}
			}
		}
	}
}
