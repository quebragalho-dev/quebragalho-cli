package providers

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/anthropic"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/codeassist"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/gemini"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/openai"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/providerio"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

type Options struct {
	UserAgent     string
	HTTPClient    *http.Client
	ModelRegistry *modelregistry.Registry
	OAuthResolver providerio.TokenResolver
	OAuthAccount  string
}

const QGConversationIDHeader = "X-QG-Conversation-ID"

func New(profile config.ProviderProfile, options Options) (qgruntime.Provider, error) {
	resolved, err := resolveProfile(profile, options)
	if err != nil {
		return nil, err
	}
	switch resolved.providerKind {
	case config.ProviderKindOpenAI, config.ProviderKindOpenAICompatible:
		return openai.New(openai.Options{
			APIKey:                profile.APIKey,
			BaseURL:               resolved.baseURL,
			Model:                 resolved.apiModel,
			AuthHeader:            profile.AuthHeader,
			AuthScheme:            profile.AuthScheme,
			AuthHeaderValue:       profile.AuthHeaderValue,
			CustomHeaders:         providerio.CopyHeaders(profile.CustomHeaders),
			MaxTokens:             resolved.maxOutputTokens,
			HTTPClient:            options.HTTPClient,
			UserAgent:             options.UserAgent,
			ParseThinkTags:        parseThinkTagsForProfile(profile, resolved),
			DisablePromptCacheKey: resolved.providerKind == config.ProviderKindOpenAICompatible && !isQGEndpoint(resolved.baseURL),
			SessionHeader:         conversationHeader(resolved.baseURL),
			OAuthResolver:         options.OAuthResolver,
			AuthHint:              resolved.authHint(),
		})
	case config.ProviderKindAnthropic, config.ProviderKindAnthropicCompat:
		return anthropic.New(anthropic.Options{
			APIKey:          profile.APIKey,
			BaseURL:         resolved.baseURL,
			Model:           resolved.apiModel,
			AuthHeader:      profile.AuthHeader,
			AuthScheme:      profile.AuthScheme,
			AuthHeaderValue: profile.AuthHeaderValue,
			CustomHeaders:   providerio.CopyHeaders(profile.CustomHeaders),
			MaxTokens:       resolved.maxOutputTokens,
			HTTPClient:      options.HTTPClient,
			UserAgent:       options.UserAgent,
			OAuthResolver:   options.OAuthResolver,
			SessionHeader:   conversationHeader(resolved.baseURL),
			AuthHint:        resolved.authHint(),
		})
	case config.ProviderKindGoogle:
		return gemini.New(gemini.Options{
			APIKey:          profile.APIKey,
			BaseURL:         resolved.baseURL,
			Model:           resolved.apiModel,
			AuthHeader:      profile.AuthHeader,
			AuthScheme:      profile.AuthScheme,
			AuthHeaderValue: profile.AuthHeaderValue,
			CustomHeaders:   providerio.CopyHeaders(profile.CustomHeaders),
			MaxTokens:       resolved.maxOutputTokens,
			HTTPClient:      options.HTTPClient,
			UserAgent:       options.UserAgent,
			OAuthResolver:   options.OAuthResolver,
			AuthHint:        resolved.authHint(),
		})
	case config.ProviderKindOpenAICodex:
		return openai.NewCodexProvider(openai.CodexOptions{
			Options: openai.Options{
				APIKey:          profile.APIKey,
				BaseURL:         resolved.baseURL,
				Model:           resolved.apiModel,
				AuthHeader:      profile.AuthHeader,
				AuthScheme:      profile.AuthScheme,
				AuthHeaderValue: profile.AuthHeaderValue,
				CustomHeaders:   providerio.CopyHeaders(profile.CustomHeaders),
				HTTPClient:      options.HTTPClient,
				UserAgent:       options.UserAgent,
				OAuthResolver:   options.OAuthResolver,
			},
			AccountID: options.OAuthAccount,
		})
	case config.ProviderKindGoogleCodeAssist:
		return codeassist.New(codeassist.Options{
			BaseURL:       resolved.baseURL,
			Model:         resolved.apiModel,
			MaxTokens:     resolved.maxOutputTokens,
			CustomHeaders: providerio.CopyHeaders(profile.CustomHeaders),
			HTTPClient:    options.HTTPClient,
			UserAgent:     options.UserAgent,
			OAuthResolver: options.OAuthResolver,
		})
	default:
		return nil, fmt.Errorf("unsupported provider kind %q", resolved.providerKind)
	}
}

func isQGEndpoint(baseURL string) bool {
	descriptor, ok := providercatalog.Get(providercatalog.QGID)
	if !ok {
		return false
	}
	return config.SameBaseURL(baseURL, descriptor.DefaultBaseURL)
}

func conversationHeader(baseURL string) string {
	if !isQGEndpoint(baseURL) {
		return ""
	}
	return QGConversationIDHeader
}

func resolveCapabilities(profile config.ProviderProfile, options Options) (qgruntime.ProviderCapabilities, error) {
	resolved, err := resolveProfile(profile, options)
	if err != nil {
		return qgruntime.ProviderCapabilities{}, err
	}
	caps := qgruntime.ProviderCapabilities{
		Model:           resolved.apiModel,
		MaxOutputTokens: resolved.maxOutputTokens,
	}
	if !resolved.qg {
		return caps, nil
	}
	registry, err := defaultRegistry(options.ModelRegistry)
	if err != nil {
		return qgruntime.ProviderCapabilities{}, err
	}
	if entry, ok := registry.Get(strings.TrimSpace(profile.Model)); ok {
		caps.ContextWindow = entry.ContextLimits.ContextWindow
		caps.SupportsVision = entry.Supports(modelregistry.ModelCapabilityVision)
		caps.SupportsReasoning = entry.Supports(modelregistry.ModelCapabilityReasoning)
		caps.SupportsPromptCache = entry.Supports(modelregistry.ModelCapabilityPromptCache)
		for _, effort := range registry.ReasoningEfforts(entry.ID) {
			caps.ReasoningEfforts = append(caps.ReasoningEfforts, string(effort))
		}
	}
	return caps, nil
}

func parseThinkTagsForProfile(profile config.ProviderProfile, resolved resolvedProfile) bool {
	if profile.ParseThinkTags != nil {
		return *profile.ParseThinkTags
	}
	if resolved.providerKind != config.ProviderKindOpenAICompatible {
		return false
	}
	return modelMayEmitThinkTags(resolved.apiModel)
}

func modelMayEmitThinkTags(model string) bool {
	model = strings.ToLower(strings.TrimSpace(model))
	for _, marker := range []string{
		"deepseek-r1",
		"deepseek-reasoner",
		"gpt-oss",
		"glm-z1",
		"kimi-k2-thinking",
		"magistral",
		"minimax-m2",
		"minimax-m3",
		"nemotron",
		"qwen3",
		"qwq",
		"reasoner",
		"reasoning",
		"thinking",
	} {
		if strings.Contains(model, marker) {
			return true
		}
	}
	return false
}

type resolvedProfile struct {
	providerKind    config.ProviderKind
	apiModel        string
	baseURL         string
	maxOutputTokens int
	qg              bool
}

func (resolved resolvedProfile) authHint() string {
	if resolved.qg {
		return ""
	}
	return providerio.APIKeyAuthHint
}

type RuntimeMetadata struct {
	ProviderKind config.ProviderKind
	APIModel     string
}

func ResolveRuntimeMetadata(profile config.ProviderProfile, options Options) (RuntimeMetadata, error) {
	resolved, err := resolveProfile(profile, options)
	if err != nil {
		return RuntimeMetadata{}, err
	}
	return RuntimeMetadata{
		ProviderKind: resolved.providerKind,
		APIModel:     resolved.apiModel,
	}, nil
}

func resolveProfile(profile config.ProviderProfile, options Options) (resolvedProfile, error) {
	model := strings.TrimSpace(profile.Model)
	if model == "" {
		return resolvedProfile{}, fmt.Errorf("provider %s requires model", profile.Name)
	}
	descriptor, hasDescriptor := providercatalog.Get(profile.CatalogID)
	var oauthMethod *providercatalog.OAuthMethod
	if hasDescriptor && profile.UsesOAuth() {
		oauthMethod = descriptor.OAuth
	}

	providerKind, explicitProvider := explicitProviderKind(profile)
	if !explicitProvider {
		switch {
		case oauthMethod != nil:
			providerKind = config.ProviderKindForTransport(oauthMethod.Transport)
		case hasDescriptor:
			providerKind = config.ProviderKindForTransport(descriptor.Transport)
		}
		explicitProvider = providerKind != ""
	}

	baseURL := strings.TrimSpace(profile.BaseURL)
	if baseURL == "" && oauthMethod != nil {
		baseURL = strings.TrimSpace(oauthMethod.BaseURL)
	}
	if baseURL == "" && hasDescriptor {
		baseURL = strings.TrimSpace(descriptor.DefaultBaseURL)
	}
	if baseURL == "" {
		baseURL = defaultBaseURL(providerKind)
	}

	qg := (hasDescriptor && descriptor.ID == providercatalog.QGID) || isQGEndpoint(baseURL)
	if qg {
		registry, err := defaultRegistry(options.ModelRegistry)
		if err != nil {
			return resolvedProfile{}, err
		}
		if entry, ok := registry.Get(model); ok {
			modelProvider := configKind(entry.Provider)
			if !explicitProvider {
				providerKind = modelProvider
			}
			if providerKind == config.ProviderKindOpenAICompatible {
				if !entry.AllowsProvider(modelregistry.ProviderOpenAICompatible) {
					return resolvedProfile{}, fmt.Errorf("qg model %s belongs to %s, not %s", entry.ID, entry.Provider, modelregistry.ProviderOpenAICompatible)
				}
			} else if providerKind == config.ProviderKindAnthropicCompat {
				if !entry.AllowsProvider(modelregistry.ProviderAnthropic) {
					return resolvedProfile{}, fmt.Errorf("qg model %s belongs to %s, not %s", entry.ID, entry.Provider, providerKind)
				}
			} else if providerKind != modelProvider {
				return resolvedProfile{}, fmt.Errorf("qg model %s belongs to %s, not %s", entry.ID, entry.Provider, providerKind)
			}
			return resolvedProfile{
				providerKind:    providerKind,
				apiModel:        entry.APIModel,
				baseURL:         baseURL,
				maxOutputTokens: entry.ContextLimits.MaxOutputTokens,
				qg:              true,
			}, nil
		}
	}

	if providerKind == "" {
		providerKind = config.ProviderKindOpenAICompatible
	}
	return resolvedProfile{
		providerKind: providerKind,
		apiModel:     model,
		baseURL:      baseURL,
		qg:           qg,
	}, nil
}

func defaultBaseURL(kind config.ProviderKind) string {
	switch kind {
	case config.ProviderKindOpenAI:
		return config.OpenAIBaseURL
	case config.ProviderKindAnthropic, config.ProviderKindAnthropicCompat:
		return config.AnthropicBaseURL
	case config.ProviderKindGoogle:
		return config.GoogleBaseURL
	case config.ProviderKindOpenAICodex:
		return providercatalog.ChatGPTCodexBaseURL
	case config.ProviderKindGoogleCodeAssist:
		return providercatalog.GoogleCodeAssistBaseURL
	default:
		return config.QGBaseURL
	}
}

func explicitProviderKind(profile config.ProviderProfile) (config.ProviderKind, bool) {
	providerKind := config.ProviderKind(strings.TrimSpace(strings.ToLower(string(profile.ProviderKind))))
	if providerKind != "" {
		return providerKind, true
	}
	provider := strings.TrimSpace(strings.ToLower(profile.Provider))
	if provider != "" {
		return config.ProviderKind(provider), true
	}
	return "", false
}

func configKind(provider modelregistry.ProviderKind) config.ProviderKind {
	if provider == modelregistry.ProviderQG {
		return config.ProviderKindOpenAICompatible
	}
	return config.ProviderKind(provider)
}

func defaultRegistry(registry *modelregistry.Registry) (modelregistry.Registry, error) {
	if registry != nil {
		return *registry, nil
	}
	return modelregistry.DefaultRegistry()
}
