package providercatalog

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

type Transport string

const (
	TransportOpenAI           Transport = "openai"
	TransportOpenAICompatible Transport = "openai-compatible"
	TransportAnthropic        Transport = "anthropic"
	TransportGoogle           Transport = "google"
	TransportOpenAICodex      Transport = "openai-codex"
	TransportGoogleCodeAssist Transport = "google-code-assist"
)

type OAuthMethod struct {
	Preset       string
	Transport    Transport
	BaseURL      string
	DefaultModel string
	Models       []string
}

type APIFormat string

const (
	APIFormatOpenAIChatCompletions APIFormat = "chat-completions"
	APIFormatOpenAIResponses       APIFormat = "responses"
	APIFormatAnthropicMessages     APIFormat = "messages"
	APIFormatGoogleGenerateContent APIFormat = "generate-content"
)

var ErrUnknownProvider = errors.New("unknown provider")

const KeyEnvHint = "QG_API_KEY (or QUEBRAGALHO_API_KEY)"

func DisplayKeyEnv(name string) string {
	switch strings.TrimSpace(name) {
	case "QG_API_KEY", "QUEBRAGALHO_API_KEY":
		return KeyEnvHint
	default:
		return strings.TrimSpace(name)
	}
}

const QGID = "qg"

type Descriptor struct {
	ID                  string
	Name                string
	Transport           Transport
	DefaultBaseURL      string
	DefaultModel        string
	AuthEnvVars         []string
	CustomHeaders       map[string]string
	RequiresAuth        bool
	UsesAmbientAuth     bool
	Public              bool
	Local               bool
	SupportedAPIFormats []APIFormat
	Aliases             []string

	Recommended bool

	APIKey           bool
	CustomBaseURL    bool
	OAuth            *OAuthMethod
	OAuthUnavailable string
}

func RuntimeSupported(descriptor Descriptor) bool {
	switch descriptor.Transport {
	case TransportOpenAI, TransportOpenAICompatible, TransportAnthropic, TransportGoogle, TransportOpenAICodex, TransportGoogleCodeAssist:
		return true
	default:
		return false
	}
}

func RuntimeUnsupportedReason(descriptor Descriptor) string {
	if RuntimeSupported(descriptor) {
		return ""
	}
	return "provider transport not implemented yet"
}

const (
	ChatGPTCodexBaseURL     = "https://chatgpt.com/backend-api/codex"
	GoogleCodeAssistBaseURL = "https://cloudcode-pa.googleapis.com"
)

var chatGPTModels = []string{
	"gpt-5.5",
	"gpt-6.3-astra",
	"gpt-6.2-sol",
	"gpt-6.2-astra",
	"gpt-6.1-terra",
	"gpt-6.1-sol",
	"gpt-6-astra",
	"gpt-6-sol",
	"gpt-6-luna",
	"gpt-5.6-sol",
	"gpt-5.6-terra",
	"gpt-5.6-luna",
}

var geminiCodeAssistModels = []string{
	"gemini-2.5-pro",
	"gemini-3.1-pro-preview",
	"gemini-3-pro-preview",
	"gemini-3-flash-preview",
	"gemini-3-flash",
	"gemini-3.1-flash-lite",
	"gemini-2.5-flash",
}

const anthropicOAuthUnavailable = "O login com a conta do Claude não está disponível: a Anthropic bloqueia o uso da assinatura fora dos apps dela. Use uma chave de API da Anthropic."

const xaiOAuthUnavailable = "O login com a conta do xAI ainda não é suportado. Use uma chave de API da xAI."

var descriptors = []Descriptor{
	recommended(withAPIKey(openAICompat(QGID, "Quebra Galho", "https://api.quebragalho.dev/v1", "muse-spark-1.3-contributor", []string{"QUEBRAGALHO_API_KEY"}, "quebragalho", "quebra-galho"))),
	withAPIKey(openAI("openai", "OpenAI", "https://api.openai.com/v1", "gpt-4.1", []string{"OPENAI_API_KEY"})),
	chatGPT(),
	withOAuthUnavailable(withAPIKey(anthropic("anthropic", "Anthropic", "https://api.anthropic.com", "claude-sonnet-4-5", []string{"ANTHROPIC_API_KEY"}, "claude")), anthropicOAuthUnavailable),
	withOAuth(withAPIKey(google("google", "Google Gemini", "https://generativelanguage.googleapis.com", "gemini-2.5-pro", []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"}, "gemini", "google-gemini")), OAuthMethod{
		Preset:       "gemini",
		Transport:    TransportGoogleCodeAssist,
		BaseURL:      GoogleCodeAssistBaseURL,
		DefaultModel: "gemini-2.5-pro",
		Models:       geminiCodeAssistModels,
	}),
	withAPIKey(openAICompat("openrouter", "OpenRouter", "https://openrouter.ai/api/v1", "openai/gpt-4.1", []string{"OPENROUTER_API_KEY"}, "open-router")),
	withOAuthUnavailable(withAPIKey(openAICompat("xai", "xAI", "https://api.x.ai/v1", "grok-4", []string{"XAI_API_KEY"}, "grok", "x-ai")), xaiOAuthUnavailable),
	withAPIKey(openAICompat("groq", "Groq", "https://api.groq.com/openai/v1", "llama-3.3-70b-versatile", []string{"GROQ_API_KEY"})),
	withAPIKey(openAICompat("deepseek", "DeepSeek", "https://api.deepseek.com/v1", "deepseek-chat", []string{"DEEPSEEK_API_KEY"})),
	withAPIKey(openAICompat("mistral", "Mistral", "https://api.mistral.ai/v1", "mistral-large-latest", []string{"MISTRAL_API_KEY"}, "mistral-ai")),
	customOpenAICompatible(),
}

func All() []Descriptor {
	copied := make([]Descriptor, 0, len(descriptors))
	for _, descriptor := range descriptors {
		copied = append(copied, cloneDescriptor(descriptor))
	}
	return copied
}

func Get(id string) (Descriptor, bool) {
	normalized := NormalizeID(id)
	for _, descriptor := range descriptors {
		if descriptor.ID == normalized {
			return cloneDescriptor(descriptor), true
		}
		for _, alias := range descriptor.Aliases {
			if NormalizeID(alias) == normalized {
				return cloneDescriptor(descriptor), true
			}
		}
	}
	return Descriptor{}, false
}

func Require(id string) (Descriptor, error) {
	normalized := NormalizeID(id)
	descriptor, ok := Get(normalized)
	if !ok {
		return Descriptor{}, fmt.Errorf("%w %q", ErrUnknownProvider, normalized)
	}
	return descriptor, nil
}

func NormalizeID(id string) string {
	var builder strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(id)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			builder.WriteRune(r)
			lastDash = false
		default:
			if builder.Len() > 0 && !lastDash {
				builder.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.Trim(builder.String(), "-")
}
func recommended(descriptor Descriptor) Descriptor {
	descriptor.Recommended = true
	return descriptor
}

func withAPIKey(descriptor Descriptor) Descriptor {
	descriptor.APIKey = true
	return descriptor
}

func withOAuth(descriptor Descriptor, method OAuthMethod) Descriptor {
	descriptor.OAuth = &method
	return descriptor
}

func withOAuthUnavailable(descriptor Descriptor, reason string) Descriptor {
	descriptor.OAuthUnavailable = reason
	return descriptor
}

func chatGPT() Descriptor {
	return withOAuth(Descriptor{
		ID:                  "chatgpt",
		Name:                "ChatGPT (assinatura)",
		Transport:           TransportOpenAICodex,
		DefaultBaseURL:      ChatGPTCodexBaseURL,
		DefaultModel:        "gpt-5.5",
		RequiresAuth:        true,
		SupportedAPIFormats: []APIFormat{APIFormatOpenAIResponses},
		Aliases:             []string{"codex", "chatgpt-codex"},
	}, OAuthMethod{
		Preset:       "chatgpt",
		Transport:    TransportOpenAICodex,
		BaseURL:      ChatGPTCodexBaseURL,
		DefaultModel: "gpt-5.5",
		Models:       chatGPTModels,
	})
}

func customOpenAICompatible() Descriptor {
	descriptor := withAPIKey(openAICompat("custom", "Outro endpoint compatível com OpenAI", "", "", nil, "custom-openai-compatible", "outro"))
	descriptor.CustomBaseURL = true
	return descriptor
}

func openAI(id string, name string, baseURL string, model string, env []string, aliases ...string) Descriptor {
	return Descriptor{
		ID:                  id,
		Name:                name,
		Transport:           TransportOpenAI,
		DefaultBaseURL:      baseURL,
		DefaultModel:        model,
		AuthEnvVars:         env,
		RequiresAuth:        true,
		SupportedAPIFormats: []APIFormat{APIFormatOpenAIChatCompletions},
		Aliases:             aliases,
	}
}

func anthropic(id string, name string, baseURL string, model string, env []string, aliases ...string) Descriptor {
	return Descriptor{
		ID:                  id,
		Name:                name,
		Transport:           TransportAnthropic,
		DefaultBaseURL:      baseURL,
		DefaultModel:        model,
		AuthEnvVars:         env,
		RequiresAuth:        true,
		SupportedAPIFormats: []APIFormat{APIFormatAnthropicMessages},
		Aliases:             aliases,
	}
}

func google(id string, name string, baseURL string, model string, env []string, aliases ...string) Descriptor {
	return Descriptor{
		ID:                  id,
		Name:                name,
		Transport:           TransportGoogle,
		DefaultBaseURL:      baseURL,
		DefaultModel:        model,
		AuthEnvVars:         env,
		RequiresAuth:        true,
		SupportedAPIFormats: []APIFormat{APIFormatGoogleGenerateContent},
		Aliases:             aliases,
	}
}
func openAICompat(id string, name string, baseURL string, model string, env []string, aliases ...string) Descriptor {
	return Descriptor{
		ID:                  id,
		Name:                name,
		Transport:           TransportOpenAICompatible,
		DefaultBaseURL:      baseURL,
		DefaultModel:        model,
		AuthEnvVars:         env,
		RequiresAuth:        len(env) > 0,
		SupportedAPIFormats: []APIFormat{APIFormatOpenAIChatCompletions},
		Aliases:             aliases,
	}
}
func cloneDescriptor(descriptor Descriptor) Descriptor {
	descriptor.AuthEnvVars = append([]string{}, descriptor.AuthEnvVars...)
	descriptor.SupportedAPIFormats = append([]APIFormat{}, descriptor.SupportedAPIFormats...)
	descriptor.Aliases = append([]string{}, descriptor.Aliases...)
	if descriptor.CustomHeaders != nil {
		descriptor.CustomHeaders = copyStringMap(descriptor.CustomHeaders)
	}
	if descriptor.OAuth != nil {
		method := *descriptor.OAuth
		method.Models = append([]string{}, method.Models...)
		descriptor.OAuth = &method
	}
	return descriptor
}

func copyStringMap(values map[string]string) map[string]string {
	if values == nil {
		return nil
	}
	copied := make(map[string]string, len(values))
	for key, value := range values {
		copied[key] = value
	}
	return copied
}
