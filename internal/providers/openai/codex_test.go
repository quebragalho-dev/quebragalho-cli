package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

type codexRequest struct {
	method         string
	path           string
	originator     string
	accountID      string
	userAgent      string
	auth           string
	beta           string
	sessionID      string
	conversationID string
	accept         string
	otherHeader    map[string]string
	body           map[string]any
}

func newCodexTestServer(t *testing.T, rec *codexRequest) *httptest.Server {
	t.Helper()
	return newCodexResponsesServer(t, rec,
		`{"type":"response.created","response":{"id":"resp-1","status":"in_progress"}}`,
		`{"type":"response.completed","response":{"id":"resp-1","status":"completed","usage":{"input_tokens":1,"output_tokens":1}}}`,
	)
}

func newCodexResponsesServer(t *testing.T, rec *codexRequest, payloads ...string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/responses", func(w http.ResponseWriter, r *http.Request) {
		rec.method = r.Method
		rec.path = r.URL.Path
		rec.originator = r.Header.Get(codexOriginatorHeader)
		rec.accountID = r.Header.Get(codexAccountHeader)
		rec.userAgent = r.Header.Get("User-Agent")
		rec.auth = r.Header.Get("Authorization")
		rec.beta = r.Header.Get("OpenAI-Beta")
		rec.sessionID = r.Header.Get("session_id")
		rec.conversationID = r.Header.Get("conversation_id")
		rec.accept = r.Header.Get("Accept")
		rec.otherHeader = map[string]string{}
		for _, k := range []string{"Content-Type", "X-Extra"} {
			rec.otherHeader[k] = r.Header.Get(k)
		}
		_ = json.NewDecoder(r.Body).Decode(&rec.body)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, payload := range payloads {
			_, _ = w.Write([]byte("data: " + payload + "\n\n"))
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	})
	return httptest.NewServer(mux)
}

func drainCodexEvents(t *testing.T, stream <-chan qgruntime.StreamEvent) {
	t.Helper()
	for ev := range stream {
		if ev.Type == qgruntime.StreamEventError {
			t.Fatalf("unexpected error event: %q", ev.Error)
		}
	}
}

func TestCodexProviderSetsExpectedHeaders(t *testing.T) {
	t.Parallel()
	var rec codexRequest
	srv := newCodexTestServer(t, &rec)
	defer srv.Close()

	provider, err := NewCodexProvider(CodexOptions{
		Options: Options{
			APIKey:  "sk-test",
			BaseURL: srv.URL,
			Model:   "gpt-5",
		},
		AccountID: "acc-from-token",
	})
	if err != nil {
		t.Fatalf("NewCodexProvider: %v", err)
	}
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages:       []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "hi"}},
		PromptCacheKey: "sess-123",
	})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	drainCodexEvents(t, stream)

	if rec.method != http.MethodPost {
		t.Fatalf("method = %q, want POST", rec.method)
	}
	if rec.path != "/responses" {
		t.Fatalf("path = %q, want /responses", rec.path)
	}
	if rec.originator != "codex_cli_rs" {
		t.Fatalf("originator = %q, want codex_cli_rs", rec.originator)
	}
	if rec.accountID != "acc-from-token" {
		t.Fatalf("chatgpt-account-id = %q, want acc-from-token", rec.accountID)
	}
	if rec.auth != "Bearer sk-test" {
		t.Fatalf("Authorization = %q, want Bearer sk-test", rec.auth)
	}
	if rec.otherHeader["Content-Type"] != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", rec.otherHeader["Content-Type"])
	}
	if rec.userAgent != "codex_cli_rs" {
		t.Fatalf("User-Agent = %q, want the Codex default codex_cli_rs", rec.userAgent)
	}
	if rec.beta != "responses=experimental" {
		t.Fatalf("OpenAI-Beta = %q, want responses=experimental", rec.beta)
	}
	if rec.sessionID != "sess-123" || rec.conversationID != "sess-123" {
		t.Fatalf("session_id = %q conversation_id = %q, want the prompt cache key", rec.sessionID, rec.conversationID)
	}
	if rec.accept != "text/event-stream" {
		t.Fatalf("Accept = %q, want text/event-stream", rec.accept)
	}
}

func TestCodexProviderUsesConfiguredBaseURL(t *testing.T) {
	t.Parallel()
	var rec codexRequest
	mux := http.NewServeMux()
	customPath := "/api/v1/codex/responses"
	var hit atomic.Int32
	mux.HandleFunc(customPath, func(w http.ResponseWriter, r *http.Request) {
		hit.Add(1)
		rec.path = r.URL.Path
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	provider, err := NewCodexProvider(CodexOptions{
		Options: Options{
			APIKey:  "sk-test",
			BaseURL: srv.URL + "/api/v1/codex",
			Model:   "gpt-5",
		},
		AccountID: "acc-x",
	})
	if err != nil {
		t.Fatalf("NewCodexProvider: %v", err)
	}
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages: []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	drainCodexEvents(t, stream)
	if rec.path != customPath {
		t.Fatalf("path = %q, want %q (the Codex baseURL must be honored)", rec.path, customPath)
	}
	if hit.Load() != 1 {
		t.Fatalf("server hit %d times, want 1", hit.Load())
	}
}

func TestCodexProviderDefaultsOriginator(t *testing.T) {
	t.Parallel()
	var rec codexRequest
	srv := newCodexTestServer(t, &rec)
	defer srv.Close()

	provider, err := NewCodexProvider(CodexOptions{
		Options: Options{
			APIKey:  "sk-test",
			BaseURL: srv.URL,
			Model:   "gpt-5",
		},
		AccountID: "acc-x",
	})
	if err != nil {
		t.Fatalf("NewCodexProvider: %v", err)
	}
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages: []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	drainCodexEvents(t, stream)
	if rec.originator != codexDefaultOriginator {
		t.Fatalf("originator = %q, want default %q", rec.originator, codexDefaultOriginator)
	}
}

func TestCodexProviderUsesConfiguredUserAgent(t *testing.T) {
	t.Parallel()
	var rec codexRequest
	srv := newCodexTestServer(t, &rec)
	defer srv.Close()

	provider, err := NewCodexProvider(CodexOptions{
		Options: Options{
			APIKey:    "sk-test",
			BaseURL:   srv.URL,
			Model:     "gpt-5",
			UserAgent: "qg/dev",
		},
		AccountID: "acc-x",
	})
	if err != nil {
		t.Fatalf("NewCodexProvider: %v", err)
	}
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages: []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	drainCodexEvents(t, stream)
	if rec.userAgent != "qg/dev" {
		t.Fatalf("User-Agent = %q, want qg/dev", rec.userAgent)
	}
	if rec.sessionID != "" || rec.conversationID != "" {
		t.Fatalf("session headers = %q/%q, want omitted without a prompt cache key", rec.sessionID, rec.conversationID)
	}
}

func TestCodexProviderOmitsAccountIDWhenUnknown(t *testing.T) {
	t.Parallel()
	var rec codexRequest
	srv := newCodexTestServer(t, &rec)
	defer srv.Close()

	provider, err := NewCodexProvider(CodexOptions{
		Options: Options{
			APIKey:  "sk-test",
			BaseURL: srv.URL,
			Model:   "gpt-5",
		},
	})
	if err != nil {
		t.Fatalf("NewCodexProvider: %v", err)
	}
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages: []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	drainCodexEvents(t, stream)
	if rec.accountID != "" {
		t.Fatalf("chatgpt-account-id = %q, want omitted when no account is known", rec.accountID)
	}
	if rec.originator != codexDefaultOriginator {
		t.Fatalf("originator = %q, want %q", rec.originator, codexDefaultOriginator)
	}
}

func TestCodexProviderSendsResponsesRequestShape(t *testing.T) {
	t.Parallel()
	var rec codexRequest
	srv := newCodexTestServer(t, &rec)
	defer srv.Close()

	provider, err := NewCodexProvider(CodexOptions{
		Options: Options{
			APIKey:  "sk-test",
			BaseURL: srv.URL,
			Model:   "gpt-5",
		},
		AccountID: "acc-x",
	})
	if err != nil {
		t.Fatalf("NewCodexProvider: %v", err)
	}
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages: []qgruntime.Message{
			{Role: qgruntime.MessageRoleSystem, Content: "sys"},
			{Role: qgruntime.MessageRoleUser, Content: "hi"},
		},
		Tools: []qgruntime.ToolDefinition{
			{Name: "get_weather", Description: "get the weather", Parameters: map[string]any{"type": "object"}},
		},
	})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	drainCodexEvents(t, stream)

	if rec.body["model"] != "gpt-5" {
		t.Fatalf("body.model = %#v, want gpt-5", rec.body["model"])
	}
	if rec.body["stream"] != true {
		t.Fatalf("body.stream = %#v, want true", rec.body["stream"])
	}
	if store, ok := rec.body["store"].(bool); !ok || store {
		t.Fatalf("body.store = %#v, want explicit false", rec.body["store"])
	}
	if _, ok := rec.body["messages"]; ok {
		t.Fatalf("body must not carry chat-completions `messages` (got %#v); the Codex backend serves the Responses API", rec.body["messages"])
	}
	if rec.body["instructions"] != "sys" {
		t.Fatalf("body.instructions = %#v, want system prompt", rec.body["instructions"])
	}
	input, ok := rec.body["input"].([]any)
	if !ok {
		t.Fatalf("body.input = %#v, want []any with user message item", rec.body["input"])
	}
	if len(input) != 1 {
		t.Fatalf("body.input has %d items, want 1 (user)", len(input))
	}
	user, _ := input[0].(map[string]any)
	if user["type"] != "message" || user["role"] != "user" {
		t.Fatalf("body.input[0] = %#v, want type=message role=user", user)
	}
	tools, ok := rec.body["tools"].([]any)
	if !ok || len(tools) != 1 {
		t.Fatalf("body.tools = %#v, want a single tool", rec.body["tools"])
	}
	tool, _ := tools[0].(map[string]any)
	if tool["type"] != "function" || tool["name"] != "get_weather" {
		t.Fatalf("body.tools[0] = %#v, want type=function name=get_weather", tool)
	}
	if rec.body["tool_choice"] != "auto" || rec.body["parallel_tool_calls"] != true {
		t.Fatalf("tool_choice = %#v parallel_tool_calls = %#v, want auto/true", rec.body["tool_choice"], rec.body["parallel_tool_calls"])
	}
	for _, unsupported := range []string{"max_output_tokens", "max_completion_tokens", "include", "reasoning"} {
		if _, ok := rec.body[unsupported]; ok {
			t.Fatalf("body.%s = %#v, want omitted", unsupported, rec.body[unsupported])
		}
	}
}

func TestCodexProviderForwardsReasoningEffort(t *testing.T) {
	t.Parallel()
	var rec codexRequest
	srv := newCodexTestServer(t, &rec)
	defer srv.Close()

	provider, err := NewCodexProvider(CodexOptions{
		Options:   Options{APIKey: "sk-test", BaseURL: srv.URL, Model: "gpt-5-codex"},
		AccountID: "acc-x",
	})
	if err != nil {
		t.Fatalf("NewCodexProvider: %v", err)
	}
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages:        []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "hi"}},
		ReasoningEffort: "high",
	})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	drainCodexEvents(t, stream)

	reasoning, ok := rec.body["reasoning"].(map[string]any)
	if !ok {
		t.Fatalf("body.reasoning = %#v, want an object carrying the effort", rec.body["reasoning"])
	}
	if reasoning["effort"] != "high" {
		t.Fatalf("body.reasoning.effort = %#v, want high", reasoning["effort"])
	}
	if reasoning["summary"] != "auto" {
		t.Fatalf("body.reasoning.summary = %#v, want auto", reasoning["summary"])
	}
	include, ok := rec.body["include"].([]any)
	if !ok || len(include) != 1 || include[0] != "reasoning.encrypted_content" {
		t.Fatalf("body.include = %#v, want [reasoning.encrypted_content]", rec.body["include"])
	}
}

func TestCodexProviderStreamsReasoningSummaryDeltas(t *testing.T) {
	t.Parallel()
	var rec codexRequest
	srv := newCodexResponsesServer(t, &rec,
		`{"type":"response.created","response":{"id":"resp-1","status":"in_progress"}}`,
		`{"type":"response.reasoning_summary_text.delta","delta":"Thinking. "}`,
		`{"type":"response.reasoning_summary_text.delta","delta":"Planning."}`,
		`{"type":"response.output_text.delta","delta":"done"}`,
		`{"type":"response.completed","response":{"id":"resp-1","status":"completed"}}`,
	)
	defer srv.Close()

	provider, err := NewCodexProvider(CodexOptions{
		Options:   Options{APIKey: "sk-test", BaseURL: srv.URL, Model: "gpt-5"},
		AccountID: "acc-x",
	})
	if err != nil {
		t.Fatalf("NewCodexProvider: %v", err)
	}
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages:        []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "solve it"}},
		ReasoningEffort: "high",
	})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	var reasoning, text []string
	for ev := range stream {
		switch ev.Type {
		case qgruntime.StreamEventReasoning:
			reasoning = append(reasoning, ev.Content)
		case qgruntime.StreamEventText:
			text = append(text, ev.Content)
		case qgruntime.StreamEventError:
			t.Fatalf("unexpected error event: %q", ev.Error)
		}
	}
	if got := strings.Join(reasoning, ""); got != "Thinking. Planning." {
		t.Fatalf("reasoning deltas = %q, want %q", got, "Thinking. Planning.")
	}
	if got := strings.Join(text, ""); got != "done" {
		t.Fatalf("text deltas = %q, want %q", got, "done")
	}
}

func TestCodexProviderOmitsReasoningWhenUnset(t *testing.T) {
	t.Parallel()
	var rec codexRequest
	srv := newCodexTestServer(t, &rec)
	defer srv.Close()

	provider, err := NewCodexProvider(CodexOptions{
		Options:   Options{APIKey: "sk-test", BaseURL: srv.URL, Model: "gpt-5-codex"},
		AccountID: "acc-x",
	})
	if err != nil {
		t.Fatalf("NewCodexProvider: %v", err)
	}
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages:        []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "hi"}},
		ReasoningEffort: "",
	})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	drainCodexEvents(t, stream)

	if _, ok := rec.body["reasoning"]; ok {
		t.Fatalf("body.reasoning must be omitted when no effort is requested, got %#v", rec.body["reasoning"])
	}
}

func TestCodexProviderRetriesHeadersAfter401(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	var rec1, rec2 codexRequest
	mux := http.NewServeMux()
	mux.HandleFunc("/responses", func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		var rec *codexRequest
		if n == 1 {
			rec = &rec1
		} else {
			rec = &rec2
		}
		rec.path = r.URL.Path
		rec.originator = r.Header.Get(codexOriginatorHeader)
		rec.accountID = r.Header.Get(codexAccountHeader)
		rec.auth = r.Header.Get("Authorization")
		if n == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp-2\",\"status\":\"completed\"}}\n\n"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	var resolverCalls, forcedCalls atomic.Int32
	provider, err := NewCodexProvider(CodexOptions{
		Options: Options{
			BaseURL: srv.URL,
			Model:   "gpt-5",
			OAuthResolver: func(_ context.Context, forceRefresh bool) (string, string, bool, error) {
				resolverCalls.Add(1)
				if forceRefresh {
					forcedCalls.Add(1)
					return "Authorization", "Bearer fresh-tok", true, nil
				}
				return "Authorization", "Bearer stale-tok", true, nil
			},
		},
		AccountID: "acc-retry",
	})
	if err != nil {
		t.Fatalf("NewCodexProvider: %v", err)
	}
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages: []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	drainCodexEvents(t, stream)
	if hits.Load() != 2 {
		t.Fatalf("server hit %d times, want 2 (initial + retry)", hits.Load())
	}
	if rec1.originator != "codex_cli_rs" || rec1.accountID != "acc-retry" {
		t.Fatalf("first attempt headers: originator=%q accountID=%q", rec1.originator, rec1.accountID)
	}
	if rec2.originator != "codex_cli_rs" || rec2.accountID != "acc-retry" {
		t.Fatalf("retry headers missing: originator=%q accountID=%q (Codex headers must survive 401-refresh)", rec2.originator, rec2.accountID)
	}
	if rec1.auth != "Bearer stale-tok" || rec2.auth != "Bearer fresh-tok" {
		t.Fatalf("Authorization = %q then %q, want stale then force-refreshed bearer", rec1.auth, rec2.auth)
	}
	if resolverCalls.Load() != 2 || forcedCalls.Load() != 1 {
		t.Fatalf("resolver calls = %d (forced %d), want 2 with exactly one forced refresh", resolverCalls.Load(), forcedCalls.Load())
	}
}

func TestCodexProviderStopsAfterOneForcedRefresh(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/responses", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, `{"error":{"message":"token revoked"}}`, http.StatusUnauthorized)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	var forcedCalls atomic.Int32
	provider, err := NewCodexProvider(CodexOptions{
		Options: Options{
			BaseURL: srv.URL,
			Model:   "gpt-5",
			OAuthResolver: func(_ context.Context, forceRefresh bool) (string, string, bool, error) {
				if forceRefresh {
					forcedCalls.Add(1)
				}
				return "Authorization", "Bearer oauth-secret-token-value", true, nil
			},
		},
		AccountID: "acc-x",
	})
	if err != nil {
		t.Fatalf("NewCodexProvider: %v", err)
	}
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages: []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	var errorsSeen []qgruntime.StreamEvent
	for ev := range stream {
		if ev.Type == qgruntime.StreamEventError {
			errorsSeen = append(errorsSeen, ev)
		}
	}
	if hits.Load() != 2 || forcedCalls.Load() != 1 {
		t.Fatalf("hits = %d forced = %d, want one retry with one forced refresh", hits.Load(), forcedCalls.Load())
	}
	if len(errorsSeen) != 1 || !strings.HasPrefix(errorsSeen[0].Error, "auth error:") || !strings.Contains(errorsSeen[0].Error, "/connect") {
		t.Fatalf("errors = %#v, want one OAuth auth error pointing at /connect", errorsSeen)
	}
	if strings.Contains(errorsSeen[0].Error, "oauth-secret-token-value") || strings.Contains(errorsSeen[0].Error, "QG_API_KEY") {
		t.Fatalf("error = %q, must not leak the token nor point at the QG API key", errorsSeen[0].Error)
	}
}

func TestCodexProviderDefaultsToChatGPTBackend(t *testing.T) {
	t.Parallel()
	provider, err := NewCodexProvider(CodexOptions{
		Options:   Options{Model: "gpt-5"},
		AccountID: "acc-x",
	})
	if err != nil {
		t.Fatalf("NewCodexProvider with empty baseURL: %v", err)
	}
	if provider.inner.endpoint != "https://chatgpt.com/backend-api/codex/responses" {
		t.Fatalf("endpoint = %q, want the ChatGPT Codex responses endpoint", provider.inner.endpoint)
	}
}

func TestCodexProviderRejectsBadBaseURL(t *testing.T) {
	t.Parallel()
	_, err := NewCodexProvider(CodexOptions{
		Options:   Options{APIKey: "sk", Model: "gpt-5", BaseURL: "://not a url"},
		AccountID: "acc-x",
	})
	if err == nil {
		t.Fatal("NewCodexProvider with a bad baseURL should error")
	}
	if !strings.Contains(err.Error(), "base URL") && !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("error = %q, want one mentioning base URL", err.Error())
	}
}

func TestCodexProviderStreamIdleTimeoutPropagates(t *testing.T) {
	var rec codexRequest
	srv := newCodexTestServer(t, &rec)
	defer srv.Close()

	provider, err := NewCodexProvider(CodexOptions{
		Options: Options{
			APIKey:            "sk-test",
			BaseURL:           srv.URL,
			Model:             "gpt-5",
			StreamIdleTimeout: 50 * time.Millisecond,
		},
		AccountID: "acc-x",
	})
	if err != nil {
		t.Fatalf("NewCodexProvider: %v", err)
	}
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages: []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	drainCodexEvents(t, stream)
}

func TestCodexProviderParsesResponsesTextDeltas(t *testing.T) {
	t.Parallel()
	var rec codexRequest
	srv := newCodexResponsesServer(t, &rec,
		`{"type":"response.created","response":{"id":"resp-1","status":"in_progress"}}`,
		`{"type":"response.output_text.delta","delta":"hello "}`,
		`{"type":"response.output_text.delta","delta":"world"}`,
		`{"type":"response.output_text.delta","delta":"!"}`,
		`{"type":"response.completed","response":{"id":"resp-1","status":"completed","usage":{"input_tokens":7,"output_tokens":3,"output_tokens_details":{"reasoning_tokens":1},"input_tokens_details":{"cached_tokens":2,"cache_write_tokens":1}}}}`,
	)
	defer srv.Close()

	provider, err := NewCodexProvider(CodexOptions{
		Options:   Options{APIKey: "sk-test", BaseURL: srv.URL, Model: "gpt-5"},
		AccountID: "acc-x",
	})
	if err != nil {
		t.Fatalf("NewCodexProvider: %v", err)
	}
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages: []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "say hi"}},
	})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	var texts []string
	var usage qgruntime.Usage
	sawUsage := false
	gotDone := false
	for ev := range stream {
		switch ev.Type {
		case qgruntime.StreamEventText:
			texts = append(texts, ev.Content)
		case qgruntime.StreamEventUsage:
			usage = ev.Usage
			sawUsage = true
		case qgruntime.StreamEventDone:
			gotDone = true
		case qgruntime.StreamEventError:
			t.Fatalf("unexpected error event: %q", ev.Error)
		}
	}
	if joined := strings.Join(texts, ""); joined != "hello world!" {
		t.Fatalf("text deltas concatenated = %q, want %q", joined, "hello world!")
	}
	if !sawUsage {
		t.Fatal("expected a usage event, got none")
	}
	if usage.InputTokens != 7 || usage.OutputTokens != 3 || usage.CachedInputTokens != 2 || usage.CacheWriteTokens != 1 || usage.ReasoningTokens != 1 {
		t.Fatalf("usage = %+v, want input=7 output=3 cached=2 cache-write=1 reasoning=1", usage)
	}
	if !gotDone {
		t.Fatal("expected a done event, got none")
	}
}

func TestCodexProviderParsesResponsesToolCalls(t *testing.T) {
	t.Parallel()
	var rec codexRequest
	srv := newCodexResponsesServer(t, &rec,
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"call-1","call_id":"call-1","name":"get_weather"}}`,
		`{"type":"response.function_call_arguments.delta","item_id":"call-1","output_index":0,"delta":"arg1"}`,
		`{"type":"response.function_call_arguments.delta","item_id":"call-1","output_index":0,"delta":"arg2"}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"call-1","call_id":"call-1","name":"get_weather","arguments":"arg1arg2"}}`,
		`{"type":"response.completed","response":{"id":"resp-1","status":"completed","usage":{"input_tokens":3,"output_tokens":2}}}`,
	)
	defer srv.Close()

	provider, err := NewCodexProvider(CodexOptions{
		Options:   Options{APIKey: "sk-test", BaseURL: srv.URL, Model: "gpt-5"},
		AccountID: "acc-x",
	})
	if err != nil {
		t.Fatalf("NewCodexProvider: %v", err)
	}
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages: []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "weather in SF?"}},
		Tools: []qgruntime.ToolDefinition{
			{Name: "get_weather", Parameters: map[string]any{"type": "object"}},
		},
	})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	var starts, deltas, ends int
	var startName, endName string
	var fragments []string
	for ev := range stream {
		switch ev.Type {
		case qgruntime.StreamEventToolCallStart:
			starts++
			startName = ev.ToolName
		case qgruntime.StreamEventToolCallDelta:
			deltas++
			fragments = append(fragments, ev.ArgumentsFragment)
		case qgruntime.StreamEventToolCallEnd:
			ends++
			endName = ev.ToolName
		case qgruntime.StreamEventError:
			t.Fatalf("unexpected error event: %q", ev.Error)
		}
	}
	if starts != 1 || startName != "get_weather" {
		t.Fatalf("tool-call-start count=%d name=%q, want 1 get_weather", starts, startName)
	}
	if deltas != 2 {
		t.Fatalf("tool-call-delta count=%d, want 2", deltas)
	}
	if joined := strings.Join(fragments, ""); joined != "arg1arg2" {
		t.Fatalf("tool-call-delta fragments = %q, want %q", joined, "arg1arg2")
	}
	if ends != 1 || endName != "get_weather" {
		t.Fatalf("tool-call-end count=%d name=%q, want 1 get_weather", ends, endName)
	}
}

func TestCodexProviderSendsAssistantToolCallsAsInputItems(t *testing.T) {
	t.Parallel()
	var rec codexRequest
	srv := newCodexTestServer(t, &rec)
	defer srv.Close()

	provider, err := NewCodexProvider(CodexOptions{
		Options:   Options{APIKey: "sk-test", BaseURL: srv.URL, Model: "gpt-5"},
		AccountID: "acc-x",
	})
	if err != nil {
		t.Fatalf("NewCodexProvider: %v", err)
	}
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages: []qgruntime.Message{
			{Role: qgruntime.MessageRoleUser, Content: "weather in SF?"},
			{
				Role:    qgruntime.MessageRoleAssistant,
				Content: "let me check",
				ToolCalls: []qgruntime.ToolCall{
					{ID: "call-1", Name: "get_weather", Arguments: `{"location":"SF"}`},
				},
			},
			{Role: qgruntime.MessageRoleTool, ToolCallID: "call-1", Content: "72F and sunny"},
			{Role: qgruntime.MessageRoleUser, Content: "thanks"},
		},
	})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	drainCodexEvents(t, stream)

	input, ok := rec.body["input"].([]any)
	if !ok || len(input) != 5 {
		t.Fatalf("body.input = %#v, want 5 items (user + assistant text + function_call + function_call_output + user)", rec.body["input"])
	}
	user, _ := input[0].(map[string]any)
	if user["type"] != "message" || user["role"] != "user" {
		t.Fatalf("body.input[0] = %#v, want type=message role=user", user)
	}
	assistant, _ := input[1].(map[string]any)
	if assistant["type"] != "message" || assistant["role"] != "assistant" {
		t.Fatalf("body.input[1] = %#v, want type=message role=assistant", assistant)
	}
	functionCall, _ := input[2].(map[string]any)
	if functionCall["type"] != "function_call" {
		t.Fatalf("body.input[2] = %#v, want type=function_call", functionCall)
	}
	if functionCall["name"] != "get_weather" {
		t.Fatalf("body.input[2].name = %#v, want get_weather", functionCall["name"])
	}
	if functionCall["arguments"] != `{"location":"SF"}` {
		t.Fatalf("body.input[2].arguments = %#v, want %q", functionCall["arguments"], `{"location":"SF"}`)
	}
	if _, hasID := functionCall["id"]; hasID || functionCall["call_id"] != "call-1" {
		t.Fatalf("body.input[2] = %#v, want call_id only (store=false rejects item ids)", functionCall)
	}
	if output, _ := input[3].(map[string]any); output["output"] != "72F and sunny" {
		t.Fatalf("body.input[3].output = %#v, want tool result", output["output"])
	}
	functionOutput, _ := input[3].(map[string]any)
	if functionOutput["type"] != "function_call_output" {
		t.Fatalf("body.input[3] = %#v, want type=function_call_output", functionOutput)
	}
	if functionOutput["call_id"] != "call-1" {
		t.Fatalf("body.input[3].call_id = %#v, want call-1", functionOutput["call_id"])
	}
	finalUser, _ := input[4].(map[string]any)
	if finalUser["type"] != "message" || finalUser["role"] != "user" {
		t.Fatalf("body.input[4] = %#v, want type=message role=user", finalUser)
	}
}

func TestCodexProviderEmitsErrorOnResponseErrorEvent(t *testing.T) {
	t.Parallel()
	for _, payload := range []string{
		`{"type":"response.error","code":"rate_limit_exceeded","message":"too many requests"}`,
		`{"type":"error","code":"rate_limit_exceeded","message":"too many requests","param":null}`,
		`{"type":"error","error":{"type":"invalid_request_error","code":"rate_limit_exceeded","message":"too many requests"}}`,
	} {
		var rec codexRequest
		srv := newCodexResponsesServer(t, &rec,
			`{"type":"response.created","response":{"id":"resp-1","status":"in_progress"}}`,
			payload,
		)
		provider, err := NewCodexProvider(CodexOptions{
			Options:   Options{APIKey: "sk-test", BaseURL: srv.URL, Model: "gpt-5"},
			AccountID: "acc-x",
		})
		if err != nil {
			t.Fatalf("NewCodexProvider: %v", err)
		}
		stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
			Messages: []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "hi"}},
		})
		if err != nil {
			t.Fatalf("StreamCompletion: %v", err)
		}
		var errorsSeen []string
		for ev := range stream {
			if ev.Type == qgruntime.StreamEventError {
				errorsSeen = append(errorsSeen, ev.Error)
			}
		}
		srv.Close()
		if len(errorsSeen) != 1 || !strings.Contains(errorsSeen[0], "rate_limit_exceeded too many requests") {
			t.Fatalf("payload %s: errors = %q, want one error carrying the code and message", payload, errorsSeen)
		}
	}
}

func TestCodexProviderEmitsErrorOnMalformedStream(t *testing.T) {
	t.Parallel()
	var rec codexRequest
	srv := newCodexResponsesServer(t, &rec,
		`{"type":"response.created","response":{"id":"resp-1","status":"in_progress"}}`,
		`{"not-a-valid-event":true}`,
	)
	defer srv.Close()

	provider, err := NewCodexProvider(CodexOptions{
		Options:   Options{APIKey: "sk-test", BaseURL: srv.URL, Model: "gpt-5"},
		AccountID: "acc-x",
	})
	if err != nil {
		t.Fatalf("NewCodexProvider: %v", err)
	}
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages: []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	var gotError string
	for ev := range stream {
		if ev.Type == qgruntime.StreamEventError {
			gotError = ev.Error
		}
	}
	if gotError == "" {
		t.Fatal("expected a StreamEventError for a malformed event, got none")
	}
}

func TestCodexProviderReportsStreamCutBeforeCompletion(t *testing.T) {
	t.Parallel()
	var rec codexRequest
	srv := newCodexResponsesServer(t, &rec,
		`{"type":"response.output_text.delta","delta":"partial"}`,
	)
	defer srv.Close()

	provider, err := NewCodexProvider(CodexOptions{
		Options:   Options{APIKey: "sk-test", BaseURL: srv.URL, Model: "gpt-5"},
		AccountID: "acc-x",
	})
	if err != nil {
		t.Fatalf("NewCodexProvider: %v", err)
	}
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages: []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	var gotDone bool
	var gotError string
	for ev := range stream {
		switch ev.Type {
		case qgruntime.StreamEventDone:
			gotDone = true
		case qgruntime.StreamEventError:
			gotError = ev.Error
		}
	}
	if gotDone {
		t.Fatal("a stream cut before response.completed must not end clean")
	}
	if !strings.Contains(gotError, "unexpected EOF") {
		t.Fatalf("error = %q, want a retryable unexpected EOF", gotError)
	}
}

func TestCodexProviderMapsIncompleteResponseToLengthFinish(t *testing.T) {
	t.Parallel()
	var rec codexRequest
	srv := newCodexResponsesServer(t, &rec,
		`{"type":"response.output_text.delta","delta":"partial"}`,
		`{"type":"response.incomplete","response":{"id":"resp-1","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":4,"output_tokens":9}}}`,
	)
	defer srv.Close()

	provider, err := NewCodexProvider(CodexOptions{
		Options:   Options{APIKey: "sk-test", BaseURL: srv.URL, Model: "gpt-5"},
		AccountID: "acc-x",
	})
	if err != nil {
		t.Fatalf("NewCodexProvider: %v", err)
	}
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages: []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	var finishReason string
	var gotDone bool
	var outputTokens int
	for ev := range stream {
		switch ev.Type {
		case qgruntime.StreamEventDone:
			gotDone = true
			finishReason = ev.FinishReason
		case qgruntime.StreamEventUsage:
			outputTokens = ev.Usage.OutputTokens
		case qgruntime.StreamEventError:
			t.Fatalf("unexpected error event: %q", ev.Error)
		}
	}
	if !gotDone {
		t.Fatal("expected a StreamEventDone, got none")
	}
	if finishReason != qgruntime.FinishReasonLength {
		t.Fatalf("finish reason = %q, want %q", finishReason, qgruntime.FinishReasonLength)
	}
	if outputTokens != 9 {
		t.Fatalf("usage output tokens = %d, want 9 from the incomplete response", outputTokens)
	}
}
