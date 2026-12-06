package tools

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
	"unicode/utf8"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
)

func bigPNG(t *testing.T, n int) []byte {
	t.Helper()
	out := make([]byte, 0, n)
	out = append(out, 137, 80, 78, 71, 13, 10, 26, 10)
	out = append(out, make([]byte, n-8)...)
	return out
}

var tinyPNG = []byte{
	137, 80, 78, 71, 13, 10, 26, 10, 0, 0, 0, 13, 73, 72, 68, 82,
	0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0, 31, 21, 196, 137,
	0, 0, 0, 10, 73, 68, 65, 84, 120, 156, 98, 0, 1, 0, 0, 5,
	0, 1, 13, 10, 45, 180, 0, 0, 0, 0, 73, 69, 78, 68, 174, 66, 96, 130,
}

type fakeMediaGateway struct {
	catalog         string
	balance         string
	calls           *int32
	image           []byte
	failGenerations int
}

func (fake *fakeMediaGateway) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/models", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(fake.catalog))
	})
	mux.HandleFunc("/balance", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(fake.balance))
	})
	mux.HandleFunc("/images/generations", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(fake.calls, 1)
		if fake.failGenerations != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(fake.failGenerations)
			_, _ = w.Write([]byte(`{"error":{"code":"upstream_outcome_uncertain","message":"upstream outcome is uncertain"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"data":[{"url":"http://%s/file.png"}]}`, r.Host)
	})
	mux.HandleFunc("/file.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(fake.image)
	})
	return mux
}

const fakeMediaCatalog = `{"data":[{
	"id": "gpt-image-2.6",
	"owned_by": "qg",
	"display_name": "GPT Image 2.6",
	"type": "image",
	"supported_endpoints": ["/v1/images/generations"],
	"input_modalities": ["text"],
	"output_modalities": ["image"],
	"image_pricing": [{"operation": "generate", "resolution": "1K", "price": "0.20"}],
	"image_pricing_brl": [{"operation": "generate", "resolution": "1K", "price": "0.42"}]
}]}`

const fakeMediaBalance = `{"currency":"BRL","available":"10.00","default":"5.00","bonus":"0"}`
const fakeMediaBalanceShort = `{"currency":"BRL","available":"0.10","default":"0.10","bonus":"0"}`

func newFakeMediaTool(t *testing.T, catalog, balance string, workspace string) (*GenerateImageTool, *int32) {
	return newFakeMediaToolWithImage(t, catalog, balance, workspace, tinyPNG)
}

func newFakeMediaToolWithImage(t *testing.T, catalog, balance string, workspace string, image []byte) (*GenerateImageTool, *int32) {
	t.Helper()
	var calls int32
	gateway := &fakeMediaGateway{catalog: catalog, balance: balance, calls: &calls, image: image}
	server := httptest.NewServer(gateway.handler())
	t.Cleanup(server.Close)
	account := qgaccount.NewClient("test-key")
	account.BaseURL = server.URL
	return NewGenerateImageTool(account, workspace), &calls
}

func TestGenerateImageApprovalReason(t *testing.T) {
	tool, calls := newFakeMediaTool(t, fakeMediaCatalog, fakeMediaBalance, t.TempDir())
	reason, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "gpt-image-2.6", "prompt": "um cavalo",
	})
	if err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	for _, want := range []string{"GPT Image 2.6", "gpt-image-2.6", "R$ 0,42", "US$ 0,20", "saldo"} {
		if !strings.Contains(reason, want) {
			t.Fatalf("Reason = %q, want contendo %q", reason, want)
		}
	}
	if n := atomic.LoadInt32(calls); n != 0 {
		t.Fatalf("aprovação chamou geração %d vezes, want 0", n)
	}
}

func TestGenerateImageApprovalRejectsUnknownModel(t *testing.T) {
	tool, calls := newFakeMediaTool(t, fakeMediaCatalog, fakeMediaBalance, t.TempDir())
	_, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "modelo-que-nao-existe", "prompt": "um cavalo",
	})
	if err == nil || !strings.Contains(err.Error(), "não é um modelo de imagem") {
		t.Fatalf("err = %v, want recusa em português sem gerar", err)
	}
	if n := atomic.LoadInt32(calls); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
}

func TestGenerateImageApprovalRejectsShortBalance(t *testing.T) {
	tool, calls := newFakeMediaTool(t, fakeMediaCatalog, fakeMediaBalanceShort, t.TempDir())
	_, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "gpt-image-2.6", "prompt": "um cavalo",
	})
	if err == nil || !strings.Contains(err.Error(), "saldo recarregado insuficiente") {
		t.Fatalf("err = %v, want recusa de saldo em português", err)
	}
	if n := atomic.LoadInt32(calls); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
}

func TestGenerateImageRunTooLargeForModelStaysSaved(t *testing.T) {
	root := t.TempDir()
	tool, calls := newFakeMediaToolWithImage(t, fakeMediaCatalog, fakeMediaBalance, root, bigPNG(t, 11<<20))
	if _, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "gpt-image-2.6", "prompt": "um cavalo enorme",
	}); err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	result := tool.Run(context.Background(), map[string]any{
		"model": "gpt-image-2.6", "prompt": "um cavalo enorme",
	})
	if result.Status != StatusOK {
		t.Fatalf("Run = (%v, %q), want ok com arquivo salvo", result.Status, result.Output)
	}
	if len(result.Images) != 0 {
		t.Fatal("Images deve vir vazio quando o modelo não pode ver")
	}
	if !strings.Contains(result.Output, "too large") {
		t.Fatalf("Output = %q, want aviso de grande demais", result.Output)
	}
	if result.Meta[MediaPathMetaKey] == "" {
		t.Fatal("Meta[media_path] vazio, mas o arquivo foi salvo")
	}
	if n := atomic.LoadInt32(calls); n != 1 {
		t.Fatalf("geração chamada %d vezes, want 1", n)
	}
}

func TestGenerateImageRunSaveFailureReportsCharged(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "not-a-dir")
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	tool, calls := newFakeMediaTool(t, fakeMediaCatalog, fakeMediaBalance, file.Name())
	if _, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "gpt-image-2.6", "prompt": "um cavalo",
	}); err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	result := tool.Run(context.Background(), map[string]any{
		"model": "gpt-image-2.6", "prompt": "um cavalo",
	})
	if result.Status != StatusError {
		t.Fatalf("Run = (%v, %q), want erro", result.Status, result.Output)
	}
	if !strings.Contains(result.Output, "gerada e cobrada") {
		t.Fatalf("Output = %q, want 'gerada e cobrada'", result.Output)
	}
	if n := atomic.LoadInt32(calls); n != 1 {
		t.Fatalf("geração chamada %d vezes, want 1 (cobrada antes de salvar)", n)
	}
}

func TestMediaFileSlugKeepsRuneBoundary(t *testing.T) {
	prompt := strings.Repeat("a", 48) + " é resto"
	got := MediaFileSlug(prompt)
	if !utf8.ValidString(got) {
		t.Fatalf("slug = %q, UTF-8 inválido", got)
	}
	if !strings.Contains(got, "é") {
		t.Fatalf("slug = %q, want o é preservado", got)
	}
}

func TestGenerateImageGatewayErrorTellsModelNotToRetry(t *testing.T) {
	root := t.TempDir()
	var calls int32
	gateway := &fakeMediaGateway{catalog: fakeMediaCatalog, balance: fakeMediaBalance, calls: &calls, image: tinyPNG, failGenerations: http.StatusServiceUnavailable}
	server := httptest.NewServer(gateway.handler())
	t.Cleanup(server.Close)
	account := qgaccount.NewClient("test-key")
	account.BaseURL = server.URL
	tool := NewGenerateImageTool(account, root)
	if _, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "gpt-image-2.6", "prompt": "um cavalo",
	}); err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	result := tool.Run(context.Background(), map[string]any{
		"model": "gpt-image-2.6", "prompt": "um cavalo",
	})
	if result.Status != StatusError {
		t.Fatalf("Run = (%v, %q), want erro", result.Status, result.Output)
	}
	if !strings.Contains(result.Output, "Do not retry") || !strings.Contains(result.Output, "asking the user") {
		t.Fatalf("Output = %q, want instrução em inglês para não repetir sem perguntar", result.Output)
	}
	if strings.Contains(result.Output, "usuário Do not retry") {
		t.Fatalf("Output = %q, want frases separadas por pontuação", result.Output)
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("geração chamada %d vezes, want 1", n)
	}
}

func TestGenerateImageRunSavesInsideWorkspace(t *testing.T) {
	root := t.TempDir()
	tool, calls := newFakeMediaTool(t, fakeMediaCatalog, fakeMediaBalance, root)
	if _, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "gpt-image-2.6", "prompt": "Um cavalo branco!",
	}); err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	result := tool.Run(context.Background(), map[string]any{
		"model": "gpt-image-2.6", "prompt": "Um cavalo branco!",
	})
	if result.Status != StatusOK {
		t.Fatalf("Run = (%v, %q), want ok", result.Status, result.Output)
	}
	if n := atomic.LoadInt32(calls); n != 1 {
		t.Fatalf("geração chamada %d vezes, want 1", n)
	}
	if got := result.Meta[MediaPathMetaKey]; got == "" || filepath.IsAbs(got) {
		t.Fatalf("Meta[%q] = %q, want caminho relativo", MediaPathMetaKey, got)
	} else if !strings.HasSuffix(got, ".png") || !strings.HasPrefix(got, "qg-media"+string(filepath.Separator)) {
		t.Fatalf("Meta[%q] = %q, want qg-media/<data>-<trecho>.png", MediaPathMetaKey, got)
	}
	if got := result.Meta[MediaModelMetaKey]; got == "" {
		t.Fatal("Meta[media_model] vazio")
	}
	if got := result.Meta[MediaCostBRLMetaKey]; got != "0.42" {
		t.Fatalf("Meta[media_cost_brl] = %q, want o preço estimado", got)
	}
	data, err := os.ReadFile(filepath.Join(root, result.Meta[MediaPathMetaKey]))
	if err != nil || string(data) != string(tinyPNG) {
		t.Fatalf("arquivo salvo = %q (err=%v), want os bytes gerados", data, err)
	}
	if len(result.Images) != 1 || string(result.Images[0].Data) != string(tinyPNG) {
		t.Fatal("Images[0] deve carregar os bytes para o modelo ver")
	}
	if len(result.ChangedFiles) != 1 || !filepath.IsAbs(result.ChangedFiles[0]) {
		t.Fatalf("ChangedFiles = %q, want o caminho absoluto", result.ChangedFiles)
	}
	if _, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "gpt-image-2.6", "prompt": "Um cavalo branco!",
	}); err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	second := tool.Run(context.Background(), map[string]any{
		"model": "gpt-image-2.6", "prompt": "Um cavalo branco!",
	})
	if second.Status != StatusOK {
		t.Fatalf("segundo Run = (%v, %q), want ok com sufixo", second.Status, second.Output)
	}
	if second.Meta[MediaPathMetaKey] == result.Meta[MediaPathMetaKey] {
		t.Fatal("segundo arquivo reutilizou o nome do primeiro")
	}
	if !strings.Contains(second.Meta[MediaPathMetaKey], "-2.png") {
		t.Fatalf("segundo arquivo = %q, want sufixo -2", second.Meta[MediaPathMetaKey])
	}
}

func TestGenerateImageRefusesWhenPriceRisesAfterApproval(t *testing.T) {
	catalogLow := strings.Replace(fakeMediaCatalog, `"price": "0.42"`, `"price": "0.10"`, 1)
	var calls int32
	gateway := &fakeMediaGateway{catalog: catalogLow, balance: fakeMediaBalance, calls: &calls, image: tinyPNG}
	server := httptest.NewServer(gateway.handler())
	t.Cleanup(server.Close)
	account := qgaccount.NewClient("test-key")
	account.BaseURL = server.URL
	tool := NewGenerateImageTool(account, t.TempDir())
	args := map[string]any{"model": "gpt-image-2.6", "prompt": "um cavalo"}
	if _, err := tool.SpendingApprovalReason(context.Background(), args); err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	gateway.catalog = fakeMediaCatalog
	result := tool.Run(context.Background(), args)
	if result.Status != StatusError {
		t.Fatalf("Run = (%v, %q), want recusa após alta de preço", result.Status, result.Output)
	}
	if !strings.Contains(result.Output, "o preço mudou desde a aprovação; peça de novo") {
		t.Fatalf("Output = %q, want recusa de preço em português", result.Output)
	}
	if strings.Contains(result.Output, "Do not retry") {
		t.Fatalf("Output = %q, want erro simples: nada foi criado nem gasto", result.Output)
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
}
