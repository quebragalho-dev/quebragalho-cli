package providermodeldiscovery

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
)

type failingTransport struct{ t *testing.T }

func (f failingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	f.t.Errorf("unexpected network request to %s", request.URL)
	return nil, errors.New("network disabled")
}

func noNetwork(t *testing.T) Options {
	return Options{HTTPClient: &http.Client{Transport: failingTransport{t: t}}}
}

func mustDescriptor(t *testing.T, id string) providercatalog.Descriptor {
	t.Helper()
	descriptor, ok := providercatalog.Get(id)
	if !ok {
		t.Fatalf("%s missing from catalog", id)
	}
	return descriptor
}

func TestDiscoverAnthropicModelsUsesNativeHeaders(t *testing.T) {
	const apiKey = "sk-ant-secret"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.URL.Query().Get("limit") != "1000" {
			t.Errorf("request = %s?%s, want /v1/models?limit=1000", r.URL.Path, r.URL.RawQuery)
		}
		if got := r.Header.Get("x-api-key"); got != apiKey {
			t.Errorf("x-api-key = %q, want the API key", got)
		}
		if got := r.Header.Get("anthropic-version"); got != "2023-06-01" {
			t.Errorf("anthropic-version = %q", got)
		}
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("Authorization = %q, want none for an API-key request", got)
		}
		_, _ = w.Write([]byte(`{"data":[
			{"type":"model","id":"claude-sonnet-4-5-20250929","display_name":"Claude Sonnet 4.5"},
			{"type":"model","id":"claude-haiku-4-5-20251001","display_name":"Claude Haiku 4.5"}
		],"has_more":false}`))
	}))
	defer server.Close()

	models, err := DiscoverCatalog(context.Background(), mustDescriptor(t, "anthropic"), config.ProviderProfile{
		Name:         "anthropic",
		CatalogID:    "anthropic",
		ProviderKind: config.ProviderKindAnthropic,
		BaseURL:      server.URL,
		APIKey:       apiKey,
	}, Options{HTTPClient: server.Client()})
	if err != nil {
		t.Fatalf("DiscoverCatalog: %v", err)
	}
	if got := strings.Join(modelIDs(models), ","); got != "claude-haiku-4-5-20251001,claude-sonnet-4-5-20250929" {
		t.Fatalf("models = %q, want both live Claude models", got)
	}
	if models[1].Description != "Claude Sonnet 4.5" || models[1].Source != "live" {
		t.Fatalf("model metadata = %#v", models[1])
	}
}

func TestDiscoverGoogleModelsUsesGoogAPIKeyAndGenerateContentModels(t *testing.T) {
	const apiKey = "gemini-secret"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1beta/models" || r.URL.Query().Get("pageSize") != "1000" {
			t.Errorf("request = %s?%s, want /v1beta/models?pageSize=1000", r.URL.Path, r.URL.RawQuery)
		}
		if got := r.Header.Get("x-goog-api-key"); got != apiKey {
			t.Errorf("x-goog-api-key = %q, want the API key", got)
		}
		if r.URL.Query().Get("key") != "" || r.Header.Get("Authorization") != "" {
			t.Errorf("API key leaked outside x-goog-api-key: query=%q auth=%q", r.URL.RawQuery, r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"models":[
			{"name":"models/gemini-2.5-pro","displayName":"Gemini 2.5 Pro","inputTokenLimit":1048576,"supportedGenerationMethods":["generateContent","countTokens"],"thinking":true},
			{"name":"models/gemini-embedding-001","displayName":"Embedding","supportedGenerationMethods":["embedContent"]},
			{"name":"models/imagen-4.0-generate-001","displayName":"Imagen","supportedGenerationMethods":["predict"]}
		]}`))
	}))
	defer server.Close()

	models, err := DiscoverCatalog(context.Background(), mustDescriptor(t, "google"), config.ProviderProfile{
		Name:         "google",
		CatalogID:    "google",
		ProviderKind: config.ProviderKindGoogle,
		BaseURL:      server.URL,
		APIKey:       apiKey,
	}, Options{HTTPClient: server.Client()})
	if err != nil {
		t.Fatalf("DiscoverCatalog: %v", err)
	}
	if len(models) != 1 || models[0].ID != "gemini-2.5-pro" {
		t.Fatalf("models = %#v, want only the generateContent model without the models/ prefix", modelIDs(models))
	}
	if models[0].ContextWindow != 1048576 || !models[0].Reasoning || models[0].Description != "Gemini 2.5 Pro" {
		t.Fatalf("gemini metadata = %#v", models[0])
	}
}

func TestVersionedModelsEndpointKeepsExplicitVersion(t *testing.T) {
	cases := map[string]string{
		"https://api.anthropic.com":                        "https://api.anthropic.com/v1/models?limit=1000",
		"https://api.anthropic.com/v1/":                    "https://api.anthropic.com/v1/models?limit=1000",
		"https://generativelanguage.googleapis.com/v1beta": "https://generativelanguage.googleapis.com/v1beta/models?limit=1000",
		"https://proxy.example.com/anthropic?x=1#fragment": "https://proxy.example.com/anthropic/v1/models?limit=1000",
	}
	for base, want := range cases {
		got, err := versionedModelsEndpoint(base, "v1", "limit", "1000")
		if err != nil || got != want {
			t.Fatalf("versionedModelsEndpoint(%q) = %q, %v; want %q", base, got, err, want)
		}
	}
	if _, err := versionedModelsEndpoint("not a url", "v1", "limit", "1000"); err == nil {
		t.Fatal("invalid base URL must be rejected")
	}
}

func TestDiscoverUsesOAuthResolverAndRefreshesOnce(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer fresh-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"model-a"}]}`))
	}))
	defer server.Close()

	var forced []bool
	resolver := func(_ context.Context, forceRefresh bool) (string, string, bool, error) {
		forced = append(forced, forceRefresh)
		if forceRefresh {
			return "Authorization", "Bearer fresh-token", true, nil
		}
		return "Authorization", "Bearer stale-token", true, nil
	}
	models, err := Discover(context.Background(), config.ProviderProfile{
		Name:         "gateway",
		ProviderKind: config.ProviderKindOpenAICompatible,
		BaseURL:      server.URL + "/v1",
		APIKey:       "must-not-be-sent",
	}, Options{HTTPClient: server.Client(), OAuthResolver: resolver})
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(models) != 1 || models[0].ID != "model-a" {
		t.Fatalf("models = %#v", modelIDs(models))
	}
	if calls.Load() != 2 || len(forced) != 2 || forced[0] || !forced[1] {
		t.Fatalf("calls = %d forced = %v, want one 401 then one forced refresh", calls.Load(), forced)
	}
}

func TestDiscoverCatalogLetsResolverStandInForAPIKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer oauth-token" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-live"}]}`))
	}))
	defer server.Close()

	resolver := func(context.Context, bool) (string, string, bool, error) {
		return "Authorization", "Bearer oauth-token", true, nil
	}
	models, err := DiscoverCatalog(context.Background(), mustDescriptor(t, "openai"), config.ProviderProfile{
		Name:         "openai",
		CatalogID:    "openai",
		ProviderKind: config.ProviderKindOpenAICompatible,
		BaseURL:      server.URL + "/v1",
	}, Options{HTTPClient: server.Client(), OAuthResolver: resolver})
	if err != nil {
		t.Fatalf("DiscoverCatalog: %v", err)
	}
	if got := strings.Join(modelIDs(models), ","); got != "gpt-live" {
		t.Fatalf("models = %q, want the live list fetched with the resolver token", got)
	}
}

func TestDiscoverCatalogReturnsStaticOAuthModelsWithoutNetwork(t *testing.T) {
	chatgpt := mustDescriptor(t, "chatgpt")
	models, err := DiscoverCatalog(context.Background(), chatgpt, config.ProviderProfile{
		Name:       "chatgpt",
		CatalogID:  "chatgpt",
		AuthMethod: config.AuthMethodOAuth,
		BaseURL:    providercatalog.ChatGPTCodexBaseURL,
	}, noNetwork(t))
	if err != nil {
		t.Fatalf("DiscoverCatalog(chatgpt): %v", err)
	}
	if got, want := strings.Join(modelIDs(models), ","), strings.Join(chatgpt.OAuth.Models, ","); got != want {
		t.Fatalf("chatgpt models = %q, want %q", got, want)
	}

	google := mustDescriptor(t, "google")
	models, err = DiscoverCatalog(context.Background(), google, config.ProviderProfile{
		Name:         "gemini-conta",
		CatalogID:    "google",
		ProviderKind: config.ProviderKindGoogleCodeAssist,
		AuthMethod:   config.AuthMethodOAuth,
		BaseURL:      providercatalog.GoogleCodeAssistBaseURL,
	}, noNetwork(t))
	if err != nil {
		t.Fatalf("DiscoverCatalog(google oauth): %v", err)
	}
	if got, want := strings.Join(modelIDs(models), ","), strings.Join(google.OAuth.Models, ","); got != want {
		t.Fatalf("google oauth models = %q, want the Code Assist list %q", got, want)
	}

	for _, profile := range []config.ProviderProfile{
		{Name: "codex", ProviderKind: config.ProviderKindOpenAICodex, BaseURL: providercatalog.ChatGPTCodexBaseURL},
		{Name: "gemini", CatalogID: "google", AuthMethod: config.AuthMethodOAuth},
	} {
		direct, err := Discover(context.Background(), profile, noNetwork(t))
		if err != nil || len(direct) == 0 {
			t.Fatalf("Discover(%s) = %#v, %v; want the static OAuth list", profile.Name, modelIDs(direct), err)
		}
	}
}

func TestDiscoverCatalogFallsBackToCuratedListWithoutCredential(t *testing.T) {
	descriptor := mustDescriptor(t, "anthropic")
	models, err := DiscoverCatalog(context.Background(), descriptor, config.ProviderProfile{
		Name:         "anthropic",
		CatalogID:    "anthropic",
		ProviderKind: config.ProviderKindAnthropic,
		BaseURL:      descriptor.DefaultBaseURL,
	}, noNetwork(t))
	if err != nil {
		t.Fatalf("DiscoverCatalog: %v", err)
	}
	if len(models) == 0 || models[0].ID != descriptor.DefaultModel {
		t.Fatalf("models = %#v, want the curated list led by %s", modelIDs(models), descriptor.DefaultModel)
	}
}

func TestDiscoverCatalogFiltersLegacyModelsForNamedProviders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[
			{"id":"gpt-4.1"},
			{"id":"babbage-002"},
			{"id":"davinci-002"},
			{"id":"whisper-1"},
			{"id":"text-embedding-3-large"},
			{"id":"house-tuned","supported_parameters":["tools"]}
		]}`))
	}))
	defer server.Close()

	models, err := DiscoverCatalog(context.Background(), mustDescriptor(t, "openai"), config.ProviderProfile{
		Name:         "openai",
		CatalogID:    "openai",
		ProviderKind: config.ProviderKindOpenAICompatible,
		BaseURL:      server.URL + "/v1",
		APIKey:       "sk-test",
	}, Options{HTTPClient: server.Client()})
	if err != nil {
		t.Fatalf("DiscoverCatalog: %v", err)
	}
	if got := strings.Join(modelIDs(models), ","); got != "gpt-4.1,house-tuned" {
		t.Fatalf("models = %q, want coding-capable ids only", got)
	}
}

func TestDiscoverCatalogKeepsTypedModelsFromThirdPartyProviders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[
			{"id":"mistral-large-latest","type":"base","max_context_length":131072},
			{"id":"ft:open-mistral-7b:custom","type":"fine-tuned"},
			{"id":"pixtral-image","type":"image"}
		]}`))
	}))
	defer server.Close()

	models, err := DiscoverCatalog(context.Background(), mustDescriptor(t, "mistral"), config.ProviderProfile{
		Name:         "mistral",
		CatalogID:    "mistral",
		ProviderKind: config.ProviderKindOpenAICompatible,
		BaseURL:      server.URL + "/v1",
		APIKey:       "sk-test",
	}, Options{HTTPClient: server.Client()})
	if err != nil {
		t.Fatalf("DiscoverCatalog: %v", err)
	}
	if got := strings.Join(modelIDs(models), ","); got != "ft:open-mistral-7b:custom,mistral-large-latest" {
		t.Fatalf("models = %q, want the base and fine-tuned chat models", got)
	}
}

func TestDiscoverCatalogCustomEndpointKeepsArbitraryModelIDs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"house-model"},{"id":"whisper-large"}]}`))
	}))
	defer server.Close()

	models, err := DiscoverCatalog(context.Background(), mustDescriptor(t, "custom"), config.ProviderProfile{
		Name:         "lab",
		CatalogID:    "custom",
		ProviderKind: config.ProviderKindOpenAICompatible,
		BaseURL:      server.URL + "/v1",
	}, Options{HTTPClient: server.Client()})
	if err != nil {
		t.Fatalf("DiscoverCatalog: %v", err)
	}
	if got := strings.Join(modelIDs(models), ","); got != "house-model" {
		t.Fatalf("models = %q, want the custom endpoint ids", got)
	}
}
