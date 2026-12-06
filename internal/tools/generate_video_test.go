package tools

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/imageinput"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
)

type fakeVideoGateway struct {
	modelsHits      *int32
	generationsHits *int32
	cancelsHits     *int32
	createBody      *[]byte
	balance         string
	catalog         string
	failCreate      int
	failCancel      int
}

func (fake *fakeVideoGateway) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/models", func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(fake.modelsHits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(fake.catalog))
	})
	mux.HandleFunc("/balance", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(fake.balance))
	})
	mux.HandleFunc("/videos", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(fake.generationsHits, 1)
		if fake.createBody != nil {
			raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			*fake.createBody = raw
		}
		w.Header().Set("Content-Type", "application/json")
		if fake.failCreate != 0 {
			w.WriteHeader(fake.failCreate)
			_, _ = w.Write([]byte(`{"error":{"code":"upstream_unavailable","message":"upstream outcome is uncertain"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"op-test-1","status":"queued","progress":0,"seconds":"6","resolution":"768p"}`))
	})
	mux.HandleFunc("/videos/", func(w http.ResponseWriter, r *http.Request) {
		if fake.cancelsHits != nil {
			atomic.AddInt32(fake.cancelsHits, 1)
		}
		w.Header().Set("Content-Type", "application/json")
		if fake.failCancel != 0 {
			w.WriteHeader(fake.failCancel)
			_, _ = w.Write([]byte(`{"error":{"code":"upstream_unavailable","message":"cancel failed"}}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	})
	return mux
}

const fakeVideoCatalog = `{"data":[{
	"id": "minimax-h3",
	"owned_by": "qg",
	"display_name": "Minimax H3",
	"type": "video",
	"video_pricing": [{"resolution": "768p", "price_per_second": "0.10"}, {"resolution": "1080p", "price_per_second": "0.20"}],
	"video_pricing_brl": [{"resolution": "768p", "price_per_second": "0.55"}, {"resolution": "1080p", "price_per_second": "1.20"}]
},{
	"id": "seedance-2.5",
	"owned_by": "qg",
	"display_name": "Seedance 2.5",
	"type": "video",
	"video_pricing": [{"resolution": "720p", "price_per_second": "0.08"}],
	"video_pricing_brl": [{"resolution": "720p", "price_per_second": "0.44"}]
}]}`

const fakeVideoBalance = `{"currency":"BRL","available":"10.00","default":"5.00","bonus":"0"}`
const fakeVideoShortBalance = `{"currency":"BRL","available":"0.10","default":"0.10","bonus":"0"}`

type fakeVideoTracker struct {
	calls int
	last  trackedVideoCall
	err   error
}

type trackedVideoCall struct {
	id, model, display, prompt, resolution, cost string
	seconds                                      int
}

func (t *fakeVideoTracker) TrackVideo(jobID, model, display, prompt string, seconds int, resolution, costBRL string) error {
	t.calls++
	t.last = trackedVideoCall{id: jobID, model: model, display: display, prompt: prompt, seconds: seconds, resolution: resolution, cost: costBRL}
	return t.err
}

func newFakeVideoTool(t *testing.T, catalog, balance string, tracker *fakeVideoTracker, workspace string) (*GenerateVideoTool, *int32, *int32) {
	t.Helper()
	var modelsHits, generationsHits int32
	gateway := &fakeVideoGateway{modelsHits: &modelsHits, generationsHits: &generationsHits, balance: balance, catalog: catalog}
	server := httptest.NewServer(gateway.handler())
	t.Cleanup(server.Close)
	account := qgaccount.NewClient("test-key")
	account.BaseURL = server.URL
	if tracker == nil {
		tracker = &fakeVideoTracker{}
	}
	return NewGenerateVideoTool(account, workspace, tracker), &modelsHits, &generationsHits
}

func newFakeVideoToolWithFail(t *testing.T, catalog, balance string, tracker *fakeVideoTracker, workspace string, failCreate int) (*GenerateVideoTool, *int32, *int32) {
	t.Helper()
	var modelsHits, generationsHits int32
	gateway := &fakeVideoGateway{modelsHits: &modelsHits, generationsHits: &generationsHits, balance: balance, catalog: catalog, failCreate: failCreate}
	server := httptest.NewServer(gateway.handler())
	t.Cleanup(server.Close)
	account := qgaccount.NewClient("test-key")
	account.BaseURL = server.URL
	if tracker == nil {
		tracker = &fakeVideoTracker{}
	}
	return NewGenerateVideoTool(account, workspace, tracker), &modelsHits, &generationsHits
}

func TestVideoApprovalReason(t *testing.T) {
	tool, _, _ := newFakeVideoTool(t, fakeVideoCatalog, fakeVideoBalance, nil, t.TempDir())
	reason, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6),
	})
	if err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	for _, want := range []string{"minimax-h3", "6", "768p", "R$", "saldo"} {
		if !strings.Contains(reason, want) {
			t.Fatalf("Reason = %q, want modelo, duração, resolução, preço e saldo", reason)
		}
	}
}

func TestVideoApprovalRejectsUnknownModel(t *testing.T) {
	tool, _, generations := newFakeVideoTool(t, fakeVideoCatalog, fakeVideoBalance, nil, t.TempDir())
	_, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "modelo-que-nao-existe", "prompt": "x", "seconds": float64(6),
	})
	if err == nil || !strings.Contains(err.Error(), "não é um modelo de vídeo") {
		t.Fatalf("err = %v, want recusa em português sem gerar", err)
	}
	if n := atomic.LoadInt32(generations); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
}

func TestVideoApprovalRejectsShortBalance(t *testing.T) {
	tool, _, generations := newFakeVideoTool(t, fakeVideoCatalog, fakeVideoShortBalance, nil, t.TempDir())
	_, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "minimax-h3", "prompt": "x", "seconds": float64(6),
	})
	if err == nil || !strings.Contains(err.Error(), "saldo recarregado insuficiente") {
		t.Fatalf("err = %v, want recusa de saldo em português", err)
	}
	if n := atomic.LoadInt32(generations); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
}

func TestVideoApprovalRequiresTracker(t *testing.T) {
	tool, modelsHits, generationsHits := newFakeVideoTool(t, fakeVideoCatalog, fakeVideoBalance, nil, t.TempDir())
	tool.tracker = nil
	_, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "minimax-h3", "prompt": "x", "seconds": float64(6),
	})
	if err == nil || !strings.Contains(err.Error(), "acompanhar o progresso") {
		t.Fatalf("err = %v, want recusa sem tracker, sem rede", err)
	}
	if n := atomic.LoadInt32(modelsHits); n != 0 {
		t.Fatalf("catálogo consultado %d vezes, want 0", n)
	}
	if n := atomic.LoadInt32(generationsHits); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
}

func TestVideoRunRegistersAndReturns(t *testing.T) {
	tracker := &fakeVideoTracker{}
	tool, _, generations := newFakeVideoTool(t, fakeVideoCatalog, fakeVideoBalance, tracker, t.TempDir())
	if _, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "minimax-h3", "prompt": "um farol ao entardecer", "seconds": float64(6),
	}); err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	result := tool.Run(context.Background(), map[string]any{
		"model": "minimax-h3", "prompt": "um farol ao entardecer", "seconds": float64(6),
	})
	if result.Status != StatusOK {
		t.Fatalf("Run = (%v, %q), want ok", result.Status, result.Output)
	}
	if n := atomic.LoadInt32(generations); n != 1 {
		t.Fatalf("geração chamada %d vezes, want exatamente 1", n)
	}
	if tracker.calls != 1 {
		t.Fatalf("TrackVideo chamado %d vezes, want 1", tracker.calls)
	}
	got := tracker.last
	if got.id == "" || got.model != "minimax-h3" || got.seconds != 6 || got.resolution != "768p" || got.cost == "" {
		t.Fatalf("TrackVideo = %+v, want job, modelo, duração, resolução e custo", got)
	}
	if result.Meta[MediaModelMetaKey] == "" || result.Meta[MediaCostBRLMetaKey] == "" {
		t.Fatalf("Meta = %#v, want modelo e custo", result.Meta)
	}
	if !strings.Contains(result.Output, "Do not call generate_video again") {
		t.Fatalf("Output = %q, want aviso de não repetir", result.Output)
	}
}

func TestVideoRunGatewayErrorDoesNotRetry(t *testing.T) {
	tool, _, generations := newFakeVideoToolWithFail(t, fakeVideoCatalog, fakeVideoBalance, nil, t.TempDir(), http.StatusServiceUnavailable)
	if _, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6),
	}); err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	result := tool.Run(context.Background(), map[string]any{
		"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6),
	})
	if result.Status != StatusError {
		t.Fatalf("Run = (%v, %q), want erro", result.Status, result.Output)
	}
	if !strings.Contains(result.Output, "Do not retry") {
		t.Fatalf("Output = %q, want instrução de não repetir", result.Output)
	}
	if strings.Contains(result.Output, "usuário Do not retry") {
		t.Fatalf("Output = %q, want frases separadas por pontuação", result.Output)
	}
	if n := atomic.LoadInt32(generations); n != 1 {
		t.Fatalf("geração chamada %d vezes, want exatamente 1 (sem retry)", n)
	}
}

func TestVideoRejectsInvalidSeconds(t *testing.T) {
	for _, seconds := range []any{float64(0), float64(-3), float64(2.5), "seis", "", nil} {
		tool, _, generations := newFakeVideoTool(t, fakeVideoCatalog, fakeVideoBalance, nil, t.TempDir())
		result := tool.Run(context.Background(), map[string]any{
			"model": "minimax-h3", "prompt": "um farol", "seconds": seconds,
		})
		if result.Status != StatusError || !strings.Contains(result.Output, "duração inválida") {
			t.Fatalf("seconds=%#v: Run = (%v, %q), want recusa de duração", seconds, result.Status, result.Output)
		}
		if n := atomic.LoadInt32(generations); n != 0 {
			t.Fatalf("seconds=%#v: geração chamada %d vezes, want 0", seconds, n)
		}
	}
}

func TestVideoRejectsBadAspectRatio(t *testing.T) {
	tool, _, generations := newFakeVideoTool(t, fakeVideoCatalog, fakeVideoBalance, nil, t.TempDir())
	result := tool.Run(context.Background(), map[string]any{
		"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6), "aspect_ratio": "4:3",
	})
	if result.Status != StatusError || !strings.Contains(result.Output, "proporção inválida") {
		t.Fatalf("Run = (%v, %q), want recusa de proporção", result.Status, result.Output)
	}
	if n := atomic.LoadInt32(generations); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
}

func TestVideoRejectsResolutionWithoutPrice(t *testing.T) {
	tool, _, _ := newFakeVideoTool(t, fakeVideoCatalog, fakeVideoBalance, nil, t.TempDir())
	_, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6), "resolution": "4K",
	})
	if err == nil || !strings.Contains(err.Error(), "Sem preço") {
		t.Fatalf("err = %v, want recusa de resolução sem preço", err)
	}
}

func TestVideoExplicitResolutionWins(t *testing.T) {
	tracker := &fakeVideoTracker{}
	tool, _, generations := newFakeVideoTool(t, fakeVideoCatalog, fakeVideoBalance, tracker, t.TempDir())
	if _, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "minimax-h3", "prompt": "um farol", "seconds": float64(2), "resolution": "1080p",
	}); err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	result := tool.Run(context.Background(), map[string]any{
		"model": "minimax-h3", "prompt": "um farol", "seconds": float64(2), "resolution": "1080p",
	})
	if result.Status != StatusOK {
		t.Fatalf("Run = (%v, %q), want ok", result.Status, result.Output)
	}
	if n := atomic.LoadInt32(generations); n != 1 {
		t.Fatalf("geração chamada %d vezes, want exatamente 1", n)
	}
	if tracker.last.resolution != "1080p" {
		t.Fatalf("resolução = %q, want a explícita (não a padrão)", tracker.last.resolution)
	}
}

func TestVideoRequiresTracker(t *testing.T) {
	tool, modelsHits, generationsHits := newFakeVideoTool(t, fakeVideoCatalog, fakeVideoBalance, nil, t.TempDir())
	tool.tracker = nil
	_, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6),
	})
	if err == nil || !strings.Contains(err.Error(), "acompanhar o progresso") {
		t.Fatalf("err = %v, want recusa sem tracker e sem rede", err)
	}
	if n := atomic.LoadInt32(modelsHits); n != 0 {
		t.Fatalf("catálogo consultado %d vezes, want 0", n)
	}
	if n := atomic.LoadInt32(generationsHits); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
}

func TestVideoTrackFailureCancelsJob(t *testing.T) {
	var modelsHits, generationsHits, cancelsHits int32
	server := httptest.NewServer((&fakeVideoGateway{
		modelsHits: &modelsHits, generationsHits: &generationsHits, cancelsHits: &cancelsHits,
		balance: fakeVideoBalance, catalog: fakeVideoCatalog,
	}).handler())
	t.Cleanup(server.Close)
	account := qgaccount.NewClient("test-key")
	account.BaseURL = server.URL
	tool := NewGenerateVideoTool(account, t.TempDir(), &fakeVideoTracker{err: errors.New("tracker encerrado")})
	if _, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6),
	}); err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	result := tool.Run(context.Background(), map[string]any{
		"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6),
	})
	if result.Status != StatusError {
		t.Fatalf("Run = (%v, %q), want recusa após falha do tracker", result.Status, result.Output)
	}
	for _, want := range []string{"op-test-1", "reserva foi devolvida", "Do not retry"} {
		if !strings.Contains(result.Output, want) {
			t.Fatalf("Output = %q, want job id, reserva devolvida e sem retentativa", result.Output)
		}
	}
	if n := atomic.LoadInt32(&generationsHits); n != 1 {
		t.Fatalf("geração chamada %d vezes, want exatamente 1 POST", n)
	}
	if n := atomic.LoadInt32(&cancelsHits); n != 1 {
		t.Fatalf("cancelamento chamado %d vezes, want exatamente 1 DELETE", n)
	}
}

func TestVideoTrackFailureCancelFailsToo(t *testing.T) {
	var modelsHits, generationsHits, cancelsHits int32
	server := httptest.NewServer((&fakeVideoGateway{
		modelsHits: &modelsHits, generationsHits: &generationsHits, cancelsHits: &cancelsHits,
		balance: fakeVideoBalance, catalog: fakeVideoCatalog, failCancel: http.StatusBadGateway,
	}).handler())
	t.Cleanup(server.Close)
	account := qgaccount.NewClient("test-key")
	account.BaseURL = server.URL
	tool := NewGenerateVideoTool(account, t.TempDir(), &fakeVideoTracker{err: errors.New("tracker encerrado")})
	if _, err := tool.SpendingApprovalReason(context.Background(), map[string]any{
		"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6),
	}); err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	result := tool.Run(context.Background(), map[string]any{
		"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6),
	})
	if result.Status != StatusError {
		t.Fatalf("Run = (%v, %q), want recusa após falha dupla", result.Status, result.Output)
	}
	for _, want := range []string{"op-test-1", "pode ser cobrado", "Do not retry"} {
		if !strings.Contains(result.Output, want) {
			t.Fatalf("Output = %q, want job id, aviso de cobrança e sem retentativa", result.Output)
		}
	}
	if n := atomic.LoadInt32(&generationsHits); n != 1 {
		t.Fatalf("geração chamada %d vezes, want exatamente 1 POST", n)
	}
	if n := atomic.LoadInt32(&cancelsHits); n != 1 {
		t.Fatalf("cancelamento chamado %d vezes, want exatamente 1 DELETE", n)
	}
}

func TestVideoRefusesWhenPriceRisesAfterApproval(t *testing.T) {
	catalogLow := strings.Replace(fakeVideoCatalog, `"price_per_second": "0.55"`, `"price_per_second": "0.10"`, 1)
	var modelsHits, generationsHits int32
	gateway := &fakeVideoGateway{modelsHits: &modelsHits, generationsHits: &generationsHits, balance: fakeVideoBalance, catalog: catalogLow}
	server := httptest.NewServer(gateway.handler())
	t.Cleanup(server.Close)
	account := qgaccount.NewClient("test-key")
	account.BaseURL = server.URL
	tool := NewGenerateVideoTool(account, t.TempDir(), &fakeVideoTracker{})
	args := map[string]any{"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6)}
	if _, err := tool.SpendingApprovalReason(context.Background(), args); err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	gateway.catalog = fakeVideoCatalog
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
	if n := atomic.LoadInt32(&generationsHits); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0 POST", n)
	}
}

func TestVideoRunsWhenPriceDropsAfterApproval(t *testing.T) {
	var modelsHits, generationsHits int32
	gateway := &fakeVideoGateway{modelsHits: &modelsHits, generationsHits: &generationsHits, balance: fakeVideoBalance, catalog: fakeVideoCatalog}
	server := httptest.NewServer(gateway.handler())
	t.Cleanup(server.Close)
	account := qgaccount.NewClient("test-key")
	account.BaseURL = server.URL
	tracker := &fakeVideoTracker{}
	tool := NewGenerateVideoTool(account, t.TempDir(), tracker)
	args := map[string]any{"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6)}
	if _, err := tool.SpendingApprovalReason(context.Background(), args); err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	catalogLow := strings.Replace(fakeVideoCatalog, `"price_per_second": "0.55"`, `"price_per_second": "0.10"`, 1)
	gateway.catalog = catalogLow
	result := tool.Run(context.Background(), args)
	if result.Status != StatusOK {
		t.Fatalf("Run = (%v, %q), want ok com preço menor", result.Status, result.Output)
	}
	if n := atomic.LoadInt32(&generationsHits); n != 1 {
		t.Fatalf("geração chamada %d vezes, want 1 POST", n)
	}
	if tracker.calls != 1 {
		t.Fatalf("TrackVideo chamado %d vezes, want 1", tracker.calls)
	}
}

func TestVideoQuoteIsSingleUse(t *testing.T) {
	tracker := &fakeVideoTracker{}
	tool, _, generations := newFakeVideoTool(t, fakeVideoCatalog, fakeVideoBalance, tracker, t.TempDir())
	args := map[string]any{"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6)}
	if _, err := tool.SpendingApprovalReason(context.Background(), args); err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	if result := tool.Run(context.Background(), args); result.Status != StatusOK {
		t.Fatalf("primeiro Run = (%v, %q), want ok", result.Status, result.Output)
	}
	second := tool.Run(context.Background(), args)
	if second.Status != StatusError {
		t.Fatalf("segundo Run = (%v, %q), want recusa sem nova aprovação", second.Status, second.Output)
	}
	if !strings.Contains(second.Output, "o preço mudou desde a aprovação; peça de novo") {
		t.Fatalf("Output = %q, want recusa de preço em português", second.Output)
	}
	if n := atomic.LoadInt32(generations); n != 1 {
		t.Fatalf("geração chamada %d vezes, want 1 POST total", n)
	}
}

func TestJoinNoRetrySeparator(t *testing.T) {
	cases := []struct {
		name string
		msg  string
		want string
	}{
		{"ponto final pede só espaço", "falhou.", "falhou. Do not retry this generation without asking the user first."},
		{"exclamação pede só espaço", "falhou!", "falhou! Do not retry this generation without asking the user first."},
		{"interrogação pede só espaço", "falhou?", "falhou? Do not retry this generation without asking the user first."},
		{"reticências pedem só espaço", "falhou…", "falhou… Do not retry this generation without asking the user first."},
		{"sem pontuação ganha ponto", "falhou", "falhou. Do not retry this generation without asking the user first."},
		{"espaço final é aparado", "falhou.  ", "falhou. Do not retry this generation without asking the user first."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := joinNoRetry(tc.msg); got != tc.want {
				t.Fatalf("joinNoRetry(%q) = %q, want %q", tc.msg, got, tc.want)
			}
		})
	}
}

var frameTestPNG = []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D}

var frameTestJPEG = []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10}
var frameTestWEBP = []byte{'R', 'I', 'F', 'F', 0x24, 0x00, 0x00, 0x00, 'W', 'E', 'B', 'P'}

func newFrameHarness(t *testing.T, workspace string, extra func(*fakeVideoGateway)) (*GenerateVideoTool, *int32, *int32, *[]byte) {
	t.Helper()
	var modelsHits, generationsHits int32
	var body []byte
	gateway := &fakeVideoGateway{modelsHits: &modelsHits, generationsHits: &generationsHits, createBody: &body, balance: fakeVideoBalance, catalog: fakeVideoCatalog}
	if extra != nil {
		extra(gateway)
	}
	server := httptest.NewServer(gateway.handler())
	t.Cleanup(server.Close)
	account := qgaccount.NewClient("test-key")
	account.BaseURL = server.URL
	tool := NewGenerateVideoTool(account, workspace, &fakeVideoTracker{})
	return tool, &modelsHits, &generationsHits, &body
}

func writeFrameFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return name
}

func decodeDataURI(t *testing.T, uri, wantPrefix string) []byte {
	t.Helper()
	rest, ok := strings.CutPrefix(uri, wantPrefix)
	if !ok {
		t.Fatalf("input_reference = %q, want prefix %q", uri, wantPrefix)
	}
	data, err := base64.StdEncoding.DecodeString(rest)
	if err != nil {
		t.Fatalf("input_reference não é base64 válido: %v", err)
	}
	return data
}

func TestVideoFirstFrameSendsDataURI(t *testing.T) {
	cases := []struct {
		name   string
		file   string
		data   []byte
		prefix string
	}{
		{name: "png", file: "qg-media/quadro.png", data: frameTestPNG, prefix: "data:image/png;base64,"},
		{name: "jpeg", file: "qg-media/quadro.jpg", data: frameTestJPEG, prefix: "data:image/jpeg;base64,"},
		{name: "webp", file: "qg-media/quadro.webp", data: frameTestWEBP, prefix: "data:image/webp;base64,"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			rel := writeFrameFile(t, root, tc.file, tc.data)
			tool, _, generations, body := newFrameHarness(t, root, nil)
			args := map[string]any{"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6), "first_frame": rel}
			reason, err := tool.SpendingApprovalReason(context.Background(), args)
			if err != nil {
				t.Fatalf("SpendingApprovalReason: %v", err)
			}
			if !strings.Contains(reason, "quadro inicial: "+rel) {
				t.Fatalf("Reason = %q, want o caminho do quadro", reason)
			}
			result := tool.Run(context.Background(), args)
			if result.Status != StatusOK {
				t.Fatalf("Run = (%v, %q), want ok", result.Status, result.Output)
			}
			if n := atomic.LoadInt32(generations); n != 1 {
				t.Fatalf("geração chamada %d vezes, want 1", n)
			}
			var sent map[string]any
			if err := json.Unmarshal(*body, &sent); err != nil {
				t.Fatalf("corpo do POST ilegível: %v", err)
			}
			uri, _ := sent["input_reference"].(string)
			if got := decodeDataURI(t, uri, tc.prefix); !bytes.Equal(got, tc.data) {
				t.Fatal("input_reference não carrega os bytes exatos do arquivo")
			}
		})
	}
}

func TestVideoFirstFrameAbsentOmitsField(t *testing.T) {
	root := t.TempDir()
	tool, _, generations, body := newFrameHarness(t, root, nil)
	args := map[string]any{"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6)}
	if _, err := tool.SpendingApprovalReason(context.Background(), args); err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	if result := tool.Run(context.Background(), args); result.Status != StatusOK {
		t.Fatalf("Run = (%v, %q), want ok", result.Status, result.Output)
	}
	if n := atomic.LoadInt32(generations); n != 1 {
		t.Fatalf("geração chamada %d vezes, want 1", n)
	}
	var sent map[string]any
	if err := json.Unmarshal(*body, &sent); err != nil {
		t.Fatalf("corpo do POST ilegível: %v", err)
	}
	if _, ok := sent["input_reference"]; ok {
		t.Fatalf("corpo = %v, want sem input_reference", sent)
	}
}

func TestVideoFirstFrameRejectsOutsideWorkspace(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "fora.png")
	if err := os.WriteFile(outside, frameTestPNG, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		path string
	}{
		{name: "relativo com ..", path: "../fora.png"},
		{name: "absoluto fora", path: outside},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tool, modelsHits, generations, _ := newFrameHarness(t, root, nil)
			args := map[string]any{"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6), "first_frame": tc.path}
			if _, err := tool.SpendingApprovalReason(context.Background(), args); err == nil ||
				!strings.Contains(err.Error(), "fora da pasta de trabalho") {
				t.Fatalf("err = %v, want recusa fora da pasta", err)
			}
			if n := atomic.LoadInt32(modelsHits); n != 0 {
				t.Fatalf("catálogo consultado %d vezes, want 0 (antes de qualquer rede)", n)
			}
			if n := atomic.LoadInt32(generations); n != 0 {
				t.Fatalf("geração chamada %d vezes, want 0", n)
			}
		})
	}
}

func TestVideoFirstFrameRejectsEscapeSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(t.TempDir(), "alvo.png")
	if err := os.WriteFile(target, frameTestPNG, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "atalho.png")); err != nil {
		t.Skipf("symlink indisponível: %v", err)
	}
	tool, modelsHits, generations, _ := newFrameHarness(t, root, nil)
	args := map[string]any{"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6), "first_frame": "atalho.png"}
	_, err := tool.SpendingApprovalReason(context.Background(), args)
	if err == nil || !strings.Contains(err.Error(), "regular") {
		t.Fatalf("err = %v, want recusa de link", err)
	}
	if n := atomic.LoadInt32(modelsHits); n != 0 {
		t.Fatalf("catálogo consultado %d vezes, want 0 (antes de qualquer rede)", n)
	}
	if n := atomic.LoadInt32(generations); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
}

func TestVideoFirstFrameRejectsUnsupportedType(t *testing.T) {
	root := t.TempDir()
	gif := []byte{'G', 'I', 'F', '8', '9', 'a', 0x01, 0x00}
	rel := writeFrameFile(t, root, "quadro.png", gif)
	tool, modelsHits, generations, _ := newFrameHarness(t, root, nil)
	args := map[string]any{"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6), "first_frame": rel}
	_, err := tool.SpendingApprovalReason(context.Background(), args)
	if err == nil || !strings.Contains(err.Error(), "png, jpeg ou webp") {
		t.Fatalf("err = %v, want recusa de tipo em PT", err)
	}
	if n := atomic.LoadInt32(modelsHits); n != 0 {
		t.Fatalf("catálogo consultado %d vezes, want 0 (antes de qualquer rede)", n)
	}
	if n := atomic.LoadInt32(generations); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
}

func TestVideoFirstFrameRejectsOversized(t *testing.T) {
	root := t.TempDir()
	big := make([]byte, imageinput.MaxImageBytes+1)
	copy(big, frameTestPNG)
	rel := writeFrameFile(t, root, "grande.png", big)
	tool, modelsHits, generations, _ := newFrameHarness(t, root, nil)
	args := map[string]any{"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6), "first_frame": rel}
	_, err := tool.SpendingApprovalReason(context.Background(), args)
	if err == nil || !strings.Contains(err.Error(), "10 MiB") {
		t.Fatalf("err = %v, want recusa de tamanho em PT", err)
	}
	if n := atomic.LoadInt32(modelsHits); n != 0 {
		t.Fatalf("catálogo consultado %d vezes, want 0 (antes de qualquer rede)", n)
	}
	if n := atomic.LoadInt32(generations); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
}

func TestVideoFirstFrameChangedAfterApproval(t *testing.T) {
	root := t.TempDir()
	rel := writeFrameFile(t, root, "quadro.png", frameTestPNG)
	tool, _, generations, _ := newFrameHarness(t, root, nil)
	args := map[string]any{"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6), "first_frame": rel}
	if _, err := tool.SpendingApprovalReason(context.Background(), args); err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, rel), frameTestJPEG, 0o644); err != nil {
		t.Fatal(err)
	}
	result := tool.Run(context.Background(), args)
	if result.Status != StatusError {
		t.Fatalf("Run = (%v, %q), want recusa após troca do arquivo", result.Status, result.Output)
	}
	if !strings.Contains(result.Output, "o preço mudou desde a aprovação; peça de novo") {
		t.Fatalf("Output = %q, want recusa de cotação", result.Output)
	}
	if strings.Contains(result.Output, "Do not retry") {
		t.Fatalf("Output = %q, want erro simples: nada foi criado nem gasto", result.Output)
	}
	if n := atomic.LoadInt32(generations); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0 POST", n)
	}
}

func TestVideoFirstFrameSameBytesStillRuns(t *testing.T) {
	root := t.TempDir()
	rel := writeFrameFile(t, root, "quadro.png", frameTestPNG)
	tool, _, generations, body := newFrameHarness(t, root, nil)
	args := map[string]any{"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6), "first_frame": rel}
	if _, err := tool.SpendingApprovalReason(context.Background(), args); err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, rel), frameTestPNG, 0o644); err != nil {
		t.Fatal(err)
	}
	if result := tool.Run(context.Background(), args); result.Status != StatusOK {
		t.Fatalf("Run = (%v, %q), want ok com bytes idênticos", result.Status, result.Output)
	}
	if n := atomic.LoadInt32(generations); n != 1 {
		t.Fatalf("geração chamada %d vezes, want 1", n)
	}
	var sent map[string]any
	if err := json.Unmarshal(*body, &sent); err != nil {
		t.Fatalf("corpo do POST ilegível: %v", err)
	}
	if _, ok := sent["input_reference"].(string); !ok {
		t.Fatalf("corpo = %v, want input_reference", sent)
	}
}

func TestVideoFirstFrameGatewayRefusalDoesNotRetry(t *testing.T) {
	root := t.TempDir()
	rel := writeFrameFile(t, root, "quadro.png", frameTestPNG)
	tool, _, generations, _ := newFrameHarness(t, root, func(g *fakeVideoGateway) { g.failCreate = http.StatusBadRequest })
	args := map[string]any{"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6), "first_frame": rel}
	if _, err := tool.SpendingApprovalReason(context.Background(), args); err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	result := tool.Run(context.Background(), args)
	if result.Status != StatusError {
		t.Fatalf("Run = (%v, %q), want erro de gateway", result.Status, result.Output)
	}
	if !strings.Contains(result.Output, "Do not retry") {
		t.Fatalf("Output = %q, want instrução de não repetir", result.Output)
	}
	if n := atomic.LoadInt32(generations); n != 1 {
		t.Fatalf("geração chamada %d vezes, want 1", n)
	}
}

func TestVideoFirstFrameAbsoluteInsideWorkspace(t *testing.T) {
	root := t.TempDir()
	rel := writeFrameFile(t, root, "qg-media/quadro.png", frameTestPNG)
	abs, err := filepath.Abs(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	tool, _, generations, body := newFrameHarness(t, root, nil)
	args := map[string]any{"model": "minimax-h3", "prompt": "um farol", "seconds": float64(6), "first_frame": abs}
	reason, err := tool.SpendingApprovalReason(context.Background(), args)
	if err != nil {
		t.Fatalf("SpendingApprovalReason: %v", err)
	}
	if !strings.Contains(reason, "quadro inicial: "+rel) {
		t.Fatalf("Reason = %q, want o caminho canônico relativo", reason)
	}
	if result := tool.Run(context.Background(), args); result.Status != StatusOK {
		t.Fatalf("Run = (%v, %q), want ok", result.Status, result.Output)
	}
	if n := atomic.LoadInt32(generations); n != 1 {
		t.Fatalf("geração chamada %d vezes, want 1", n)
	}
	var sent map[string]any
	if err := json.Unmarshal(*body, &sent); err != nil {
		t.Fatalf("corpo do POST ilegível: %v", err)
	}
	uri, _ := sent["input_reference"].(string)
	if got := decodeDataURI(t, uri, "data:image/png;base64,"); !bytes.Equal(got, frameTestPNG) {
		t.Fatal("input_reference não carrega os bytes exatos do arquivo")
	}
}
