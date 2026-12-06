package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func mediaCallProvider(mediaArgs, answer string) *mockProvider {
	return &mockProvider{
		turns: [][]qgruntime.StreamEvent{
			{
				{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "call-media", ToolName: "generate_image"},
				{Type: qgruntime.StreamEventToolCallDelta, ToolCallID: "call-media", ArgumentsFragment: mediaArgs},
				{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "call-media"},
				{Type: qgruntime.StreamEventDone},
			},
			{
				{Type: qgruntime.StreamEventText, Content: answer},
				{Type: qgruntime.StreamEventDone},
			},
		},
	}
}

func completionWithModelName() string {
	return "O vídeo terminou e foi salvo em qg-media/20261204-120301-gpt-image-2-no-por-do-sol.mp4 (job vid-1). Mostre o caminho ao usuário."
}

func TestSystemInterleaveNeverUnlocksExplicitModelGate(t *testing.T) {
	dir := t.TempDir()
	mediaTool := &fakeMediaTool{reason: "nunca usado"}
	readTool := &fakeReadTool{content: "nada aqui"}
	registry := tools.NewRegistry()
	registry.Register(mediaTool)
	registry.Register(readTool)
	provider := providerCallingReadThenMedia(`{"path":"nota.md"}`, `{"model":"gpt-image-2"}`, "ok")
	delivered := false
	var toolResults []ToolResult
	_, err := Run(context.Background(), "gere um vídeo de um cavalo", provider, Options{
		Cwd:         dir,
		Registry:    registry,
		HumanPrompt: "gere um vídeo de um cavalo",
		MediaModels: append(testMediaCatalog(), MediaModel{ID: "gpt-image-2", DisplayNames: []string{"GPT Image 2"}}),
		SystemInterleave: func() []Message {
			if delivered {
				return nil
			}
			delivered = true
			return []Message{{Role: qgruntime.MessageRoleUser, Content: completionWithModelName()}}
		},
		PermissionMode: PermissionModeUnsafe,
		OnToolResult:   func(r ToolResult) { toolResults = append(toolResults, r) },
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if mediaTool.runCalls != 0 {
		t.Fatal("generate_image rodou a partir de nome só em aviso de sistema")
	}
	found := false
	for _, r := range toolResults {
		if r.Name == "generate_image" {
			found = true
			if r.Status != tools.StatusError || !strings.Contains(r.Output, "pedido explícito") {
				t.Fatalf("generate_image = (%v, %q), want recusa com a regra", r.Status, r.Output)
			}
		}
	}
	if !found {
		t.Fatal("generate_image nem chegou a ser chamada pelo modelo no teste")
	}
	if !delivered {
		t.Fatal("SystemInterleave nunca foi drenado pelo loop")
	}
}

func TestExtraUserMessagesNeverUnlockExplicitModelGate(t *testing.T) {
	dir := t.TempDir()
	mediaTool := &fakeMediaTool{reason: "nunca usado"}
	registry := mediaTestRegistry(mediaTool)
	provider := mediaCallProvider(`{"model":"gpt-image-2"}`, "ok")
	var toolResults []ToolResult
	_, err := Run(context.Background(), "gere um vídeo de um cavalo", provider, Options{
		Cwd:         dir,
		Registry:    registry,
		HumanPrompt: "gere um vídeo de um cavalo",
		MediaModels: append(testMediaCatalog(), MediaModel{ID: "gpt-image-2", DisplayNames: []string{"GPT Image 2"}}),
		ExtraUserMessages: []Message{
			{Role: qgruntime.MessageRoleUser, Content: completionWithModelName()},
		},
		PermissionMode: PermissionModeUnsafe,
		OnToolResult:   func(r ToolResult) { toolResults = append(toolResults, r) },
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if mediaTool.runCalls != 0 {
		t.Fatal("generate_image rodou a partir de nome só em mensagem extra do sistema")
	}
	found := false
	for _, r := range toolResults {
		if r.Name == "generate_image" {
			found = true
			if r.Status != tools.StatusError {
				t.Fatalf("generate_image = (%v, %q), want recusa", r.Status, r.Output)
			}
		}
	}
	if !found {
		t.Fatal("generate_image nem chegou a ser chamada pelo modelo no teste")
	}
}
