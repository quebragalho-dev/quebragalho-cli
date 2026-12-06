package sessions

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

const ContinuationFile = "continuation.json"

const continuationVersion = 1

type ContinuationSnapshot struct {
	Version         int                 `json:"v"`
	SessionID       string              `json:"sessionId"`
	ModelID         string              `json:"modelId"`
	Provider        string              `json:"provider,omitempty"`
	ReasoningEffort string              `json:"reasoningEffort,omitempty"`
	GoalKey         string              `json:"goalKey,omitempty"`
	EventSeq        int                 `json:"eventSeq"`
	RunID           int64               `json:"runId,omitempty"`
	Messages        []qgruntime.Message `json:"messages"`
	LoadedTools     []string            `json:"loadedTools,omitempty"`
	SavedAt         string              `json:"savedAt"`
}

func (store *Store) continuationPath(sessionID string) string {
	return filepath.Join(store.sessionPath(sessionID), ContinuationFile)
}

func (store *Store) WriteContinuation(snap ContinuationSnapshot) error {
	if !ValidSessionID(snap.SessionID) {
		return fmt.Errorf("invalid qg session id %q", snap.SessionID)
	}
	if len(snap.Messages) == 0 {
		return fmt.Errorf("qg continuation requires messages")
	}
	snap.Version = continuationVersion
	if strings.TrimSpace(snap.SavedAt) == "" {
		snap.SavedAt = store.timestamp()
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return fmt.Errorf("encode qg continuation: %w", err)
	}
	data = append(data, '\n')
	path := store.continuationPath(snap.SessionID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create qg session dir: %w", err)
	}
	if err := store.writeFileAtomicSync(path, data, 0o600); err != nil {
		return fmt.Errorf("write qg continuation: %w", err)
	}
	return nil
}

func (store *Store) ReadContinuation(sessionID string) (*ContinuationSnapshot, error) {
	if !ValidSessionID(sessionID) {
		return nil, fmt.Errorf("invalid qg session id %q", sessionID)
	}
	data, err := os.ReadFile(store.continuationPath(sessionID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var snap ContinuationSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return nil, fmt.Errorf("invalid qg continuation %s: %w", sessionID, err)
	}
	if err := ValidateContinuationSnapshot(sessionID, &snap); err != nil {
		return nil, err
	}
	return &snap, nil
}

func ValidateContinuationSnapshot(sessionID string, snap *ContinuationSnapshot) error {
	if snap == nil {
		return fmt.Errorf("invalid qg continuation %s: empty snapshot", sessionID)
	}
	if snap.Version != continuationVersion {
		return fmt.Errorf("invalid qg continuation %s: unsupported version %d", sessionID, snap.Version)
	}
	if strings.TrimSpace(snap.SessionID) == "" || snap.SessionID != sessionID {
		return fmt.Errorf("invalid qg continuation %s: session mismatch %q", sessionID, snap.SessionID)
	}
	if len(snap.Messages) == 0 {
		return fmt.Errorf("invalid qg continuation %s: no messages", sessionID)
	}
	if first := snap.Messages[0].Role; first != qgruntime.MessageRoleSystem && first != qgruntime.MessageRoleUser {
		return fmt.Errorf("invalid qg continuation %s: first message is %q, want system or user", sessionID, first)
	}
	calls := map[string]bool{}
	for index, message := range snap.Messages {
		switch message.Role {
		case qgruntime.MessageRoleSystem, qgruntime.MessageRoleUser, qgruntime.MessageRoleAssistant, qgruntime.MessageRoleTool:
		default:
			return fmt.Errorf("invalid qg continuation %s: message %d has unknown role %q", sessionID, index, message.Role)
		}
		if message.Role == qgruntime.MessageRoleAssistant {
			for _, call := range message.ToolCalls {
				if strings.TrimSpace(call.ID) == "" {
					return fmt.Errorf("invalid qg continuation %s: message %d has a nameless tool call", sessionID, index)
				}
				calls[call.ID] = false
			}
		}
		if message.Role == qgruntime.MessageRoleTool {
			if strings.TrimSpace(message.ToolCallID) == "" {
				return fmt.Errorf("invalid qg continuation %s: message %d is a tool result without a call id", sessionID, index)
			}
			calls[message.ToolCallID] = true
		}
	}
	for id, answered := range calls {
		if !answered {
			return fmt.Errorf("invalid qg continuation %s: tool call %q has no result", sessionID, id)
		}
	}
	return nil
}

func (store *Store) InvalidateContinuation(sessionID string) error {
	if !ValidSessionID(sessionID) {
		return fmt.Errorf("invalid qg session id %q", sessionID)
	}
	err := os.Remove(store.continuationPath(sessionID))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (store *Store) CheckContinuationFresh(sessionID string, snap *ContinuationSnapshot) (bool, []Event, error) {
	if snap == nil {
		return false, nil, nil
	}
	events, err := store.ReadEvents(sessionID)
	if err != nil {
		return false, nil, err
	}
	if len(events) == 0 {
		return true, nil, nil
	}
	last := events[len(events)-1].Sequence
	if last <= snap.EventSeq {
		if last < snap.EventSeq {
			return false, nil, nil
		}
		return true, nil, nil
	}
	var delta []Event
	for _, event := range events {
		if event.Sequence > snap.EventSeq {
			delta = append(delta, event)
		}
	}
	covered := map[string]bool{}
	for _, message := range snap.Messages {
		for _, call := range message.ToolCalls {
			if strings.TrimSpace(call.ID) != "" {
				covered[call.ID] = true
			}
		}
		if message.Role == qgruntime.MessageRoleTool && strings.TrimSpace(message.ToolCallID) != "" {
			covered[message.ToolCallID] = true
		}
	}
	for _, event := range delta {
		if continuationToleratedEvents[event.Type] {
			continue
		}
		switch event.Type {
		case EventToolCall, EventToolResult:
			if id := eventToolCallID(event.Payload); id != "" && covered[id] {
				continue
			}
			return false, delta, nil
		default:
			return false, delta, nil
		}
	}
	return true, delta, nil
}

const interruptedToolResultNotice = "interrupted: run halted before the tool result was recorded"

func RepairOrphanToolCalls(messages []qgruntime.Message) []qgruntime.Message {
	answered := map[string]bool{}
	for _, message := range messages {
		if message.Role == qgruntime.MessageRoleTool && message.ToolCallID != "" {
			answered[message.ToolCallID] = true
		}
	}
	needsRepair := false
	for _, message := range messages {
		if message.Role != qgruntime.MessageRoleAssistant {
			continue
		}
		for _, call := range message.ToolCalls {
			if call.ID != "" && !answered[call.ID] {
				needsRepair = true
			}
		}
	}
	if !needsRepair {
		return messages
	}
	return spliceOrphanResults(messages, answered)
}

func spliceOrphanResults(messages []qgruntime.Message, answered map[string]bool) []qgruntime.Message {
	orphanOf := func(call qgruntime.ToolCall) bool {
		return call.ID != "" && !answered[call.ID]
	}
	out := make([]qgruntime.Message, 0, len(messages)+1)
	index := 0
	for index < len(messages) {
		message := messages[index]
		out = append(out, message)
		index++
		if message.Role != qgruntime.MessageRoleAssistant || len(message.ToolCalls) == 0 {
			continue
		}
		for index < len(messages) && messages[index].Role == qgruntime.MessageRoleTool {
			out = append(out, messages[index])
			index++
		}
		for _, call := range message.ToolCalls {
			if !orphanOf(call) {
				continue
			}
			answered[call.ID] = true
			out = append(out, qgruntime.Message{
				Role:               qgruntime.MessageRoleTool,
				Content:            interruptedToolResultNotice,
				ToolCallID:         call.ID,
				ToolCallProviderID: call.ProviderCallID,
				IsError:            true,
			})
		}
	}
	return out
}

func FilterContinuationForModel(messages []qgruntime.Message, fromModel, toModel string) []qgruntime.Message {
	if strings.TrimSpace(fromModel) == strings.TrimSpace(toModel) {
		return deepCopyMessages(messages)
	}
	return FilterContinuationForProviderSwitch(messages)
}

func FilterContinuationForProviderSwitch(messages []qgruntime.Message) []qgruntime.Message {
	out := deepCopyMessages(messages)
	if len(out) > 0 && out[0].Role == qgruntime.MessageRoleSystem {
		out = out[1:]
	}
	for i := range out {
		out[i].Reasoning = nil
		for j := range out[i].ToolCalls {
			out[i].ToolCalls[j].ProviderCallID = ""
			out[i].ToolCalls[j].Signature = ""
		}
		if out[i].Role == qgruntime.MessageRoleTool {
			out[i].ToolCallProviderID = ""
		}
	}
	return out
}

func deepCopyMessages(messages []qgruntime.Message) []qgruntime.Message {
	out := make([]qgruntime.Message, len(messages))
	for i, message := range messages {
		out[i] = message
		if message.ToolCalls != nil {
			out[i].ToolCalls = append([]qgruntime.ToolCall(nil), message.ToolCalls...)
		}
		if message.Reasoning != nil {
			out[i].Reasoning = append([]qgruntime.ReasoningBlock(nil), message.Reasoning...)
		}
		if message.ChangedFiles != nil {
			out[i].ChangedFiles = append([]string(nil), message.ChangedFiles...)
		}
		out[i].Images = qgruntime.CloneImageBlocks(message.Images)
	}
	return out
}

func ReconstructContinuationMessages(events []Event) []qgruntime.Message {
	filtered := make([]Event, 0, len(events))
	seenCalls := map[string]bool{}
	for _, event := range events {
		switch event.Type {
		case EventMessage, EventCompaction:
			filtered = append(filtered, event)
		case EventToolCall:
			if id := eventToolCallID(event.Payload); id != "" {
				seenCalls[id] = true
			}
			filtered = append(filtered, event)
		case EventToolResult:
			if id := eventToolCallID(event.Payload); id != "" && seenCalls[id] {
				filtered = append(filtered, event)
			}
		}
	}
	return mergeToolCallAssistants(CompactionMessages(filtered))
}

func LoadResumeContinuation(prepared PreparedExec, effectiveModel, effectiveProvider, goalKey string) (messages []qgruntime.Message, loadedTools []string, exact bool) {
	if prepared.Mode != ModeResume || prepared.Store == nil || strings.TrimSpace(prepared.Session.SessionID) == "" {
		return nil, nil, false
	}
	sessionID := prepared.Session.SessionID
	snap, snapErr := prepared.Store.ReadContinuation(sessionID)
	fresh := false
	if snapErr == nil && snap != nil {
		fresh, _, _ = prepared.Store.CheckContinuationFresh(sessionID, snap)
	}
	goalMatch := snap != nil && snap.GoalKey == goalKey
	if DecideResumeVerdict(snap, snapErr, fresh, goalMatch) == ContExact {
		repaired := RepairOrphanToolCalls(snap.Messages)
		fromModel := strings.TrimSpace(snap.ModelID)
		toModel := strings.TrimSpace(effectiveModel)
		snapProvider := strings.ToLower(strings.TrimSpace(snap.Provider))
		curProvider := strings.ToLower(strings.TrimSpace(effectiveProvider))
		if snapProvider != "" && curProvider != "" {
			fromModel = snapProvider + "/" + fromModel
			toModel = curProvider + "/" + toModel
		}
		filtered := FilterContinuationForModel(repaired, fromModel, toModel)
		if len(filtered) > 0 {
			return filtered, append([]string(nil), snap.LoadedTools...), true
		}
	}
	rebuilt := RepairOrphanToolCalls(ReconstructContinuationMessages(prepared.ContextEvents))
	if len(rebuilt) == 0 {
		return nil, nil, false
	}
	return rebuilt, nil, false
}

func mergeToolCallAssistants(messages []qgruntime.Message) []qgruntime.Message {
	out := make([]qgruntime.Message, 0, len(messages))
	index := 0
	for index < len(messages) {
		message := messages[index]
		if message.Role != qgruntime.MessageRoleAssistant || len(message.ToolCalls) == 0 || strings.TrimSpace(message.Content) != "" {
			out = append(out, message)
			index++
			continue
		}
		var calls []qgruntime.ToolCall
		var results []qgruntime.Message
		for index < len(messages) {
			current := messages[index]
			if current.Role == qgruntime.MessageRoleAssistant && len(current.ToolCalls) > 0 && strings.TrimSpace(current.Content) == "" && current.Reasoning == nil && len(current.Images) == 0 {
				calls = append(calls, current.ToolCalls...)
				index++
				continue
			}
			if current.Role == qgruntime.MessageRoleTool && strings.TrimSpace(current.ToolCallID) != "" {
				results = append(results, current)
				index++
				continue
			}
			break
		}
		merged := qgruntime.Message{Role: qgruntime.MessageRoleAssistant, ToolCalls: calls}
		out = append(out, merged)
		out = append(out, results...)
	}
	return out
}

func (store *Store) BackfillOrphanResults(sessionID string, snap *ContinuationSnapshot) (int, error) {
	if snap == nil || len(snap.Messages) == 0 {
		return 0, nil
	}
	events, err := store.ReadEvents(sessionID)
	if err != nil {
		return 0, err
	}
	loggedCalls := map[string]bool{}
	loggedResults := map[string]bool{}
	for _, event := range events {
		switch event.Type {
		case EventToolCall:
			if id := eventToolCallID(event.Payload); id != "" {
				loggedCalls[id] = true
			}
		case EventToolResult:
			if id := eventToolCallID(event.Payload); id != "" {
				loggedResults[id] = true
			}
		}
	}
	inputs := []AppendEventInput{}
	seen := map[string]bool{}
	for _, message := range snap.Messages {
		if message.Role != qgruntime.MessageRoleAssistant {
			continue
		}
		for _, call := range message.ToolCalls {
			if strings.TrimSpace(call.ID) == "" || seen[call.ID] || loggedResults[call.ID] {
				continue
			}
			seen[call.ID] = true
			if !loggedCalls[call.ID] {
				inputs = append(inputs, AppendEventInput{Type: EventToolCall, Payload: map[string]any{
					"id": call.ID, "name": call.Name, "arguments": call.Arguments,
				}})
			}
			inputs = append(inputs, AppendEventInput{Type: EventToolResult, Payload: map[string]any{
				"toolCallId": call.ID,
				"name":       call.Name,
				"status":     "error",
				"output":     interruptedToolResultNotice,
			}})
		}
	}
	if len(inputs) == 0 {
		return 0, nil
	}
	appended, err := store.AppendEvents(sessionID, inputs)
	if err != nil {
		return 0, err
	}
	return len(appended), nil
}

func eventToolCallID(payload json.RawMessage) string {
	var decoded map[string]any
	_ = json.Unmarshal(payload, &decoded)
	for _, key := range []string{"toolCallId", "id"} {
		if value, _ := decoded[key].(string); strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
