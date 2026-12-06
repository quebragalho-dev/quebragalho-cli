package acp

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func agentMessageChunk(delta string) ContentChunk {
	return ContentChunk{SessionUpdate: UpdateAgentMessageChunk, Content: TextBlock(delta)}
}

func replayMessageChunk(role, messageID, text string) ContentChunk {
	update := UpdateAgentMessageChunk
	if role == "user" {
		update = UpdateUserMessageChunk
	}
	return ContentChunk{SessionUpdate: update, MessageID: messageID, Content: TextBlock(text)}
}

func agentThoughtChunk(delta string) ContentChunk {
	return ContentChunk{SessionUpdate: UpdateAgentThoughtChunk, Content: TextBlock(delta)}
}

func toolKindFor(name string) string {
	switch name {
	case "read_file", "read_minified_file", "list_directory":
		return ToolKindRead
	case "glob", "grep":
		return ToolKindSearch
	case "write_file", "edit_file", "apply_patch":
		return ToolKindEdit
	case "bash", "exec_command", "write_stdin":
		return ToolKindExecute
	case "web_fetch", "web_search":
		return ToolKindFetch
	case "update_plan":
		return ToolKindThink
	default:
		return ToolKindOther
	}
}

func toolTitle(name, rawArgs string) string {
	if browser, ok := browserToolDetails(name); ok {
		return browserToolTitle(browser.Command, rawArgs)
	}
	if hint := primaryArgHint(rawArgs); hint != "" {
		return name + " " + hint
	}
	return name
}

func browserToolDetails(name string) (*BrowserToolDetails, bool) {
	const prefix = "browser_"
	command, ok := strings.CutPrefix(name, prefix)
	if !ok {
		return nil, false
	}
	switch command {
	case "install", "launch", "connect", "open", "snapshot", "click", "type", "press", "action":
		return &BrowserToolDetails{Version: 1, Command: command}, true
	default:
		return nil, false
	}
}

const zeroBrowserMetaKey = "github.com/quebragalho-dev/quebragalho-cli/browser"

func attachBrowserToolDetails(update *ToolCallUpdate, name string) {
	browser, ok := browserToolDetails(name)
	if !ok {
		return
	}
	raw, err := json.Marshal(browser)
	if err != nil {
		return
	}
	update.Meta = map[string]json.RawMessage{zeroBrowserMetaKey: raw}
}

func browserToolTitle(command, rawArgs string) string {
	switch command {
	case "action":
		action, ok := exactJSONStringArg(rawArgs, "command")
		if !ok {
			return "browser action"
		}
		if action, ok := tools.NormalizedBrowserActionCommand(action); ok {
			return "browser action " + action
		}
		return "browser action"
	case "open":
		rawURL, ok := exactJSONStringArg(rawArgs, "url")
		if !ok {
			return "browser open"
		}
		normalized, err := tools.NormalizeBrowserOpenURL(rawURL)
		if err != nil {
			return "browser open"
		}
		u, err := url.Parse(normalized)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return "browser open"
		}
		origin := u.Scheme + "://" + u.Host
		if !browserTitleTextSafe(origin) {
			return "browser open"
		}
		return "browser open " + truncateHint(origin)
	default:
		return "browser " + command
	}
}

func browserTitleTextSafe(text string) bool {
	if !utf8.ValidString(text) {
		return false
	}
	for _, r := range text {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return false
		}
	}
	return true
}

func exactJSONStringArg(rawArgs, key string) (string, bool) {
	var args map[string]json.RawMessage
	if json.Unmarshal([]byte(rawArgs), &args) != nil {
		return "", false
	}
	raw, ok := args[key]
	if !ok {
		return "", false
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return "", false
	}
	return value, true
}

func primaryArgHint(rawArgs string) string {
	if strings.TrimSpace(rawArgs) == "" {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(rawArgs), &m); err != nil {
		return ""
	}
	for _, key := range []string{"path", "file_path", "pattern", "query", "command", "url", "cwd"} {
		if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
			return truncateHint(v)
		}
	}
	return ""
}

func truncateHint(s string) string {
	s = strings.TrimSpace(s)
	const max = 60
	if utf8.RuneCountInString(s) > max {
		return string([]rune(s)[:max]) + "…"
	}
	return s
}

func rawInput(args string) json.RawMessage {
	if strings.TrimSpace(args) == "" || !json.Valid([]byte(args)) {
		return nil
	}
	return json.RawMessage(args)
}

func toolCallStart(call agent.ToolCall) ToolCallUpdate {
	upd := ToolCallUpdate{
		SessionUpdate: UpdateToolCall,
		ToolCallID:    call.ID,
		Title:         toolTitle(call.Name, call.Arguments),
		Kind:          toolKindFor(call.Name),
		Status:        ToolStatusInProgress,
		RawInput:      rawInput(call.Arguments),
	}
	attachBrowserToolDetails(&upd, call.Name)
	return upd
}

func toolCallResult(result agent.ToolResult) ToolCallUpdate {
	status := ToolStatusCompleted
	if result.Status == tools.StatusError {
		status = ToolStatusFailed
	}
	upd := ToolCallUpdate{
		SessionUpdate: UpdateToolCallUpdate,
		ToolCallID:    result.ToolCallID,
		Status:        status,
	}
	if content := toolResultContent(result); len(content) > 0 {
		upd.Content = content
	}
	if locs := toolResultLocations(result); len(locs) > 0 {
		upd.Locations = locs
	}
	attachBrowserToolDetails(&upd, result.Name)
	return upd
}

func toolResultContent(result agent.ToolResult) []ToolCallContent {
	content := make([]ToolCallContent, 0, 1+len(result.FileDiffs))
	text := strings.TrimRight(result.Output, "\n")
	if text == "" {
		text = result.Display.Summary
	}
	if text == "" {
		return appendToolResultDiffs(content, result.FileDiffs)
	}
	content = append(content, ToolContent(TextBlock(text)))
	return appendToolResultDiffs(content, result.FileDiffs)
}

func appendToolResultDiffs(content []ToolCallContent, diffs []tools.FileDiff) []ToolCallContent {
	for _, diff := range diffs {
		if !filepath.IsAbs(diff.Path) || (!diff.OldExists && !diff.NewExists) {
			continue
		}
		var oldText *string
		if diff.OldExists {
			old := diff.OldText
			oldText = &old
		}
		var newText *string
		if diff.NewExists {
			updated := diff.NewText
			newText = &updated
		}
		content = append(content, ToolCallContent{Type: "diff", Path: diff.Path, OldText: oldText, NewText: newText})
	}
	return content
}

func toolResultLocations(result agent.ToolResult) []ToolCallLocation {
	locs := make([]ToolCallLocation, 0, len(result.FileDiffs)+len(result.ChangedFiles))
	seen := make(map[string]bool, len(result.FileDiffs)+len(result.ChangedFiles))
	for _, diff := range result.FileDiffs {
		path := diff.Path
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		locs = append(locs, ToolCallLocation{Path: path})
	}
	for _, f := range result.ChangedFiles {
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		locs = append(locs, ToolCallLocation{Path: f})
	}
	return locs
}

func planUpdate(items []tools.PlanItem) PlanUpdate {
	entries := make([]PlanEntry, 0, len(items))
	for _, it := range items {
		entries = append(entries, PlanEntry{
			Content:  it.Content,
			Priority: PlanPriorityMedium,
			Status:   planStatusToACP(it.Status),
		})
	}
	return PlanUpdate{SessionUpdate: UpdatePlan, Entries: entries}
}

func planStatusToACP(s string) string {
	switch s {
	case "in_progress":
		return PlanStatusInProgress
	case "completed", "failed":
		return PlanStatusCompleted
	default:
		return PlanStatusPending
	}
}

func promptText(blocks []ContentBlock) string {
	var b strings.Builder
	for _, blk := range blocks {
		if blk.Type == "text" {
			b.WriteString(blk.Text)
		}
	}
	return b.String()
}

type notifier struct {
	conn      *Conn
	sessionID string
}

func (n *notifier) send(update any) {
	_ = n.conn.Notify(MethodSessionUpdate, SessionNotification{SessionID: n.sessionID, Update: update})
}

func (n *notifier) text(delta string) {
	if delta != "" {
		n.send(agentMessageChunk(delta))
	}
}

func (n *notifier) thought(delta string) {
	if delta != "" {
		n.send(agentThoughtChunk(delta))
	}
}

func (n *notifier) toolCall(call agent.ToolCall)       { n.send(toolCallStart(call)) }
func (n *notifier) toolResult(result agent.ToolResult) { n.send(toolCallResult(result)) }

func (n *notifier) plan(items []tools.PlanItem) {
	if len(items) > 0 {
		n.send(planUpdate(items))
	}
}

func (n *notifier) currentMode(modeID string) {
	n.send(CurrentModeUpdate{SessionUpdate: UpdateCurrentMode, CurrentModeID: modeID})
}
