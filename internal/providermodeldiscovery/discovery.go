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

type Options struct {
	HTTPClient *http.Client
	UserAgent  string
}

func DiscoverCatalog(ctx context.Context, provider providercatalog.Descriptor, profile config.ProviderProfile, options Options) ([]Model, error) {
	var liveErr error
	if modelDiscoveryAllowed(profile) && (!provider.RequiresAuth ||
		discoveryHasCredential(profile)) {
		var liveModels []Model
		liveModels, liveErr = Discover(ctx, profile, options)
		if liveErr == nil {
			usable := make([]Model, 0, len(liveModels))
			for _, model := range liveModels {
				if model.ID == "" || providermodelcatalog.IsKnownNonCodingModelID(model.ID) {
					continue
				}
				if model.APIModel != nil && !model.APIModel.ConversationUsable() {
					continue
				}
				usable = append(usable, model)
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

func discoveryHasCredential(profile config.ProviderProfile) bool {
	return strings.TrimSpace(profile.APIKey) != "" || strings.TrimSpace(profile.AuthHeaderValue) != ""
}

func Discover(ctx context.Context, profile config.ProviderProfile, options Options) ([]Model, error) {
	switch discoveryProviderKind(profile) {
	case config.ProviderKindOpenAI, config.ProviderKindOpenAICompatible:
		return discoverOpenAIModels(ctx, profile, options)
	default:
		return nil, fmt.Errorf("qg: single provider only supports OpenAI-compatible discovery (got %q)", discoveryProviderKind(profile))
	}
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
	}, nil)
}

func fetchProviderModels(ctx context.Context, endpoint string, profile config.ProviderProfile, options Options, auth providerio.AuthHeaders, configure func(*http.Request)) ([]Model, error) {
	client := options.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	response, err := providerio.SendWithRetry(ctx, client, http.MethodGet, endpoint, nil, func(request *http.Request) {
		request.Header.Set("Accept", "application/json")
		if configure != nil {
			configure(request)
		}
		providerio.ApplyAuthHeaders(request, auth)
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

	models, err := parseModelsResponse(body)
	if err != nil {
		return nil, redactDiscoveryError(err, profile)
	}
	return models, nil
}

func modelDiscoveryAllowed(profile config.ProviderProfile) bool {
	switch discoveryProviderKind(profile) {
	case config.ProviderKindOpenAI, config.ProviderKindOpenAICompatible:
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
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return "", fmt.Errorf("provider base URL is required for model discovery")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("invalid provider base URL %q", baseURL)
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/models"
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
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
