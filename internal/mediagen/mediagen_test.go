package mediagen

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
)

const testKey = "qg-sk-test-0123456789abcdef"

func gatewayFixture(t *testing.T, check func(t *testing.T, body map[string]any), downloadHandler http.HandlerFunc) *httptest.Server {
	t.Helper()
	var downloadURL string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/images/generations" {
			if r.Method != http.MethodPost {
				t.Errorf("method = %s, want POST", r.Method)
			}
			if got := r.Header.Get("Authorization"); got != "Bearer "+testKey {
				t.Errorf("Authorization = %q, want bearer key", got)
			}
			if got := r.Header.Get("x-api-key"); got != testKey {
				t.Errorf("x-api-key = %q, want key", got)
			}
			if contentType := r.Header.Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") {
				t.Errorf("Content-Type = %q, want application/json", contentType)
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode request: %v", err)
			}
			check(t, body)
			_, _ = w.Write([]byte(`{"created":1764627504,"data":[{"url":` + jsonString(downloadURL) + `}]}`))
			return
		}
		downloadHandler(w, r)
	}))
	downloadURL = server.URL + "/file.png"
	return server
}

func sniffableImage(ext string) []byte {
	var magic string
	switch ext {
	case ".png":
		magic = "\x89PNG\r\n\x1a\n"
	case ".jpg":
		magic = "\xff\xd8\xff\xe0\x00\x10JFIF"
	case ".webp":
		magic = "RIFF\x00\x00\x00\x00WEBP"
	case ".gif":
		magic = "GIF89a"
	default:
		magic = "img"
	}
	return append([]byte(magic), bytes.Repeat([]byte("0"), 64)...)
}

func jsonString(value string) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

func testClient(server *httptest.Server) *Client {
	account := qgaccount.NewClient(testKey)
	account.BaseURL = server.URL
	return NewClient(account)
}

func TestGenerateImageSendsJSONRequest(t *testing.T) {
	cases := []struct {
		name           string
		resolution     string
		wantResolution string
	}{
		{"explicita", "2K", "2K"},
		{"padrao", "", "1K"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := gatewayFixture(t, func(t *testing.T, body map[string]any) {
				t.Helper()
				if body["model"] != "nano-banana-2" {
					t.Errorf("model = %#v, want nano-banana-2", body["model"])
				}
				if body["prompt"] != "um farol ao entardecer" {
					t.Errorf("prompt = %#v", body["prompt"])
				}
				if body["resolution"] != tc.wantResolution {
					t.Errorf("resolution = %#v, want %s", body["resolution"], tc.wantResolution)
				}
				if body["n"] != float64(1) {
					t.Errorf("n = %#v, want 1", body["n"])
				}
				if body["response_format"] != "url" {
					t.Errorf("response_format = %#v, want url", body["response_format"])
				}
			}, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(sniffableImage(".png"))
			})
			defer server.Close()

			file, err := testClient(server).GenerateImage(context.Background(), "nano-banana-2", "um farol ao entardecer", tc.resolution)
			if err != nil {
				t.Fatalf("GenerateImage: %v", err)
			}
			if file.Extension != ".png" || sniffImageType(file.Data) != "image/png" {
				t.Fatalf("file = %+v", file)
			}
		})
	}
}

func TestPost200FailuresAreCharged(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "JSON inválido", body: `{"data": [corrompido`},
		{name: "data vazia", body: `{"created":1764627504,"data":[]}`},
		{name: "item sem url nem b64", body: `{"created":1764627504,"data":[{}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			account := qgaccount.NewClient(testKey)
			account.BaseURL = server.URL
			_, err := NewClient(account).GenerateImage(context.Background(), "gpt-image-2.6", "um cavalo", "1K")
			if err == nil || !strings.Contains(err.Error(), "cobrada") {
				t.Fatalf("err = %v, want aviso de cobrança", err)
			}
		})
	}
}

func TestGenerateImageRejectsBlankInput(t *testing.T) {
	client := NewClient(qgaccount.NewClient(testKey))
	if _, err := client.GenerateImage(context.Background(), "", "prompt", "1K"); err == nil {
		t.Fatal("empty model must fail")
	}
	if _, err := client.GenerateImage(context.Background(), "nano-banana-2", "  ", "1K"); err == nil {
		t.Fatal("blank prompt must fail")
	}
	if _, err := NewClient(nil).GenerateImage(context.Background(), "m", "p", "1K"); err == nil {
		t.Fatal("nil account must fail")
	}
}

func TestDownloadNeverSendsGatewayAuth(t *testing.T) {
	type hop struct{ authorization, apiKey string }
	var hops []hop
	record := func(r *http.Request) {
		hops = append(hops, hop{r.Header.Get("Authorization"), r.Header.Get("x-api-key")})
	}
	final := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record(r)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(sniffableImage(".png"))
	}))
	defer final.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record(r)
		http.Redirect(w, r, final.URL+"/real.png", http.StatusFound)
	}))
	defer first.Close()
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"url":` + jsonString(first.URL+"/pic.png") + `}]}`))
	}))
	defer gateway.Close()

	file, err := testClient(gateway).GenerateImage(context.Background(), "nano-banana-2", "um farol", "1K")
	if err != nil {
		t.Fatalf("GenerateImage: %v", err)
	}
	if len(hops) != 2 {
		t.Fatalf("hops = %d, want first plus redirected request", len(hops))
	}
	for i, h := range hops {
		if h.authorization != "" || h.apiKey != "" {
			t.Fatalf("hop %d carried gateway auth: %+v", i, h)
		}
	}
	if file.Extension != ".png" || sniffImageType(file.Data) != "image/png" {
		t.Fatalf("file = %+v", file)
	}
}

func TestDownloadRejectsOversize(t *testing.T) {
	server := gatewayFixture(t, func(t *testing.T, body map[string]any) {}, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(make([]byte, maxDownloadBytes+1))
	})
	defer server.Close()

	_, err := testClient(server).GenerateImage(context.Background(), "nano-banana-2", "um farol", "1K")
	if err == nil || !strings.Contains(err.Error(), "50 MB") {
		t.Fatalf("oversize must fail mentioning 50 MB, got %v", err)
	}
}

func TestDownloadFailureIsChargedWithoutSignature(t *testing.T) {
	const secret = "X-Amz-Signature=LEAKME123"
	var hits int
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/images/generations" {
			_, _ = w.Write([]byte(`{"data":[{"url":` + jsonString(server.URL+"/file.png?"+secret) + `}]}`))
			return
		}
		hits++
		http.Error(w, "boom", http.StatusNotFound)
	}))
	defer server.Close()

	_, err := testClient(server).GenerateImage(context.Background(), "nano-banana-2", "um farol", "1K")
	if err == nil {
		t.Fatal("expected a download error")
	}
	if hits != 1 {
		t.Fatalf("hits = %d, want a single attempt for 4xx", hits)
	}
	if strings.Contains(err.Error(), "LEAKME123") {
		t.Fatalf("error leaked the signature: %q", err.Error())
	}
	for _, want := range []string{"/file.png", "cobrada", "HTTP 404"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q must contain %q", err.Error(), want)
		}
	}
}

func TestGatewayErrorsMapToPortuguese(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantSubstr []string
	}{
		{"saldo insuficiente", 402, `{"error":{"message":"not enough paid","code":"insufficient_paid_balance"}}`,
			[]string{"saldo recarregado insuficiente", "bônus não vale"}},
		{"modelo sem acesso", 403, `{"error":{"message":"denied","code":"model_not_allowed"}}`,
			[]string{"não tem acesso"}},
		{"modelo inexistente", 404, `{"error":"model_not_found","error_description":"nope"}`,
			[]string{"não encontrado"}},
		{"modelo nao gera imagem", 400, `{"error":{"message":"bad endpoint","code":"model_not_supported_on_endpoint"}}`,
			[]string{"não gera imagens"}},
		{"generico com mensagem", 500, `{"error":{"message":"pane interna"}}`,
			[]string{"HTTP 500", "pane interna"}},
		{"generico sem corpo", 503, `nao-json`,
			[]string{"HTTP 503"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			_, err := testClient(server).GenerateImage(context.Background(), "nano-banana-2", "um farol", "1K")
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, want := range tc.wantSubstr {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %q must contain %q", err.Error(), want)
				}
			}
		})
	}
}

func imageTestModel() qgaccount.ModelInfo {
	display := "Nano Banana 2"
	return qgaccount.ModelInfo{
		ID:              "nano-banana-2",
		DisplayName:     &display,
		AcceptsBonus:    false,
		ImagePricing:    []qgaccount.ImagePriceEntry{{Operation: "generate", Resolution: "1K", Currency: "USD", Price: "0.09"}},
		ImagePricingBRL: []qgaccount.ImagePriceEntry{{Operation: "generate", Resolution: "1K", Currency: "BRL", Price: "0.4635"}},
	}
}

func TestEstimateGenerateQuotesBothCurrencies(t *testing.T) {
	estimate, err := EstimateGenerate(imageTestModel(), "1K", qgaccount.Balance{Currency: "BRL", Available: "249.1", Default: "86.0", Bonus: "163.0"})
	if err != nil {
		t.Fatalf("EstimateGenerate: %v", err)
	}
	if estimate.PriceUSD != "0.09" || estimate.PriceBRL != "0.4635" {
		t.Fatalf("prices = %+v", estimate)
	}
	if estimate.PaidAfterBRL != "85.5365" {
		t.Fatalf("PaidAfterBRL = %q, want 85.5365", estimate.PaidAfterBRL)
	}
	if estimate.DisplayName != "Nano Banana 2" || estimate.Resolution != "1K" {
		t.Fatalf("estimate = %+v", estimate)
	}
	text, err := estimate.ApprovalText()
	if err != nil {
		t.Fatalf("ApprovalText: %v", err)
	}
	for _, want := range []string{"Gerar imagem", "Nano Banana 2", "nano-banana-2", "1K", "R$ 0,46", "US$ 0,09", "R$ 85,54"} {
		if !strings.Contains(text, want) {
			t.Fatalf("approval text %q must contain %q", text, want)
		}
	}
}

func TestEstimateGenerateFailsWithoutPriceOrBalance(t *testing.T) {
	full := imageTestModel()
	balance := qgaccount.Balance{Currency: "BRL", Default: "86.0"}
	if _, err := EstimateGenerate(full, "4K", balance); err == nil {
		t.Fatal("missing resolution price must fail")
	}
	onlyUSD := full
	onlyUSD.ImagePricingBRL = nil
	if _, err := EstimateGenerate(onlyUSD, "1K", balance); err == nil {
		t.Fatal("missing BRL price must fail")
	}
	if _, err := EstimateGenerate(full, "1K", qgaccount.Balance{}); err == nil {
		t.Fatal("unreadable balance must fail")
	}
	poor := qgaccount.Balance{Currency: "BRL", Default: "0.10"}
	if _, err := EstimateGenerate(full, "1K", poor); err == nil {
		t.Fatal("short balance must fail")
	} else if !strings.Contains(err.Error(), "saldo recarregado insuficiente") {
		t.Fatalf("short balance error = %q", err.Error())
	}
	estimate, err := EstimateGenerate(full, "", balance)
	if err != nil {
		t.Fatalf("empty resolution must default: %v", err)
	}
	if estimate.Resolution != "1K" {
		t.Fatalf("resolution = %q, want 1K", estimate.Resolution)
	}
}

func TestGenerateImageAcceptsB64Fallback(t *testing.T) {
	const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"created":1764627504,"data":[{"b64_json":` + jsonString(tinyPNG) + `}]}`))
	}))
	defer server.Close()

	file, err := testClient(server).GenerateImage(context.Background(), "nano-banana-2", "um farol", "1K")
	if err != nil {
		t.Fatalf("GenerateImage: %v", err)
	}
	if file.Extension != ".png" {
		t.Fatalf("extension = %q, want .png", file.Extension)
	}
	if got := http.DetectContentType(file.Data); got != "image/png" {
		t.Fatalf("data type = %q, want image/png", got)
	}
}

func TestGenerateImageRejectsOversizeB64(t *testing.T) {
	oversize := make([]byte, maxDownloadBytes+1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"b64_json":` + jsonString(base64.StdEncoding.EncodeToString(oversize)) + `}]}`))
	}))
	defer server.Close()

	_, err := testClient(server).GenerateImage(context.Background(), "nano-banana-2", "um farol", "1K")
	if err == nil || !strings.Contains(err.Error(), "50 MB") {
		t.Fatalf("oversize b64 must fail mentioning 50 MB, got %v", err)
	}
}

func TestDecimalValidation(t *testing.T) {
	prices := []struct {
		value string
		ok    bool
	}{
		{"0.09", true}, {"86", true}, {"  0.4635  ", true},
		{"0", false}, {"0.00", false}, {"-1", false},
		{"1/3", false}, {"1e3", false}, {"abc", false}, {"", false},
	}
	for _, tc := range prices {
		if _, ok := parsePrice(tc.value); ok != tc.ok {
			t.Errorf("parsePrice(%q) ok = %v, want %v", tc.value, ok, tc.ok)
		}
	}
	balances := []struct {
		value string
		ok    bool
	}{
		{"86.0", true}, {"-5", true}, {"0", true},
		{"1/3", false}, {"1e3", false}, {"", false},
	}
	for _, tc := range balances {
		if _, ok := parseBalance(tc.value); ok != tc.ok {
			t.Errorf("parseBalance(%q) ok = %v, want %v", tc.value, ok, tc.ok)
		}
	}
}

func TestDownloadTransportFailureRedactsSignedURL(t *testing.T) {
	const secret = "X-Amz-Signature=LEAKME123"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			t.Error("sem suporte a hijack")
			return
		}
		conn, _, err := hijacker.Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		conn.Close()
	}))
	defer server.Close()

	_, err := testClient(server).downloadImage(context.Background(), server.URL+"/f.png?"+secret)
	if err == nil {
		t.Fatal("expected a download error")
	}
	if strings.Contains(err.Error(), "LEAKME123") {
		t.Fatalf("transport error leaked the signature: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "/f.png") {
		t.Fatalf("error should keep the redacted path: %q", err.Error())
	}
}

func TestDownloadDecidesTypeBySniffing(t *testing.T) {
	cases := []struct {
		name        string
		contentType string
		body        []byte
		wantExt     string
		wantErr     string
	}{
		{"octet-stream com png passa", "application/octet-stream", sniffableImage(".png"), ".png", ""},
		{"html como image/png falha", "image/png", []byte("<html><body>nope</body></html>"), "", "esperado imagem"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := gatewayFixture(t, func(t *testing.T, body map[string]any) {}, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				_, _ = w.Write(tc.body)
			})
			defer server.Close()
			file, err := testClient(server).GenerateImage(context.Background(), "nano-banana-2", "um farol", "1K")
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("got %+v, %v; want error containing %q", file, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("GenerateImage: %v", err)
			}
			if file.Extension != tc.wantExt {
				t.Fatalf("extension = %q, want %s", file.Extension, tc.wantExt)
			}
		})
	}
}

func TestGatewayRedirectIsRefused(t *testing.T) {
	var otherHits int
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHits++
	}))
	defer other.Close()
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/generations", http.StatusTemporaryRedirect)
	}))
	defer gateway.Close()

	_, err := testClient(gateway).GenerateImage(context.Background(), "nano-banana-2", "um farol", "1K")
	if err == nil {
		t.Fatal("expected a redirect error")
	}
	if otherHits != 0 {
		t.Fatalf("other server got %d hits, want none", otherHits)
	}
	if !strings.Contains(err.Error(), "redirecionamento") {
		t.Fatalf("error %q must name the refused redirect", err.Error())
	}
}

func TestDownloadRetriesServerErrors(t *testing.T) {
	var hits int
	server := gatewayFixture(t, func(t *testing.T, body map[string]any) {}, func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits <= 2 {
			http.Error(w, "tente de novo", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(sniffableImage(".png"))
	})
	defer server.Close()

	file, err := testClient(server).GenerateImage(context.Background(), "nano-banana-2", "um farol", "1K")
	if err != nil {
		t.Fatalf("GenerateImage: %v", err)
	}
	if hits != 3 {
		t.Fatalf("hits = %d, want 2 failures plus success", hits)
	}
	if file.Extension != ".png" {
		t.Fatalf("extension = %q, want .png", file.Extension)
	}
}
