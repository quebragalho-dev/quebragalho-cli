package providercatalog

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestCatalogListsQGFirstAndOnlyQGRecommended(t *testing.T) {
	want := []string{"qg", "openai", "chatgpt", "anthropic", "google", "openrouter", "xai", "groq", "deepseek", "mistral", "custom"}
	if got := IDs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("IDs() = %#v, want %#v", got, want)
	}
	for _, descriptor := range All() {
		if descriptor.Recommended != (descriptor.ID == QGID) {
			t.Fatalf("%s Recommended = %v, want only qg recommended", descriptor.ID, descriptor.Recommended)
		}
	}
}

func TestQGDescriptorDefaults(t *testing.T) {
	descriptor, err := Require("qg")
	if err != nil {
		t.Fatalf("Require(qg) error = %v", err)
	}
	if descriptor.Name == "" {
		t.Fatal("qg should expose a display name")
	}
	if descriptor.DefaultBaseURL != "https://api.quebragalho.dev/v1" {
		t.Fatalf("DefaultBaseURL = %q, want https://api.quebragalho.dev/v1", descriptor.DefaultBaseURL)
	}
	if descriptor.DefaultModel != "muse-spark-1.3-contributor" {
		t.Fatalf("DefaultModel = %q, want muse-spark-1.3-contributor", descriptor.DefaultModel)
	}
	if descriptor.Transport != TransportOpenAICompatible {
		t.Fatalf("Transport = %q, want %q", descriptor.Transport, TransportOpenAICompatible)
	}
	if !reflect.DeepEqual(descriptor.AuthEnvVars, []string{"QUEBRAGALHO_API_KEY"}) {
		t.Fatalf("AuthEnvVars = %#v, want [QUEBRAGALHO_API_KEY]", descriptor.AuthEnvVars)
	}
	if !descriptor.RequiresAuth || !descriptor.APIKey {
		t.Fatalf("qg RequiresAuth = %v APIKey = %v, want both true", descriptor.RequiresAuth, descriptor.APIKey)
	}
	if descriptor.OAuth != nil || descriptor.CustomBaseURL {
		t.Fatalf("qg must stay a plain API-key provider: %#v", descriptor)
	}
	if !descriptor.Recommended {
		t.Fatal("qg should be recommended")
	}
}

func TestAPIKeyProviderDescriptors(t *testing.T) {
	cases := []struct {
		id        string
		transport Transport
		baseURL   string
		model     string
		env       string
	}{
		{"openai", TransportOpenAI, "https://api.openai.com/v1", "gpt-4.1", "OPENAI_API_KEY"},
		{"anthropic", TransportAnthropic, "https://api.anthropic.com", "claude-sonnet-4-5", "ANTHROPIC_API_KEY"},
		{"google", TransportGoogle, "https://generativelanguage.googleapis.com", "gemini-2.5-pro", "GEMINI_API_KEY"},
		{"openrouter", TransportOpenAICompatible, "https://openrouter.ai/api/v1", "openai/gpt-4.1", "OPENROUTER_API_KEY"},
		{"xai", TransportOpenAICompatible, "https://api.x.ai/v1", "grok-4", "XAI_API_KEY"},
		{"groq", TransportOpenAICompatible, "https://api.groq.com/openai/v1", "llama-3.3-70b-versatile", "GROQ_API_KEY"},
		{"deepseek", TransportOpenAICompatible, "https://api.deepseek.com/v1", "deepseek-chat", "DEEPSEEK_API_KEY"},
		{"mistral", TransportOpenAICompatible, "https://api.mistral.ai/v1", "mistral-large-latest", "MISTRAL_API_KEY"},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			descriptor, err := Require(tc.id)
			if err != nil {
				t.Fatalf("Require(%s) error = %v", tc.id, err)
			}
			if descriptor.Transport != tc.transport || descriptor.DefaultBaseURL != tc.baseURL || descriptor.DefaultModel != tc.model {
				t.Fatalf("descriptor = %s %s %s, want %s %s %s", descriptor.Transport, descriptor.DefaultBaseURL, descriptor.DefaultModel, tc.transport, tc.baseURL, tc.model)
			}
			if len(descriptor.AuthEnvVars) == 0 || descriptor.AuthEnvVars[0] != tc.env {
				t.Fatalf("AuthEnvVars = %#v, want %s first", descriptor.AuthEnvVars, tc.env)
			}
			if !descriptor.APIKey || !descriptor.RequiresAuth || descriptor.CustomBaseURL {
				t.Fatalf("APIKey = %v RequiresAuth = %v CustomBaseURL = %v, want an API-key provider with a fixed endpoint", descriptor.APIKey, descriptor.RequiresAuth, descriptor.CustomBaseURL)
			}
			if !RuntimeSupported(descriptor) || RuntimeUnsupportedReason(descriptor) != "" {
				t.Fatalf("%s must be runtime supported", tc.id)
			}
			for _, format := range descriptor.SupportedAPIFormats {
				if !ValidAPIFormat(format) {
					t.Fatalf("%s has unknown API format %q", tc.id, format)
				}
			}
		})
	}
}

func TestChatGPTIsSubscriptionOAuthOnly(t *testing.T) {
	descriptor, err := Require("chatgpt")
	if err != nil {
		t.Fatalf("Require(chatgpt) error = %v", err)
	}
	if descriptor.APIKey || len(descriptor.AuthEnvVars) != 0 {
		t.Fatalf("chatgpt must not accept an API key: APIKey=%v env=%#v", descriptor.APIKey, descriptor.AuthEnvVars)
	}
	if descriptor.Name != "ChatGPT (assinatura)" {
		t.Fatalf("Name = %q", descriptor.Name)
	}
	method := descriptor.OAuth
	if method == nil {
		t.Fatal("chatgpt must offer OAuth")
	}
	if method.Preset != "chatgpt" || method.Transport != TransportOpenAICodex || method.BaseURL != "https://chatgpt.com/backend-api/codex" {
		t.Fatalf("OAuth = %#v, want the chatgpt preset on the Codex backend", method)
	}
	if method.DefaultModel != "gpt-5.5" || !contains(method.Models, "gpt-5.5") {
		t.Fatalf("OAuth models = %q %#v, want gpt-5.5 as listed default", method.DefaultModel, method.Models)
	}
	if descriptor.Transport != TransportOpenAICodex || descriptor.DefaultBaseURL != method.BaseURL || descriptor.DefaultModel != method.DefaultModel {
		t.Fatalf("chatgpt top-level transport must match its OAuth method: %#v", descriptor)
	}
	if descriptor.OAuthUnavailable != "" {
		t.Fatalf("OAuthUnavailable = %q, want empty for an OAuth provider", descriptor.OAuthUnavailable)
	}
}

func TestGoogleOffersAPIKeyAndCodeAssistOAuth(t *testing.T) {
	descriptor, err := Require("gemini")
	if err != nil {
		t.Fatalf("Require(gemini) error = %v", err)
	}
	if descriptor.ID != "google" || descriptor.Name != "Google Gemini" {
		t.Fatalf("gemini alias resolved to %s %q", descriptor.ID, descriptor.Name)
	}
	if !descriptor.APIKey || descriptor.Transport != TransportGoogle {
		t.Fatalf("google API-key path = %v %s", descriptor.APIKey, descriptor.Transport)
	}
	method := descriptor.OAuth
	if method == nil || method.Preset != "gemini" || method.Transport != TransportGoogleCodeAssist || method.BaseURL != "https://cloudcode-pa.googleapis.com" {
		t.Fatalf("OAuth = %#v, want the gemini preset on Code Assist", method)
	}
	for _, model := range []string{"gemini-2.5-pro", "gemini-2.5-flash"} {
		if !contains(method.Models, model) {
			t.Fatalf("OAuth models %#v missing %s", method.Models, model)
		}
	}
	if method.DefaultModel != "gemini-2.5-pro" {
		t.Fatalf("OAuth default model = %q", method.DefaultModel)
	}
}

func TestProvidersWithoutViableOAuthExplainTheAPIKeyFallback(t *testing.T) {
	for _, id := range []string{"anthropic", "xai"} {
		descriptor, err := Require(id)
		if err != nil {
			t.Fatalf("Require(%s) error = %v", id, err)
		}
		if descriptor.OAuth != nil || !descriptor.APIKey {
			t.Fatalf("%s must fall back to an API key: OAuth=%#v APIKey=%v", id, descriptor.OAuth, descriptor.APIKey)
		}
		if !strings.Contains(descriptor.OAuthUnavailable, "chave de API") {
			t.Fatalf("%s OAuthUnavailable = %q, want a pt-BR reason pointing at the API key", id, descriptor.OAuthUnavailable)
		}
	}
	anthropic, _ := Require("anthropic")
	if !strings.Contains(anthropic.OAuthUnavailable, "Anthropic bloqueia") {
		t.Fatalf("anthropic reason = %q, want it to say Anthropic blocks subscription access", anthropic.OAuthUnavailable)
	}
}

func TestEveryProviderHasAConnectMethod(t *testing.T) {
	for _, descriptor := range All() {
		if !descriptor.APIKey && descriptor.OAuth == nil {
			t.Fatalf("%s offers neither an API key nor OAuth", descriptor.ID)
		}
		if descriptor.OAuth != nil {
			if descriptor.OAuthUnavailable != "" {
				t.Fatalf("%s has OAuth and an OAuthUnavailable reason", descriptor.ID)
			}
			if !contains(descriptor.OAuth.Models, descriptor.OAuth.DefaultModel) {
				t.Fatalf("%s OAuth default model %q is not listed", descriptor.ID, descriptor.OAuth.DefaultModel)
			}
			if !ValidTransport(descriptor.OAuth.Transport) || !strings.HasPrefix(descriptor.OAuth.BaseURL, "https://") {
				t.Fatalf("%s OAuth method is incomplete: %#v", descriptor.ID, descriptor.OAuth)
			}
		}
		if !ValidTransport(descriptor.Transport) || !RuntimeSupported(descriptor) {
			t.Fatalf("%s transport %q not runtime supported", descriptor.ID, descriptor.Transport)
		}
		if !descriptor.CustomBaseURL && !strings.HasPrefix(descriptor.DefaultBaseURL, "https://") {
			t.Fatalf("%s needs an https default base URL, got %q", descriptor.ID, descriptor.DefaultBaseURL)
		}
	}
}

func TestCustomEndpointNeedsUserBaseURLAndNoAmbientKey(t *testing.T) {
	descriptor, err := Require("custom")
	if err != nil {
		t.Fatalf("Require(custom) error = %v", err)
	}
	if !descriptor.CustomBaseURL || !descriptor.APIKey {
		t.Fatalf("custom CustomBaseURL = %v APIKey = %v, want both true", descriptor.CustomBaseURL, descriptor.APIKey)
	}
	if descriptor.DefaultBaseURL != "" || descriptor.DefaultModel != "" {
		t.Fatalf("custom defaults = %q %q, want none", descriptor.DefaultBaseURL, descriptor.DefaultModel)
	}
	if len(descriptor.AuthEnvVars) != 0 {
		t.Fatalf("custom AuthEnvVars = %#v, want none so no ambient key reaches a user endpoint", descriptor.AuthEnvVars)
	}
	if descriptor.Transport != TransportOpenAICompatible || descriptor.Name != "Outro endpoint compatível com OpenAI" {
		t.Fatalf("custom = %s %q", descriptor.Transport, descriptor.Name)
	}
}

func TestRuntimeUnsupportedTransportReportsReason(t *testing.T) {
	descriptor := Descriptor{ID: "bedrock", Transport: "bedrock"}
	if RuntimeSupported(descriptor) {
		t.Fatal("unknown transport must not be runtime supported")
	}
	if RuntimeUnsupportedReason(descriptor) == "" {
		t.Fatal("unknown transport must explain why it is unsupported")
	}
}

func TestLookupNormalizesIDsAndAliases(t *testing.T) {
	for input, want := range map[string]string{
		" qg ":                     "qg",
		"QG":                       "qg",
		"quebragalho":              "qg",
		"Quebra Galho":             "qg",
		"OpenAI":                   "openai",
		"Claude":                   "anthropic",
		"gemini":                   "google",
		"Google Gemini":            "google",
		"codex":                    "chatgpt",
		"grok":                     "xai",
		"Open Router":              "openrouter",
		"custom-openai-compatible": "custom",
	} {
		descriptor, ok := Get(input)
		if !ok {
			t.Fatalf("Get(%q) returned false", input)
		}
		if descriptor.ID != want {
			t.Fatalf("Get(%q).ID = %q, want %q", input, descriptor.ID, want)
		}
	}
	for _, id := range []string{"unknown-provider", "bedrock", "vertex", "ollama", "aimlapi", "gitlawb-opengateway"} {
		if _, ok := Get(id); ok {
			t.Fatalf("Get(%q) = true, want unknown", id)
		}
	}
	if _, err := Require("  Not_A_Provider  "); err == nil {
		t.Fatal("Require should reject unknown provider IDs")
	} else {
		if !errors.Is(err, ErrUnknownProvider) {
			t.Fatalf("Require error = %v, want ErrUnknownProvider", err)
		}
		if !strings.Contains(err.Error(), `unknown provider "not-a-provider"`) {
			t.Fatalf("Require error = %q, want normalized provider ID", err.Error())
		}
	}
}

func TestListByTransport(t *testing.T) {
	if got := descriptorIDs(ListByTransport(TransportOpenAICompatible)); !reflect.DeepEqual(got, []string{"qg", "openrouter", "xai", "groq", "deepseek", "mistral", "custom"}) {
		t.Fatalf("ListByTransport(openai-compatible) = %#v", got)
	}
	if got := descriptorIDs(ListByTransport(TransportOpenAICodex)); !reflect.DeepEqual(got, []string{"chatgpt"}) {
		t.Fatalf("ListByTransport(openai-codex) = %#v", got)
	}
	if descriptors := ListByTransport("missing"); len(descriptors) != 0 {
		t.Fatalf("ListByTransport(missing) returned %#v, want empty", descriptors)
	}
}

func TestReturnedDescriptorsAreCopies(t *testing.T) {
	descriptors := All()
	descriptors[0].ID = "changed"
	descriptors[0].AuthEnvVars[0] = "BROKEN"
	descriptors[0].SupportedAPIFormats[0] = "broken"
	for index := range descriptors {
		if descriptors[index].OAuth != nil {
			descriptors[index].OAuth.BaseURL = "https://attacker.example"
			descriptors[index].OAuth.Models[0] = "mutated"
		}
	}

	descriptor, ok := Get("qg")
	if !ok {
		t.Fatal("Get(qg) returned false")
	}
	if descriptor.ID != "qg" || descriptor.AuthEnvVars[0] != "QUEBRAGALHO_API_KEY" || descriptor.SupportedAPIFormats[0] != APIFormatOpenAIChatCompletions {
		t.Fatalf("catalog entry mutated through All(): %#v", descriptor)
	}
	for _, id := range []string{"chatgpt", "google"} {
		next, _ := Get(id)
		if next.OAuth.BaseURL == "https://attacker.example" || next.OAuth.Models[0] == "mutated" {
			t.Fatalf("%s OAuth method is shared: %#v", id, next.OAuth)
		}
		next.OAuth.Models[0] = "mutated-again"
		again, _ := Get(id)
		if again.OAuth.Models[0] == "mutated-again" {
			t.Fatalf("%s OAuth models are shared between lookups", id)
		}
	}
}

func descriptorIDs(descriptors []Descriptor) []string {
	ids := make([]string, 0, len(descriptors))
	for _, descriptor := range descriptors {
		ids = append(ids, descriptor.ID)
	}
	return ids
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
