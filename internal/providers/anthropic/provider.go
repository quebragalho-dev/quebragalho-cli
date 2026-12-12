package anthropic

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/providerio"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

const defaultBaseURL = "https://api.anthropic.com"
const defaultVersion = "2023-06-01"
const defaultMaxTokens = 32000

const providerName = "anthropic"

const (
	minThinkingBudget = 1024
	minResponseTokens = 4096
)

func thinkingBudgetForEffort(effort string) int {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "minimal":
		return minThinkingBudget
	case "low":
		return 4096
	case "medium":
		return 10000
	case "high":
		return 24000
	default:
		return 0
	}
}

func resolveThinking(effort string, maxTokens int) (budget int, effectiveMax int, enabled bool) {
	budget = thinkingBudgetForEffort(effort)
	if budget <= 0 {
		return 0, maxTokens, false
	}
	effectiveMax = maxTokens
	if effectiveMax <= 0 {
		effectiveMax = defaultMaxTokens
	}
	if effectiveMax < budget+minResponseTokens {
		effectiveMax = budget + minResponseTokens
	}
	return budget, effectiveMax, true
}

type Options struct {
	APIKey            string
	BaseURL           string
	Model             string
	MaxTokens         int
	Version           string
	Beta              string
	AuthHeader        string
	AuthScheme        string
	AuthHeaderValue   string
	CustomHeaders     map[string]string
	HTTPClient        *http.Client
	UserAgent         string
	OAuthResolver     providerio.TokenResolver
	StreamIdleTimeout time.Duration
	SessionHeader     string
	AuthHint          string
}

type Provider struct {
	apiKey            string
	baseURL           string
	model             string
	maxTokens         int
	version           string
	beta              string
	authHeader        string
	authScheme        string
	authHeaderValue   string
	customHeaders     map[string]string
	oauthResolver     providerio.TokenResolver
	httpClient        *http.Client
	userAgent         string
	streamIdleTimeout time.Duration
	sessionHeader     providerio.SessionHeader
	authHint          string
}

func New(options Options) (*Provider, error) {
	model := strings.TrimSpace(options.Model)
	if model == "" {
		return nil, errors.New("anthropic provider requires a model")
	}
	if options.MaxTokens < 0 {
		return nil, errors.New("qg Anthropic provider maxTokens must be a positive integer")
	}
	maxTokens := options.MaxTokens
	if maxTokens == 0 {
		maxTokens = defaultMaxTokensForModel(model)
	}
	baseURL, err := providerio.NormalizeBaseURL(options.BaseURL, defaultBaseURL, "Anthropic")
	if err != nil {
		return nil, err
	}
	version := strings.TrimSpace(options.Version)
	if version == "" {
		version = defaultVersion
	}
	return &Provider{
		apiKey:            options.APIKey,
		baseURL:           baseURL,
		model:             model,
		maxTokens:         maxTokens,
		version:           version,
		beta:              strings.TrimSpace(options.Beta),
		authHeader:        strings.TrimSpace(options.AuthHeader),
		authScheme:        strings.TrimSpace(options.AuthScheme),
		authHeaderValue:   strings.TrimSpace(options.AuthHeaderValue),
		customHeaders:     providerio.CopyHeaders(options.CustomHeaders),
		oauthResolver:     options.OAuthResolver,
		httpClient:        providerio.HTTPClient(options.HTTPClient),
		userAgent:         options.UserAgent,
		streamIdleTimeout: providerio.ResolveStreamIdleTimeout(options.StreamIdleTimeout),
		sessionHeader:     providerio.NewSessionHeader(options.SessionHeader),
		authHint:          options.AuthHint,
	}, nil
}

func (provider *Provider) StreamCompletion(
	ctx context.Context,
	request qgruntime.CompletionRequest,
) (<-chan qgruntime.StreamEvent, error) {
	mapped, err := provider.anthropicRequest(request)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(mapped)
	if err != nil {
		return nil, fmt.Errorf("encode Anthropic request: %w", err)
	}

	events := make(chan qgruntime.StreamEvent, 16)
	go func() {
		defer close(events)
		provider.stream(ctx, body, request.PromptCacheKey, events)
	}()
	return events, nil
}

func (provider *Provider) stream(ctx context.Context, body []byte, sessionID string, events chan<- qgruntime.StreamEvent) {
	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()

	response, err := providerio.SendWithAuthRetry(streamCtx, provider.httpClient, http.MethodPost, provider.baseURL+"/v1/messages", body,
		providerio.AuthHeaders{
			APIKey:            provider.apiKey,
			DefaultAuthHeader: "x-api-key",
			AuthHeader:        provider.authHeader,
			AuthScheme:        provider.authScheme,
			AuthHeaderValue:   provider.authHeaderValue,
			CustomHeaders:     provider.customHeaders,
		},
		provider.oauthResolver,
		func(request *http.Request) {
			provider.sessionHeader.Apply(request, sessionID)
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("anthropic-version", provider.version)
			if provider.beta != "" {
				request.Header.Set("anthropic-beta", provider.beta)
			}
			if provider.userAgent != "" {
				request.Header.Set("User-Agent", provider.userAgent)
			}
		}, 0)
	if err != nil {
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

	state := newStreamState()
	err = providerio.ScanSSEDataWithContext(streamCtx, cancelStream, response.Body, provider.streamIdleTimeout, func(data string) bool {
		return provider.emitPayload(ctx, data, state, events)
	})
	if state.done {
		return
	}
	if errors.Is(err, providerio.ErrStreamIdle) || errors.Is(err, providerio.ErrStreamStalled) {
		state.closeOpen(ctx, events)
		providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
			Type:  qgruntime.StreamEventError,
			Error: provider.redact("provider stream error: " + providerio.StreamTimeoutMessage(err, provider.streamIdleTimeout)),
		})
		return
	}
	if err != nil {
		message := err.Error()
		if errors.Is(err, io.ErrUnexpectedEOF) {
			message = "upstream closed the stream before message_stop: " + message
		}
		state.closeOpen(ctx, events)
		providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventError, Error: provider.redact("provider stream error: " + message)})
		return
	}
	if err := ctx.Err(); err != nil {
		state.closeOpen(ctx, events)
		providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventError, Error: provider.redact("provider stream error: " + err.Error())})
		return
	}
	provider.emitDone(ctx, state, events)
}

func defaultMaxTokensForModel(model string) int {
	model = strings.ToLower(model)
	switch {
	case strings.Contains(model, "claude-3-5"), strings.Contains(model, "claude-3-7"):
		return 8192
	case strings.Contains(model, "claude-3"):
		return 4096
	default:
		return defaultMaxTokens
	}
}

func (provider *Provider) emitPayload(ctx context.Context, data string, state *streamState, events chan<- qgruntime.StreamEvent) bool {
	var payload streamPayload
	if err := json.Unmarshal([]byte(data), &payload); err != nil {
		state.closeOpen(ctx, events)
		providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
			Type:  qgruntime.StreamEventError,
			Error: provider.redact("provider stream error: malformed JSON: " + err.Error()),
		})
		state.done = true
		return false
	}

	switch payload.Type {
	case "message_start":
		if payload.Message != nil {
			state.recordUsage(payload.Message.Usage)
		}
	case "content_block_start":
		if payload.ContentBlock != nil && (payload.ContentBlock.Type == "thinking" || payload.ContentBlock.Type == "redacted_thinking") {
			state.startThinking(payload.Index, payload.ContentBlock)
			return true
		}
		if payload.ContentBlock != nil && payload.ContentBlock.Type == "tool_use" {
			if payload.ContentBlock.ID == "" || payload.ContentBlock.Name == "" {
				providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventToolCallDropped})
				return true
			}
			state.startTool(ctx, payload.Index, payload.ContentBlock.ID, payload.ContentBlock.Name, events)
			if len(payload.ContentBlock.Input) > 0 {
				encoded, err := json.Marshal(payload.ContentBlock.Input)
				if err == nil {
					state.deltaTool(ctx, payload.Index, string(encoded), events)
				}
			}
		}
	case "content_block_delta":
		if payload.Delta == nil {
			return true
		}
		switch payload.Delta.Type {
		case "text_delta":
			if payload.Delta.Text != "" {
				providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventText, Content: payload.Delta.Text})
			}
		case "input_json_delta":
			if payload.Delta.PartialJSON != "" {
				state.deltaTool(ctx, payload.Index, payload.Delta.PartialJSON, events)
			}
		case "thinking_delta", "signature_delta":
			state.deltaThinking(payload.Index, payload.Delta)
		}
	case "content_block_stop":
		state.stopThinking(payload.Index)
		state.stopTool(ctx, payload.Index, events)
	case "message_delta":
		if payload.Usage != nil {
			state.recordUsage(*payload.Usage)
		}
		if payload.Delta != nil {
			if reason := mapStopReason(payload.Delta.StopReason); reason != "" {
				state.finishReason = reason
			}
		}
	case "message_stop":
		provider.emitDone(ctx, state, events)
		return false
	case "error":
		message := "Anthropic stream error"
		if payload.Error != nil {
			message = firstNonEmpty(payload.Error.Message, payload.Error.Type, message)
		}
		state.closeOpen(ctx, events)
		providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
			Type:  qgruntime.StreamEventError,
			Error: provider.classifiedError(http.StatusInternalServerError, message),
		})
		state.done = true
		return false
	}
	return true
}

func (provider *Provider) emitDone(ctx context.Context, state *streamState, events chan<- qgruntime.StreamEvent) {
	state.closeOpen(ctx, events)
	if state.hasInputUsage || state.hasOutputUsage {
		usage, err := qgruntime.NormalizeUsage(qgruntime.TokenUsage{
			InputTokens:       state.inputTokens + state.cacheReadTokens + state.cacheCreationTokens,
			CachedInputTokens: state.cacheReadTokens,
			CacheWriteTokens:  state.cacheCreationTokens,
			OutputTokens:      state.outputTokens,
		})
		if err == nil {
			providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventUsage, Usage: usage})
		}
	}
	providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
		Type:            qgruntime.StreamEventDone,
		FinishReason:    state.finishReason,
		ReasoningBlocks: state.reasoningBlocks,
	})
	state.done = true
}

func (provider *Provider) emitHTTPError(ctx context.Context, response *http.Response, events chan<- qgruntime.StreamEvent) {
	body, _ := io.ReadAll(io.LimitReader(response.Body, 64*1024))
	message := response.Status
	if parsed := parseErrorMessage(body); parsed != "" {
		message = parsed
	} else if trimmed := strings.TrimSpace(string(body)); trimmed != "" {
		message = trimmed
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

func (provider *Provider) anthropicRequest(request qgruntime.CompletionRequest) (messagesRequest, error) {
	system, messages, err := mapMessages(request.Messages)
	if err != nil {
		return messagesRequest{}, err
	}
	if len(messages) == 0 {
		return messagesRequest{}, errors.New("qg Anthropic provider requires at least one non-system message")
	}

	mapped := messagesRequest{
		Model:     provider.model,
		MaxTokens: provider.maxTokens,
		Messages:  messages,
		Stream:    true,
	}
	if budget, effectiveMax, enabled := resolveThinking(request.ReasoningEffort, provider.maxTokens); enabled {
		mapped.MaxTokens = effectiveMax
		mapped.Thinking = &thinkingConfig{Type: "enabled", BudgetTokens: budget}
	}
	if strings.TrimSpace(system) != "" {
		mapped.System = []systemBlock{{
			Type:         "text",
			Text:         system,
			CacheControl: &cacheControl{Type: cacheEphemeral},
		}}
	}
	if len(request.Tools) > 0 {
		mapped.Tools = make([]anthropicTool, 0, len(request.Tools))
		for _, tool := range request.Tools {
			mapped.Tools = append(mapped.Tools, anthropicTool{
				Name:        tool.Name,
				Description: tool.Description,
				InputSchema: tool.Parameters,
			})
		}
		mapped.Tools[len(mapped.Tools)-1].CacheControl = &cacheControl{Type: cacheEphemeral}
	}
	applyMessageCacheBreakpoints(mapped.Messages)
	return mapped, nil
}

func applyMessageCacheBreakpoints(messages []anthropicMessage) {
	marked := 0
	for i := len(messages) - 1; i >= 0 && marked < 2; i-- {
		blocks := contentBlocks(messages[i].Content)
		for j := len(blocks) - 1; j >= 0; j-- {
			blockType, _ := blocks[j]["type"].(string)
			if blockType == "thinking" || blockType == "redacted_thinking" {
				continue
			}
			blocks[j]["cache_control"] = map[string]any{"type": cacheEphemeral}
			messages[i].Content = blocks
			marked++
			break
		}
	}
}

func mapMessages(messages []qgruntime.Message) (string, []anthropicMessage, error) {
	systemParts := []string{}
	mapped := []anthropicMessage{}
	for _, message := range messages {
		content := message.Content
		hasContent := strings.TrimSpace(content) != ""
		switch message.Role {
		case qgruntime.MessageRoleSystem:
			if hasContent {
				systemParts = append(systemParts, content)
			}
		case qgruntime.MessageRoleTool:
			if message.ToolCallID == "" {
				return "", nil, errors.New("qg Anthropic provider requires toolCallId on tool result messages")
			}
			appendUserBlocks(&mapped, []map[string]any{{
				"type":        "tool_result",
				"tool_use_id": message.ToolCallID,
				"content":     content,
			}})
		case qgruntime.MessageRoleAssistant:
			blocks := []map[string]any{}
			for _, block := range message.Reasoning {
				if block.Provider != providerName {
					continue
				}
				switch block.Type {
				case "thinking":
					blocks = append(blocks, map[string]any{"type": "thinking", "thinking": block.Text, "signature": block.Signature})
				case "redacted_thinking":
					blocks = append(blocks, map[string]any{"type": "redacted_thinking", "data": block.Data})
				}
			}
			if hasContent {
				blocks = append(blocks, map[string]any{"type": "text", "text": content})
			}
			for _, toolCall := range message.ToolCalls {
				input, err := parseToolArguments(toolCall.Arguments, toolCall.Name)
				if err != nil {
					return "", nil, err
				}
				blocks = append(blocks, map[string]any{
					"type":  "tool_use",
					"id":    toolCall.ID,
					"name":  toolCall.Name,
					"input": input,
				})
			}
			if len(blocks) == 0 {
				continue
			}
			var messageContent any = blocks
			if len(blocks) == 1 && blocks[0]["type"] == "text" {
				messageContent = blocks[0]["text"]
			}
			mapped = append(mapped, anthropicMessage{Role: "assistant", Content: messageContent})
		default:
			blocks := []map[string]any{}
			if hasContent {
				blocks = append(blocks, map[string]any{"type": "text", "text": content})
			}
			for _, image := range message.Images {
				blocks = append(blocks, map[string]any{
					"type": "image",
					"source": map[string]any{
						"type":       "base64",
						"media_type": image.MediaType,
						"data":       base64.StdEncoding.EncodeToString(image.Data),
					},
				})
			}
			if len(blocks) > 0 {
				appendUserBlocks(&mapped, blocks)
			}
		}
	}
	return strings.Join(systemParts, "\n\n"), mapped, nil
}

func appendUserBlocks(messages *[]anthropicMessage, blocks []map[string]any) {
	if len(*messages) > 0 && (*messages)[len(*messages)-1].Role == "user" {
		last := &(*messages)[len(*messages)-1]
		last.Content = append(contentBlocks(last.Content), blocks...)
		return
	}
	*messages = append(*messages, anthropicMessage{Role: "user", Content: blocks})
}

func contentBlocks(content any) []map[string]any {
	if content == nil {
		return nil
	}
	if text, ok := content.(string); ok {
		return []map[string]any{{"type": "text", "text": text}}
	}
	if blocks, ok := content.([]map[string]any); ok {
		return blocks
	}
	return nil
}

func parseToolArguments(argumentsJSON string, toolName string) (map[string]any, error) {
	if strings.TrimSpace(argumentsJSON) == "" {
		return map[string]any{}, nil
	}
	var parsed any
	if err := json.Unmarshal([]byte(argumentsJSON), &parsed); err != nil {
		return nil, fmt.Errorf("qg Anthropic provider could not parse tool arguments for %s as JSON", toolName)
	}
	object, ok := parsed.(map[string]any)
	if !ok || object == nil {
		return nil, fmt.Errorf("qg Anthropic provider requires tool arguments for %s to be a JSON object", toolName)
	}
	return object, nil
}

func parseErrorMessage(body []byte) string {
	var parsed struct {
		Error   apiError `json:"error"`
		Message string   `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return ""
	}
	return firstNonEmpty(parsed.Error.Message, parsed.Message)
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

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}

type toolBlock struct {
	id   string
	name string
}

type streamState struct {
	tools               map[int]toolBlock
	thinking            map[int]*thinkingBuf
	reasoningBlocks     []qgruntime.ReasoningBlock
	inputTokens         int
	outputTokens        int
	cacheReadTokens     int
	cacheCreationTokens int
	hasInputUsage       bool
	hasOutputUsage      bool
	finishReason        string
	done                bool
}

type thinkingBuf struct {
	kind      string
	text      strings.Builder
	signature string
	data      string
}

func mapStopReason(reason string) string {
	switch reason {
	case "max_tokens":
		return qgruntime.FinishReasonLength
	case "refusal":
		return qgruntime.FinishReasonContentFilter
	default:
		return ""
	}
}

func newStreamState() *streamState {
	return &streamState{tools: make(map[int]toolBlock), thinking: make(map[int]*thinkingBuf)}
}

func (state *streamState) startThinking(index int, block *contentBlock) {
	buf := &thinkingBuf{kind: block.Type}
	if block.Type == "redacted_thinking" {
		buf.data = block.Data
	}
	state.thinking[index] = buf
}

func (state *streamState) deltaThinking(index int, delta *streamDelta) {
	buf, ok := state.thinking[index]
	if !ok {
		return
	}
	if delta.Thinking != "" {
		buf.text.WriteString(delta.Thinking)
	}
	if delta.Signature != "" {
		buf.signature = delta.Signature
	}
}

func (state *streamState) stopThinking(index int) {
	buf, ok := state.thinking[index]
	if !ok {
		return
	}
	state.reasoningBlocks = append(state.reasoningBlocks, qgruntime.ReasoningBlock{
		Provider:  providerName,
		Type:      buf.kind,
		Text:      buf.text.String(),
		Signature: buf.signature,
		Data:      buf.data,
	})
	delete(state.thinking, index)
}

func (state *streamState) recordUsage(usage usage) {
	if usage.InputTokens != 0 {
		state.inputTokens = usage.InputTokens
		state.hasInputUsage = true
	}
	if usage.CacheReadInputTokens != 0 {
		state.cacheReadTokens = usage.CacheReadInputTokens
		state.hasInputUsage = true
	}
	if usage.CacheCreationInputTokens != 0 {
		state.cacheCreationTokens = usage.CacheCreationInputTokens
		state.hasInputUsage = true
	}
	if usage.OutputTokens != 0 {
		state.outputTokens = usage.OutputTokens
		state.hasOutputUsage = true
	}
}

func (state *streamState) startTool(ctx context.Context, index int, id string, name string, events chan<- qgruntime.StreamEvent) {
	state.tools[index] = toolBlock{id: id, name: name}
	providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
		Type:       qgruntime.StreamEventToolCallStart,
		ToolCallID: id,
		ToolName:   name,
	})
}

func (state *streamState) deltaTool(ctx context.Context, index int, fragment string, events chan<- qgruntime.StreamEvent) {
	tool, ok := state.tools[index]
	if !ok || fragment == "" {
		return
	}
	providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
		Type:              qgruntime.StreamEventToolCallDelta,
		ToolCallID:        tool.id,
		ArgumentsFragment: fragment,
	})
}

func (state *streamState) stopTool(ctx context.Context, index int, events chan<- qgruntime.StreamEvent) {
	tool, ok := state.tools[index]
	if !ok {
		return
	}
	providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
		Type:       qgruntime.StreamEventToolCallEnd,
		ToolCallID: tool.id,
	})
	delete(state.tools, index)
}

func (state *streamState) closeOpen(ctx context.Context, events chan<- qgruntime.StreamEvent) {
	for index := range state.tools {
		state.stopTool(ctx, index, events)
	}
	if len(state.thinking) > 0 {
		indices := make([]int, 0, len(state.thinking))
		for index := range state.thinking {
			indices = append(indices, index)
		}
		sort.Ints(indices)
		for _, index := range indices {
			state.stopThinking(index)
		}
	}
}
