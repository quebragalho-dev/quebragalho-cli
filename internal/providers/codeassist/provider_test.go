package codeassist

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

type codeAssistServer struct {
	t        *testing.T
	mu       sync.Mutex
	calls    map[string]int
	bodies   map[string][]map[string]any
	auth     map[string][]string
	handlers map[string]func(w http.ResponseWriter, call int)
}

func newCodeAssistServer(t *testing.T, handlers map[string]func(w http.ResponseWriter, call int)) (*codeAssistServer, *httptest.Server) {
	t.Helper()
	recorder := &codeAssistServer{
		t:        t,
		calls:    map[string]int{},
		bodies:   map[string][]map[string]any{},
		auth:     map[string][]string{},
		handlers: handlers,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := strings.TrimPrefix(r.URL.Path, "/v1internal:")
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		recorder.mu.Lock()
		recorder.calls[method]++
		call := recorder.calls[method]
		recorder.bodies[method] = append(recorder.bodies[method], body)
		recorder.auth[method] = append(recorder.auth[method], r.Header.Get("Authorization"))
		handler := recorder.handlers[method]
		recorder.mu.Unlock()
		if method == "streamGenerateContent" && r.URL.Query().Get("alt") != "sse" {
			http.Error(w, "missing alt=sse", http.StatusBadRequest)
			return
		}
		if handler == nil {
			http.Error(w, `{"error":{"code":404,"message":"unexpected method"}}`, http.StatusNotFound)
			return
		}
		handler(w, call)
	}))
	t.Cleanup(server.Close)
	return recorder, server
}

func (server *codeAssistServer) callCount(method string) int {
	server.mu.Lock()
	defer server.mu.Unlock()
	return server.calls[method]
}

func (server *codeAssistServer) body(method string, index int) map[string]any {
	server.mu.Lock()
	defer server.mu.Unlock()
	return server.bodies[method][index]
}

func writeJSON(w http.ResponseWriter, payload string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(payload))
}

func writeSSE(w http.ResponseWriter, payloads ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, payload := range payloads {
		_, _ = w.Write([]byte("data: " + payload + "\n\n"))
	}
}

func bearer(token string) func(context.Context, bool) (string, string, bool, error) {
	return func(context.Context, bool) (string, string, bool, error) {
		return "Authorization", "Bearer " + token, true, nil
	}
}

func newTestProvider(t *testing.T, baseURL string, envProject string) *Provider {
	t.Helper()
	t.Setenv("GOOGLE_CLOUD_PROJECT", envProject)
	t.Setenv("GOOGLE_CLOUD_PROJECT_ID", "")
	provider, err := New(Options{
		BaseURL:       baseURL,
		Model:         "gemini-2.5-pro",
		OAuthResolver: bearer("google-token"),
		UserAgent:     "qg-test",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	provider.pollInterval = time.Millisecond
	return provider
}

func agentRequest() qgruntime.CompletionRequest {
	return qgruntime.CompletionRequest{
		Messages: []qgruntime.Message{
			{Role: qgruntime.MessageRoleSystem, Content: "Você é o QG."},
			{Role: qgruntime.MessageRoleUser, Content: "Leia o go.mod"},
		},
		Tools: []qgruntime.ToolDefinition{{
			Name:        "read_file",
			Description: "Read a file",
			Parameters: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties":           map[string]any{"path": map[string]any{"type": "string"}},
			},
		}},
	}
}

func collect(t *testing.T, provider *Provider) qgruntime.CollectedStream {
	t.Helper()
	stream, err := provider.StreamCompletion(context.Background(), agentRequest())
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	return qgruntime.CollectStream(context.Background(), stream)
}

func currentTier(project string) func(http.ResponseWriter, int) {
	return func(w http.ResponseWriter, _ int) {
		writeJSON(w, `{"currentTier":{"id":"standard-tier"},"cloudaicompanionProject":"`+project+`"}`)
	}
}

func textAndToolCallStream(w http.ResponseWriter, _ int) {
	writeSSE(w,
		`{"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"Vou ler "},{"text":"o arquivo."}]}}]},"traceId":"trace-1"}`,
		`{"response":{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"read_file","args":{"path":"go.mod"}},"thoughtSignature":"sig-1"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":4,"thoughtsTokenCount":2}},"traceId":"trace-1"}`,
	)
}

func TestStreamCompletionDiscoversProjectAndParsesWrappedStream(t *testing.T) {
	recorder, server := newCodeAssistServer(t, map[string]func(http.ResponseWriter, int){
		"loadCodeAssist":        currentTier("proj-1"),
		"streamGenerateContent": textAndToolCallStream,
	})
	provider := newTestProvider(t, server.URL, "")

	collected := collect(t, provider)
	if collected.Error != "" {
		t.Fatalf("stream error: %s", collected.Error)
	}
	if collected.Text != "Vou ler o arquivo." {
		t.Fatalf("text = %q", collected.Text)
	}
	if len(collected.ToolCalls) != 1 {
		t.Fatalf("tool calls = %#v, want one", collected.ToolCalls)
	}
	call := collected.ToolCalls[0]
	if call.Name != "read_file" || call.Arguments != `{"path":"go.mod"}` || call.Signature != "sig-1" || call.ID == "" {
		t.Fatalf("tool call = %#v", call)
	}
	if collected.Usage.InputTokens != 10 || collected.Usage.OutputTokens != 6 || collected.Usage.ReasoningTokens != 2 {
		t.Fatalf("usage = %+v", collected.Usage)
	}

	load := recorder.body("loadCodeAssist", 0)
	metadata, _ := load["metadata"].(map[string]any)
	if metadata["pluginType"] != "GEMINI" || metadata["ideType"] != "IDE_UNSPECIFIED" {
		t.Fatalf("loadCodeAssist metadata = %#v", metadata)
	}
	if _, ok := load["cloudaicompanionProject"]; ok {
		t.Fatalf("loadCodeAssist body = %#v, want no project without GOOGLE_CLOUD_PROJECT", load)
	}

	body := recorder.body("streamGenerateContent", 0)
	if body["model"] != "gemini-2.5-pro" || body["project"] != "proj-1" {
		t.Fatalf("stream wrapper = %#v, want model and discovered project", body)
	}
	if promptID, _ := body["user_prompt_id"].(string); promptID == "" {
		t.Fatalf("stream wrapper = %#v, want a user_prompt_id", body)
	}
	inner, _ := body["request"].(map[string]any)
	contents, _ := inner["contents"].([]any)
	if len(contents) != 1 || contents[0].(map[string]any)["role"] != "user" {
		t.Fatalf("inner contents = %#v", inner["contents"])
	}
	system, _ := inner["systemInstruction"].(map[string]any)
	if parts, _ := system["parts"].([]any); len(parts) != 1 || parts[0].(map[string]any)["text"] != "Você é o QG." {
		t.Fatalf("systemInstruction = %#v", inner["systemInstruction"])
	}
	tools, _ := inner["tools"].([]any)
	declarations := tools[0].(map[string]any)["functionDeclarations"].([]any)
	parameters := declarations[0].(map[string]any)["parameters"].(map[string]any)
	if declarations[0].(map[string]any)["name"] != "read_file" || parameters["additionalProperties"] != nil {
		t.Fatalf("function declarations = %#v", declarations)
	}
	if _, ok := inner["generationConfig"]; !ok {
		t.Fatalf("inner request = %#v, want generationConfig", inner)
	}
	for _, method := range []string{"loadCodeAssist", "streamGenerateContent"} {
		recorder.mu.Lock()
		auth := recorder.auth[method][0]
		recorder.mu.Unlock()
		if auth != "Bearer google-token" {
			t.Fatalf("%s Authorization = %q, want the OAuth bearer", method, auth)
		}
	}

	if second := collect(t, provider); second.Error != "" {
		t.Fatalf("second stream error: %s", second.Error)
	}
	if calls := recorder.callCount("loadCodeAssist"); calls != 1 {
		t.Fatalf("loadCodeAssist calls = %d, want the project cached per provider", calls)
	}
	if calls := recorder.callCount("streamGenerateContent"); calls != 2 {
		t.Fatalf("streamGenerateContent calls = %d, want 2", calls)
	}
}

func TestStreamCompletionHonoursGoogleCloudProjectEnv(t *testing.T) {
	recorder, server := newCodeAssistServer(t, map[string]func(http.ResponseWriter, int){
		"loadCodeAssist":        currentTier(""),
		"streamGenerateContent": textAndToolCallStream,
	})
	provider := newTestProvider(t, server.URL, "env-project")

	if collected := collect(t, provider); collected.Error != "" {
		t.Fatalf("stream error: %s", collected.Error)
	}
	load := recorder.body("loadCodeAssist", 0)
	metadata, _ := load["metadata"].(map[string]any)
	if load["cloudaicompanionProject"] != "env-project" || metadata["duetProject"] != "env-project" {
		t.Fatalf("loadCodeAssist body = %#v, want the env project", load)
	}
	if project := recorder.body("streamGenerateContent", 0)["project"]; project != "env-project" {
		t.Fatalf("stream project = %#v, want env-project", project)
	}
}

func TestStreamCompletionOnboardsFreeTierUser(t *testing.T) {
	recorder, server := newCodeAssistServer(t, map[string]func(http.ResponseWriter, int){
		"loadCodeAssist": func(w http.ResponseWriter, _ int) {
			writeJSON(w, `{"allowedTiers":[{"id":"legacy-tier"},{"id":"free-tier","isDefault":true}]}`)
		},
		"onboardUser": func(w http.ResponseWriter, call int) {
			if call == 1 {
				writeJSON(w, `{"name":"operations/1","done":false}`)
				return
			}
			writeJSON(w, `{"name":"operations/1","done":true,"response":{"cloudaicompanionProject":{"id":"managed-9","name":"managed"}}}`)
		},
		"streamGenerateContent": textAndToolCallStream,
	})
	provider := newTestProvider(t, server.URL, "env-project")

	if collected := collect(t, provider); collected.Error != "" {
		t.Fatalf("stream error: %s", collected.Error)
	}
	if calls := recorder.callCount("onboardUser"); calls != 2 {
		t.Fatalf("onboardUser calls = %d, want polling until done", calls)
	}
	onboard := recorder.body("onboardUser", 0)
	if onboard["tierId"] != "free-tier" {
		t.Fatalf("onboardUser body = %#v, want the default free tier", onboard)
	}
	if _, ok := onboard["cloudaicompanionProject"]; ok {
		t.Fatalf("onboardUser body = %#v, free tier must not send a project", onboard)
	}
	if project := recorder.body("streamGenerateContent", 0)["project"]; project != "managed-9" {
		t.Fatalf("stream project = %#v, want the onboarded managed project", project)
	}
}

func TestStreamCompletionReportsMissingProject(t *testing.T) {
	recorder, server := newCodeAssistServer(t, map[string]func(http.ResponseWriter, int){
		"loadCodeAssist":        currentTier(""),
		"streamGenerateContent": textAndToolCallStream,
	})
	provider := newTestProvider(t, server.URL, "")

	collected := collect(t, provider)
	if !strings.Contains(collected.Error, "GOOGLE_CLOUD_PROJECT") {
		t.Fatalf("error = %q, want guidance to set GOOGLE_CLOUD_PROJECT", collected.Error)
	}
	if calls := recorder.callCount("streamGenerateContent"); calls != 0 {
		t.Fatalf("streamGenerateContent calls = %d, want none without a project", calls)
	}
}

func TestStreamCompletionRefreshesTokenOnceOn401(t *testing.T) {
	recorder, server := newCodeAssistServer(t, map[string]func(http.ResponseWriter, int){
		"loadCodeAssist": currentTier("proj-1"),
		"streamGenerateContent": func(w http.ResponseWriter, call int) {
			if call == 1 {
				http.Error(w, `{"error":{"code":401,"message":"token expired"}}`, http.StatusUnauthorized)
				return
			}
			textAndToolCallStream(w, call)
		},
	})
	t.Setenv("GOOGLE_CLOUD_PROJECT", "")
	t.Setenv("GOOGLE_CLOUD_PROJECT_ID", "")
	var mu sync.Mutex
	forced := []bool{}
	provider, err := New(Options{
		BaseURL: server.URL,
		Model:   "gemini-2.5-pro",
		OAuthResolver: func(_ context.Context, forceRefresh bool) (string, string, bool, error) {
			mu.Lock()
			defer mu.Unlock()
			forced = append(forced, forceRefresh)
			if forceRefresh {
				return "Authorization", "Bearer fresh", true, nil
			}
			return "Authorization", "Bearer stale", true, nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if collected := collect(t, provider); collected.Error != "" {
		t.Fatalf("stream error: %s", collected.Error)
	}
	recorder.mu.Lock()
	streamAuth := append([]string(nil), recorder.auth["streamGenerateContent"]...)
	recorder.mu.Unlock()
	if len(streamAuth) != 2 || streamAuth[0] != "Bearer stale" || streamAuth[1] != "Bearer fresh" {
		t.Fatalf("stream Authorization = %v, want stale then one forced refresh", streamAuth)
	}
	mu.Lock()
	defer mu.Unlock()
	forcedCount := 0
	for _, value := range forced {
		if value {
			forcedCount++
		}
	}
	if len(forced) != 3 || forcedCount != 1 {
		t.Fatalf("resolver calls = %v, want one per request and exactly one forced refresh", forced)
	}
}

func TestNewRequiresAccountLoginAndModel(t *testing.T) {
	if _, err := New(Options{Model: "gemini-2.5-pro"}); err == nil || !strings.Contains(err.Error(), "login") {
		t.Fatalf("New without resolver error = %v, want a login error", err)
	}
	if _, err := New(Options{OAuthResolver: bearer("x")}); err == nil {
		t.Fatal("New without model returned nil error")
	}
}
