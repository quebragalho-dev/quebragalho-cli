package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/providerio"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

const (
	responsesEventCreated           = "response.created"
	responsesEventInProgress        = "response.in_progress"
	responsesEventOutputItemAdded   = "response.output_item.added"
	responsesEventContentPartAdded  = "response.content_part.added"
	responsesEventOutputTextDelta   = "response.output_text.delta"
	responsesEventReasoningDelta    = "response.reasoning_summary_text.delta"
	responsesEventOutputTextDone    = "response.output_text.done"
	responsesEventFunctionArgsDelta = "response.function_call_arguments.delta"
	responsesEventCustomInputDelta  = "response.custom_tool_call_input.delta"
	responsesEventContentPartDone   = "response.content_part.done"
	responsesEventOutputItemDone    = "response.output_item.done"
	responsesEventCompleted         = "response.completed"
	responsesEventFailed            = "response.failed"
	responsesEventError             = "response.error"
	responsesEventBareError         = "error"
	responsesEventIncomplete        = "response.incomplete"
)

const reasoningEncryptedContent = "reasoning.encrypted_content"

const applyPatchLarkGrammar = `start: begin_patch hunk+ end_patch
begin_patch: "*** Begin Patch" LF
end_patch: "*** End Patch" LF?
hunk: add_hunk | delete_hunk | update_hunk
add_hunk: "*** Add File: " filename LF add_line+
delete_hunk: "*** Delete File: " filename LF
update_hunk: "*** Update File: " filename LF change_move? change?
filename: /(.+)/
add_line: "+" /(.*)/ LF -> line
change_move: "*** Move to: " filename LF
change: (change_context | change_line)+ eof_line?
change_context: ("@@" | "@@ " /(.+)/) LF
change_line: ("+" | "-" | " ") /(.*)/ LF
eof_line: "*** End of File" LF
%import common.LF`

type responsesRequest struct {
	Type               string              `json:"type,omitempty"`
	Model              string              `json:"model"`
	Instructions       string              `json:"instructions"`
	PreviousResponseID string              `json:"previous_response_id,omitempty"`
	Input              []inputItem         `json:"input"`
	Tools              []responsesTool     `json:"tools,omitempty"`
	ToolChoice         string              `json:"tool_choice"`
	ParallelToolCalls  bool                `json:"parallel_tool_calls"`
	Reasoning          *responsesReasoning `json:"reasoning,omitempty"`
	Store              bool                `json:"store"`
	Stream             bool                `json:"stream"`
	Include            []string            `json:"include,omitempty"`
	PromptCacheKey     string              `json:"prompt_cache_key,omitempty"`
}

type responsesReasoning struct {
	Effort  string `json:"effort,omitempty"`
	Summary string `json:"summary,omitempty"`
}

type inputItem struct {
	Type      string        `json:"type"`
	Role      string        `json:"role,omitempty"`
	Content   []contentItem `json:"content,omitempty"`
	CallID    string        `json:"call_id,omitempty"`
	Name      string        `json:"name,omitempty"`
	Arguments string        `json:"arguments,omitempty"`
	Input     string        `json:"input,omitempty"`
	Output    *string       `json:"output,omitempty"`
}

type contentItem struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
}

type responsesTool struct {
	Type        string                          `json:"type"`
	Name        string                          `json:"name"`
	Description string                          `json:"description,omitempty"`
	Parameters  map[string]any                  `json:"parameters,omitempty"`
	Format      *qgruntime.ToolDefinitionFormat `json:"format,omitempty"`
}

type responsesEvent struct {
	Type        string           `json:"type"`
	Delta       string           `json:"delta,omitempty"`
	ItemID      string           `json:"item_id,omitempty"`
	CallID      string           `json:"call_id,omitempty"`
	OutputIndex *int             `json:"output_index,omitempty"`
	Item        *itemPayload     `json:"item,omitempty"`
	Response    *responsePayload `json:"response,omitempty"`
	Code        string           `json:"code,omitempty"`
	Message     string           `json:"message,omitempty"`
	Error       *errorPayload    `json:"error,omitempty"`
}

func (event *responsesEvent) isError() bool {
	return event.Type == responsesEventError || event.Type == responsesEventBareError
}

func (event *responsesEvent) errorCode() string {
	if event.Code != "" || event.Error == nil {
		return event.Code
	}
	return event.Error.Code
}

func (event *responsesEvent) errorMessage() string {
	message := event.Message
	if message == "" && event.Error != nil {
		message = event.Error.Message
	}
	if code := event.errorCode(); code != "" {
		message = strings.TrimSpace(code + " " + message)
	}
	if message == "" {
		return "provider error"
	}
	return message
}

type itemPayload struct {
	Type      string `json:"type"`
	ID        string `json:"id,omitempty"`
	CallID    string `json:"call_id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
	Input     string `json:"input,omitempty"`
	Status    string `json:"status,omitempty"`
}

type responsePayload struct {
	ID                string             `json:"id"`
	Status            string             `json:"status"`
	Usage             *usagePayload      `json:"usage,omitempty"`
	Error             *errorPayload      `json:"error,omitempty"`
	IncompleteDetails *incompleteDetails `json:"incomplete_details,omitempty"`
}

type incompleteDetails struct {
	Reason string `json:"reason"`
}

type usagePayload struct {
	InputTokens         int            `json:"input_tokens"`
	OutputTokens        int            `json:"output_tokens"`
	TotalTokens         int            `json:"total_tokens"`
	OutputTokensDetails *outputDetails `json:"output_tokens_details,omitempty"`
	InputTokensDetails  *inputDetails  `json:"input_tokens_details,omitempty"`
}

type outputDetails struct {
	ReasoningTokens int `json:"reasoning_tokens"`
}

type inputDetails struct {
	CachedTokens     int `json:"cached_tokens"`
	CacheWriteTokens int `json:"cache_write_tokens"`
}

type errorPayload struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type toolCallBuilder struct {
	ID        string
	CallID    string
	Name      string
	Arguments strings.Builder
	Freeform  bool
	started   bool
	ended     bool
}

type responsesState struct {
	started    time.Time
	toolCalls  map[string]*toolCallBuilder
	toolOrder  []string
	text       strings.Builder
	responseID string
	emitted    bool
	done       bool
}

func newResponsesState() *responsesState {
	return &responsesState{started: time.Now(), toolCalls: map[string]*toolCallBuilder{}}
}

func (state *responsesState) outputInputItems() []inputItem {
	items := make([]inputItem, 0, len(state.toolOrder)+1)
	if state.text.Len() > 0 {
		items = append(items, inputItem{
			Type:    "message",
			Role:    "assistant",
			Content: []contentItem{{Type: "output_text", Text: state.text.String()}},
		})
	}
	for _, key := range state.toolOrder {
		builder := state.toolCalls[key]
		if builder == nil || builder.ID == "" || builder.Name == "" {
			continue
		}
		callID := builder.CallID
		if callID == "" {
			callID = builder.ID
		}
		items = append(items, toolCallInputItem(callID, builder.Name, builder.Arguments.String(), builder.Freeform))
	}
	return items
}

func toolCallInputItem(callID, name, arguments string, freeform bool) inputItem {
	if freeform {
		return inputItem{Type: "custom_tool_call", CallID: callID, Name: name, Input: arguments}
	}
	if strings.TrimSpace(arguments) == "" {
		arguments = "{}"
	}
	return inputItem{Type: "function_call", CallID: callID, Name: name, Arguments: arguments}
}

func (p *CodexProvider) buildResponsesRequest(request qgruntime.CompletionRequest) (*responsesRequest, error) {
	if p.inner == nil || strings.TrimSpace(p.inner.model) == "" {
		return nil, errors.New("codex provider: model is required")
	}
	req := &responsesRequest{
		Model:             p.inner.model,
		Input:             []inputItem{},
		ToolChoice:        "auto",
		ParallelToolCalls: true,
		Stream:            true,
		PromptCacheKey:    request.PromptCacheKey,
	}
	instructions := []string{}
	customCallIDs := map[string]string{}
	for _, msg := range request.Messages {
		switch msg.Role {
		case qgruntime.MessageRoleSystem:
			if content := strings.TrimSpace(msg.Content); content != "" {
				instructions = append(instructions, content)
			}
		case qgruntime.MessageRoleUser:
			req.Input = append(req.Input, p.userInputItem(msg))
		case qgruntime.MessageRoleAssistant:
			items, err := p.assistantInputItems(msg)
			if err != nil {
				return nil, err
			}
			req.Input = append(req.Input, items...)
			for _, call := range msg.ToolCalls {
				if call.Freeform && call.ID != "" {
					customCallIDs[call.ID] = providerCallID(call)
				}
			}
		case qgruntime.MessageRoleTool:
			if msg.ToolCallID == "" {
				return nil, fmt.Errorf("codex provider: tool message missing tool call id")
			}
			outputType := "function_call_output"
			callID := msg.ToolCallProviderID
			if callID == "" {
				callID = msg.ToolCallID
			}
			if customID, custom := customCallIDs[msg.ToolCallID]; custom {
				outputType = "custom_tool_call_output"
				callID = customID
			}
			output := msg.Content
			req.Input = append(req.Input, inputItem{
				Type:   outputType,
				CallID: callID,
				Output: &output,
			})
		default:
			return nil, fmt.Errorf("codex provider: unsupported message role %q", msg.Role)
		}
	}
	req.Instructions = strings.Join(instructions, "\n\n")
	for _, tool := range request.Tools {
		definition := tool
		if definition.Name == "apply_patch" && definition.Type == qgruntime.ToolDefinitionFreeform {
			definition.Description = "The apply_patch tool edits files from a raw structured patch. Use absolute file paths in patch headers to target a granted extra write root. Do not wrap the patch in JSON."
			definition.Format = &qgruntime.ToolDefinitionFormat{Type: "grammar", Syntax: "lark", Definition: applyPatchLarkGrammar}
		}
		wireTool := responsesTool{
			Type:        string(definition.Type),
			Name:        definition.Name,
			Description: definition.Description,
			Parameters:  definition.Parameters,
			Format:      definition.Format,
		}
		if wireTool.Type == "" {
			wireTool.Type = string(qgruntime.ToolDefinitionFunction)
		}
		if wireTool.Type == string(qgruntime.ToolDefinitionFreeform) {
			wireTool.Parameters = nil
		} else {
			wireTool.Parameters = normalizeToolParameters(wireTool.Parameters)
		}
		req.Tools = append(req.Tools, wireTool)
	}
	if effort := openAIReasoningEffort(request.ReasoningEffort); effort != "" {
		req.Reasoning = &responsesReasoning{Effort: effort, Summary: "auto"}
		req.Include = []string{reasoningEncryptedContent}
	}
	return req, nil
}

func providerCallID(call qgruntime.ToolCall) string {
	if call.ProviderCallID != "" {
		return call.ProviderCallID
	}
	return call.ID
}

func (p *CodexProvider) userInputItem(msg qgruntime.Message) inputItem {
	parts := []contentItem{}
	if msg.Content != "" {
		parts = append(parts, contentItem{Type: "input_text", Text: msg.Content})
	}
	for _, image := range msg.Images {
		encoded := base64.StdEncoding.EncodeToString(image.Data)
		parts = append(parts, contentItem{
			Type:     "input_image",
			ImageURL: "data:" + image.MediaType + ";base64," + encoded,
		})
	}
	return inputItem{Type: "message", Role: "user", Content: parts}
}

func (p *CodexProvider) assistantInputItems(msg qgruntime.Message) ([]inputItem, error) {
	items := []inputItem{}
	if msg.Content != "" {
		items = append(items, inputItem{
			Type:    "message",
			Role:    "assistant",
			Content: []contentItem{{Type: "output_text", Text: msg.Content}},
		})
	}
	for _, tc := range msg.ToolCalls {
		if tc.ID == "" {
			return nil, errors.New("codex provider: assistant tool call missing id")
		}
		if tc.Name == "" {
			return nil, errors.New("codex provider: assistant tool call missing name")
		}
		items = append(items, toolCallInputItem(providerCallID(tc), tc.Name, tc.Arguments, tc.Freeform))
	}
	return items, nil
}

func (p *CodexProvider) streamResponses(
	ctx context.Context,
	body []byte,
	sessionID string,
	events chan<- qgruntime.StreamEvent,
) {
	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()

	inner := p.inner
	response, err := providerio.SendWithAuthRetry(streamCtx, inner.httpClient, http.MethodPost, inner.endpoint, body,
		p.authHeaders(), inner.oauthResolver,
		func(request *http.Request) {
			p.applyRequestHeaders(request, sessionID)
		}, 0)
	if err != nil {
		message := "provider stream error: " + err.Error()
		if ctxErr := ctx.Err(); ctxErr != nil {
			message = "provider stream error: " + ctxErr.Error()
		} else if humanized, ok := providerio.UpstreamUnreachable(err.Error()); ok {
			message = humanized
		}
		p.emitError(ctx, events, p.redact(message))
		return
	}
	defer func() {
		_ = response.Body.Close()
	}()

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		p.emitResponsesHTTPError(ctx, response, events)
		return
	}

	state := newResponsesState()
	err = providerio.ScanSSEDataWithContext(streamCtx, cancelStream, response.Body, inner.streamIdleTimeout, func(data string) bool {
		return p.emitResponsesEvent(ctx, data, state, events)
	})
	if state.done {
		return
	}
	switch {
	case errors.Is(err, providerio.ErrStreamIdle) || errors.Is(err, providerio.ErrStreamStalled):
		p.emitError(ctx, events, p.redact("provider stream error: "+providerio.StreamTimeoutMessage(err, inner.streamIdleTimeout)))
	case errors.Is(err, io.ErrUnexpectedEOF):
		p.emitError(ctx, events, p.redact("provider stream error: upstream closed the stream before response.completed: "+err.Error()))
	case err != nil:
		p.emitError(ctx, events, p.redact("provider stream error: "+err.Error()))
	default:
		providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
			Type:         qgruntime.StreamEventDone,
			FinishReason: qgruntime.FinishReasonLength,
		})
	}
}

func (p *CodexProvider) authHeaders() providerio.AuthHeaders {
	return providerio.AuthHeaders{
		APIKey:            p.inner.apiKey,
		DefaultAuthHeader: "Authorization",
		DefaultAuthScheme: "Bearer",
		AuthHeader:        p.inner.authHeader,
		AuthScheme:        p.inner.authScheme,
		AuthHeaderValue:   p.inner.authHeaderValue,
		CustomHeaders:     p.inner.customHeaders,
	}
}

func (p *CodexProvider) emitError(ctx context.Context, events chan<- qgruntime.StreamEvent, message string) {
	providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventError, Error: message})
}

func (p *CodexProvider) emitResponsesHTTPError(
	ctx context.Context,
	response *http.Response,
	events chan<- qgruntime.StreamEvent,
) {
	body, _ := io.ReadAll(io.LimitReader(response.Body, 64*1024))
	message := strings.TrimSpace(string(body))
	var parsed struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
		Detail  string `json:"detail"`
	}
	if err := json.Unmarshal(body, &parsed); err == nil {
		for _, candidate := range []string{parsed.Error.Message, parsed.Message, parsed.Detail} {
			if strings.TrimSpace(candidate) != "" {
				message = strings.TrimSpace(candidate)
				break
			}
		}
	}
	if message == "" {
		message = response.Status
	}
	if humanized, ok := providerio.UpstreamUnreachable(message); ok {
		p.emitError(ctx, events, p.redact(humanized))
		return
	}
	statusErr := &providerio.StatusError{
		StatusCode: response.StatusCode,
		RetryAfter: providerio.RetryAfter(response),
		Message:    p.classifiedError(response.StatusCode, message),
	}
	providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventError, Error: statusErr.Message, Err: statusErr})
}

func (p *CodexProvider) emitResponsesEvent(
	ctx context.Context,
	data string,
	state *responsesState,
	events chan<- qgruntime.StreamEvent,
) bool {
	var event responsesEvent
	if err := json.Unmarshal([]byte(data), &event); err != nil {
		p.emitError(ctx, events, p.redact("provider stream error: malformed Responses event: "+err.Error()))
		state.done = true
		return false
	}
	return p.emitParsedResponsesEvent(ctx, &event, state, events)
}

func (p *CodexProvider) emitParsedResponsesEvent(
	ctx context.Context,
	event *responsesEvent,
	state *responsesState,
	events chan<- qgruntime.StreamEvent,
) bool {
	if event.Type == "" {
		p.emitError(ctx, events, p.redact("provider stream error: Responses event missing required `type` field"))
		state.done = true
		return false
	}
	switch event.Type {
	case responsesEventCreated, responsesEventInProgress,
		responsesEventContentPartAdded, responsesEventContentPartDone,
		responsesEventOutputTextDone:
		if event.Response != nil && event.Response.ID != "" {
			state.responseID = event.Response.ID
		}
		return true
	case responsesEventOutputItemAdded:
		p.handleOutputItemAdded(ctx, event, state, events)
		return true
	case responsesEventOutputTextDelta:
		if event.Delta != "" {
			state.emitted = true
			state.text.WriteString(event.Delta)
			providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
				Type:    qgruntime.StreamEventText,
				Content: event.Delta,
			})
		}
		return true
	case responsesEventReasoningDelta:
		if event.Delta != "" {
			state.emitted = true
			providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
				Type:    qgruntime.StreamEventReasoning,
				Content: event.Delta,
			})
		}
		return true
	case responsesEventFunctionArgsDelta:
		p.handleToolInputDelta(ctx, event, state, events, false)
		return true
	case responsesEventCustomInputDelta:
		p.handleToolInputDelta(ctx, event, state, events, true)
		return true
	case responsesEventOutputItemDone:
		p.handleOutputItemDone(ctx, event, state, events)
		return true
	case responsesEventCompleted, responsesEventFailed, responsesEventIncomplete:
		return p.handleTerminalResponse(ctx, event, state, events)
	case responsesEventError, responsesEventBareError:
		p.emitError(ctx, events, p.redact(event.errorMessage()))
		state.done = true
		return false
	default:
		return true
	}
}

func (p *CodexProvider) handleOutputItemAdded(
	ctx context.Context,
	event *responsesEvent,
	state *responsesState,
	events chan<- qgruntime.StreamEvent,
) {
	if event.Item == nil {
		return
	}
	switch event.Item.Type {
	case "function_call", "custom_tool_call":
		key := p.toolCallKey(event)
		if key == "" {
			return
		}
		builder, exists := state.toolCalls[key]
		if !exists {
			builder = &toolCallBuilder{ID: key, Freeform: event.Item.Type == "custom_tool_call"}
			state.toolCalls[key] = builder
			state.toolOrder = append(state.toolOrder, key)
		}
		if event.Item.CallID != "" {
			builder.CallID = event.Item.CallID
		}
		if event.Item.Name != "" {
			builder.Name = event.Item.Name
		}
		builder.Freeform = builder.Freeform || event.Item.Type == "custom_tool_call"
		if builder.Freeform && event.Item.Input != "" && builder.Arguments.Len() == 0 {
			builder.Arguments.WriteString(event.Item.Input)
		}
		state.emitted = true
		if !builder.started {
			providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
				Type:               qgruntime.StreamEventToolCallStart,
				ToolCallID:         key,
				ToolCallProviderID: builder.CallID,
				ToolName:           builder.Name,
				ToolCallFreeform:   builder.Freeform,
			})
			builder.started = true
		}
	}
}

func (p *CodexProvider) handleToolInputDelta(
	ctx context.Context,
	event *responsesEvent,
	state *responsesState,
	events chan<- qgruntime.StreamEvent,
	freeform bool,
) {
	key := p.toolCallKey(event)
	if key == "" {
		return
	}
	builder, ok := state.toolCalls[key]
	if !ok {
		builder = &toolCallBuilder{ID: key, Freeform: freeform}
		state.toolCalls[key] = builder
		state.toolOrder = append(state.toolOrder, key)
	}
	builder.Freeform = builder.Freeform || freeform
	if event.CallID != "" && builder.CallID == "" {
		builder.CallID = event.CallID
	}
	builder.Arguments.WriteString(event.Delta)
	state.emitted = true
	providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
		Type:              qgruntime.StreamEventToolCallDelta,
		ToolCallID:        key,
		ArgumentsFragment: event.Delta,
	})
}

func (p *CodexProvider) handleOutputItemDone(
	ctx context.Context,
	event *responsesEvent,
	state *responsesState,
	events chan<- qgruntime.StreamEvent,
) {
	if event.Item == nil || (event.Item.Type != "function_call" && event.Item.Type != "custom_tool_call") {
		return
	}
	key := p.toolCallKey(event)
	if key == "" {
		return
	}
	builder, ok := state.toolCalls[key]
	if !ok {
		builder = &toolCallBuilder{ID: key, Freeform: event.Item.Type == "custom_tool_call"}
		state.toolCalls[key] = builder
		state.toolOrder = append(state.toolOrder, key)
	}
	if event.Item.Name != "" {
		builder.Name = event.Item.Name
	}
	if event.Item.CallID != "" {
		builder.CallID = event.Item.CallID
	}
	builder.Freeform = builder.Freeform || event.Item.Type == "custom_tool_call"
	if !builder.started {
		providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
			Type:               qgruntime.StreamEventToolCallStart,
			ToolCallID:         key,
			ToolCallProviderID: builder.CallID,
			ToolName:           builder.Name,
			ToolCallFreeform:   builder.Freeform,
		})
		builder.started = true
	}
	finalInput := event.Item.Arguments
	if builder.Freeform {
		finalInput = event.Item.Input
	}
	if finalInput != "" && builder.Arguments.Len() == 0 {
		builder.Arguments.WriteString(finalInput)
		providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
			Type:              qgruntime.StreamEventToolCallDelta,
			ToolCallID:        key,
			ArgumentsFragment: finalInput,
		})
	}
	providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
		Type:       qgruntime.StreamEventToolCallEnd,
		ToolCallID: key,
		ToolName:   builder.Name,
	})
	builder.ended = true
	state.emitted = true
}

func (p *CodexProvider) handleTerminalResponse(
	ctx context.Context,
	event *responsesEvent,
	state *responsesState,
	events chan<- qgruntime.StreamEvent,
) bool {
	state.done = true
	if event.Response == nil {
		switch event.Type {
		case responsesEventFailed:
			p.emitError(ctx, events, "codex: response.failed with no error detail")
		case responsesEventIncomplete:
			providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventDone, FinishReason: qgruntime.FinishReasonLength})
		default:
			providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventDone})
		}
		return false
	}
	state.responseID = event.Response.ID
	if event.Response.Usage != nil {
		p.emitUsage(ctx, *event.Response.Usage, state, events)
	}
	if event.Response.Error != nil {
		p.emitError(ctx, events, p.redact(event.Response.Error.Message))
		return false
	}
	if event.Type == responsesEventFailed || event.Response.Status == "failed" {
		msg := "codex: response.failed with no error detail"
		if status := strings.TrimSpace(event.Response.Status); status != "" {
			msg = fmt.Sprintf("codex: response.failed (status %q) with no error detail", status)
		}
		p.emitError(ctx, events, msg)
		return false
	}
	if event.Type == responsesEventIncomplete || event.Response.Status == "incomplete" {
		providerio.SendEvent(ctx, events, qgruntime.StreamEvent{
			Type:         qgruntime.StreamEventDone,
			FinishReason: incompleteFinishReason(event.Response.IncompleteDetails),
			ResponseID:   event.Response.ID,
		})
		return false
	}
	providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventDone, ResponseID: event.Response.ID})
	return false
}

func incompleteFinishReason(details *incompleteDetails) string {
	if details != nil && details.Reason == "content_filter" {
		return qgruntime.FinishReasonContentFilter
	}
	return qgruntime.FinishReasonLength
}

func (p *CodexProvider) emitUsage(ctx context.Context, payload usagePayload, state *responsesState, events chan<- qgruntime.StreamEvent) {
	usage := qgruntime.Usage{
		ModelID:      p.inner.model,
		Elapsed:      time.Since(state.started),
		InputTokens:  payload.InputTokens,
		OutputTokens: payload.OutputTokens,
	}
	if payload.InputTokensDetails != nil {
		usage.CachedInputTokens = payload.InputTokensDetails.CachedTokens
		usage.CacheWriteTokens = payload.InputTokensDetails.CacheWriteTokens
	}
	if payload.OutputTokensDetails != nil {
		usage.ReasoningTokens = payload.OutputTokensDetails.ReasoningTokens
	}
	providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventUsage, Usage: usage})
}

func (p *CodexProvider) toolCallKey(event *responsesEvent) string {
	if event.ItemID != "" {
		return event.ItemID
	}
	if event.Item != nil && event.Item.ID != "" {
		return event.Item.ID
	}
	if event.Item != nil && event.Item.CallID != "" {
		return event.Item.CallID
	}
	if event.CallID != "" {
		return event.CallID
	}
	if event.OutputIndex != nil {
		return fmt.Sprintf("output-%d", *event.OutputIndex)
	}
	return ""
}

func (p *CodexProvider) redact(message string) string {
	if p.inner == nil {
		return providerio.Redact(message)
	}
	return p.inner.redact(message)
}

func (p *CodexProvider) classifiedError(statusCode int, message string) string {
	if p.inner == nil {
		return providerio.ClassifiedError(statusCode, message)
	}
	return p.inner.classifiedError(statusCode, message)
}
