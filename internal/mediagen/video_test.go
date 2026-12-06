package mediagen

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
)

func videoGatewayFixture(t *testing.T, check func(t *testing.T, body map[string]any)) (*httptest.Server, *int) {
	t.Helper()
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/videos" {
			t.Errorf("path = %q, want /videos", r.URL.Path)
			return
		}
		hits++
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+testKey {
			t.Errorf("Authorization = %q, want bearer key", got)
		}
		if got := r.Header.Get("x-api-key"); got != testKey {
			t.Errorf("x-api-key = %q, want key", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		check(t, body)
		_, _ = w.Write([]byte(`{"id":"op_test123","object":"video","model":"minimax-h3","status":"queued","progress":0,"seconds":"6","resolution":"768p"}`))
	}))
	return server, &hits
}

func videoTestClient(server *httptest.Server) *Client {
	account := qgaccount.NewClient(testKey)
	account.BaseURL = server.URL
	return NewClient(account)
}

func mp4Bytes() []byte {
	out := []byte{0, 0, 0, 24}
	out = append(out, []byte("ftypmp42")...)
	return append(out, bytes.Repeat([]byte{1}, 64)...)
}

func TestCreateVideoSendsExactJSON(t *testing.T) {
	cases := []struct {
		name        string
		aspectRatio string
		wantKeys    []string
	}{
		{"com proporcao", "16:9", []string{"model", "prompt", "seconds", "resolution", "aspect_ratio"}},
		{"sem proporcao", "", []string{"model", "prompt", "seconds", "resolution"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, _ := videoGatewayFixture(t, func(t *testing.T, body map[string]any) {
				t.Helper()
				if body["model"] != "minimax-h3" {
					t.Errorf("model = %#v", body["model"])
				}
				if body["prompt"] != "ondas na areia" {
					t.Errorf("prompt = %#v", body["prompt"])
				}
				if seconds, ok := body["seconds"].(float64); !ok || seconds != 6 {
					t.Errorf("seconds = %#v, want number 6", body["seconds"])
				}
				if body["resolution"] != "768p" {
					t.Errorf("resolution = %#v", body["resolution"])
				}
				if len(body) != len(tc.wantKeys) {
					t.Errorf("body keys = %v, want %v", body, tc.wantKeys)
				}
				for _, key := range tc.wantKeys {
					if _, ok := body[key]; !ok {
						t.Errorf("body missing %q: %v", key, body)
					}
				}
			})
			defer server.Close()
			job, err := videoTestClient(server).CreateVideo(context.Background(), VideoRequest{
				Model: "minimax-h3", Prompt: "ondas na areia", Seconds: 6, Resolution: "768p", AspectRatio: tc.aspectRatio,
			})
			if err != nil {
				t.Fatalf("CreateVideo: %v", err)
			}
			if job.ID != "op_test123" || job.Status != "queued" || job.Progress != 0 {
				t.Fatalf("job = %+v", job)
			}
			if job.Done() {
				t.Fatal("queued job must not be done")
			}
		})
	}
}

func TestCreateVideoRejectsBadInput(t *testing.T) {
	client := NewClient(qgaccount.NewClient(testKey))
	for _, req := range []VideoRequest{
		{Prompt: "x", Seconds: 6, Resolution: "768p"},
		{Model: "minimax-h3", Seconds: 6, Resolution: "768p"},
		{Model: "minimax-h3", Prompt: "x", Seconds: 0, Resolution: "768p"},
		{Model: "minimax-h3", Prompt: "x", Seconds: 6},
	} {
		if _, err := client.CreateVideo(context.Background(), req); err == nil {
			t.Fatalf("CreateVideo(%+v) must fail", req)
		}
	}
	if _, err := NewClient(nil).CreateVideo(context.Background(), VideoRequest{Model: "m", Prompt: "p", Seconds: 6, Resolution: "768p"}); err == nil {
		t.Fatal("nil account must fail")
	}
}

func TestCreateVideoNeverRetries(t *testing.T) {
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Error(w, "tente de novo", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	_, err := videoTestClient(server).CreateVideo(context.Background(), VideoRequest{Model: "minimax-h3", Prompt: "x", Seconds: 6, Resolution: "768p"})
	if err == nil {
		t.Fatal("expected a 503 error")
	}
	if hits != 1 {
		t.Fatalf("hits = %d, want a single POST (no retry: it could double-charge)", hits)
	}
	for _, want := range []string{"pode ter sido criado", "não repita"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q must warn %q", err.Error(), want)
		}
	}
}

func TestCreateVideoMalformedSuccessWarnsNoRepeat(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"corpo truncado", `{"id":"op_1","status":"que`},
		{"sem id", `{"object":"video","status":"queued","progress":0}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hits := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits++
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			_, err := videoTestClient(server).CreateVideo(context.Background(), VideoRequest{Model: "minimax-h3", Prompt: "x", Seconds: 6, Resolution: "768p"})
			if err == nil {
				t.Fatal("expected an error")
			}
			if hits != 1 {
				t.Fatalf("hits = %d, want a single POST", hits)
			}
			for _, want := range []string{"aceitou o pedido", "pode ter sido criado", "não repita"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %q must warn %q", err.Error(), want)
				}
			}
		})
	}
}

func TestVideoStatusRetriesTransientFailures(t *testing.T) {
	cases := []struct {
		name    string
		handler func(hits *int) http.HandlerFunc
	}{
		{"429 com Retry-After", func(hits *int) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				*hits++
				if *hits <= 2 {
					w.Header().Set("Retry-After", "0")
					http.Error(w, "calma", http.StatusTooManyRequests)
					return
				}
				_, _ = w.Write([]byte(`{"id":"op_test123","status":"running","progress":42}`))
			}
		}},
		{"503 duas vezes", func(hits *int) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				*hits++
				if *hits <= 2 {
					http.Error(w, "instavel", http.StatusServiceUnavailable)
					return
				}
				_, _ = w.Write([]byte(`{"id":"op_test123","status":"running","progress":42}`))
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hits := 0
			server := httptest.NewServer(tc.handler(&hits))
			defer server.Close()

			job, err := videoTestClient(server).VideoStatus(context.Background(), "op_test123")
			if err != nil {
				t.Fatalf("VideoStatus: %v", err)
			}
			if hits != 3 {
				t.Fatalf("hits = %d, want 2 failures plus success", hits)
			}
			if job.ID != "op_test123" || job.Status != "running" || job.Progress != 42 {
				t.Fatalf("job = %+v", job)
			}
			if job.Done() {
				t.Fatal("running job must not be done")
			}
		})
	}
}

func TestVideoStatusTranslatesClientErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		want   string
	}{
		{"job sumiu", http.StatusNotFound, "o job de vídeo não existe mais no gateway"},
		{"job expirou", http.StatusGone, "o vídeo expirou no gateway"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hits := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits++
				http.Error(w, "sumiu", tc.status)
			}))
			defer server.Close()

			_, err := videoTestClient(server).VideoStatus(context.Background(), "op_test123")
			if err == nil {
				t.Fatal("expected an error")
			}
			if hits != 1 {
				t.Fatalf("hits = %d, want no retry on 4xx", hits)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q must say %q", err.Error(), tc.want)
			}
		})
	}
}

func TestVideoJobDone(t *testing.T) {
	for status, done := range map[string]bool{
		"queued": false, "running": false,
		"completed": true, "failed": true, "expired": true,
		"": false, "weird": false,
	} {
		if got := (VideoJob{Status: status}).Done(); got != done {
			t.Errorf("Done(%q) = %v, want %v", status, got, done)
		}
	}
}

func TestDownloadVideoStreamsMP4(t *testing.T) {
	payload := mp4Bytes()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+testKey {
			t.Errorf("Authorization = %q, want bearer key", got)
		}
		if got := r.Header.Get("Accept"); got != "video/mp4" {
			t.Errorf("Accept = %q, want video/mp4", got)
		}
		if got := r.Header.Get("Content-Type"); got != "" {
			t.Errorf("Content-Type = %q, want none on a bodiless GET", got)
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	var out bytes.Buffer
	n, err := videoTestClient(server).DownloadVideo(context.Background(), "op_test123", &out)
	if err != nil {
		t.Fatalf("DownloadVideo: %v", err)
	}
	if n != int64(len(payload)) || !bytes.Equal(out.Bytes(), payload) {
		t.Fatalf("streamed %d bytes, want %d identical", n, len(payload))
	}
}

func TestDownloadVideoRejectsNonMP4(t *testing.T) {
	html := []byte("<html><body>nope</body></html>")
	var out bytes.Buffer
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(html)
	}))
	defer server.Close()

	n, err := videoTestClient(server).DownloadVideo(context.Background(), "op_test123", &out)
	if err == nil || !strings.Contains(err.Error(), "não é MP4") {
		t.Fatalf("got %d, %v; want an MP4 refusal", n, err)
	}
	if out.Len() != 0 {
		t.Fatalf("refused download must not write, wrote %d bytes", out.Len())
	}
	if !strings.Contains(err.Error(), "cobrado") {
		t.Fatalf("post-completion failure must mention charging: %q", err.Error())
	}
}

func TestDownloadVideoExpired(t *testing.T) {
	var out bytes.Buffer
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gone", http.StatusGone)
	}))
	defer server.Close()

	_, err := videoTestClient(server).DownloadVideo(context.Background(), "op_test123", &out)
	if err == nil || !strings.Contains(err.Error(), "expirou") {
		t.Fatalf("got %v; want expiry in Portuguese", err)
	}
	if !strings.Contains(err.Error(), "cobrado") {
		t.Fatalf("expired download must mention charging: %q", err.Error())
	}
}

func TestDownloadVideoRefusesRedirect(t *testing.T) {
	var otherHits int
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHits++
	}))
	defer other.Close()
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/video.mp4", http.StatusTemporaryRedirect)
	}))
	defer gateway.Close()

	var out bytes.Buffer
	_, err := videoTestClient(gateway).DownloadVideo(context.Background(), "op_test123", &out)
	if err == nil {
		t.Fatal("expected a redirect error")
	}
	if otherHits != 0 {
		t.Fatalf("other server got %d hits, want none", otherHits)
	}
	if !strings.Contains(err.Error(), "redirecion") {
		t.Fatalf("error %q must name the refused redirect", err.Error())
	}
}

func TestDownloadVideoRejectsOversize(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		chunk := append(mp4Bytes(), bytes.Repeat([]byte{2}, 1<<20)...)
		for written := int64(0); written <= maxVideoBytes; {
			if _, err := w.Write(chunk); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			written += int64(len(chunk))
		}
	}))
	defer server.Close()

	var out countingWriter
	_, err := videoTestClient(server).DownloadVideo(context.Background(), "op_test123", &out)
	if err == nil || !strings.Contains(err.Error(), "1 GB") {
		t.Fatalf("got %v; want the 1 GB cap", err)
	}
	if out.n <= maxVideoBytes {
		t.Fatalf("wrote %d bytes, want past the 1 GB cap", out.n)
	}
}

type countingWriter struct{ n int64 }

func (w *countingWriter) Write(p []byte) (int, error) {
	w.n += int64(len(p))
	return len(p), nil
}

func TestDownloadVideoRetriesBeforeFirstByte(t *testing.T) {
	hits := 0
	payload := mp4Bytes()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits == 1 {
			http.Error(w, "instavel", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	var out bytes.Buffer
	n, err := videoTestClient(server).DownloadVideo(context.Background(), "op_test123", &out)
	if err != nil {
		t.Fatalf("DownloadVideo: %v", err)
	}
	if hits != 2 {
		t.Fatalf("hits = %d, want failure plus success", hits)
	}
	if n != int64(len(payload)) || !bytes.Equal(out.Bytes(), payload) {
		t.Fatalf("streamed %d bytes, want %d identical", n, len(payload))
	}
}

func TestDownloadVideoNoRetryAfterFirstByte(t *testing.T) {
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(mp4Bytes())
		w.(http.Flusher).Flush()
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

	var out bytes.Buffer
	_, err := videoTestClient(server).DownloadVideo(context.Background(), "op_test123", &out)
	if err == nil {
		t.Fatal("expected a mid-body failure")
	}
	if hits != 1 {
		t.Fatalf("hits = %d, want no retry once bytes were written", hits)
	}
	if out.Len() == 0 {
		t.Fatal("the ftyp probe must have reached the writer before the drop")
	}
	for _, want := range []string{"cobrado", "interrompida"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("partial download error %q must contain %q", err.Error(), want)
		}
	}
}

func TestDownloadVideoChargedOnClientError(t *testing.T) {
	var out bytes.Buffer
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "sumiu", http.StatusNotFound)
	}))
	defer server.Close()

	_, err := videoTestClient(server).DownloadVideo(context.Background(), "op_test123", &out)
	if err == nil || !strings.Contains(err.Error(), "cobrado") {
		t.Fatalf("got %v; post-completion failures must mention charging", err)
	}
}

func TestCancelVideo(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		wantErr []string
	}{
		{"200 remove", 200, nil},
		{"404 ja sumiu", 404, nil},
		{"410 expirado", 410, nil},
		{"500 traduz", 500, []string{"HTTP 500"}},
		{"403 sem acesso", 403, []string{"não tem acesso"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodDelete {
					t.Errorf("method = %s, want DELETE", r.Method)
				}
				if got := r.Header.Get("Authorization"); got != "Bearer "+testKey {
					t.Errorf("Authorization = %q, want bearer key", got)
				}
				w.WriteHeader(tc.status)
			}))
			defer server.Close()
			err := videoTestClient(server).CancelVideo(context.Background(), "op_test123")
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("CancelVideo: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %q must contain %q", err.Error(), want)
				}
			}
		})
	}
}

func TestVideoJobIDValidationSkipsNetwork(t *testing.T) {
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
	}))
	defer server.Close()
	client := videoTestClient(server)

	for _, id := range []string{"", "op/a", "../x", "a b", "op?1", strings.Repeat("a", maxVideoJobIDLength+1)} {
		if _, err := client.VideoStatus(context.Background(), id); err == nil {
			t.Errorf("VideoStatus(%q) must fail", id)
		}
		var buf bytes.Buffer
		if _, err := client.DownloadVideo(context.Background(), id, &buf); err == nil {
			t.Errorf("DownloadVideo(%q) must fail", id)
		}
		if err := client.CancelVideo(context.Background(), id); err == nil {
			t.Errorf("CancelVideo(%q) must fail", id)
		}
	}
	if hits != 0 {
		t.Fatalf("hits = %d, want no network for invalid ids", hits)
	}
}

func videoPriceModel() qgaccount.ModelInfo {
	display := "MiniMax H3"
	return qgaccount.ModelInfo{
		ID:              "minimax-h3",
		DisplayName:     &display,
		AcceptsBonus:    false,
		VideoPricing:    []qgaccount.VideoPriceEntry{{Resolution: "768p", Currency: "USD", PricePerSecond: "0.062"}},
		VideoPricingBRL: []qgaccount.VideoPriceEntry{{Resolution: "768p", Currency: "BRL", PricePerSecond: "0.3193"}},
	}
}

func TestEstimateVideoQuotesPerSecond(t *testing.T) {
	estimate, err := EstimateVideo(videoPriceModel(), "768p", 6, qgaccount.Balance{Currency: "BRL", Available: "249.1", Default: "86.0", Bonus: "163.0"})
	if err != nil {
		t.Fatalf("EstimateVideo: %v", err)
	}
	if estimate.PriceUSD != "0.372" || estimate.PriceBRL != "1.9158" {
		t.Fatalf("prices = %+v", estimate)
	}
	if estimate.PaidAfterBRL != "84.0842" {
		t.Fatalf("PaidAfterBRL = %q, want 84.0842", estimate.PaidAfterBRL)
	}
	text, err := estimate.ApprovalText()
	if err != nil {
		t.Fatalf("ApprovalText: %v", err)
	}
	for _, want := range []string{"Gerar vídeo", "MiniMax H3", "minimax-h3", "duração: 6s", "768p", "R$ 1,92", "US$ 0,37", "R$ 84,08"} {
		if !strings.Contains(text, want) {
			t.Fatalf("approval text %q must contain %q", text, want)
		}
	}
}

func TestEstimateVideoSeedanceExample(t *testing.T) {
	display := "Seedance 2.5"
	model := qgaccount.ModelInfo{
		ID:              "seedance-2.5",
		DisplayName:     &display,
		VideoPricingBRL: []qgaccount.VideoPriceEntry{{Resolution: "720p", Currency: "BRL", PricePerSecond: "0.927"}},
		VideoPricing:    []qgaccount.VideoPriceEntry{{Resolution: "720p", Currency: "USD", PricePerSecond: "0.18"}},
	}
	estimate, err := EstimateVideo(model, "720p", 5, qgaccount.Balance{Currency: "BRL", Default: "86.0"})
	if err != nil {
		t.Fatalf("EstimateVideo: %v", err)
	}
	if estimate.PriceBRL != "4.635" {
		t.Fatalf("PriceBRL = %q, want 4.635", estimate.PriceBRL)
	}
}

func TestEstimateVideoRejectsBadInput(t *testing.T) {
	model := videoPriceModel()
	balance := qgaccount.Balance{Currency: "BRL", Default: "86.0"}
	for name, args := range map[string]struct {
		resolution string
		seconds    int
		balance    qgaccount.Balance
	}{
		"segundos zero":     {"768p", 0, balance},
		"segundos negativo": {"768p", -1, balance},
		"sem resolucao":     {"", 6, balance},
		"sem preco":         {"1080p", 6, balance},
		"saldo curto":       {"768p", 6, qgaccount.Balance{Currency: "BRL", Default: "0.10"}},
		"saldo ilegivel":    {"768p", 6, qgaccount.Balance{}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := EstimateVideo(model, args.resolution, args.seconds, args.balance)
			if err == nil {
				t.Fatal("expected an error")
			}
		})
	}
	if _, err := EstimateVideo(model, "768p", 6, qgaccount.Balance{Currency: "BRL", Default: "0.10"}); !strings.Contains(fmt.Sprint(err), "para gerar o vídeo") {
		t.Fatalf("short balance must name video generation: %v", err)
	}
}
