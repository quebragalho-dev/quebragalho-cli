package gemini

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/providerio"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

const DefaultBaseURL = "https://generativelanguage.googleapis.com"

func thinkingBudgetForEffort(effort string) int {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "minimal":
		return 1024
	case "low":
		return 4096
	case "medium":
		return 8192
	case "high":
		return 24576
	default:
		return 0
	}
}

type Options struct {
	APIKey            string
	BaseURL           string
	Model             string
	MaxTokens         int
	AuthHeader        string
	AuthScheme        string
	AuthHeaderValue   string
	CustomHeaders     map[string]string
	HTTPClient        *http.Client
	UserAgent         string
	OAuthResolver     providerio.TokenResolver
	StreamIdleTimeout time.Duration
	AuthHint          string
}

type Provider struct {
	apiKey            string
	baseURL           string
	model             string
	maxTokens         int
	authHeader        string
	authScheme        string
	authHeaderValue   string
	customHeaders     map[string]string
	httpClient        *http.Client
	userAgent         string
	oauthResolver     providerio.TokenResolver
	streamIdleTimeout time.Duration
	authHint          string
}

func New(options Options) (*Provider, error) {
	model := NormalizeModel(options.Model)
	if model == "" {
		return nil, errors.New("gemini provider requires a model")
	}
	if options.MaxTokens < 0 {
		return nil, errors.New("qg Gemini provider maxTokens must be a positive integer")
	}
	baseURL, err := providerio.NormalizeBaseURL(options.BaseURL, DefaultBaseURL, "Gemini")
	if err != nil {
		return nil, err
	}
	return &Provider{
		apiKey:            options.APIKey,
		baseURL:           baseURL,
		model:             model,
		maxTokens:         options.MaxTokens,
		authHeader:        strings.TrimSpace(options.AuthHeader),
		authScheme:        strings.TrimSpace(options.AuthScheme),
		authHeaderValue:   strings.TrimSpace(options.AuthHeaderValue),
		customHeaders:     providerio.CopyHeaders(options.CustomHeaders),
		httpClient:        providerio.HTTPClient(options.HTTPClient),
		userAgent:         options.UserAgent,
		oauthResolver:     options.OAuthResolver,
		streamIdleTimeout: providerio.ResolveStreamIdleTimeout(options.StreamIdleTimeout),
		authHint:          options.AuthHint,
	}, nil
}

func (provider *Provider) StreamCompletion(
	ctx context.Context,
	request qgruntime.CompletionRequest,
) (<-chan qgruntime.StreamEvent, error) {
	mapped, err := NewRequest(request, provider.maxTokens)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(mapped)
	if err != nil {
		return nil, fmt.Errorf("encode Gemini request: %w", err)
	}

	events := make(chan qgruntime.StreamEvent, 16)
	go func() {
		defer close(events)
		provider.streamer().Run(ctx, body, events)
	}()
	return events, nil
}

func (provider *Provider) streamer() Stream {
	return Stream{
		HTTPClient: provider.httpClient,
		URL:        provider.streamURL(),
		Auth: providerio.AuthHeaders{
			APIKey:            provider.apiKey,
			DefaultAuthHeader: "x-goog-api-key",
			AuthHeader:        provider.authHeader,
			AuthScheme:        provider.authScheme,
			AuthHeaderValue:   provider.authHeaderValue,
			CustomHeaders:     provider.customHeaders,
		},
		Resolver: provider.oauthResolver,
		SetHeaders: func(request *http.Request) {
			request.Header.Set("Content-Type", "application/json")
			if provider.userAgent != "" {
				request.Header.Set("User-Agent", provider.userAgent)
			}
		},
		IdleTimeout: provider.streamIdleTimeout,
		Classify:    provider.classifiedError,
		Redact:      provider.redact,
	}
}

type Request struct {
	SystemInstruction *geminiContent    `json:"systemInstruction,omitempty"`
	Contents          []geminiContent   `json:"contents"`
	GenerationConfig  generationConfig  `json:"generationConfig"`
	Tools             []geminiToolGroup `json:"tools,omitempty"`
}

func NewRequest(request qgruntime.CompletionRequest, maxTokens int) (Request, error) {
	systemInstruction, contents, err := mapMessages(request.Messages)
	if err != nil {
		return Request{}, err
	}
	if len(contents) == 0 {
		return Request{}, errors.New("qg Gemini provider requires at least one non-system message")
	}

	mapped := Request{
		SystemInstruction: systemInstruction,
		Contents:          contents,
		GenerationConfig:  generationConfig{MaxOutputTokens: maxTokens},
	}
	if budget := thinkingBudgetForEffort(request.ReasoningEffort); budget > 0 {
		mapped.GenerationConfig.ThinkingConfig = &thinkingConfig{ThinkingBudget: budget}
	}
	if len(request.Tools) > 0 {
		declarations := make([]geminiFunctionDeclaration, 0, len(request.Tools))
		for _, tool := range request.Tools {
			declarations = append(declarations, geminiFunctionDeclaration{
				Name:        tool.Name,
				Description: tool.Description,
				Parameters:  sanitizeGeminiSchema(tool.Parameters),
			})
		}
		mapped.Tools = []geminiToolGroup{{FunctionDeclarations: declarations}}
	}
	return mapped, nil
}

var geminiSchemaFields = map[string]bool{
	"type": true, "format": true, "title": true, "description": true,
	"nullable": true, "enum": true, "items": true, "properties": true,
	"required": true, "anyOf": true, "propertyOrdering": true, "default": true,
	"minimum": true, "maximum": true, "minItems": true, "maxItems": true,
	"minLength": true, "maxLength": true, "minProperties": true,
	"maxProperties": true, "pattern": true, "example": true,
}

func sanitizeGeminiSchema(schema map[string]any) map[string]any {
	if schema == nil {
		return nil
	}
	out := make(map[string]any, len(schema))
	for key, value := range schema {
		if !geminiSchemaFields[key] {
			continue
		}
		switch key {
		case "properties":
			if props, ok := value.(map[string]any); ok {
				cleaned := make(map[string]any, len(props))
				for name, sub := range props {
					if subMap, ok := sub.(map[string]any); ok {
						cleaned[name] = sanitizeGeminiSchema(subMap)
					} else {
						cleaned[name] = sub
					}
				}
				value = cleaned
			}
		case "items":
			if subMap, ok := value.(map[string]any); ok {
				value = sanitizeGeminiSchema(subMap)
			}
		case "anyOf":
			if variants, ok := value.([]any); ok {
				cleaned := make([]any, len(variants))
				for i, variant := range variants {
					if subMap, ok := variant.(map[string]any); ok {
						cleaned[i] = sanitizeGeminiSchema(subMap)
					} else {
						cleaned[i] = variant
					}
				}
				value = cleaned
			}
		}
		out[key] = value
	}
	return out
}

func mapMessages(messages []qgruntime.Message) (*geminiContent, []geminiContent, error) {
	systemParts := []geminiPart{}
	contents := []geminiContent{}
	toolNamesByID := make(map[string]string)

	for _, message := range messages {
		content := message.Content
		hasContent := strings.TrimSpace(content) != ""
		switch message.Role {
		case qgruntime.MessageRoleSystem:
			if hasContent {
				systemParts = append(systemParts, geminiPart{Text: content})
			}
		case qgruntime.MessageRoleTool:
			if message.ToolCallID == "" {
				return nil, nil, errors.New("qg Gemini provider requires toolCallId on tool result messages")
			}
			name := toolNamesByID[message.ToolCallID]
			if name == "" {
				name = message.ToolCallID
			}
			appendUserParts(&contents, []geminiPart{{
				FunctionResponse: &geminiFunctionResponse{
					ID:       message.ToolCallID,
					Name:     name,
					Response: map[string]any{"result": content},
				},
			}})
		case qgruntime.MessageRoleAssistant:
			parts := []geminiPart{}
			if hasContent {
				parts = append(parts, geminiPart{Text: content})
			}
			for _, toolCall := range message.ToolCalls {
				args, err := parseToolArguments(toolCall.Arguments, toolCall.Name)
				if err != nil {
					return nil, nil, err
				}
				toolNamesByID[toolCall.ID] = toolCall.Name
				parts = append(parts, geminiPart{
					FunctionCall: &geminiFunctionCall{
						ID:   toolCall.ID,
						Name: toolCall.Name,
						Args: args,
					},
					ThoughtSignature: toolCall.Signature,
				})
			}
			if len(parts) > 0 {
				contents = append(contents, geminiContent{Role: "model", Parts: parts})
			}
		default:
			parts := []geminiPart{}
			if hasContent {
				parts = append(parts, geminiPart{Text: content})
			}
			for _, image := range message.Images {
				parts = append(parts, geminiPart{InlineData: &geminiInlineData{
					MimeType: image.MediaType,
					Data:     base64.StdEncoding.EncodeToString(image.Data),
				}})
			}
			if len(parts) > 0 {
				appendUserParts(&contents, parts)
			}
		}
	}
	var systemInstruction *geminiContent
	if len(systemParts) > 0 {
		systemInstruction = &geminiContent{Parts: systemParts}
	}
	return systemInstruction, contents, nil
}

func appendUserParts(contents *[]geminiContent, parts []geminiPart) {
	if len(*contents) > 0 && (*contents)[len(*contents)-1].Role == "user" {
		(*contents)[len(*contents)-1].Parts = append((*contents)[len(*contents)-1].Parts, parts...)
		return
	}
	*contents = append(*contents, geminiContent{Role: "user", Parts: parts})
}

func parseToolArguments(argumentsJSON string, toolName string) (map[string]any, error) {
	if strings.TrimSpace(argumentsJSON) == "" {
		return map[string]any{}, nil
	}
	var parsed any
	if err := json.Unmarshal([]byte(argumentsJSON), &parsed); err != nil {
		return nil, fmt.Errorf("qg Gemini provider could not parse tool arguments for %s as JSON", toolName)
	}
	object, ok := parsed.(map[string]any)
	if !ok || object == nil {
		return nil, fmt.Errorf("qg Gemini provider requires tool arguments for %s to be a JSON object", toolName)
	}
	return object, nil
}

func (provider *Provider) streamURL() string {
	return provider.baseURL + "/v1beta/models/" + url.PathEscape(provider.model) + ":streamGenerateContent?alt=sse"
}

func (provider *Provider) classifiedError(statusCode int, message string) string {
	authHint := provider.authHint
	if provider.oauthResolver != nil {
		authHint = providerio.OAuthAuthHint
	}
	return providerio.ClassifiedErrorWithAuthHint(statusCode, message, authHint, provider.apiKey, provider.authHeaderValue)
}

func (provider *Provider) redact(message string) string {
	return providerio.Redact(message, provider.apiKey, provider.authHeaderValue)
}

func NormalizeModel(model string) string {
	model = strings.TrimSpace(model)
	model = strings.TrimPrefix(model, "models/")
	return strings.TrimSpace(model)
}
