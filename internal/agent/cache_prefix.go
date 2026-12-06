package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

const cachePrefixSnapshotVersion = 1

type CachePrefixMessage struct {
	Hash      string            `json:"hash"`
	ChainHash string            `json:"chainHash"`
	Role      string            `json:"role"`
	Size      int               `json:"size"`
	Fields    map[string]string `json:"fields,omitempty"`
}

type CachePrefixSnapshot struct {
	Version    int                  `json:"version"`
	SystemHash string               `json:"systemHash,omitempty"`
	ToolsHash  string               `json:"toolsHash,omitempty"`
	ChainHash  string               `json:"chainHash,omitempty"`
	Messages   []CachePrefixMessage `json:"messages,omitempty"`
}

type CachePrefixSummary struct {
	Version      int    `json:"version"`
	SystemHash   string `json:"systemHash"`
	ToolsHash    string `json:"toolsHash"`
	ChainHash    string `json:"chainHash"`
	MessageCount int    `json:"messageCount"`
}

type CachePrefixDiff struct {
	State      string `json:"state"`
	Part       string `json:"part,omitempty"`
	Index      int    `json:"index"`
	Role       string `json:"role,omitempty"`
	Field      string `json:"field,omitempty"`
	CacheBreak bool   `json:"cacheBreak"`
}

func SummarizeCachePrefixSnapshot(snapshot CachePrefixSnapshot) CachePrefixSummary {
	return CachePrefixSummary{
		Version:      snapshot.Version,
		SystemHash:   snapshot.SystemHash,
		ToolsHash:    snapshot.ToolsHash,
		ChainHash:    snapshot.ChainHash,
		MessageCount: len(snapshot.Messages),
	}
}

func CachePrefixSnapshotFromJSON(data []byte) (CachePrefixSnapshot, bool) {
	var snapshot CachePrefixSnapshot
	if json.Unmarshal(data, &snapshot) != nil || snapshot.Version == 0 || snapshot.ChainHash == "" {
		return CachePrefixSnapshot{}, false
	}
	return snapshot, true
}

func BuildCachePrefixSnapshot(messages []qgruntime.Message, tools []qgruntime.ToolDefinition, systemHash, toolsHash string) CachePrefixSnapshot {
	if toolsHash == "" {
		toolsSubstr, schemaSubstr := toolSubstrings(tools)
		toolsHash = shortCacheHash(toolsSubstr + "\x00" + schemaSubstr)
	}
	snapshot := CachePrefixSnapshot{
		Version:    cachePrefixSnapshotVersion,
		SystemHash: systemHash,
		ToolsHash:  toolsHash,
		Messages:   make([]CachePrefixMessage, 0, len(messages)),
	}
	chain := ""
	for _, message := range messages {
		entry := fingerprintCacheMessage(message)
		chain = shortCacheHash(chain + "\x00" + entry.Hash)
		entry.ChainHash = chain
		snapshot.Messages = append(snapshot.Messages, entry)
	}
	snapshot.ChainHash = chain
	return snapshot
}

func DiffCachePrefixSnapshots(previous, current CachePrefixSnapshot) CachePrefixDiff {
	diff := CachePrefixDiff{State: "unchanged", Index: -1}
	if previous.Version == 0 || previous.ChainHash == "" {
		diff.State = "initial"
		return diff
	}
	if previous.SystemHash != current.SystemHash {
		return CachePrefixDiff{State: "changed", Part: "system", Index: 0, Role: "system", Field: "content", CacheBreak: true}
	}
	if previous.ToolsHash != current.ToolsHash {
		return CachePrefixDiff{State: "changed", Part: "tools", Index: -1, Field: "definition", CacheBreak: true}
	}
	shared := len(previous.Messages)
	if len(current.Messages) < shared {
		shared = len(current.Messages)
	}
	for index := 0; index < shared; index++ {
		before := previous.Messages[index]
		after := current.Messages[index]
		if before.Hash == after.Hash {
			continue
		}
		return CachePrefixDiff{
			State:      "changed",
			Part:       "message",
			Index:      index,
			Role:       after.Role,
			Field:      firstChangedCacheField(before.Fields, after.Fields),
			CacheBreak: true,
		}
	}
	if len(current.Messages) < len(previous.Messages) {
		role := ""
		if len(previous.Messages) > len(current.Messages) {
			role = previous.Messages[len(current.Messages)].Role
		}
		return CachePrefixDiff{State: "truncated", Part: "message", Index: len(current.Messages), Role: role, Field: "presence", CacheBreak: true}
	}
	if len(current.Messages) > len(previous.Messages) {
		return CachePrefixDiff{State: "appended", Index: len(previous.Messages), Role: current.Messages[len(previous.Messages)].Role}
	}
	return diff
}

func firstChangedCacheField(before, after map[string]string) string {
	keys := map[string]bool{}
	for key := range before {
		keys[key] = true
	}
	for key := range after {
		keys[key] = true
	}
	ordered := make([]string, 0, len(keys))
	for key := range keys {
		ordered = append(ordered, key)
	}
	preferred := []string{"content", "tool_calls", "tool_call_id", "tool_call_provider_id", "images", "reasoning", "changed_files", "is_error"}
	for _, key := range preferred {
		if before[key] != after[key] {
			return key
		}
	}
	sort.Strings(ordered)
	for _, key := range ordered {
		if before[key] != after[key] {
			return key
		}
	}
	return "unknown"
}

func fingerprintCacheMessage(message qgruntime.Message) CachePrefixMessage {
	fields := map[string]string{}
	size := len(message.Content)
	fields["content"] = shortCacheHash(message.Content)
	if len(message.ToolCalls) > 0 {
		var b strings.Builder
		for _, call := range message.ToolCalls {
			writeLengthPrefixed(&b, call.ID)
			writeLengthPrefixed(&b, call.ProviderCallID)
			writeLengthPrefixed(&b, call.Name)
			writeLengthPrefixed(&b, call.Arguments)
			writeLengthPrefixed(&b, call.Signature)
			fmt.Fprintf(&b, "%t;", call.Freeform)
			size += len(call.Arguments)
		}
		fields["tool_calls"] = shortCacheHash(b.String())
	}
	if message.ToolCallID != "" {
		fields["tool_call_id"] = shortCacheHash(message.ToolCallID)
	}
	if message.ToolCallProviderID != "" {
		fields["tool_call_provider_id"] = shortCacheHash(message.ToolCallProviderID)
	}
	if message.IsError {
		fields["is_error"] = shortCacheHash("true")
	}
	if len(message.ChangedFiles) > 0 {
		var b strings.Builder
		for _, path := range message.ChangedFiles {
			writeLengthPrefixed(&b, path)
		}
		fields["changed_files"] = shortCacheHash(b.String())
	}
	if len(message.Images) > 0 {
		var b strings.Builder
		for _, image := range message.Images {
			writeLengthPrefixed(&b, image.MediaType)
			fmt.Fprintf(&b, "%d:%x;", len(image.Data), sha256.Sum256(image.Data))
			size += len(image.Data)
		}
		fields["images"] = shortCacheHash(b.String())
	}
	if len(message.Reasoning) > 0 {
		var b strings.Builder
		for _, block := range message.Reasoning {
			writeLengthPrefixed(&b, block.Provider)
			writeLengthPrefixed(&b, block.Type)
			writeLengthPrefixed(&b, block.Text)
			writeLengthPrefixed(&b, block.Signature)
			writeLengthPrefixed(&b, block.Data)
		}
		fields["reasoning"] = shortCacheHash(b.String())
	}
	var canonical strings.Builder
	writeLengthPrefixed(&canonical, string(message.Role))
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		writeLengthPrefixed(&canonical, key)
		writeLengthPrefixed(&canonical, fields[key])
	}
	return CachePrefixMessage{
		Hash:   shortCacheHash(canonical.String()),
		Role:   string(message.Role),
		Size:   size,
		Fields: fields,
	}
}

func shortCacheHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:8])
}
