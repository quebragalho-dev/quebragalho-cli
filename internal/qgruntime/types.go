package qgruntime

import (
	"context"
	"strings"
	"time"
)

type MessageRole string

type StreamEventType string

type AgentEventType string

const (
	MessageRoleSystem    MessageRole = "system"
	MessageRoleUser      MessageRole = "user"
	MessageRoleAssistant MessageRole = "assistant"
	MessageRoleTool      MessageRole = "tool"
)

const (
	AgentEventText       AgentEventType = "text"
	AgentEventToolCall   AgentEventType = "tool_call"
	AgentEventToolResult AgentEventType = "tool_result"
	AgentEventThinking   AgentEventType = "thinking"
	AgentEventUsage      AgentEventType = "usage"
	AgentEventPlanUpdate AgentEventType = "plan_update"
	AgentEventError      AgentEventType = "error"
	AgentEventTurnEnd    AgentEventType = "turn_end"
)

const (
	StreamEventText            StreamEventType = "text"
	StreamEventReasoning       StreamEventType = "reasoning"
	StreamEventToolCallStart   StreamEventType = "tool-call-start"
	StreamEventToolCallDelta   StreamEventType = "tool-call-delta"
	StreamEventToolCallEnd     StreamEventType = "tool-call-end"
	StreamEventToolCallDropped StreamEventType = "tool-call-dropped"
	StreamEventUsage           StreamEventType = "usage"
	StreamEventDone            StreamEventType = "done"
	StreamEventError           StreamEventType = "error"
)

const (
	FinishReasonLength        = "length"
	FinishReasonContentFilter = "content_filter"
)

type ToolCall struct {
	ID             string
	ProviderCallID string
	Name           string
	Arguments      string
	Freeform       bool
	Signature      string
}

type ReasoningBlock struct {
	Provider  string
	Type      string
	Text      string
	Signature string
	Data      string
}

type Message struct {
	Role               MessageRole
	Content            string
	ToolCalls          []ToolCall
	ToolCallID         string
	ToolCallProviderID string
	IsError            bool
	ChangedFiles       []string
	Images             []ImageBlock
	Reasoning          []ReasoningBlock
}

type ToolDefinitionType string

const (
	ToolDefinitionFunction ToolDefinitionType = "function"
	ToolDefinitionFreeform ToolDefinitionType = "custom"
)

type ToolDefinitionFormat struct {
	Type       string `json:"type"`
	Syntax     string `json:"syntax"`
	Definition string `json:"definition"`
}

type ToolDefinition struct {
	Name        string
	Description string
	Parameters  map[string]any
	Type        ToolDefinitionType
	Format      *ToolDefinitionFormat
}

type TokenUsage struct {
	InputTokens       int
	PromptTokens      int
	CachedInputTokens int
	CacheWriteTokens  int
	OutputTokens      int
	CompletionTokens  int
	ReasoningTokens   int
}

type Usage struct {
	ModelID           string
	Elapsed           time.Duration
	InputTokens       int
	OutputTokens      int
	PromptTokens      int
	CompletionTokens  int
	CachedInputTokens int
	CacheWriteTokens  int
	ReasoningTokens   int
	Summarizer        bool
}

func (usage Usage) TotalTokens() int {
	return usage.EffectiveInputTokens() + usage.EffectiveOutputTokens()
}

func (usage Usage) EffectiveInputTokens() int {
	if usage.InputTokens != 0 {
		return usage.InputTokens
	}
	return usage.PromptTokens
}

func (usage Usage) EffectiveOutputTokens() int {
	if usage.OutputTokens != 0 {
		return usage.OutputTokens
	}
	return usage.CompletionTokens
}

func (usage Usage) BillableOutputTokens() int {
	return usage.EffectiveOutputTokens()
}

func (usage Usage) VisibleOutputTokens() int {
	visible := usage.EffectiveOutputTokens() - usage.ReasoningTokens
	if visible < 0 {
		return 0
	}
	return visible
}

type StreamEvent struct {
	Type               StreamEventType
	Content            string
	ToolCallID         string
	ToolCallProviderID string
	ToolName           string
	ToolCallSignature  string
	ToolCallFreeform   bool
	ArgumentsFragment  string
	Usage              Usage
	Error              string
	Err                error
	ResponseID         string
	FinishReason       string
	ReasoningBlocks    []ReasoningBlock
}

type CompletionRequest struct {
	Messages        []Message
	Tools           []ToolDefinition
	ReasoningEffort string
	PromptCacheKey  string
	MaxTokens       int
}

type Provider interface {
	StreamCompletion(ctx context.Context, request CompletionRequest) (<-chan StreamEvent, error)
}

type ImageBlock struct {
	MediaType string
	Data      []byte
}

func NormalizeImageMediaType(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	if rest, ok := strings.CutPrefix(s, "data:"); ok {
		if i := strings.IndexByte(rest, ';'); i >= 0 {
			s = rest[:i]
		} else {
			s = rest
		}
		s = strings.TrimSpace(s)
	}
	switch s {
	case "png", "image/png":
		return "image/png"
	case "jpeg", "jpg", "image/jpeg", "image/jpg":
		return "image/jpeg"
	case "gif", "image/gif":
		return "image/gif"
	case "webp", "image/webp":
		return "image/webp"
	default:
		return ""
	}
}
