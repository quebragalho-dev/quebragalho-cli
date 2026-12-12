package providers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

type capturedRequest struct {
	url    string
	header http.Header
	body   string
}

type routeTransport struct {
	mu       sync.Mutex
	routes   map[string]string
	requests []capturedRequest
}

func (transport *routeTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	body := ""
	if request.Body != nil {
		data, _ := io.ReadAll(request.Body)
		body = string(data)
	}
	transport.mu.Lock()
	transport.requests = append(transport.requests, capturedRequest{url: request.URL.String(), header: request.Header.Clone(), body: body})
	response, ok := transport.routes[request.URL.Host+request.URL.Path]
	transport.mu.Unlock()
	status := http.StatusOK
	if !ok {
		status = http.StatusNotFound
		response = `{"error":{"message":"no route"}}`
	}
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(response)),
		Request:    request,
	}, nil
}

func (transport *routeTransport) captured() []capturedRequest {
	transport.mu.Lock()
	defer transport.mu.Unlock()
	return append([]capturedRequest(nil), transport.requests...)
}

func staticResolver(token string) func(context.Context, bool) (string, string, bool, error) {
	return func(context.Context, bool) (string, string, bool, error) {
		return "Authorization", "Bearer " + token, true, nil
	}
}

func collectProviderText(t *testing.T, provider qgruntime.Provider) qgruntime.CollectedStream {
	t.Helper()
	stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
		Messages: []qgruntime.Message{
			{Role: qgruntime.MessageRoleSystem, Content: "be brief"},
			{Role: qgruntime.MessageRoleUser, Content: "hi"},
		},
		PromptCacheKey: "sess-dispatch",
	})
	if err != nil {
		t.Fatalf("StreamCompletion() error = %v", err)
	}
	collected := qgruntime.CollectStream(context.Background(), stream)
	if collected.Error != "" {
		t.Fatalf("stream error: %s", collected.Error)
	}
	return collected
}

func TestNewDispatchesEachProviderKind(t *testing.T) {
	t.Setenv("GOOGLE_CLOUD_PROJECT", "")
	t.Setenv("GOOGLE_CLOUD_PROJECT_ID", "")
	cases := []struct {
		name        string
		profile     config.ProviderProfile
		options     Options
		routes      map[string]string
		wantKind    config.ProviderKind
		wantURLs    []string
		wantHeaders map[string]string
		wantModel   string
	}{
		{
			name:     "openai api key",
			profile:  config.ProviderProfile{Name: "openai", CatalogID: "openai", AuthMethod: config.AuthMethodAPIKey, APIKey: "sk-openai", Model: "gpt-4.1"},
			routes:   map[string]string{"api.openai.com/v1/chat/completions": "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"},
			wantKind: config.ProviderKindOpenAI,
			wantURLs: []string{"https://api.openai.com/v1/chat/completions"},
			wantHeaders: map[string]string{
				"Authorization": "Bearer sk-openai",
			},
			wantModel: "gpt-4.1",
		},
		{
			name:     "openrouter api key keeps the model id",
			profile:  config.ProviderProfile{Name: "openrouter", CatalogID: "openrouter", AuthMethod: config.AuthMethodAPIKey, APIKey: "sk-or", Model: "muse-spark-1.3-contributor"},
			routes:   map[string]string{"openrouter.ai/api/v1/chat/completions": "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"},
			wantKind: config.ProviderKindOpenAICompatible,
			wantURLs: []string{"https://openrouter.ai/api/v1/chat/completions"},
			wantHeaders: map[string]string{
				"Authorization": "Bearer sk-or",
			},
			wantModel: "muse-spark-1.3-contributor",
		},
		{
			name:     "anthropic api key",
			profile:  config.ProviderProfile{Name: "anthropic", CatalogID: "anthropic", AuthMethod: config.AuthMethodAPIKey, APIKey: "sk-ant", Model: "claude-sonnet-4-5"},
			routes:   map[string]string{"api.anthropic.com/v1/messages": "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"},
			wantKind: config.ProviderKindAnthropic,
			wantURLs: []string{"https://api.anthropic.com/v1/messages"},
			wantHeaders: map[string]string{
				"X-Api-Key":         "sk-ant",
				"Anthropic-Version": "2023-06-01",
			},
			wantModel: "claude-sonnet-4-5",
		},
		{
			name:     "google api key",
			profile:  config.ProviderProfile{Name: "google", CatalogID: "google", AuthMethod: config.AuthMethodAPIKey, APIKey: "g-key", Model: "gemini-2.5-pro"},
			routes:   map[string]string{"generativelanguage.googleapis.com/v1beta/models/gemini-2.5-pro:streamGenerateContent": "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"ok\"}]},\"finishReason\":\"STOP\"}]}\n\n"},
			wantKind: config.ProviderKindGoogle,
			wantURLs: []string{"https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-pro:streamGenerateContent?alt=sse"},
			wantHeaders: map[string]string{
				"X-Goog-Api-Key": "g-key",
			},
		},
		{
			name:     "chatgpt oauth uses the codex transport",
			profile:  config.ProviderProfile{Name: "chatgpt", CatalogID: "chatgpt", AuthMethod: config.AuthMethodOAuth, Model: "gpt-5.5"},
			options:  Options{OAuthResolver: staticResolver("chatgpt-token"), OAuthAccount: "acct-123"},
			routes:   map[string]string{"chatgpt.com/backend-api/codex/responses": "data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp-1\",\"status\":\"completed\"}}\n\n"},
			wantKind: config.ProviderKindOpenAICodex,
			wantURLs: []string{"https://chatgpt.com/backend-api/codex/responses"},
			wantHeaders: map[string]string{
				"Authorization":      "Bearer chatgpt-token",
				"Chatgpt-Account-Id": "acct-123",
				"Originator":         "codex_cli_rs",
				"Openai-Beta":        "responses=experimental",
				"Session_id":         "sess-dispatch",
			},
			wantModel: "gpt-5.5",
		},
		{
			name:    "google oauth uses the code assist transport",
			profile: config.ProviderProfile{Name: "gemini", CatalogID: "google", AuthMethod: config.AuthMethodOAuth, Model: "gemini-2.5-pro"},
			options: Options{OAuthResolver: staticResolver("google-token")},
			routes: map[string]string{
				"cloudcode-pa.googleapis.com/v1internal:loadCodeAssist":        `{"currentTier":{"id":"standard-tier"},"cloudaicompanionProject":"proj-42"}`,
				"cloudcode-pa.googleapis.com/v1internal:streamGenerateContent": "data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"ok\"}]},\"finishReason\":\"STOP\"}]}}\n\n",
			},
			wantKind: config.ProviderKindGoogleCodeAssist,
			wantURLs: []string{
				"https://cloudcode-pa.googleapis.com/v1internal:loadCodeAssist",
				"https://cloudcode-pa.googleapis.com/v1internal:streamGenerateContent?alt=sse",
			},
			wantHeaders: map[string]string{
				"Authorization": "Bearer google-token",
			},
			wantModel: "gemini-2.5-pro",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			metadata, err := ResolveRuntimeMetadata(tc.profile, Options{})
			if err != nil {
				t.Fatalf("ResolveRuntimeMetadata() error = %v", err)
			}
			if metadata.ProviderKind != tc.wantKind || metadata.APIModel != tc.profile.Model {
				t.Fatalf("metadata = %#v, want kind %s and model %s passed through", metadata, tc.wantKind, tc.profile.Model)
			}

			transport := &routeTransport{routes: tc.routes}
			options := tc.options
			options.HTTPClient = &http.Client{Transport: transport}
			provider, err := New(tc.profile, options)
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}
			if collected := collectProviderText(t, provider); collected.Text != "ok" {
				t.Fatalf("text = %q, want ok", collected.Text)
			}
			requests := transport.captured()
			if len(requests) != len(tc.wantURLs) {
				t.Fatalf("requests = %d (%#v), want %v", len(requests), requests, tc.wantURLs)
			}
			for index, want := range tc.wantURLs {
				if requests[index].url != want {
					t.Fatalf("request %d URL = %q, want %q", index, requests[index].url, want)
				}
			}
			last := requests[len(requests)-1]
			for header, want := range tc.wantHeaders {
				if got := last.header.Get(header); got != want {
					t.Fatalf("%s = %q, want %q", header, got, want)
				}
			}
			if tc.wantModel != "" && !strings.Contains(last.body, `"model":"`+tc.wantModel+`"`) {
				t.Fatalf("body = %s, want model %s", last.body, tc.wantModel)
			}
		})
	}
}

func TestNewCodeAssistWrapsGeminiRequestWithDiscoveredProject(t *testing.T) {
	t.Setenv("GOOGLE_CLOUD_PROJECT", "")
	t.Setenv("GOOGLE_CLOUD_PROJECT_ID", "")
	transport := &routeTransport{routes: map[string]string{
		"cloudcode-pa.googleapis.com/v1internal:loadCodeAssist":        `{"currentTier":{"id":"free-tier"},"cloudaicompanionProject":"managed-7"}`,
		"cloudcode-pa.googleapis.com/v1internal:streamGenerateContent": "data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"ok\"}]},\"finishReason\":\"STOP\"}]}}\n\n",
	}}
	provider, err := New(config.ProviderProfile{Name: "gemini", CatalogID: "google", AuthMethod: config.AuthMethodOAuth, Model: "gemini-2.5-flash"}, Options{
		HTTPClient:    &http.Client{Transport: transport},
		OAuthResolver: staticResolver("google-token"),
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	collectProviderText(t, provider)
	requests := transport.captured()
	var body struct {
		Model        string `json:"model"`
		Project      string `json:"project"`
		UserPromptID string `json:"user_prompt_id"`
		Request      struct {
			Contents          []map[string]any `json:"contents"`
			SystemInstruction map[string]any   `json:"systemInstruction"`
		} `json:"request"`
	}
	if err := json.Unmarshal([]byte(requests[len(requests)-1].body), &body); err != nil {
		t.Fatalf("decode code assist body: %v", err)
	}
	if body.Model != "gemini-2.5-flash" || body.Project != "managed-7" || body.UserPromptID == "" {
		t.Fatalf("wrapper = %+v, want model, discovered project and prompt id", body)
	}
	if len(body.Request.Contents) != 1 || body.Request.SystemInstruction == nil {
		t.Fatalf("inner request = %+v, want gemini contents with system instruction", body.Request)
	}
}

func TestNewExplicitProfileValuesWinOverOAuthDefaults(t *testing.T) {
	transport := &routeTransport{routes: map[string]string{
		"proxy.example/codex/responses": "data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp-1\",\"status\":\"completed\"}}\n\n",
	}}
	provider, err := New(config.ProviderProfile{
		Name:       "chatgpt",
		CatalogID:  "chatgpt",
		AuthMethod: config.AuthMethodOAuth,
		BaseURL:    "https://proxy.example/codex",
		Model:      "gpt-5.5",
	}, Options{HTTPClient: &http.Client{Transport: transport}, OAuthResolver: staticResolver("tok")})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	collectProviderText(t, provider)
	if requests := transport.captured(); len(requests) != 1 || requests[0].url != "https://proxy.example/codex/responses" {
		t.Fatalf("requests = %#v, want the profile base URL", requests)
	}

	metadata, err := ResolveRuntimeMetadata(config.ProviderProfile{
		Name:         "google",
		CatalogID:    "google",
		AuthMethod:   config.AuthMethodOAuth,
		ProviderKind: config.ProviderKindGoogle,
		Model:        "gemini-2.5-pro",
	}, Options{})
	if err != nil {
		t.Fatalf("ResolveRuntimeMetadata() error = %v", err)
	}
	if metadata.ProviderKind != config.ProviderKindGoogle {
		t.Fatalf("kind = %s, want the explicit google kind", metadata.ProviderKind)
	}
}

func TestNewCodexOAuthProfileStreamsTextAndToolCall(t *testing.T) {
	transport := &routeTransport{routes: map[string]string{
		"chatgpt.com/backend-api/codex/responses": strings.Join([]string{
			`data: {"type":"response.created","response":{"id":"resp-9","status":"in_progress"}}`,
			`data: {"type":"response.output_text.delta","delta":"Lendo "}`,
			`data: {"type":"response.output_text.delta","delta":"o arquivo."}`,
			`data: {"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"read_file"}}`,
			`data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":1,"delta":"{\"path\":"}`,
			`data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":1,"delta":"\"go.mod\"}"}`,
			`data: {"type":"response.output_item.done","output_index":1,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"read_file","arguments":"{\"path\":\"go.mod\"}"}}`,
			`data: {"type":"response.completed","response":{"id":"resp-9","status":"completed","usage":{"input_tokens":12,"output_tokens":5}}}`,
		}, "\n\n") + "\n\n",
	}}
	provider, err := New(config.ProviderProfile{Name: "chatgpt", CatalogID: "chatgpt", AuthMethod: config.AuthMethodOAuth, Model: "gpt-5.5"}, Options{
		HTTPClient:    &http.Client{Transport: transport},
		OAuthResolver: staticResolver("chatgpt-token"),
		OAuthAccount:  "acct-123",
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	collected := collectProviderText(t, provider)
	if collected.Text != "Lendo o arquivo." {
		t.Fatalf("text = %q", collected.Text)
	}
	if len(collected.ToolCalls) != 1 {
		t.Fatalf("tool calls = %#v, want one", collected.ToolCalls)
	}
	call := collected.ToolCalls[0]
	if call.Name != "read_file" || call.Arguments != `{"path":"go.mod"}` || call.ProviderCallID != "call_1" {
		t.Fatalf("tool call = %#v", call)
	}
	if collected.Usage.InputTokens != 12 || collected.Usage.OutputTokens != 5 {
		t.Fatalf("usage = %+v", collected.Usage)
	}
	request := transport.captured()[0]
	if request.header.Get("originator") != "codex_cli_rs" || request.header.Get("chatgpt-account-id") != "acct-123" {
		t.Fatalf("codex headers = %v", request.header)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(request.body), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["instructions"] != "be brief" || body["store"] != false || body["stream"] != true {
		t.Fatalf("codex body = %v", body)
	}
}

func TestResolveRuntimeMetadataAcceptsExplicitOAuthKinds(t *testing.T) {
	for _, kind := range []config.ProviderKind{config.ProviderKindOpenAICodex, config.ProviderKindGoogleCodeAssist} {
		metadata, err := ResolveRuntimeMetadata(config.ProviderProfile{Name: "x", ProviderKind: kind, Model: "some-model"}, Options{})
		if err != nil {
			t.Fatalf("%s: ResolveRuntimeMetadata() error = %v", kind, err)
		}
		if metadata.ProviderKind != kind || metadata.APIModel != "some-model" {
			t.Fatalf("%s: metadata = %#v", kind, metadata)
		}
		caps, err := resolveCapabilities(config.ProviderProfile{Name: "x", ProviderKind: kind, Model: "some-model"}, Options{})
		if err != nil || caps.Model != "some-model" {
			t.Fatalf("%s: caps = %#v, err = %v", kind, caps, err)
		}
	}
}

type unauthorizedTransport struct{}

func (unauthorizedTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusUnauthorized,
		Status:     "401 Unauthorized",
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"invalid key"}}`)),
		Request:    request,
	}, nil
}

func TestNewAuthErrorsPointAtTheRightCredential(t *testing.T) {
	cases := []struct {
		name    string
		profile config.ProviderProfile
		want    string
		reject  string
	}{
		{name: "qg", profile: qgProfile(), want: "QG_API_KEY", reject: "/connect"},
		{name: "openrouter", profile: config.ProviderProfile{Name: "openrouter", CatalogID: "openrouter", APIKey: "sk-or", Model: "openai/gpt-4.1"}, want: "rejected the API key", reject: "QG_API_KEY"},
		{name: "anthropic", profile: config.ProviderProfile{Name: "anthropic", CatalogID: "anthropic", APIKey: "sk-ant", Model: "claude-sonnet-4-5"}, want: "rejected the API key", reject: "QG_API_KEY"},
		{name: "google", profile: config.ProviderProfile{Name: "google", CatalogID: "google", APIKey: "g-key", Model: "gemini-2.5-pro"}, want: "rejected the API key", reject: "QG_API_KEY"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider, err := New(tc.profile, Options{HTTPClient: &http.Client{Transport: unauthorizedTransport{}}})
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}
			stream, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{
				Messages: []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "hi"}},
			})
			if err != nil {
				t.Fatalf("StreamCompletion() error = %v", err)
			}
			collected := qgruntime.CollectStream(context.Background(), stream)
			if !strings.HasPrefix(collected.Error, "auth error:") || !strings.Contains(collected.Error, tc.want) || strings.Contains(collected.Error, tc.reject) {
				t.Fatalf("error = %q, want an auth error mentioning %q and not %q", collected.Error, tc.want, tc.reject)
			}
		})
	}
}

func TestNewCodeAssistRequiresAccountLogin(t *testing.T) {
	_, err := New(config.ProviderProfile{Name: "gemini", CatalogID: "google", AuthMethod: config.AuthMethodOAuth, Model: "gemini-2.5-pro"}, Options{})
	if err == nil || !strings.Contains(err.Error(), "login") {
		t.Fatalf("New() error = %v, want a missing-login error", err)
	}
}
