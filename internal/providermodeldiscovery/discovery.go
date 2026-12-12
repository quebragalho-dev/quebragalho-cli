package providermodeldiscovery

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/envstr"
	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodelcatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/providerio"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
)

type Model struct {
	APIModel               *qgaccount.ModelInfo
	ID                     string
	Description            string
	ContextWindow          int
	ToolCall               bool
	Reasoning              bool
	ReasoningEfforts       []string
	DefaultReasoningEffort string
	InputModalities        []string
	OutputModalities       []string
	InputCost              float64
	OutputCost             float64
	Tags                   []string
	Source                 string
}

const (
	anthropicVersion     = "2023-06-01"
	anthropicModelsLimit = "1000"
	googleModelsPageSize = "1000"
)

type Options struct {
	HTTPClient    *http.Client
	UserAgent     string
	OAuthResolver providerio.TokenResolver
}

func DiscoverCatalog(ctx context.Context, provider providercatalog.Descriptor, profile config.ProviderProfile, options Options) ([]Model, error) {
	if catalogOAuthProfile(provider, profile) {
		return modelsFromCatalog(providermodelcatalog.OAuthModels(provider)), nil
	}
	var liveErr error
	if modelDiscoveryAllowed(profile) && (!provider.RequiresAuth ||
		discoveryHasCredential(profile) || options.OAuthResolver != nil) {
		var liveModels []Model
		liveModels, liveErr = Discover(ctx, profile, options)
		if liveErr == nil {
			usable := make([]Model, 0, len(liveModels))
			for _, model := range liveModels {
				if liveModelUsable(provider, model) {
					usable = append(usable, model)
				}
			}
			if len(usable) > 0 {
				return usable, nil
			}
		}
	}
	if curated := modelsFromCatalog(providermodelcatalog.Models(provider)); len(curated) > 0 {
		return curated, nil
	}
	if liveErr != nil {
		return nil, liveErr
	}
	return nil, fmt.Errorf("no provider models discovered")
}

func liveModelUsable(provider providercatalog.Descriptor, model Model) bool {
	if model.ID == "" || providermodelcatalog.IsKnownNonCodingModelID(model.ID) {
		return false
	}
	if provider.ID == providercatalog.QGID {
		return model.APIModel == nil || model.APIModel.ConversationUsable()
	}
	if model.APIModel != nil && (model.APIModel.IsImageModel() || model.APIModel.IsVideoModel()) {
		return false
	}
	if provider.ID == "" || provider.CustomBaseURL || provider.Local {
		return true
	}
	return model.ToolCall || model.Reasoning || providermodelcatalog.LooksLikeCodingModelID(model.ID)
}

func catalogOAuthProfile(provider providercatalog.Descriptor, profile config.ProviderProfile) bool {
	if provider.OAuth == nil {
		return false
	}
	return !provider.APIKey || profile.UsesOAuth() || config.ProviderKindForTransport(provider.OAuth.Transport) == discoveryProviderKind(profile)
}

func discoveryHasCredential(profile config.ProviderProfile) bool {
	return strings.TrimSpace(profile.APIKey) != "" || strings.TrimSpace(profile.AuthHeaderValue) != ""
}

func Discover(ctx context.Context, profile config.ProviderProfile, options Options) ([]Model, error) {
	if models, ok := staticOAuthModels(profile); ok {
		return models, nil
	}
	switch discoveryProviderKind(profile) {
	case config.ProviderKindOpenAI, config.ProviderKindOpenAICompatible:
		return discoverOpenAIModels(ctx, profile, options)
	case config.ProviderKindAnthropic, config.ProviderKindAnthropicCompat:
		return discoverAnthropicModels(ctx, profile, options)
	case config.ProviderKindGoogle:
		return discoverGoogleModels(ctx, profile, options)
	default:
		return nil, fmt.Errorf("provider %s does not expose model discovery", displayProviderName(profile))
	}
}

func staticOAuthModels(profile config.ProviderProfile) ([]Model, bool) {
	kind := discoveryProviderKind(profile)
	if !profile.UsesOAuth() && kind != config.ProviderKindOpenAICodex && kind != config.ProviderKindGoogleCodeAssist {
		return nil, false
	}
	descriptor, ok := providercatalog.Get(profile.CatalogID)
	if !ok || descriptor.OAuth == nil {
		descriptor, ok = oauthDescriptorForKind(kind)
	}
	if !ok {
		return nil, false
	}
	models := modelsFromCatalog(providermodelcatalog.OAuthModels(descriptor))
	return models, len(models) > 0
}

func oauthDescriptorForKind(kind config.ProviderKind) (providercatalog.Descriptor, bool) {
	if kind == "" {
		return providercatalog.Descriptor{}, false
	}
	for _, descriptor := range providercatalog.All() {
		if descriptor.OAuth != nil && config.ProviderKindForTransport(descriptor.OAuth.Transport) == kind {
			return descriptor, true
		}
	}
	return providercatalog.Descriptor{}, false
}

func discoverOpenAIModels(ctx context.Context, profile config.ProviderProfile, options Options) ([]Model, error) {
	endpoint, err := modelsEndpoint(profile.BaseURL)
	if err != nil {
		return nil, err
	}
	return fetchProviderModels(ctx, endpoint, profile, options, providerio.AuthHeaders{
		APIKey:            profile.APIKey,
		DefaultAuthHeader: "Authorization",
		DefaultAuthScheme: "Bearer",
		AuthHeader:        profile.AuthHeader,
		AuthScheme:        profile.AuthScheme,
		AuthHeaderValue:   profile.AuthHeaderValue,
		CustomHeaders:     providerio.CopyHeaders(profile.CustomHeaders),
	}, nil, parseModelsResponse)
}

func discoverAnthropicModels(ctx context.Context, profile config.ProviderProfile, options Options) ([]Model, error) {
	endpoint, err := versionedModelsEndpoint(profile.BaseURL, "v1", "limit", anthropicModelsLimit)
	if err != nil {
		return nil, err
	}
	return fetchProviderModels(ctx, endpoint, profile, options, providerio.AuthHeaders{
		APIKey:            profile.APIKey,
		DefaultAuthHeader: "x-api-key",
		AuthHeader:        profile.AuthHeader,
		AuthScheme:        profile.AuthScheme,
		AuthHeaderValue:   profile.AuthHeaderValue,
		CustomHeaders:     providerio.CopyHeaders(profile.CustomHeaders),
	}, func(request *http.Request) {
		request.Header.Set("anthropic-version", anthropicVersion)
	}, parseAnthropicModelsResponse)
}

func discoverGoogleModels(ctx context.Context, profile config.ProviderProfile, options Options) ([]Model, error) {
	endpoint, err := versionedModelsEndpoint(profile.BaseURL, "v1beta", "pageSize", googleModelsPageSize)
	if err != nil {
		return nil, err
	}
	return fetchProviderModels(ctx, endpoint, profile, options, providerio.AuthHeaders{
		APIKey:            profile.APIKey,
		DefaultAuthHeader: "x-goog-api-key",
		AuthHeader:        profile.AuthHeader,
		AuthScheme:        profile.AuthScheme,
		AuthHeaderValue:   profile.AuthHeaderValue,
		CustomHeaders:     providerio.CopyHeaders(profile.CustomHeaders),
	}, nil, parseGoogleModelsResponse)
}

func fetchProviderModels(ctx context.Context, endpoint string, profile config.ProviderProfile, options Options, auth providerio.AuthHeaders, configure func(*http.Request), parse func([]byte) ([]Model, error)) ([]Model, error) {
	client := options.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	response, err := providerio.SendWithAuthRetry(ctx, client, http.MethodGet, endpoint, nil, auth, options.OAuthResolver, func(request *http.Request) {
		request.Header.Set("Accept", "application/json")
		if configure != nil {
			configure(request)
		}
	}, 1)
	if err != nil {
		return nil, redactDiscoveryError(err, profile)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return nil, redactDiscoveryError(err, profile)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, redactDiscoveryError(fmt.Errorf("models endpoint returned %s: %s", response.Status, strings.TrimSpace(string(body))), profile)
	}

	models, err := parse(body)
	if err != nil {
		return nil, redactDiscoveryError(err, profile)
	}
	return models, nil
}

func modelDiscoveryAllowed(profile config.ProviderProfile) bool {
	switch discoveryProviderKind(profile) {
	case config.ProviderKindOpenAI, config.ProviderKindOpenAICompatible, config.ProviderKindAnthropic, config.ProviderKindAnthropicCompat, config.ProviderKindGoogle:
		return true
	default:
		return false
	}
}

func discoveryProviderKind(profile config.ProviderProfile) config.ProviderKind {
	kind := config.ProviderKind(strings.TrimSpace(strings.ToLower(string(profile.ProviderKind))))
	if kind == "" {
		kind = config.ProviderKind(strings.TrimSpace(strings.ToLower(profile.Provider)))
	}
	return kind
}

func modelsEndpoint(baseURL string) (string, error) {
	parsed, err := parseDiscoveryBaseURL(baseURL)
	if err != nil {
		return "", err
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/models"
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}

func versionedModelsEndpoint(baseURL string, version string, pageParam string, pageSize string) (string, error) {
	parsed, err := parseDiscoveryBaseURL(baseURL)
	if err != nil {
		return "", err
	}
	path := strings.TrimRight(parsed.Path, "/")
	if !versionPathSegment(path[strings.LastIndex(path, "/")+1:]) {
		path += "/" + version
	}
	parsed.Path = path + "/models"
	parsed.RawQuery = url.Values{pageParam: {pageSize}}.Encode()
	parsed.Fragment = ""
	return parsed.String(), nil
}

func versionPathSegment(segment string) bool {
	segment = strings.ToLower(segment)
	return len(segment) > 1 && segment[0] == 'v' && segment[1] >= '0' && segment[1] <= '9'
}

func parseDiscoveryBaseURL(baseURL string) (*url.URL, error) {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return nil, fmt.Errorf("provider base URL is required for model discovery")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, fmt.Errorf("invalid provider base URL %q", baseURL)
	}
	return parsed, nil
}

func parseAnthropicModelsResponse(body []byte) ([]Model, error) {
	var payload struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode models response: %w", err)
	}
	models := make([]Model, 0, len(payload.Data))
	seen := map[string]bool{}
	for _, item := range payload.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		models = append(models, Model{ID: id, Description: strings.TrimSpace(item.DisplayName), Source: "live"})
	}
	return sortedLiveModels(models)
}

func parseGoogleModelsResponse(body []byte) ([]Model, error) {
	var payload struct {
		Models []struct {
			Name                       string   `json:"name"`
			DisplayName                string   `json:"displayName"`
			InputTokenLimit            int      `json:"inputTokenLimit"`
			SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
			Thinking                   bool     `json:"thinking"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode models response: %w", err)
	}
	models := make([]Model, 0, len(payload.Models))
	seen := map[string]bool{}
	for _, item := range payload.Models {
		id := strings.TrimPrefix(strings.TrimSpace(item.Name), "models/")
		if id == "" || seen[id] {
			continue
		}
		if len(item.SupportedGenerationMethods) > 0 && !discoveryContainsFold(item.SupportedGenerationMethods, "generateContent") {
			continue
		}
		seen[id] = true
		models = append(models, Model{
			ID:            id,
			Description:   strings.TrimSpace(item.DisplayName),
			ContextWindow: item.InputTokenLimit,
			Reasoning:     item.Thinking,
			Source:        "live",
		})
	}
	return sortedLiveModels(models)
}

func sortedLiveModels(models []Model) ([]Model, error) {
	if len(models) == 0 {
		return nil, fmt.Errorf("models endpoint returned no model ids")
	}
	sort.SliceStable(models, func(i, j int) bool {
		return models[i].ID < models[j].ID
	})
	return models, nil
}

func displayProviderName(profile config.ProviderProfile) string {
	for _, value := range []string{profile.Name, profile.CatalogID, string(profile.ProviderKind), profile.Provider} {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return "provider"
}

type modelsResponseItem struct {
	ID                 string   `json:"id"`
	Slug               string   `json:"slug"`
	DisplayName        string   `json:"display_name"`
	Name               string   `json:"name"`
	Description        string   `json:"description"`
	Visibility         string   `json:"visibility"`
	ContextWindow      int      `json:"context_window"`
	ContextWindowAlt   int      `json:"contextWindow"`
	ContextLength      int      `json:"context_length"`
	MaxContextLength   int      `json:"max_context_length"`
	Free               bool     `json:"free"`
	IsFree             bool     `json:"is_free"`
	ToolCall           bool     `json:"tool_call"`
	ToolCallCamel      bool     `json:"toolCall"`
	Tools              bool     `json:"tools"`
	Reasoning          bool     `json:"reasoning"`
	ReasoningEfforts   []string `json:"reasoning_efforts"`
	DefaultReasoning   string   `json:"default_reasoning_level"`
	SupportedReasoning []struct {
		Effort string `json:"effort"`
	} `json:"supported_reasoning_levels"`
	SupportedParameters []string `json:"supported_parameters"`
}

type modelsResponse struct {
	Data   []modelsResponseItem `json:"data"`
	Models []modelsResponseItem `json:"models"`
}

func parseModelsResponse(body []byte) ([]Model, error) {
	var payload modelsResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode models response: %w", err)
	}
	seen := map[string]bool{}
	items := payload.Data
	if len(items) == 0 {
		items = payload.Models
	}
	var apiPayload struct {
		Data   []json.RawMessage `json:"data"`
		Models []json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(body, &apiPayload); err != nil {
		return nil, fmt.Errorf("decode QG model metadata: %w", err)
	}
	apiModels := apiPayload.Data
	if len(apiModels) == 0 {
		apiModels = apiPayload.Models
	}
	models := make([]Model, 0, len(items))
	for index, item := range items {
		id := envstr.FirstNonEmpty(item.ID, item.Slug)
		if id == "" || seen[id] {
			continue
		}
		if visibility := strings.ToLower(strings.TrimSpace(item.Visibility)); visibility != "" && visibility != "list" {
			continue
		}
		seen[id] = true
		description := envstr.FirstNonEmpty(
			item.DisplayName,
			item.Name,
			item.Description,
		)
		if (item.Free || item.IsFree || strings.HasSuffix(strings.ToLower(id), ":free")) &&
			description != "" &&
			!strings.Contains(strings.ToLower(description), "free") {
			description = description + " (free)"
		}
		contextWindow := firstPositiveDiscovery(
			item.ContextWindow,
			item.ContextWindowAlt,
			item.ContextLength,
			item.MaxContextLength,
		)
		toolCall := item.ToolCall || item.ToolCallCamel || item.Tools ||
			discoveryContainsFold(item.SupportedParameters, "tools")
		reasoning := item.Reasoning ||
			discoveryContainsFold(item.SupportedParameters, "reasoning") ||
			discoveryContainsFold(item.SupportedParameters, "reasoning_effort") ||
			discoveryContainsFold(item.SupportedParameters, "include_reasoning")
		efforts := reasoningEfforts(item)
		var inputModalities []string
		var info *qgaccount.ModelInfo
		decoded := new(qgaccount.ModelInfo)
		if json.Unmarshal(apiModels[index], decoded) == nil {
			decoded.ID = id
			info = decoded
			inputModalities = append([]string{}, decoded.InputModalities...)
			reasoning = reasoning || decoded.Capabilities.Reasoning
			toolCall = toolCall || decoded.Capabilities.Tools
		}
		models = append(models, Model{
			APIModel:               info,
			ID:                     id,
			Description:            description,
			ContextWindow:          contextWindow,
			ToolCall:               toolCall,
			Reasoning:              reasoning || len(efforts) > 0,
			ReasoningEfforts:       efforts,
			DefaultReasoningEffort: strings.TrimSpace(item.DefaultReasoning),
			InputModalities:        inputModalities,
			Source:                 "live",
		})
	}
	sort.SliceStable(models, func(i, j int) bool {
		return models[i].ID < models[j].ID
	})
	if len(models) == 0 {
		return nil, fmt.Errorf("models endpoint returned no model ids")
	}
	return models, nil
}

func SupportsVision(registry modelregistry.Registry, modelID string, models []Model) bool {
	target := strings.TrimSpace(modelID)
	for _, model := range models {
		if strings.EqualFold(strings.TrimSpace(model.ID), target) {
			return modelregistry.SupportsVisionWithEvidence(registry, modelID, VisionEvidence(model))
		}
	}
	return modelregistry.SupportsVision(registry, modelID)
}

func VisionEvidence(model Model) modelregistry.VisionEvidence {
	evidence := modelregistry.VisionEvidence{
		InputModalities: append([]string{}, model.InputModalities...),
	}
	if model.APIModel == nil {
		return evidence
	}
	if len(evidence.InputModalities) == 0 {
		evidence.InputModalities = append([]string{}, model.APIModel.InputModalities...)
	}
	if model.APIModel.Capabilities.VisionSet || model.APIModel.Capabilities.Vision {
		vision := model.APIModel.Capabilities.Vision
		evidence.Vision = &vision
	}
	return evidence
}

func reasoningEfforts(item modelsResponseItem) []string {
	efforts := append([]string{}, item.ReasoningEfforts...)
	for _, level := range item.SupportedReasoning {
		efforts = append(efforts, level.Effort)
	}
	seen := map[string]bool{}
	result := make([]string, 0, len(efforts))
	for _, effort := range efforts {
		effort = strings.ToLower(strings.TrimSpace(effort))
		if effort == "" || seen[effort] {
			continue
		}
		seen[effort] = true
		result = append(result, effort)
	}
	return result
}

func modelsFromCatalog(models []providermodelcatalog.Model) []Model {
	result := make([]Model, 0, len(models))
	for _, model := range models {
		result = append(result, Model{
			ID:                     model.ID,
			Description:            model.Description,
			ContextWindow:          model.ContextWindow,
			ToolCall:               model.ToolCall,
			Reasoning:              model.Reasoning,
			ReasoningEfforts:       append([]string{}, model.ReasoningEfforts...),
			DefaultReasoningEffort: model.DefaultReasoningEffort,
			InputModalities:        append([]string{}, model.InputModalities...),
			OutputModalities:       append([]string{}, model.OutputModalities...),
			InputCost:              model.InputCost,
			OutputCost:             model.OutputCost,
			Tags:                   append([]string{}, model.Tags...),
			Source:                 model.Source,
		})
	}
	return result
}

func discoveryContainsFold(values []string, want string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), want) {
			return true
		}
	}
	return false
}

func firstPositiveDiscovery(values ...int) int {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

func redactDiscoveryError(err error, profile config.ProviderProfile) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s", redaction.RedactString(err.Error(), redaction.Options{ExtraSecretValues: []string{
		profile.APIKey,
		profile.AuthHeaderValue,
	}}))
}
