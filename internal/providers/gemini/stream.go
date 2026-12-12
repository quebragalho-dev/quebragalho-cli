package gemini

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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

type Stream struct {
	HTTPClient  *http.Client
	URL         string
	Auth        providerio.AuthHeaders
	Resolver    providerio.TokenResolver
	SetHeaders  func(*http.Request)
	IdleTimeout time.Duration
	Wrapped     bool
	Classify    func(statusCode int, message string) string
	Redact      func(message string) string
}

type streamState struct {
	inputTokens     int
	outputTokens    int
	reasoningTokens int
	cachedTokens    int
	hasUsage        bool
	toolIDPrefix    string
	toolCount       int
	finishReason    string
	finished        bool
	done            bool
}

func (stream Stream) Run(ctx context.Context, body []byte, events chan<- qgruntime.StreamEvent) {
	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()

	response, err := providerio.SendWithAuthRetry(streamCtx, stream.HTTPClient, http.MethodPost, stream.URL, body, stream.Auth, stream.Resolver, stream.SetHeaders, 0)
	if err != nil {
		stream.EmitSendError(ctx, err, events)
		return
	}
	defer func() {
		_ = response.Body.Close()
	}()

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		stream.emitHTTPError(ctx, response, events)
		return
	}

	state := &streamState{}
	err = providerio.ScanSSEDataWithContext(streamCtx, cancelStream, response.Body, stream.IdleTimeout, func(data string) bool {
		return stream.emitData(ctx, data, state, events)
	})
	stream.finish(ctx, err, state, events)
}

func (stream Stream) EmitSendError(ctx context.Context, err error, events chan<- qgruntime.StreamEvent) {
	message := "provider stream error: " + err.Error()
	if ctxErr := ctx.Err(); ctxErr != nil {
		message = "provider stream error: " + ctxErr.Error()
	} else if humanized, ok := providerio.UpstreamUnreachable(err.Error()); ok {
		message = humanized
	}
	stream.emitError(ctx, stream.redact(message), events)
}

func (stream Stream) finish(ctx context.Context, err error, state *streamState, events chan<- qgruntime.StreamEvent) {
	if state.done {
		return
	}
	if errors.Is(err, providerio.ErrStreamIdle) || errors.Is(err, providerio.ErrStreamStalled) {
		stream.emitError(ctx, stream.redact("provider stream error: "+providerio.StreamTimeoutMessage(err, stream.IdleTimeout)), events)
		return
	}
	if errors.Is(err, io.ErrUnexpectedEOF) && state.finished {
		err = nil
	}
	if err != nil {
		message := err.Error()
		if errors.Is(err, io.ErrUnexpectedEOF) {
			message = "upstream closed the stream before a finishReason: " + message
		}
		stream.emitError(ctx, stream.redact("provider stream error: "+message), events)
		return
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		stream.emitError(ctx, stream.redact("provider stream error: "+ctxErr.Error()), events)
		return
	}
	stream.emitDone(ctx, state, events)
}

func (stream Stream) decode(data string) (streamPayload, error) {
	var payload streamPayload
	if !stream.Wrapped {
		err := json.Unmarshal([]byte(data), &payload)
		return payload, err
	}
	var envelope struct {
		Response *streamPayload `json:"response"`
		Error    *apiError      `json:"error"`
	}
	if err := json.Unmarshal([]byte(data), &envelope); err != nil {
		return payload, err
	}
	if envelope.Response != nil {
		payload = *envelope.Response
	}
	if envelope.Error != nil {
		payload.Error = envelope.Error
	}
	return payload, nil
}

func (stream Stream) emitData(ctx context.Context, data string, state *streamState, events chan<- qgruntime.StreamEvent) bool {
	payload, err := stream.decode(data)
	if err != nil {
		stream.emitError(ctx, stream.redact("provider stream error: malformed JSON: "+err.Error()), events)
		state.done = true
		return false
	}
	if payload.Error != nil {
		message := firstNonEmpty(payload.Error.Message, payload.Error.Status, "Gemini stream error")
		status := payload.Error.Code
		if status == 0 {
			status = http.StatusInternalServerError
		}
		stream.emitError(ctx, stream.classify(status, message), events)
		state.done = true
		return false
	}
	if payload.PromptFeedback != nil && payload.PromptFeedback.BlockReason != "" {
		message := firstNonEmpty(payload.PromptFeedback.BlockReasonMessage, payload.PromptFeedback.BlockReason)
		stream.emitError(ctx, stream.redact("provider error: Content blocked: "+message), events)
		state.done = true
		return false
	}
	if payload.UsageMetadata != nil {
		state.inputTokens = payload.UsageMetadata.PromptTokenCount
		state.reasoningTokens = payload.UsageMetadata.ThoughtsTokenCount
		state.outputTokens = payload.UsageMetadata.CandidatesTokenCount + state.reasoningTokens
		state.cachedTokens = payload.UsageMetadata.CachedContentTokenCount
		state.hasUsage = true
	}
	for _, candidate := range payload.Candidates {
		if candidate.FinishReason != "" {
			state.finished = true
		}
		if reason := mapFinishReason(candidate.FinishReason); reason != "" {
			state.finishReason = reason
		}
		if candidate.Content == nil {
			continue
		}
		for _, part := range candidate.Content.Parts {
			if part.Thought {
				continue
			}
			if part.Text != "" {
				providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventText, Content: part.Text})
			}
			if part.FunctionCall != nil {
				if part.FunctionCall.Name == "" {
					providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventToolCallDropped})
					continue
				}
				if !stream.emitToolCall(ctx, *part.FunctionCall, part.ThoughtSignature, state, events) {
					state.done = true
					return false
				}
			}
		}
	}
	for _, functionCall := range payload.FunctionCalls {
		if functionCall.Name == "" {
			providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventToolCallDropped})
			continue
		}
		if !stream.emitToolCall(ctx, functionCall, "", state, events) {
			state.done = true
			return false
		}
	}
	return true
}

func (stream Stream) emitDone(ctx context.Context, state *streamState, events chan<- qgruntime.StreamEvent) {
	if state.hasUsage {
		usage, err := qgruntime.NormalizeUsage(qgruntime.TokenUsage{
			InputTokens:       state.inputTokens,
			OutputTokens:      state.outputTokens,
			ReasoningTokens:   state.reasoningTokens,
			CachedInputTokens: state.cachedTokens,
		})
		if err == nil {
			providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventUsage, Usage: usage})
		}
	}
	providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventDone, FinishReason: state.finishReason})
	state.done = true
}

func (stream Stream) emitToolCall(ctx context.Context, functionCall functionCall, signature string, state *streamState, events chan<- qgruntime.StreamEvent) bool {
	id := functionCall.ID
	if id == "" {
		id = state.syntheticToolID()
	}
	args, err := normalizeFunctionCallArgs(firstNonNil(functionCall.Args, functionCall.Arguments), functionCall.Name)
	if err != nil {
		stream.emitError(ctx, stream.redact("provider error: "+err.Error()), events)
		return false
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		stream.emitError(ctx, stream.redact("provider error: "+err.Error()), events)
		return false
	}
	providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventToolCallStart, ToolCallID: id, ToolName: functionCall.Name, ToolCallSignature: signature})
	providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventToolCallDelta, ToolCallID: id, ArgumentsFragment: string(encoded)})
	providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: id})
	return true
}

func (state *streamState) syntheticToolID() string {
	if state.toolIDPrefix == "" {
		var random [6]byte
		_, _ = rand.Read(random[:])
		state.toolIDPrefix = "gemini_tool_" + hex.EncodeToString(random[:])
	}
	state.toolCount++
	return fmt.Sprintf("%s_%d", state.toolIDPrefix, state.toolCount)
}

func (stream Stream) emitHTTPError(ctx context.Context, response *http.Response, events chan<- qgruntime.StreamEvent) {
	body, _ := io.ReadAll(io.LimitReader(response.Body, 64*1024))
	statusErr := &providerio.StatusError{
		StatusCode: response.StatusCode,
		RetryAfter: providerio.RetryAfter(response),
		Message:    stream.classify(response.StatusCode, ParseErrorMessage(body, response.Status)),
	}
	providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventError, Error: statusErr.Message, Err: statusErr})
}

func (stream Stream) emitError(ctx context.Context, message string, events chan<- qgruntime.StreamEvent) {
	providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventError, Error: message})
}

func (stream Stream) classify(statusCode int, message string) string {
	if stream.Classify == nil {
		return providerio.ClassifiedError(statusCode, message)
	}
	return stream.Classify(statusCode, message)
}

func (stream Stream) redact(message string) string {
	if stream.Redact == nil {
		return providerio.Redact(message)
	}
	return stream.Redact(message)
}

func normalizeFunctionCallArgs(value any, toolName string) (map[string]any, error) {
	if value == nil {
		return map[string]any{}, nil
	}
	object, ok := value.(map[string]any)
	if !ok || object == nil {
		return nil, fmt.Errorf("qg Gemini provider requires streamed tool arguments for %s to be a JSON object", toolName)
	}
	return object, nil
}

func ParseErrorMessage(body []byte, status string) string {
	var parsed struct {
		Error   apiError `json:"error"`
		Message string   `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err == nil {
		if message := firstNonEmpty(parsed.Error.Message, parsed.Message); message != "" {
			return message
		}
	}
	if trimmed := strings.TrimSpace(string(body)); trimmed != "" {
		return trimmed
	}
	return status
}

func mapFinishReason(reason string) string {
	switch reason {
	case "", "STOP", "FINISH_REASON_UNSPECIFIED":
		return ""
	case "MAX_TOKENS":
		return qgruntime.FinishReasonLength
	case "SAFETY", "PROHIBITED_CONTENT", "BLOCKLIST", "SPII", "RECITATION", "IMAGE_SAFETY":
		return qgruntime.FinishReasonContentFilter
	default:
		return reason
	}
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

func firstNonNil(values ...any) any {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}
