package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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

type acpVideoGateway struct {
	modelsHits      *int32
	generationsHits *int32
}

func (fake *acpVideoGateway) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/models", func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(fake.modelsHits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{
			"id": "minimax-h3",
			"owned_by": "qg",
			"display_name": "Minimax H3",
			"type": "video",
			"video_pricing": [{"resolution": "768p", "price_per_second": "0.10"}],
			"video_pricing_brl": [{"resolution": "768p", "price_per_second": "0.55"}]
		}]}`))
	})
	mux.HandleFunc("/balance", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"currency":"BRL","available":"10.00","default":"5.00","bonus":"0"}`))
	})
	mux.HandleFunc("/images/generations", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(fake.generationsHits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"data":[{"url":"http://%s/file.mp4"}]}`, r.Host)
	})
	return mux
}

func TestACPMediaVideoRefusedWithoutTracker(t *testing.T) {
	root := t.TempDir()
	var modelsHits, generationsHits int32
	gateway := &acpVideoGateway{modelsHits: &modelsHits, generationsHits: &generationsHits}
	server := httptest.NewServer(gateway.handler())
	t.Cleanup(server.Close)
	account := qgaccount.NewClient("test-key")
	account.BaseURL = server.URL
	tool := tools.NewGenerateVideoTool(account, root, nil)
	catalog := agent.NewMediaCatalog()
	catalog.Publish([]agent.MediaModel{{ID: "minimax-h3", DisplayNames: []string{"Minimax H3"}, Kind: agent.MediaKindVideo}})
	var providerCalls int32
	deps := testDeps(t)
	deps.NewProvider = func(config.ProviderProfile) (qgruntime.Provider, error) {
		return acpToolCallProvider{toolName: tools.GenerateVideoToolName, calls: &providerCalls, args: `{"model":"minimax-h3","prompt":"um farol","seconds":6}`}, nil
	}
	engine := sandbox.NewEngine(sandbox.EngineOptions{WorkspaceRoot: root})
	deps.BuildWorkspace = func(context.Context, string, config.ResolvedConfig, agent.PermissionMode) (*Workspace, error) {
		registry := tools.NewRegistry()
		registry.Register(tool)
		return &Workspace{Registry: registry, Sandbox: engine, MediaCatalog: catalog}, nil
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
	var promptRes PromptResult
	if err := h.client.Call(ctx, MethodSessionPrompt, PromptParams{
		SessionID: created.SessionID,
		Prompt:    []ContentBlock{TextBlock("use o minimax-h3 e gere um farol")},
	}, &promptRes); err != nil {
		t.Fatalf("session/prompt: %v", err)
	}
	if approved {
		t.Fatal("aprovação não deveria ser pedida sem tracker")
	}
	if n := atomic.LoadInt32(&generationsHits); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
	if n := atomic.LoadInt32(&modelsHits); n != 0 {
		t.Fatalf("catálogo consultado %d vezes, want 0", n)
	}
}
