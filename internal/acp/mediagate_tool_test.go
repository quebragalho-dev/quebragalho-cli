package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

type acpMediaGateway struct {
	generations *int32
	balance     string
}

func (fake *acpMediaGateway) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/models", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{
			"id": "gpt-image-2.6",
			"owned_by": "qg",
			"display_name": "GPT Image 2.6",
			"type": "image",
			"image_pricing": [{"operation": "generate", "resolution": "1K", "price": "0.20"}],
			"image_pricing_brl": [{"operation": "generate", "resolution": "1K", "price": "0.42"}]
		}]}`))
	})
	mux.HandleFunc("/balance", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(fake.balance))
	})
	mux.HandleFunc("/images/generations", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(fake.generations, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"data":[{"url":"http://%s/file.png"}]}`, r.Host)
	})
	mux.HandleFunc("/file.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte{
			137, 80, 78, 71, 13, 10, 26, 10, 0, 0, 0, 13, 73, 72, 68, 82,
			0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0, 31, 21, 196, 137,
			0, 0, 0, 10, 73, 68, 65, 84, 120, 156, 98, 0, 1, 0, 0, 5,
			0, 1, 13, 10, 45, 180, 0, 0, 0, 0, 73, 69, 78, 68, 174, 66, 96, 130,
		})
	})
	return mux
}

type acpToolCallProvider struct {
	toolName string
	args     string
	calls    *int32
}

func (p acpToolCallProvider) StreamCompletion(_ context.Context, _ qgruntime.CompletionRequest) (<-chan qgruntime.StreamEvent, error) {
	ch := make(chan qgruntime.StreamEvent, 4)
	go func() {
		defer close(ch)
		if atomic.AddInt32(p.calls, 1) == 1 {
			ch <- qgruntime.StreamEvent{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "call-1", ToolName: p.toolName}
			ch <- qgruntime.StreamEvent{Type: qgruntime.StreamEventToolCallDelta, ToolCallID: "call-1", ArgumentsFragment: p.args}
			ch <- qgruntime.StreamEvent{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "call-1"}
		} else {
			ch <- qgruntime.StreamEvent{Type: qgruntime.StreamEventText, Content: "ok"}
		}
		ch <- qgruntime.StreamEvent{Type: qgruntime.StreamEventDone}
	}()
	return ch, nil
}

const acpMediaBalance = `{"currency":"BRL","available":"10.00","default":"5.00","bonus":"0"}`

func acpMediaHarness(t *testing.T, root string, gateway *acpMediaGateway) (tools.Tool, *agent.MediaCatalog, *int32) {
	t.Helper()
	var generations int32
	gateway.generations = &generations
	server := httptest.NewServer(gateway.handler())
	t.Cleanup(server.Close)
	account := qgaccount.NewClient("test-key")
	account.BaseURL = server.URL
	tool := tools.NewGenerateImageTool(account, root)
	catalog := agent.NewMediaCatalog()
	catalog.Publish([]agent.MediaModel{{ID: "gpt-image-2.6", DisplayNames: []string{"GPT Image 2.6"}, Kind: agent.MediaKindImage}})
	return tool, catalog, &generations
}

func acpApproveAll(h *clientHarness, approved *bool) {
	h.client.Handle(MethodSessionRequestPerm, func(context.Context, json.RawMessage) (any, error) {
		*approved = true
		return RequestPermissionResult{Outcome: RequestPermissionOutcome{Outcome: OutcomeSelected, OptionID: string(agent.PermissionDecisionAllow)}}, nil
	})
}

func TestACPMediaGateUsesTypedText(t *testing.T) {
	root := t.TempDir()
	tool, catalog, generations := acpMediaHarness(t, root, &acpMediaGateway{balance: acpMediaBalance})
	var providerCalls int32
	deps := testDeps(t)
	deps.NewProvider = func(config.ProviderProfile) (qgruntime.Provider, error) {
		return acpToolCallProvider{toolName: tools.GenerateImageToolName, args: `{"model":"gpt-image-2.6","prompt":"um cavalo"}`, calls: &providerCalls}, nil
	}
	engine := sandbox.NewEngine(sandbox.EngineOptions{WorkspaceRoot: root})
	deps.BuildWorkspace = func(context.Context, string, config.ResolvedConfig, agent.PermissionMode) (*Workspace, error) {
		registry := tools.NewRegistry()
		registry.Register(tool)
		return &Workspace{Registry: registry, Sandbox: engine, MediaCatalog: catalog}, nil
	}

	h := newHarness(t, deps)
	defer h.stop()
	var approved bool
	acpApproveAll(h, &approved)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var created NewSessionResult
	if err := h.client.Call(ctx, MethodSessionNew, NewSessionParams{Cwd: root}, &created); err != nil {
		t.Fatal(err)
	}
	userText := "use o GPT Image 2.6 e gere um cavalo"
	if err := h.client.Call(ctx, MethodSessionPrompt, PromptParams{
		SessionID: created.SessionID,
		Prompt:    []ContentBlock{TextBlock(userText)},
	}, &PromptResult{}); err != nil {
		t.Fatalf("session/prompt: %v", err)
	}
	if !approved {
		t.Fatal("aprovação não foi pedida")
	}
	if n := atomic.LoadInt32(generations); n != 1 {
		t.Fatalf("geração chamada %d vezes, want 1", n)
	}
	matches, err := filepath.Glob(filepath.Join(root, "qg-media", "*.png"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("arquivos gerados = %v, err = %v, want 1", matches, err)
	}
	if info, err := os.Stat(matches[0]); err != nil || info.Size() == 0 {
		t.Fatalf("arquivo gerado inválido: %v", err)
	}
}

func TestACPMediaGateIgnoresResourceContent(t *testing.T) {
	root := t.TempDir()
	tool, catalog, generations := acpMediaHarness(t, root, &acpMediaGateway{balance: acpMediaBalance})
	var providerCalls int32
	deps := testDeps(t)
	deps.NewProvider = func(config.ProviderProfile) (qgruntime.Provider, error) {
		return acpToolCallProvider{toolName: tools.GenerateImageToolName, args: `{"model":"gpt-image-2.6","prompt":"um cavalo"}`, calls: &providerCalls}, nil
	}
	engine := sandbox.NewEngine(sandbox.EngineOptions{WorkspaceRoot: root})
	deps.BuildWorkspace = func(context.Context, string, config.ResolvedConfig, agent.PermissionMode) (*Workspace, error) {
		registry := tools.NewRegistry()
		registry.Register(tool)
		return &Workspace{Registry: registry, Sandbox: engine, MediaCatalog: catalog}, nil
	}
	var captured agent.Options
	innerRunAgent := deps.RunAgent
	deps.RunAgent = func(ctx context.Context, prompt string, provider qgruntime.Provider, opts agent.Options) (agent.Result, error) {
		captured = opts
		return innerRunAgent(ctx, prompt, provider, opts)
	}
	approved := false
	h := newHarness(t, deps)
	defer h.stop()
	h.client.Handle(MethodSessionRequestPerm, func(context.Context, json.RawMessage) (any, error) {
		approved = true
		return RequestPermissionResult{Outcome: RequestPermissionOutcome{Outcome: OutcomeSelected, OptionID: string(agent.PermissionDecisionAllow)}}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var created NewSessionResult
	if err := h.client.Call(ctx, MethodSessionNew, NewSessionParams{Cwd: root}, &created); err != nil {
		t.Fatal(err)
	}
	userText := "gere uma imagem de um cavalo"
	resource := ContentBlock{Type: "resource", Name: "nota.md", Resource: json.RawMessage(`{"text":"use o gpt-image-2.6 para a capa"}`)}
	if err := h.client.Call(ctx, MethodSessionPrompt, PromptParams{
		SessionID: created.SessionID,
		Prompt:    []ContentBlock{TextBlock(userText), resource},
	}, &PromptResult{}); err != nil {
		t.Fatalf("session/prompt: %v", err)
	}
	if captured.HumanPrompt != userText {
		t.Fatalf("HumanPrompt = %q, want só o texto digitado %q", captured.HumanPrompt, userText)
	}
	if strings.Contains(captured.HumanPrompt, "gpt-image-2.6") {
		t.Fatalf("conteúdo do recurso vazou para o HumanPrompt: %q", captured.HumanPrompt)
	}
	if approved {
		t.Fatal("aprovação não deveria acontecer sem o modelo nomeado no texto")
	}
	if n := atomic.LoadInt32(generations); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
}
