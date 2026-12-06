package qgruntime

import (
	"context"
	"fmt"
	"strings"
	"time"
)

type CollectedStream struct {
	Text             string
	ToolCalls        []ToolCall
	Usage            Usage
	Error            string
	Err              error
	DroppedToolCalls int
	FinishReason     string
	ReasoningBlocks  []ReasoningBlock
	HasReasoning     bool
}

type CollectOptions struct {
	OnText          func(string)
	OnReasoning     func(string)
	OnUsage         func(Usage)
	OnUsageProgress func(Usage)
	OnToolCallStart func(id, name string)
	OnToolCallDelta func(id, fragment string)
}

func SeedMessagesWithImages(systemPrompt string, userPrompt string, images []ImageBlock) []Message {
	return []Message{
		{Role: MessageRoleSystem, Content: systemPrompt},
		{Role: MessageRoleUser, Content: userPrompt, Images: CloneImageBlocks(images)},
	}
}

func CloneImageBlocks(in []ImageBlock) []ImageBlock {
	if len(in) == 0 {
		return nil
	}
	out := make([]ImageBlock, len(in))
	for index, block := range in {
		out[index] = ImageBlock{
			MediaType: block.MediaType,
			Data:      append([]byte(nil), block.Data...),
		}
	}
	return out
}

func CollectStream(ctx context.Context, events <-chan StreamEvent) CollectedStream {
	return CollectStreamWithOptions(ctx, events, CollectOptions{})
}

func CollectStreamWithOptions(ctx context.Context, events <-chan StreamEvent, options CollectOptions) CollectedStream {
	collected := CollectedStream{}
	collector := newToolCallCollector()
	usageSeen := false
	var firstOutput time.Time
	var measured Usage
	progress := func() {
		if options.OnUsageProgress != nil {
			options.OnUsageProgress(measured)
		}
	}
	progress()
	finish := func() CollectedStream {
		collector.flush(&collected)
		if !firstOutput.IsZero() {
			collected.Usage.Elapsed = time.Since(firstOutput)
		}
		if usageSeen && options.OnUsage != nil {
			options.OnUsage(collected.Usage)
		}
		if usageSeen {
			progress()
		}
		return collected
	}

	for {
		select {
		case <-ctx.Done():
			collected.Error = ctx.Err().Error()
			return finish()
		case event, ok := <-events:
			if !ok {
				return finish()
			}

			if event.FinishReason != "" {
				collected.FinishReason = event.FinishReason
			}
			if len(event.ReasoningBlocks) > 0 {
				collected.ReasoningBlocks = append(collected.ReasoningBlocks, event.ReasoningBlocks...)
			}

			if firstOutput.IsZero() && ((event.Type == StreamEventText || event.Type == StreamEventReasoning) && event.Content != "" || event.Type == StreamEventToolCallDelta && event.ArgumentsFragment != "") {
				firstOutput = time.Now()
			}
			switch event.Type {
			case StreamEventText:
				collector.text.WriteString(event.Content)
				if options.OnText != nil {
					options.OnText(event.Content)
				}
			case StreamEventReasoning:
				if strings.TrimSpace(event.Content) != "" {
					collected.HasReasoning = true
				}
				if options.OnReasoning != nil {
					options.OnReasoning(event.Content)
				}
			case StreamEventToolCallStart:
				collector.start(event.ToolCallID, event.ToolCallProviderID, event.ToolName, event.ToolCallSignature, event.ToolCallFreeform)
				if options.OnToolCallStart != nil {
					options.OnToolCallStart(event.ToolCallID, event.ToolName)
				}
			case StreamEventToolCallDelta:
				collector.delta(event.ToolCallID, event.ArgumentsFragment)
				if options.OnToolCallDelta != nil {
					options.OnToolCallDelta(event.ToolCallID, event.ArgumentsFragment)
				}
			case StreamEventToolCallEnd:
				collector.end(event.ToolCallID)
			case StreamEventToolCallDropped:
				collected.DroppedToolCalls++
			case StreamEventUsage:
				collected.Usage = mergeUsageSnapshot(collected.Usage, event.Usage)
				usageSeen = true
				measured = collected.Usage
				measured.Elapsed = 0
				if !firstOutput.IsZero() {
					measured.Elapsed = time.Since(firstOutput)
				}
				progress()
			case StreamEventError:
				collected.Error = event.Error
				collected.Err = event.Err
				return finish()
			case StreamEventDone:
				return finish()
			}
		}
	}
}

func mergeUsageSnapshot(left Usage, right Usage) Usage {
	inputTokens := left.EffectiveInputTokens()
	if value := right.EffectiveInputTokens(); value != 0 {
		inputTokens = value
	}

	outputTokens := left.EffectiveOutputTokens()
	if value := right.EffectiveOutputTokens(); value != 0 {
		outputTokens = value
	}

	cachedInputTokens := left.CachedInputTokens
	if right.CachedInputTokens != 0 {
		cachedInputTokens = right.CachedInputTokens
	}

	cacheWriteTokens := left.CacheWriteTokens
	if right.CacheWriteTokens != 0 {
		cacheWriteTokens = right.CacheWriteTokens
	}

	reasoningTokens := left.ReasoningTokens
	if right.ReasoningTokens != 0 {
		reasoningTokens = right.ReasoningTokens
	}

	usage, err := NormalizeUsage(TokenUsage{
		InputTokens:       inputTokens,
		OutputTokens:      outputTokens,
		CachedInputTokens: cachedInputTokens,
		CacheWriteTokens:  cacheWriteTokens,
		ReasoningTokens:   reasoningTokens,
	})
	if err != nil {
		return right
	}
	usage.ModelID = left.ModelID
	if right.ModelID != "" {
		usage.ModelID = right.ModelID
	}
	usage.Elapsed = max(left.Elapsed, right.Elapsed)
	return usage
}

type toolCallCollector struct {
	calls             map[string]*ToolCall
	order             []string
	openEmptyID       []string
	synthetic         int
	text              strings.Builder
	pendingEmptyDelta string
}

func newToolCallCollector() *toolCallCollector {
	return &toolCallCollector{calls: make(map[string]*ToolCall)}
}

func (collector *toolCallCollector) start(id string, providerCallID string, name string, signature string, freeform bool) {
	key := id
	if id == "" {
		if collector.pendingEmptyDelta != "" {
			key = collector.pendingEmptyDelta
			collector.pendingEmptyDelta = ""
		} else {
			collector.synthetic++
			key = fmt.Sprintf("\x00synthetic-%d", collector.synthetic)
			collector.openEmptyID = append(collector.openEmptyID, key)
		}
	}
	call := collector.ensure(key, id)
	if providerCallID != "" && call.ProviderCallID == "" {
		call.ProviderCallID = providerCallID
	}
	if name != "" && call.Name == "" {
		call.Name = name
	}
	if signature != "" && call.Signature == "" {
		call.Signature = signature
	}
	call.Freeform = call.Freeform || freeform
}

func (collector *toolCallCollector) delta(id string, fragment string) {
	key, ok := collector.resolveKey(id)
	if !ok {
		if id == "" {
			collector.synthetic++
			key = fmt.Sprintf("\x00synthetic-%d", collector.synthetic)
			collector.openEmptyID = append(collector.openEmptyID, key)
			collector.pendingEmptyDelta = key
		} else {
			key = id
		}
		collector.ensure(key, id)
	}
	collector.calls[key].Arguments += fragment
}

func (collector *toolCallCollector) end(id string) {
	if id == "" {
		if len(collector.openEmptyID) > 0 {
			closed := collector.openEmptyID[len(collector.openEmptyID)-1]
			collector.openEmptyID = collector.openEmptyID[:len(collector.openEmptyID)-1]
			if closed == collector.pendingEmptyDelta {
				collector.pendingEmptyDelta = ""
			}
		}
	}
}

func (collector *toolCallCollector) resolveKey(id string) (string, bool) {
	if id == "" {
		if len(collector.openEmptyID) == 0 {
			return "", false
		}
		return collector.openEmptyID[len(collector.openEmptyID)-1], true
	}
	if _, ok := collector.calls[id]; ok {
		return id, true
	}
	return "", false
}

func (collector *toolCallCollector) ensure(key string, id string) *ToolCall {
	if call, ok := collector.calls[key]; ok {
		return call
	}
	call := &ToolCall{ID: id}
	collector.calls[key] = call
	collector.order = append(collector.order, key)
	return call
}

func (collector *toolCallCollector) flush(collected *CollectedStream) {
	for _, key := range collector.order {
		call, ok := collector.calls[key]
		if !ok {
			continue
		}
		delete(collector.calls, key)
		if call.Name != "" {
			collected.ToolCalls = append(collected.ToolCalls, *call)
		} else {
			collected.DroppedToolCalls++
		}
	}
	collector.order = collector.order[:0]
	collector.openEmptyID = collector.openEmptyID[:0]
	collector.pendingEmptyDelta = ""
	collected.Text = collector.text.String()
}
