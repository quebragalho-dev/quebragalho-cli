package agent

import (
	"fmt"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

const (
	pruneProtectRecentTokens = 40000
	pruneMinReclaimTokens    = 20000
	pruneMinBodyTokens       = 200
)

func prunedPlaceholder(toolName string, originalTokens int) string {
	if toolName == "" {
		toolName = "tool"
	}
	return fmt.Sprintf("[pruned %s output (~%d tokens) to reclaim context — re-run the tool if you need it again]", toolName, originalTokens)
}

func pruneStaleToolOutput(messages []qgruntime.Message, preserveLast int) ([]qgruntime.Message, int) {
	if len(messages) == 0 {
		return messages, 0
	}
	if preserveLast < 0 {
		preserveLast = 0
	}

	type candidate struct {
		index  int
		tokens int
	}
	var candidates []candidate
	recentToolTokens := 0
	reclaimable := 0
	protectUntil := len(messages) - preserveLast // indices >= this are protected

	for i := len(messages) - 1; i >= 0; i-- {
		msg := messages[i]
		if msg.Role != qgruntime.MessageRoleTool {
			continue
		}
		bodyTokens := ApproxTextTokens(msg.Content)
		if i >= protectUntil {
			recentToolTokens += bodyTokens
			continue
		}
		if recentToolTokens < pruneProtectRecentTokens {
			recentToolTokens += bodyTokens
			continue
		}
		if bodyTokens < pruneMinBodyTokens || isPrunedPlaceholder(msg.Content) {
			continue
		}
		candidates = append(candidates, candidate{index: i, tokens: bodyTokens})
		reclaimable += bodyTokens
	}

	if reclaimable < pruneMinReclaimTokens || len(candidates) == 0 {
		return messages, 0
	}

	out := make([]qgruntime.Message, len(messages))
	copy(out, messages)
	reclaimed := 0
	for _, c := range candidates {
		toolName := toolNameForResult(out, c.index)
		newBody := prunedPlaceholder(toolName, c.tokens)
		reclaimed += c.tokens - ApproxTextTokens(newBody)
		out[c.index].Content = newBody
	}
	return out, reclaimed
}

func toolNameForResult(messages []qgruntime.Message, index int) string {
	id := messages[index].ToolCallID
	if id == "" {
		return ""
	}
	for j := index - 1; j >= 0; j-- {
		for _, call := range messages[j].ToolCalls {
			if call.ID == id {
				return call.Name
			}
		}
	}
	return ""
}

func isPrunedPlaceholder(content string) bool {
	return strings.HasPrefix(strings.TrimSpace(content), "[pruned ")
}

var supersedableReadTools = map[string]bool{
	"read_file":          true,
	"read_minified_file": true,
	"grep":               true,
	"glob":               true,
	"list_directory":     true,
}

func pruneSupersededReadResults(messages []qgruntime.Message) ([]qgruntime.Message, int) {
	type seenResultKey struct {
		call    string
		content string
	}
	seen := map[seenResultKey]struct{}{}
	out := messages
	reclaimed := 0
	copied := false

	for index := len(messages) - 1; index >= 0; index-- {
		message := messages[index]
		if message.Role != qgruntime.MessageRoleTool || isPrunedPlaceholder(message.Content) {
			continue
		}
		call, ok := toolCallForResult(messages, index)
		if !ok || !supersedableReadTools[call.Name] {
			continue
		}
		key := seenResultKey{
			call:    call.Name + "\x00" + strings.TrimSpace(call.Arguments),
			content: message.Content,
		}
		if _, exists := seen[key]; exists {
			placeholder := fmt.Sprintf("[superseded identical %s result — the newer result remains in context]", call.Name)
			if !copied {
				out = append([]qgruntime.Message(nil), messages...)
				copied = true
			}
			out[index].Content = placeholder
			reclaimed += max(0, ApproxTextTokens(message.Content)-ApproxTextTokens(placeholder))
			continue
		}
		seen[key] = struct{}{}
	}
	return out, reclaimed
}

func toolCallForResult(messages []qgruntime.Message, resultIndex int) (qgruntime.ToolCall, bool) {
	id := messages[resultIndex].ToolCallID
	if id == "" {
		return qgruntime.ToolCall{}, false
	}
	for index := resultIndex - 1; index >= 0; index-- {
		for _, call := range messages[index].ToolCalls {
			if call.ID == id {
				return call, true
			}
		}
	}
	return qgruntime.ToolCall{}, false
}
