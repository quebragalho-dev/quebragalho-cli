package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/envbool"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/providerio"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

const defaultBaseURL = "https://api.openai.com/v1"

type Options struct {
	APIKey            string
	BaseURL           string
	Endpoint          string
	Model             string
	AuthHeader        string
	AuthScheme        string
	AuthHeaderValue   string
	CustomHeaders     map[string]string
	HTTPClient        *http.Client
	UserAgent         string
	MaxTokens         int
	StreamIdleTimeout time.Duration
	ParseThinkTags    bool
	SetRequestExtra   func(*http.Request)
	// DisablePromptCacheKey omits OpenAI's prompt_cache_key even when the
	// caller supplies a session identity. Used for openai-compatible gateways
	// (NVIDIA NIM, strict local proxies, …) that validate and reject unknown
	// request fields instead of ignoring them. Official OpenAI keeps the field
	// enabled; the QG_DISABLE_PROMPT_CACHE_KEY env kill switch still applies
	// on top for any endpoint.
	DisablePromptCacheKey bool
	SessionHeader         string
	OAuthResolver         providerio.TokenResolver
	AuthHint              string
}

type Provider struct {
	apiKey                string
	baseURL               string
	endpoint              string
	model                 string
	authHeader            string
	authScheme            string
	authHeaderValue       string
	customHeaders         map[string]string
	maxTokens             int
	httpClient            *http.Client
	userAgent             string
	streamIdleTimeout     time.Duration
	parseThinkTags        bool
	setRequestExtra       func(*http.Request)
	disablePromptCacheKey bool
	sessionHeader         providerio.SessionHeader
	oauthResolver         providerio.TokenResolver
	authHint              string
}

func New(options Options) (*Provider, error) {
	model := strings.TrimSpace(options.Model)
	if model == "" {
		return nil, errors.New("openai provider requires a model")
	}

	baseURL := strings.TrimSpace(options.BaseURL)
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if _, err := url.ParseRequestURI(baseURL); err != nil {
		return nil, fmt.Errorf("invalid OpenAI base URL: %w", err)
	}

	endpoint := strings.TrimSpace(options.Endpoint)
	if endpoint == "" {
		endpoint = baseURL + "/chat/completions"
	}

	httpClient := providerio.HTTPClient(options.HTTPClient)

	maxTokens := options.MaxTokens
	if maxTokens < 0 {
		maxTokens = 0
	}

	return &Provider{
		apiKey:                options.APIKey,
		baseURL:               baseURL,
		endpoint:              endpoint,
		model:                 model,
		authHeader:            strings.TrimSpace(options.AuthHeader),
		authScheme:            strings.TrimSpace(options.AuthScheme),
		authHeaderValue:       strings.TrimSpace(options.AuthHeaderValue),
		customHeaders:         providerio.CopyHeaders(options.CustomHeaders),
		maxTokens:             maxTokens,
		httpClient:            httpClient,
		userAgent:             options.UserAgent,
		streamIdleTimeout:     providerio.ResolveStreamIdleTimeout(options.StreamIdleTimeout),
		parseThinkTags:        options.ParseThinkTags,
		setRequestExtra:       options.SetRequestExtra,
		disablePromptCacheKey: options.DisablePromptCacheKey,
		sessionHeader:         providerio.NewSessionHeader(options.SessionHeader),
		oauthResolver:         options.OAuthResolver,
		authHint:              options.AuthHint,
	}, nil
}

func (provider *Provider) StreamCompletion(
	ctx context.Context,
	request qgruntime.CompletionRequest,
) (<-chan qgruntime.StreamEvent, error) {
	body, err := json.Marshal(provider.openAIRequest(request))
	if err != nil {
		return nil, fmt.Errorf("encode OpenAI request: %w", err)
	}

	events := make(chan qgruntime.StreamEvent, 16)
	go func() {
		defer close(events)
		provider.stream(ctx, body, request.PromptCacheKey, events)
	}()

	return events, nil
}

func (provider *Provider) stream(ctx context.Context, body []byte, sessionID string, events chan<- qgruntime.StreamEvent) {
	started := time.Now()
	endpoint := provider.endpoint

	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()

	auth := providerio.AuthHeaders{
		APIKey:            provider.apiKey,
		DefaultAuthHeader: "Authorization",
		DefaultAuthScheme: "Bearer",
		AuthHeader:        provider.authHeader,
		AuthScheme:        provider.authScheme,
		AuthHeaderValue:   provider.authHeaderValue,
		CustomHeaders:     provider.customHeaders,
	}
	response, err := providerio.SendWithAuthRetry(streamCtx, provider.httpClient, http.MethodPost, endpoint, body, auth, provider.oauthResolver,
		func(request *http.Request) {
			provider.sessionHeader.Apply(request, sessionID)
			request.Header.Set("Content-Type", "application/json")
			if provider.userAgent != "" {
				request.Header.Set("User-Agent", provider.userAgent)
			}
			if provider.setRequestExtra != nil {
				provider.setRequestExtra(request)
			}
		}, 0)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventError, Error: provider.redact("provider stream error: " + ctxErr.Error())})
			return
		}
		if humanized, ok := providerio.UpstreamUnreachable(err.Error()); ok {
			providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventError, Error: provider.redact(humanized)})
			return
		}
		providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventError, Error: provider.redact("provider stream error: " + err.Error())})
		return
	}
	defer func() {
		_ = response.Body.Close()
	}()

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		provider.emitHTTPError(ctx, response, events)
		return
	}

	state := newToolState(provider.parseThinkTags)
	state.callStarted = started
	err = providerio.ScanSSEDataWithContext(streamCtx, cancelStream, response.Body, provider.streamIdleTimeout, func(data string) bool {
		return provider.emitPayload(ctx, data, state, events)
	})
	if errors.Is(err, providerio.ErrStreamIdle) || errors.Is(err, providerio.ErrStreamStalled) {
		if emit, _ := state.transition(streamEvError, ""); emit {
			state.flushBufferedContent(events)
			state.closeBufferedOpen(events)
			providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
				Type:  qgruntime.StreamEventError,
				Error: provider.redact("provider stream error: " + providerio.StreamTimeoutMessage(err, provider.streamIdleTimeout)),
			})
		}
		return
	}
	if err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) && state.isTerminated() {
			err = nil
		} else {
			ev := streamEvError
			if errors.Is(err, io.ErrUnexpectedEOF) {
				ev = streamEvTruncated
			}
			if emit, _ := state.transition(ev, ""); emit {
				state.flushBufferedContent(events)
				state.closeBufferedOpen(events)
				message := err.Error()
				if errors.Is(err, io.ErrUnexpectedEOF) {
					message = "upstream closed the stream without a terminator ([DONE]): " + message
				}
				providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventError, Error: provider.redact("provider stream error: " + message)})
			}
			return
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		if emit, _ := state.transition(streamEvError, ""); emit {
			state.flushBufferedContent(events)
			state.closeBufferedOpen(events)
			providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventError, Error: provider.redact("provider stream error: " + ctxErr.Error())})
		}
		return
	}
	if emit, _ := state.transition(streamEvCleanEnd, ""); emit {
		state.flushContent(ctx, events)
		state.closeOpen(ctx, events)
		providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventDone, FinishReason: state.finishReason})
	}
}

var openAIStreamErrorStatusByCode = map[string]int{
	"429":                 http.StatusTooManyRequests,
	"401":                 http.StatusUnauthorized,
	"403":                 http.StatusForbidden,
	"rate_limit_exceeded": http.StatusTooManyRequests,
	"insufficient_quota":  http.StatusTooManyRequests,
	"invalid_api_key":     http.StatusUnauthorized,
}

func (provider *Provider) emitPayload(ctx context.Context, data string, state *toolState, events chan<- qgruntime.StreamEvent) bool {
	var chunk streamChunk
	if err := json.Unmarshal([]byte(data), &chunk); err != nil {
		if emit, _ := state.transition(streamEvError, ""); emit {
			state.flushContent(ctx, events)
			state.closeOpen(ctx, events)
			providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
				Type:  qgruntime.StreamEventError,
				Error: provider.redact("provider stream error: malformed JSON: " + err.Error()),
			})
		}
		return false
	}
	if chunk.Error != nil {
		emit, _ := state.transition(streamEvError, "")
		statusCode := http.StatusInternalServerError
		if chunk.Error.Code != nil {
			switch c := chunk.Error.Code.(type) {
			case string:
				if code, ok := openAIStreamErrorStatusByCode[c]; ok {
					statusCode = code
				}
			case float64:
				if code, ok := openAIStreamErrorStatusByCode[strconv.Itoa(int(c))]; ok {
					statusCode = code
				}
			case int:
				if code, ok := openAIStreamErrorStatusByCode[strconv.Itoa(c)]; ok {
					statusCode = code
				}
			}
		}
		if emit {
			state.flushContent(ctx, events)
			state.closeOpen(ctx, events)
			providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
				Type:  qgruntime.StreamEventError,
				Error: provider.classifiedError(statusCode, chunk.Error.Message),
			})
		}
		return false
	}
	provider.emitChunk(ctx, chunk, state, events)
	return true
}

func (provider *Provider) emitChunk(
	ctx context.Context,
	chunk streamChunk,
	state *toolState,
	events chan<- qgruntime.StreamEvent,
) {
	for _, choice := range chunk.Choices {
		if reasoning := choice.Delta.reasoningText(); reasoning != "" {
			providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
				Type:    qgruntime.StreamEventReasoning,
				Content: reasoning,
			})
		}
		if choice.Delta.Content != "" {
			state.emitContent(ctx, events, choice.Delta.Content)
		}
		for _, toolCall := range choice.Delta.ToolCalls {
			state.applyDelta(ctx, toolCall, events)
		}
		if choice.FinishReason == "tool_calls" {
			state.flushContent(ctx, events)
			state.closeOpen(ctx, events)
		}
		if choice.FinishReason != "" {
			_, _ = state.transition(streamEvFinish, mapFinishReason(choice.FinishReason))
		}
	}

	if chunk.Usage != nil {
		elapsed := time.Duration(0)
		if !state.callStarted.IsZero() {
			elapsed = time.Since(state.callStarted)
		}
		providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
			Type: qgruntime.StreamEventUsage,
			Usage: qgruntime.Usage{
				ModelID: provider.model, Elapsed: elapsed,
				PromptTokens:      chunk.Usage.PromptTokens,
				CompletionTokens:  chunk.Usage.CompletionTokens,
				CachedInputTokens: chunk.Usage.PromptTokensDetails.CachedTokens,
				CacheWriteTokens:  chunk.Usage.PromptTokensDetails.CacheWriteTokens,
				ReasoningTokens:   chunk.Usage.CompletionTokensDetails.ReasoningTokens,
			},
		})
	}
}

func (delta streamDelta) reasoningText() string {
	if delta.ReasoningContent != "" {
		return delta.ReasoningContent
	}
	return delta.Reasoning
}

func mapFinishReason(reason string) string {
	switch reason {
	case "length":
		return qgruntime.FinishReasonLength
	case "content_filter":
		return qgruntime.FinishReasonContentFilter
	default:
		return ""
	}
}

func (provider *Provider) emitHTTPError(ctx context.Context, response *http.Response, events chan<- qgruntime.StreamEvent) {
	body, _ := io.ReadAll(io.LimitReader(response.Body, 64*1024))
	message := strings.TrimSpace(string(body))
	var parsed struct {
		Error apiError `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err == nil && parsed.Error.Message != "" {
		message = parsed.Error.Message
	}
	if message == "" {
		message = response.Status
	}
	if humanized, ok := providerio.UpstreamUnreachable(message); ok {
		providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventError, Error: provider.redact(humanized), Err: &providerio.StatusError{
			StatusCode: response.StatusCode,
			RetryAfter: providerio.RetryAfter(response),
			Message:    provider.redact(humanized),
		}})
		return
	}
	statusErr := &providerio.StatusError{
		StatusCode: response.StatusCode,
		RetryAfter: providerio.RetryAfter(response),
		Message:    provider.classifiedError(response.StatusCode, message),
	}
	providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
		Type:  qgruntime.StreamEventError,
		Error: statusErr.Message,
		Err:   statusErr,
	})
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

func sendBufferedEvent(events chan<- qgruntime.StreamEvent, event qgruntime.StreamEvent) {
	select {
	case events <- event:
	default:
	}
}

func (provider *Provider) openAIRequest(request qgruntime.CompletionRequest) chatCompletionRequest {
	messages := make([]chatMessage, 0, len(request.Messages))
	for _, message := range request.Messages {
		if message.Role == qgruntime.MessageRoleAssistant &&
			strings.TrimSpace(message.Content) == "" && len(message.ToolCalls) == 0 {
			continue
		}
		messages = append(messages, mapMessage(message))
	}

	mapped := chatCompletionRequest{
		Model:    provider.model,
		Messages: messages,
		Stream:   true,
		// Request the terminal usage chunk; OpenAI omits it on streams otherwise,
		// which silently zeroes token accounting.
		StreamOptions: &streamOptions{IncludeUsage: true},
	}
	if provider.maxTokens > 0 {
		mapped.MaxCompletionTokens = provider.maxTokens
	}
	// reasoning_effort is only valid for reasoning models; callers gate it against
	// the model's capabilities, so an empty value (the default for non-reasoning
	// models) is simply omitted. Only forward the values the API accepts.
	if effort := openAIReasoningEffort(request.ReasoningEffort); effort != "" {
		mapped.ReasoningEffort = effort
	}
	// prompt_cache_key is a documented OpenAI parameter for server-side prefix
	// cache routing. Official OpenAI accepts it; many openai-compatible
	// gateways (NVIDIA NIM, strict local proxies) reject unknown fields with a
	// 400. Those providers are constructed with DisablePromptCacheKey, and any
	// endpoint can still force-omit via QG_DISABLE_PROMPT_CACHE_KEY=1.
	if key := strings.TrimSpace(request.PromptCacheKey); key != "" && !provider.disablePromptCacheKey && !promptCacheKeyDisabled() {
		mapped.PromptCacheKey = key
	}
	if len(request.Tools) > 0 {
		mapped.Tools = make([]toolDefinition, 0, len(request.Tools))
		for _, tool := range request.Tools {
			mapped.Tools = append(mapped.Tools, toolDefinition{
				Type: "function",
				Function: toolFunction{
					Name:        tool.Name,
					Description: tool.Description,
					Parameters:  normalizeToolParameters(tool.Parameters),
				},
			})
		}
	}
	return mapped
}

func normalizeToolParameters(parameters map[string]any) map[string]any {
	normalized := make(map[string]any, len(parameters)+1)
	for key, value := range parameters {
		normalized[key] = value
	}
	properties, ok := normalized["properties"].(map[string]any)
	if !ok || properties == nil {
		normalized["properties"] = map[string]any{}
	}
	return normalized
}

func promptCacheKeyDisabled() bool {
	return envbool.Loose(os.Getenv("QG_DISABLE_PROMPT_CACHE_KEY"))
}

func openAIReasoningEffort(requested string) string {
	switch strings.ToLower(strings.TrimSpace(requested)) {
	case "minimal", "low", "medium", "high", "xhigh", "max", "ultra":
		return strings.ToLower(strings.TrimSpace(requested))
	default:
		return ""
	}
}

func mapMessage(message qgruntime.Message) chatMessage {
	mapped := chatMessage{
		Role:       string(message.Role),
		ToolCallID: message.ToolCallID,
	}

	if len(message.Images) == 0 || message.Role != qgruntime.MessageRoleUser {
		mapped.Content = message.Content
	} else {
		parts := make([]contentPart, 0, len(message.Images)+1)
		if message.Content != "" {
			parts = append(parts, contentPart{Type: "text", Text: message.Content})
		}
		for _, image := range message.Images {
			parts = append(parts, contentPart{
				Type: "image_url",
				ImageURL: &imageURLPart{
					URL: "data:" + image.MediaType + ";base64," +
						base64.StdEncoding.EncodeToString(image.Data),
				},
			})
		}
		mapped.Content = parts
	}

	if len(message.ToolCalls) > 0 {
		mapped.ToolCalls = make([]requestToolCall, 0, len(message.ToolCalls))
		for _, toolCall := range message.ToolCalls {
			mapped.ToolCalls = append(mapped.ToolCalls, requestToolCall{
				ID:   toolCall.ID,
				Type: "function",
				Function: requestToolCallFunction{
					Name:      toolCall.Name,
					Arguments: toolCall.Arguments,
				},
			})
		}
	}
	return mapped
}
