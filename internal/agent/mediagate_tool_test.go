package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

type fakeToolGateway struct {
	modelsHits      *int32
	generationsHits *int32
	balance         string
	image           []byte
}

func (fake *fakeToolGateway) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/models", func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(fake.modelsHits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{
			"id": "gpt-image-2.6",
			"owned_by": "qg",
			"display_name": "GPT Image 2.6",
			"type": "image",
			"supported_endpoints": ["/v1/images/generations"],
			"input_modalities": ["text"],
			"output_modalities": ["image"],
			"image_pricing": [{"operation": "generate", "resolution": "1K", "price": "0.20"}],
			"image_pricing_brl": [{"operation": "generate", "resolution": "1K", "price": "0.42"}]
		}]}`))
	})
	mux.HandleFunc("/balance", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(fake.balance))
	})
	mux.HandleFunc("/images/generations", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(fake.generationsHits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"data":[{"url":"http://%s/file.png"}]}`, r.Host)
	})
	mux.HandleFunc("/file.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(fake.image)
	})
	return mux
}

var toolTestPNG = []byte{
	137, 80, 78, 71, 13, 10, 26, 10, 0, 0, 0, 13, 73, 72, 68, 82,
	0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0, 31, 21, 196, 137,
	0, 0, 0, 10, 73, 68, 65, 84, 120, 156, 98, 0, 1, 0, 0, 5,
	0, 1, 13, 10, 45, 180, 0, 0, 0, 0, 73, 69, 78, 68, 174, 66, 96, 130,
}

const toolTestBalance = `{"currency":"BRL","available":"10.00","default":"5.00","bonus":"0"}`

func toolTestCatalog() []MediaModel {
	return []MediaModel{{ID: "gpt-image-2.6", DisplayNames: []string{"GPT Image 2.6"}, Kind: MediaKindImage}}
}

func toolTestServer(t *testing.T, gateway *fakeToolGateway) (*tools.GenerateImageTool, *int32, *int32, string) {
	t.Helper()
	root := t.TempDir()
	var modelsHits, generationsHits int32
	gateway.modelsHits = &modelsHits
	gateway.generationsHits = &generationsHits
	server := httptest.NewServer(gateway.handler())
	t.Cleanup(server.Close)
	account := qgaccount.NewClient("test-key")
	account.BaseURL = server.URL
	return tools.NewGenerateImageTool(account, root), &modelsHits, &generationsHits, root
}

func toolTestProvider(toolArgs string) *mockProvider {
	return &mockProvider{
		turns: [][]qgruntime.StreamEvent{
			{
				{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "call-media", ToolName: tools.GenerateImageToolName},
				{Type: qgruntime.StreamEventToolCallDelta, ToolCallID: "call-media", ArgumentsFragment: toolArgs},
				{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "call-media"},
				{Type: qgruntime.StreamEventDone},
			},
			{
				{Type: qgruntime.StreamEventText, Content: "ok"},
				{Type: qgruntime.StreamEventDone},
			},
		},
	}
}

func TestGenerateImageRunSavesAndReports(t *testing.T) {
	gateway := &fakeToolGateway{balance: toolTestBalance, image: toolTestPNG}
	tool, _, generationsHits, root := toolTestServer(t, gateway)
	registry := tools.NewRegistry()
	registry.Register(tool)
	var approved *PermissionRequest
	var results []ToolResult
	provider := toolTestProvider(`{"model":"gpt-image-2.6","prompt":"um cavalo branco"}`)
	_, err := Run(context.Background(), "use o GPT Image 2.6 e gere um cavalo", provider, Options{
		Cwd:         root,
		Registry:    registry,
		HumanPrompt: "use o GPT Image 2.6 e gere um cavalo",
		MediaModels: toolTestCatalog(),
		OnPermissionRequest: func(_ context.Context, request PermissionRequest) (PermissionDecision, error) {
			approved = &request
			return PermissionDecision{Action: PermissionDecisionAllow}, nil
		},
		OnToolResult: func(r ToolResult) { results = append(results, r) },
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if approved == nil {
		t.Fatal("aprovação não foi pedida")
	}
	for _, want := range []string{"gpt-image-2.6", "R$ 0,42", "saldo"} {
		if !strings.Contains(approved.Reason, want) {
			t.Fatalf("Reason = %q, want modelo, preço e saldo", approved.Reason)
		}
	}
	if n := atomic.LoadInt32(generationsHits); n != 1 {
		t.Fatalf("geração chamada %d vezes, want 1", n)
	}
	if len(results) != 1 || results[0].Name != tools.GenerateImageToolName {
		t.Fatalf("toolResults = %#v, want 1 generate_image", results)
	}
	got := results[0]
	if got.Status != tools.StatusOK {
		t.Fatalf("generate_image = (%v, %q), want ok", got.Status, got.Output)
	}
	rel := got.Meta[tools.MediaPathMetaKey]
	if rel == "" || filepath.IsAbs(rel) || !strings.HasSuffix(rel, ".png") {
		t.Fatalf("Meta[media_path] = %q, want relativo qg-media/....png", rel)
	}
	if got.Meta[tools.MediaModelMetaKey] == "" {
		t.Fatal("Meta[media_model] vazio")
	}
	if got.Meta[tools.MediaCostBRLMetaKey] != "0.42" {
		t.Fatalf("Meta[media_cost_brl] = %q, want o preço estimado", got.Meta[tools.MediaCostBRLMetaKey])
	}
	if len(got.Images) != 1 || string(got.Images[0].Data) != string(toolTestPNG) {
		t.Fatal("Images[0] deve carregar os bytes para o modelo ver")
	}
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil || string(data) != string(toolTestPNG) {
		t.Fatalf("arquivo salvo inválido (err=%v)", err)
	}
	if len(got.ChangedFiles) != 1 || got.ChangedFiles[0] != filepath.Join(root, rel) {
		t.Fatalf("ChangedFiles = %q, want o caminho absoluto", got.ChangedFiles)
	}
}

func TestGenerateImageRunRefusedHeadless(t *testing.T) {
	gateway := &fakeToolGateway{balance: toolTestBalance, image: toolTestPNG}
	tool, modelsHits, generationsHits, root := toolTestServer(t, gateway)
	registry := tools.NewRegistry()
	registry.Register(tool)
	var results []ToolResult
	provider := toolTestProvider(`{"model":"gpt-image-2.6","prompt":"um cavalo"}`)
	_, err := Run(context.Background(), "use o GPT Image 2.6 e gere um cavalo", provider, Options{
		Cwd:         root,
		Registry:    registry,
		HumanPrompt: "use o GPT Image 2.6 e gere um cavalo",
		MediaModels: toolTestCatalog(),
		OnToolResult: func(r ToolResult) {
			results = append(results, r)
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(results) != 1 || results[0].Status != tools.StatusError {
		t.Fatalf("toolResults = %#v, want recusa", results)
	}
	if !strings.Contains(results[0].Output, "aprovação humana") {
		t.Fatalf("output = %q, want recusa em português", results[0].Output)
	}
	if n := atomic.LoadInt32(generationsHits); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
	if n := atomic.LoadInt32(modelsHits); n != 0 {
		t.Fatalf("catálogo consultado %d vezes, want 0 (recusa antes de qualquer rede)", n)
	}
}

func TestGenerateImageRunRefusedWithoutModel(t *testing.T) {
	gateway := &fakeToolGateway{balance: toolTestBalance, image: toolTestPNG}
	tool, modelsHits, generationsHits, root := toolTestServer(t, gateway)
	registry := tools.NewRegistry()
	registry.Register(tool)
	provider := toolTestProvider(`{"model":"gpt-image-2.6","prompt":"um cavalo"}`)
	_, err := Run(context.Background(), "gere uma imagem de um cavalo", provider, Options{
		Cwd:         root,
		Registry:    registry,
		HumanPrompt: "gere uma imagem de um cavalo",
		MediaModels: toolTestCatalog(),
		OnPermissionRequest: func(_ context.Context, _ PermissionRequest) (PermissionDecision, error) {
			t.Error("aprovação não deveria ser pedida sem modelo nomeado")
			return PermissionDecision{Action: PermissionDecisionDeny}, nil
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if n := atomic.LoadInt32(generationsHits); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
	if n := atomic.LoadInt32(modelsHits); n != 0 {
		t.Fatalf("catálogo consultado %d vezes, want 0 (trava é local)", n)
	}
}

func TestGenerateImageRunRefusedWithoutPublishedPrice(t *testing.T) {
	gateway := &fakeToolGateway{balance: toolTestBalance, image: toolTestPNG}
	tool, _, generationsHits, root := toolTestServer(t, gateway)
	registry := tools.NewRegistry()
	registry.Register(tool)
	var results []ToolResult
	provider := toolTestProvider(`{"model":"gpt-image-2.6","prompt":"um cavalo","resolution":"2K"}`)
	_, err := Run(context.Background(), "use o GPT Image 2.6 em 2K e gere um cavalo", provider, Options{
		Cwd:         root,
		Registry:    registry,
		HumanPrompt: "use o GPT Image 2.6 em 2K e gere um cavalo",
		MediaModels: toolTestCatalog(),
		OnPermissionRequest: func(_ context.Context, _ PermissionRequest) (PermissionDecision, error) {
			t.Error("aprovação não deveria ser pedida sem preço")
			return PermissionDecision{Action: PermissionDecisionDeny}, nil
		},
		OnToolResult: func(r ToolResult) { results = append(results, r) },
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(results) != 1 || results[0].Status != tools.StatusError {
		t.Fatalf("toolResults = %#v, want recusa", results)
	}
	if n := atomic.LoadInt32(generationsHits); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
}
