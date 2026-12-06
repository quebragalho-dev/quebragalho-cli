package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

type fakeVideoGateway struct {
	modelsHits      *int32
	generationsHits *int32
	balance         string
}

func videoCatalogJSON() string {
	return `{"data":[{
		"id": "minimax-h3",
		"owned_by": "qg",
		"display_name": "Minimax H3",
		"type": "video",
		"video_pricing": [{"resolution": "768p", "price_per_second": "0.10"}],
		"video_pricing_brl": [{"resolution": "768p", "price_per_second": "0.55"}, {"resolution": "1080p", "price_per_second": "1.20"}]
	},{
		"id": "seedance-2.5",
		"owned_by": "qg",
		"display_name": "Seedance 2.5",
		"type": "video",
		"video_pricing": [{"resolution": "720p", "price_per_second": "0.08"}],
		"video_pricing_brl": [{"resolution": "720p", "price_per_second": "0.44"}]
	}]}`
}

func (fake *fakeVideoGateway) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/models", func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(fake.modelsHits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(videoCatalogJSON()))
	})
	mux.HandleFunc("/balance", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(fake.balance))
	})
	mux.HandleFunc("/videos", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(fake.generationsHits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"id":"op-test-1","status":"queued","progress":0,"seconds":"6","resolution":"768p"}`)
	})
	return mux
}

const videoTestBalance = `{"currency":"BRL","available":"10.00","default":"5.00","bonus":"0"}`

type fakeVideoTracker struct {
	calls int
	last  trackedVideoCall
}

type trackedVideoCall struct {
	id, model, display, prompt, resolution, cost string
	seconds                                      int
}

func (t *fakeVideoTracker) TrackVideo(jobID, model, display, prompt string, seconds int, resolution, costBRL string) error {
	t.calls++
	t.last = trackedVideoCall{id: jobID, model: model, display: display, prompt: prompt, seconds: seconds, resolution: resolution, cost: costBRL}
	return nil
}

func videoTestServer(t *testing.T, gateway *fakeVideoGateway, root string, tracker *fakeVideoTracker) (tools.Tool, *int32, *int32, *fakeVideoTracker) {
	t.Helper()
	var modelsHits, generationsHits int32
	gateway.modelsHits = &modelsHits
	gateway.generationsHits = &generationsHits
	_ = modelsHits
	_ = generationsHits
	server := httptest.NewServer(gateway.handler())
	t.Cleanup(server.Close)
	account := qgaccount.NewClient("test-key")
	account.BaseURL = server.URL
	if tracker == nil {
		tracker = &fakeVideoTracker{}
	}
	tool := tools.NewGenerateVideoTool(account, root, tracker)
	return tool, &modelsHits, &generationsHits, tracker
}

func videoTestCatalog() []MediaModel {
	return []MediaModel{{ID: "minimax-h3", DisplayNames: []string{"Minimax H3"}, Kind: MediaKindVideo}}
}

func videoTestProvider(toolArgs string) *mockProvider {
	return videoTestProviderFor(tools.GenerateVideoToolName, toolArgs)
}

func videoTestProviderFor(toolName, toolArgs string) *mockProvider {
	return &mockProvider{
		turns: [][]qgruntime.StreamEvent{
			{
				{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "call-1", ToolName: toolName},
				{Type: qgruntime.StreamEventToolCallDelta, ToolCallID: "call-1", ArgumentsFragment: toolArgs},
				{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "call-1"},
				{Type: qgruntime.StreamEventDone},
			},
			{
				{Type: qgruntime.StreamEventText, Content: "ok"},
				{Type: qgruntime.StreamEventDone},
			},
		},
	}
}

func TestVideoGateApprovesNamedModelEndToEnd(t *testing.T) {
	root := t.TempDir()
	tracker := &fakeVideoTracker{}
	tool, _, generations, _ := videoTestServer(t, &fakeVideoGateway{balance: videoTestBalance}, root, tracker)
	registry := tools.NewRegistry()
	registry.Register(tool)
	var approved *PermissionRequest
	var results []ToolResult
	provider := videoTestProvider(`{"model":"minimax-h3","prompt":"um farol","seconds":6}`)
	_, err := Run(context.Background(), "use o minimax-h3 e gere um farol", provider, Options{
		Cwd:         root,
		Registry:    registry,
		HumanPrompt: "use o minimax-h3 e gere um farol",
		MediaModels: videoTestCatalog(),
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
	for _, want := range []string{"minimax-h3", "6", "768p", "R$", "saldo"} {
		if !strings.Contains(approved.Reason, want) {
			t.Fatalf("Reason = %q, want modelo, duração, resolução, preço e saldo", approved.Reason)
		}
	}
	if n := atomic.LoadInt32(generations); n != 1 {
		t.Fatalf("geração chamada %d vezes, want exatamente 1", n)
	}
	if tracker.calls != 1 {
		t.Fatalf("TrackVideo chamado %d vezes, want 1", tracker.calls)
	}
	if len(results) != 1 || results[0].Status != tools.StatusOK {
		t.Fatalf("toolResults = %#v, want 1 ok", results)
	}
	if got := results[0].Meta[tools.MediaModelMetaKey]; got == "" {
		t.Fatal("Meta sem modelo")
	}
	if got := results[0].Meta[tools.MediaCostBRLMetaKey]; got == "" {
		t.Fatal("Meta sem custo")
	}
}

func TestVideoGateRefusesUnnamedModelEndToEnd(t *testing.T) {
	root := t.TempDir()
	tool, modelsHits, generationsHits, tracker := videoTestServer(t, &fakeVideoGateway{balance: videoTestBalance}, root, nil)
	registry := tools.NewRegistry()
	registry.Register(tool)
	provider := videoTestProvider(`{"model":"minimax-h3","prompt":"um farol","seconds":6}`)
	_, err := Run(context.Background(), "gere um vídeo de um farol", provider, Options{
		Cwd:         root,
		Registry:    registry,
		HumanPrompt: "gere um vídeo de um farol",
		MediaModels: videoTestCatalog(),
		OnPermissionRequest: func(context.Context, PermissionRequest) (PermissionDecision, error) {
			t.Fatal("aprovação não deveria ser pedida sem modelo nomeado")
			return PermissionDecision{Action: PermissionDecisionDeny}, nil
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if tracker.calls != 0 {
		t.Fatal("TrackVideo não deveria rodar")
	}
	if n := atomic.LoadInt32(generationsHits); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
	if n := atomic.LoadInt32(modelsHits); n != 0 {
		t.Fatalf("catálogo consultado %d vezes, want 0 (trava é local)", n)
	}
}

func TestVideoRunRefusesWithoutTrackerEndToEnd(t *testing.T) {
	root := t.TempDir()
	gateway := &fakeVideoGateway{balance: videoTestBalance}
	modelsHits, generationsHits := new(int32), new(int32)
	gateway.modelsHits = modelsHits
	gateway.generationsHits = generationsHits
	server := httptest.NewServer(gateway.handler())
	t.Cleanup(server.Close)
	account := qgaccount.NewClient("test-key")
	account.BaseURL = server.URL
	tool := tools.NewGenerateVideoTool(account, root, nil)
	registry := tools.NewRegistry()
	registry.Register(tool)
	provider := videoTestProvider(`{"model":"minimax-h3","prompt":"um farol","seconds":6}`)
	var results []ToolResult
	_, err := Run(context.Background(), "use o minimax-h3 e gere um farol", provider, Options{
		Cwd:         root,
		Registry:    registry,
		HumanPrompt: "use o minimax-h3 e gere um farol",
		MediaModels: videoTestCatalog(),
		OnPermissionRequest: func(context.Context, PermissionRequest) (PermissionDecision, error) {
			t.Fatal("aprovação não deveria ser pedida sem tracker")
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
	if !strings.Contains(results[0].Output, "Use o qg no terminal") {
		t.Fatalf("output = %q, want recusa em português", results[0].Output)
	}
	if n := atomic.LoadInt32(modelsHits); n != 0 {
		t.Fatalf("catálogo consultado %d vezes, want 0", n)
	}
	if n := atomic.LoadInt32(generationsHits); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
}

func TestVideoRunRefusedHeadless(t *testing.T) {
	root := t.TempDir()
	tool, modelsHits, generationsHits, tracker := videoTestServer(t, &fakeVideoGateway{balance: videoTestBalance}, root, nil)
	_ = tracker
	registry := tools.NewRegistry()
	registry.Register(tool)
	provider := videoTestProvider(`{"model":"minimax-h3","prompt":"um farol","seconds":6}`)
	var results []ToolResult
	_, err := Run(context.Background(), "use o minimax-h3 e gere um farol", provider, Options{
		Cwd:         root,
		Registry:    registry,
		HumanPrompt: "use o minimax-h3 e gere um farol",
		MediaModels: videoTestCatalog(),
		OnToolResult: func(r ToolResult) {
			results = append(results, r)
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(results) != 1 || results[0].Status != tools.StatusError {
		t.Fatalf("toolResults = %#v, want recusa sem aprovador", results)
	}
	if n := atomic.LoadInt32(generationsHits); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
	if n := atomic.LoadInt32(modelsHits); n != 0 {
		t.Fatalf("catálogo consultado %d vezes, want 0", n)
	}
	_ = modelsHits
}

func mixedKindCatalog() []MediaModel {
	return []MediaModel{
		{ID: "gpt-image-2.6", DisplayNames: []string{"GPT Image 2.6"}, Kind: MediaKindImage},
		{ID: "minimax-h3", DisplayNames: []string{"Minimax H3"}, Kind: MediaKindVideo},
	}
}

func TestMediaGateFiltersByKind(t *testing.T) {
	cases := []struct {
		name      string
		kind      string
		modelArg  string
		humanText string
		wantID    string
		wantOK    bool
	}{
		{name: "vídeo aceita vídeo", kind: MediaKindVideo, modelArg: "minimax-h3", humanText: "use o minimax-h3 e gere um farol", wantID: "minimax-h3", wantOK: true},
		{name: "vídeo recusa imagem", kind: MediaKindVideo, modelArg: "gpt-image-2.6", humanText: "use o GPT Image 2.6 e gere um farol", wantOK: false},
		{name: "imagem aceita imagem", kind: MediaKindImage, modelArg: "GPT Image 2.6", humanText: "use o GPT Image 2.6 e gere um cavalo", wantID: "gpt-image-2.6", wantOK: true},
		{name: "imagem recusa vídeo", kind: MediaKindImage, modelArg: "minimax-h3", humanText: "use o minimax-h3 e gere um farol", wantOK: false},
		{name: "sem kind aceita ambos", kind: "", modelArg: "minimax-h3", humanText: "use o minimax-h3 e gere um farol", wantID: "minimax-h3", wantOK: true},
		{name: "entrada sem kind não libera ferramenta com kind", kind: MediaKindVideo, modelArg: "sem-kind", humanText: "use o sem-kind e gere", wantOK: false},
	}
	unkinded := []MediaModel{{ID: "sem-kind", DisplayNames: []string{"Sem Kind"}}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			catalog := mixedKindCatalog()
			if tc.modelArg == "sem-kind" {
				catalog = unkinded
			}
			gotID, ok := checkExplicitModelGate(map[string]any{"model": tc.modelArg}, "model", tc.kind, catalog, tc.humanText)
			if ok != tc.wantOK || gotID != tc.wantID {
				t.Fatalf("checkExplicitModelGate(%q, kind %q) = (%q, %v), want (%q, %v)",
					tc.modelArg, tc.kind, gotID, ok, tc.wantID, tc.wantOK)
			}
		})
	}
}

func TestMediaGateRefusalCitesOnlySameKind(t *testing.T) {
	catalog := mixedKindCatalog()
	video := explicitModelRefusal("generate_video", MediaKindVideo, catalog)
	if !strings.Contains(video, "Minimax H3") {
		t.Fatalf("refusa de vídeo = %q, want cita o modelo de vídeo", video)
	}
	if strings.Contains(video, "GPT Image 2.6") {
		t.Fatalf("refusa de vídeo = %q, want NÃO cita o modelo de imagem", video)
	}
	if !strings.Contains(video, "/video") {
		t.Fatalf("refusa de vídeo = %q, want sugere /video", video)
	}
	image := explicitModelRefusal("generate_image", MediaKindImage, catalog)
	if !strings.Contains(image, "GPT Image 2.6") {
		t.Fatalf("refusa de imagem = %q, want cita o modelo de imagem", image)
	}
	if strings.Contains(image, "Minimax H3") {
		t.Fatalf("refusa de imagem = %q, want NÃO cita o modelo de vídeo", image)
	}
	if !strings.Contains(image, "/imagem") {
		t.Fatalf("refusa de imagem = %q, want sugere /imagem", image)
	}
}

func TestVideoToolRefusesImageModelEndToEnd(t *testing.T) {
	root := t.TempDir()
	tool, modelsHits, generationsHits, _ := videoTestServer(t, &fakeVideoGateway{balance: videoTestBalance}, root, nil)
	registry := tools.NewRegistry()
	registry.Register(tool)
	provider := videoTestProvider(`{"model":"gpt-image-2.6","prompt":"um farol","seconds":6}`)
	var outputs []string
	_, err := Run(context.Background(), "use o GPT Image 2.6 e gere um farol", provider, Options{
		Cwd:         root,
		Registry:    registry,
		HumanPrompt: "use o GPT Image 2.6 e gere um farol",
		MediaModels: mixedKindCatalog(),
		OnPermissionRequest: func(context.Context, PermissionRequest) (PermissionDecision, error) {
			t.Fatal("aprovação não deveria ser pedida para modelo de outro kind")
			return PermissionDecision{Action: PermissionDecisionDeny}, nil
		},
		OnToolResult: func(r ToolResult) { outputs = append(outputs, r.Output) },
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(outputs) != 1 || !strings.Contains(outputs[0], "pedido explícito") {
		t.Fatalf("outputs = %q, want a regra da trava em português", outputs)
	}
	if strings.Contains(outputs[0], "GPT Image 2.6") {
		t.Fatalf("outputs = %q, want NÃO cita o modelo de imagem", outputs)
	}
	if !strings.Contains(outputs[0], "Minimax H3") {
		t.Fatalf("outputs = %q, want cita a opção de vídeo", outputs)
	}
	if n := atomic.LoadInt32(generationsHits); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
	if n := atomic.LoadInt32(modelsHits); n != 0 {
		t.Fatalf("catálogo consultado %d vezes, want 0 (trava é local)", n)
	}
}

func TestImageToolRefusesVideoModelEndToEnd(t *testing.T) {
	root := t.TempDir()
	account := qgaccount.NewClient("test-key")
	tool := tools.NewGenerateImageTool(account, root)
	registry := tools.NewRegistry()
	registry.Register(tool)
	provider := videoTestProviderFor(tools.GenerateImageToolName, `{"model":"minimax-h3","prompt":"um farol"}`)
	var outputs []string
	_, err := Run(context.Background(), "use o minimax-h3 e gere um farol", provider, Options{
		Cwd:         root,
		Registry:    registry,
		HumanPrompt: "use o minimax-h3 e gere um farol",
		MediaModels: mixedKindCatalog(),
		OnPermissionRequest: func(context.Context, PermissionRequest) (PermissionDecision, error) {
			t.Fatal("aprovação não deveria ser pedida para modelo de outro kind")
			return PermissionDecision{Action: PermissionDecisionDeny}, nil
		},
		OnToolResult: func(r ToolResult) { outputs = append(outputs, r.Output) },
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(outputs) != 1 || !strings.Contains(outputs[0], "pedido explícito") {
		t.Fatalf("outputs = %q, want a regra da trava em português", outputs)
	}
	if strings.Contains(outputs[0], "Minimax H3") {
		t.Fatalf("outputs = %q, want NÃO cita o modelo de vídeo", outputs)
	}
	if !strings.Contains(outputs[0], "GPT Image 2.6") {
		t.Fatalf("outputs = %q, want cita a opção de imagem", outputs)
	}
}

func videoTestCatalogBoth() []MediaModel {
	return []MediaModel{
		{ID: "minimax-h3", DisplayNames: []string{"Minimax H3"}, Kind: MediaKindVideo},
		{ID: "seedance-2.5", DisplayNames: []string{"Seedance 2.5"}, Kind: MediaKindVideo},
	}
}

func askThenVideoProvider(askArgs, videoArgs string) *mockProvider {
	return &mockProvider{
		turns: [][]qgruntime.StreamEvent{
			{
				{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "call-ask", ToolName: "ask_user"},
				{Type: qgruntime.StreamEventToolCallDelta, ToolCallID: "call-ask", ArgumentsFragment: askArgs},
				{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "call-ask"},
				{Type: qgruntime.StreamEventDone},
			},
			{
				{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "call-1", ToolName: tools.GenerateVideoToolName},
				{Type: qgruntime.StreamEventToolCallDelta, ToolCallID: "call-1", ArgumentsFragment: videoArgs},
				{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "call-1"},
				{Type: qgruntime.StreamEventDone},
			},
			{
				{Type: qgruntime.StreamEventText, Content: "ok"},
				{Type: qgruntime.StreamEventDone},
			},
		},
	}
}

const askVideoModelArgs = `{"questions":[{"question":"Qual modelo devo usar?","options":["seedance-2.5","minimax-h3"]}]}`

func TestVideoAskUserHumanAnswerUnlocksGate(t *testing.T) {
	root := t.TempDir()
	tracker := &fakeVideoTracker{}
	tool, _, generations, _ := videoTestServer(t, &fakeVideoGateway{balance: videoTestBalance}, root, tracker)
	registry := tools.NewRegistry()
	registry.Register(tool)
	provider := askThenVideoProvider(askVideoModelArgs, `{"model":"seedance-2.5","prompt":"um gato pulando","seconds":5}`)
	var approved *PermissionRequest
	var results []ToolResult
	_, err := Run(context.Background(), "gere um video curto de um gato pulando", provider, Options{
		Cwd:         root,
		Registry:    registry,
		HumanPrompt: "gere um video curto de um gato pulando",
		MediaModels: videoTestCatalogBoth(),
		OnAskUser: func(_ context.Context, _ AskUserRequest) (AskUserResponse, error) {
			return AskUserResponse{Answers: []string{"seedance-2.5"}, Human: true}, nil
		},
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
	if n := atomic.LoadInt32(generations); n != 1 {
		t.Fatalf("geração chamada %d vezes, want 1", n)
	}
	if tracker.calls != 1 {
		t.Fatalf("TrackVideo chamado %d vezes, want 1", tracker.calls)
	}
	found := false
	for _, r := range results {
		if r.Name == tools.GenerateVideoToolName && r.Status == tools.StatusOK {
			found = true
		}
	}
	if !found {
		t.Fatalf("toolResults = %#v, want generate_video ok", results)
	}
}

func TestVideoAskUserAutoAnswerDoesNotUnlock(t *testing.T) {
	root := t.TempDir()
	tool, modelsHits, generationsHits, _ := videoTestServer(t, &fakeVideoGateway{balance: videoTestBalance}, root, nil)
	registry := tools.NewRegistry()
	registry.Register(tool)
	provider := askThenVideoProvider(askVideoModelArgs, `{"model":"seedance-2.5","prompt":"um gato pulando","seconds":5}`)
	var results []ToolResult
	_, err := Run(context.Background(), "gere um video curto de um gato pulando", provider, Options{
		Cwd:         root,
		Registry:    registry,
		HumanPrompt: "gere um video curto de um gato pulando",
		MediaModels: videoTestCatalogBoth(),
		OnAskUser: func(_ context.Context, _ AskUserRequest) (AskUserResponse, error) {
			return AskUserResponse{Answers: []string{"seedance-2.5"}}, nil
		},
		OnPermissionRequest: func(context.Context, PermissionRequest) (PermissionDecision, error) {
			t.Fatal("aprovação não deveria ser pedida sem pedido humano")
			return PermissionDecision{Action: PermissionDecisionDeny}, nil
		},
		OnToolResult: func(r ToolResult) { results = append(results, r) },
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	foundRefusal := false
	for _, r := range results {
		if r.Name == tools.GenerateVideoToolName && r.Status == tools.StatusError {
			foundRefusal = true
		}
	}
	if !foundRefusal {
		t.Fatalf("toolResults = %#v, want generate_video recusado", results)
	}
	if n := atomic.LoadInt32(generationsHits); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
	if n := atomic.LoadInt32(modelsHits); n != 0 {
		t.Fatalf("catálogo consultado %d vezes, want 0 (trava é local)", n)
	}
}

func TestVideoAskUserQuestionNeverUnlocks(t *testing.T) {
	root := t.TempDir()
	tool, modelsHits, generationsHits, _ := videoTestServer(t, &fakeVideoGateway{balance: videoTestBalance}, root, nil)
	registry := tools.NewRegistry()
	registry.Register(tool)
	askArgs := `{"questions":[{"question":"Qual modelo devo usar: seedance-2.5 ou minimax-h3?"}]}`
	provider := askThenVideoProvider(askArgs, `{"model":"seedance-2.5","prompt":"um gato pulando","seconds":5}`)
	var results []ToolResult
	_, err := Run(context.Background(), "gere um video curto de um gato pulando", provider, Options{
		Cwd:         root,
		Registry:    registry,
		HumanPrompt: "gere um video curto de um gato pulando",
		MediaModels: videoTestCatalogBoth(),
		OnAskUser: func(_ context.Context, _ AskUserRequest) (AskUserResponse, error) {
			return AskUserResponse{Answers: []string{"tanto faz, escolha você"}, Human: true}, nil
		},
		OnPermissionRequest: func(context.Context, PermissionRequest) (PermissionDecision, error) {
			t.Fatal("aprovação não deveria ser pedida sem modelo nomeado pelo humano")
			return PermissionDecision{Action: PermissionDecisionDeny}, nil
		},
		OnToolResult: func(r ToolResult) { results = append(results, r) },
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	foundRefusal := false
	for _, r := range results {
		if r.Name == tools.GenerateVideoToolName && r.Status == tools.StatusError {
			foundRefusal = true
		}
	}
	if !foundRefusal {
		t.Fatalf("toolResults = %#v, want generate_video recusado", results)
	}
	if n := atomic.LoadInt32(generationsHits); n != 0 {
		t.Fatalf("geração chamada %d vezes, want 0", n)
	}
	if n := atomic.LoadInt32(modelsHits); n != 0 {
		t.Fatalf("catálogo consultado %d vezes, want 0 (trava é local)", n)
	}
}

func TestScrubHumanAnswerFoldsOnlyAnswers(t *testing.T) {
	if got := scrubHumanAnswer(nil); got != "" {
		t.Fatalf("scrubHumanAnswer(nil) = %q, want vazio", got)
	}
	if got := scrubHumanAnswer([]string{"", "  "}); got != "" {
		t.Fatalf("scrubHumanAnswer(brancos) = %q, want vazio", got)
	}
	if got := scrubHumanAnswer([]string{"seedance-2.5", ""}); got != "seedance-2.5" {
		t.Fatalf("scrubHumanAnswer = %q, want só a resposta", got)
	}
}
