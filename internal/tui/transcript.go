package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
	"github.com/quebragalho-dev/quebragalho-cli/internal/termimage"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

type rowKind int

const (
	rowWelcome rowKind = iota
	rowUser
	rowAssistant
	rowReasoning
	rowToolCall
	rowToolResult
	rowPermission
	rowAskUser
	rowSystem
	rowError
	rowSpecialist
	rowRecap
	rowMediaImage
)

type transcriptRow struct {
	kind       rowKind
	id         string
	text       string
	tool       string       // tool name, for tool call/result rows
	status     tools.Status // result status, for tool result rows
	detail     string       // raw multi-line output (e.g. a diff to render as a card)
	hint       string       // one-line actionable hint, rendered faintly below error rows
	arg        string       // secondary argument hint (pattern/command), for tool call rows
	meta       map[string]string
	runID      int // owning run, for tool call rows (0 = rehydrated/unknown)
	permission *agent.PermissionEvent
	askUser    *agent.AskUserRequest
	expanded   bool // collapsible transcript rows, e.g. provider thoughts

	changedFiles    []string
	changeSummaries []execution.Change

	specialistInfo *specialistInfo

	final       bool
	turnTools   int
	turnElapsed time.Duration

	attachments transcriptAttachmentSummary

	mediaImage *termimage.Animation
}

type transcriptAttachmentSummary struct {
	images    int
	documents int
	videos    []videoAttachmentSummary
}

type videoAttachmentSummary struct {
	frames int
	gif    bool
}

const (
	persistedAttachmentCountLimit = 64
	attachmentSummaryVisibleItems = 4
)

func (summary transcriptAttachmentSummary) empty() bool {
	return summary.images <= 0 && summary.documents <= 0 && len(summary.videos) == 0
}

func attachmentSummaryPayload(summary transcriptAttachmentSummary) map[string]any {
	payload := map[string]any{
		"images":    summary.images,
		"documents": summary.documents,
	}
	if len(summary.videos) == 0 {
		return payload
	}
	videos := make([]any, 0, len(summary.videos))
	for _, video := range summary.videos {
		entry := map[string]any{"frames": video.frames}
		if video.gif {
			entry["gif"] = true
		}
		videos = append(videos, entry)
	}
	payload["videos"] = videos
	return payload
}

type transcriptActionKind int

const (
	actionAppendUser transcriptActionKind = iota
	actionAppendAssistant
	actionAppendSystem
	actionAppendError
	actionClear
)

type transcriptAction struct {
	kind        transcriptActionKind
	text        string
	attachments transcriptAttachmentSummary
}

func initialTranscript() []transcriptRow {
	return []transcriptRow{{
		kind: rowWelcome,
		text: "Welcome to QG. Type /help for commands.",
	}}
}

func reduceTranscript(rows []transcriptRow, action transcriptAction) []transcriptRow {
	switch action.kind {
	case actionClear:
		return initialTranscript()
	case actionAppendUser:
		return appendTranscriptRow(rows, transcriptRow{kind: rowUser, text: action.text, attachments: action.attachments})
	case actionAppendAssistant:
		return appendRow(rows, rowAssistant, action.text)
	case actionAppendSystem:
		return appendRow(rows, rowSystem, action.text)
	case actionAppendError:
		return appendRow(rows, rowError, action.text)
	default:
		return rows
	}
}

func appendRow(rows []transcriptRow, kind rowKind, text string) []transcriptRow {
	return appendTranscriptRow(rows, transcriptRow{kind: kind, text: text})
}

func appendTranscriptRow(rows []transcriptRow, row transcriptRow) []transcriptRow {
	if hasTranscriptRow(rows, row) {
		return rows
	}
	return append(rows, row)
}

func appendTranscriptRowsDedup(rows []transcriptRow, newRows []transcriptRow) []transcriptRow {
	if len(newRows) == 0 {
		return rows
	}
	seen := make(map[string]struct{}, len(rows)+len(newRows))
	for _, existing := range rows {
		if key := transcriptRowKey(existing); key != "" {
			seen[key] = struct{}{}
		}
	}
	for _, row := range newRows {
		if key := transcriptRowKey(row); key != "" {
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
		}
		rows = append(rows, row)
	}
	return rows
}

func isSwarmStatusTool(name string) bool {
	return name == "swarm_status" || name == "swarm_collect"
}

func collapseRepeatedStatusCard(rows []transcriptRow, newResult transcriptRow) []transcriptRow {
	if newResult.kind != rowToolResult || !isSwarmStatusTool(newResult.tool) {
		return rows
	}
	n := len(rows)
	if n < 3 {
		return rows
	}
	newCall, prevResult, prevCall := rows[n-1], rows[n-2], rows[n-3]
	if newCall.kind != rowToolCall || newCall.tool != newResult.tool {
		return rows
	}
	if prevResult.kind != rowToolResult || prevResult.tool != newResult.tool || prevResult.detail != newResult.detail {
		return rows
	}
	if prevCall.kind != rowToolCall || prevCall.tool != newResult.tool {
		return rows
	}
	return append(rows[:n-3], newCall)
}

func hasTranscriptRow(rows []transcriptRow, row transcriptRow) bool {
	key := transcriptRowKey(row)
	if key == "" {
		return false
	}
	for _, existing := range rows {
		if transcriptRowKey(existing) == key {
			return true
		}
	}
	return false
}

func transcriptRowKey(row transcriptRow) string {
	switch row.kind {
	case rowSystem:
		if row.tool == "model-usage" && row.id != "" {
			return fmt.Sprintf("%d:%d:%s", row.kind, row.runID, row.id)
		}
	case rowToolCall, rowToolResult:
		if row.id != "" {
			return fmt.Sprintf("%d:%d:%s", row.kind, row.runID, row.id)
		}
	case rowReasoning:
		if row.id != "" {
			return fmt.Sprintf("%d:%d:%s", row.kind, row.runID, row.id)
		}
	case rowUser:
		if row.id != "" {
			return fmt.Sprintf("%d:%s", row.kind, row.id)
		}
	case rowPermission:
		if row.permission != nil && row.permission.ToolCallID != "" {
			return fmt.Sprintf("%d:%d:%s:%s", row.kind, row.runID, row.permission.ToolCallID, row.permission.Action)
		}
	case rowAskUser:
		if row.id != "" {
			return fmt.Sprintf("%d:%d:%s", row.kind, row.runID, row.id)
		}
		if row.askUser != nil && row.askUser.ToolCallID != "" {
			return fmt.Sprintf("%d:%d:%s", row.kind, row.runID, row.askUser.ToolCallID)
		}
	case rowMediaImage:
		if row.id != "" {
			return fmt.Sprintf("%d:%d:%s", row.kind, row.runID, row.id)
		}
	}
	return ""
}

func reasoningTranscriptRow(id string, runID int, text string) (transcriptRow, bool) {
	text = strings.TrimRight(text, "\n")
	if strings.TrimSpace(text) == "" {
		return transcriptRow{}, false
	}
	return transcriptRow{kind: rowReasoning, id: id, runID: runID, text: text}, true
}

func previousVisibleTranscriptKind(rows []transcriptRow, before int, rc rowContext) (rowKind, bool) {
	if before > len(rows) {
		before = len(rows)
	}
	for index := before - 1; index >= 0; index-- {
		row := rows[index]
		if row.kind == rowWelcome || rc.skip(row) {
			continue
		}
		return row.kind, true
	}
	return rowWelcome, false
}

func effectiveToolRowID(id string, seq int) string {
	if id == "" || seq <= 1 {
		return id
	}
	return fmt.Sprintf("%s#%d", id, seq)
}

func askUserTranscriptRow(request agent.AskUserRequest) transcriptRow {
	return transcriptRow{
		kind:    rowAskUser,
		id:      request.ToolCallID,
		text:    askUserRowText(request),
		detail:  askUserDetailText(request),
		askUser: &request,
	}
}

func askUserRowText(request agent.AskUserRequest) string {
	parts := []string{"ask_user:"}
	if header := strings.TrimSpace(request.Header); header != "" {
		parts = append(parts, header)
	} else {
		parts = append(parts, fmt.Sprintf("%d question(s)", len(request.Questions)))
	}
	return strings.Join(parts, " ")
}

func askUserDetailText(request agent.AskUserRequest) string {
	lines := make([]string, 0, len(request.Questions))
	for index, question := range request.Questions {
		line := fmt.Sprintf("%d. %s", index+1, question.Question)
		if len(question.Options) > 0 {
			line += "  (" + strings.Join(question.Options, ", ") + ")"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func askUserSessionPayload(request agent.AskUserRequest) map[string]any {
	questions := make([]map[string]any, 0, len(request.Questions))
	for _, question := range request.Questions {
		entry := map[string]any{"question": question.Question}
		if len(question.Options) > 0 {
			entry["options"] = question.Options
		}
		if question.MultiSelect {
			entry["multiSelect"] = true
		}
		questions = append(questions, entry)
	}
	payload := map[string]any{
		"role":       "ask_user",
		"toolCallId": request.ToolCallID,
		"questions":  questions,
	}
	if header := strings.TrimSpace(request.Header); header != "" {
		payload["header"] = header
	}
	return payload
}

func permissionTranscriptRow(event agent.PermissionEvent) transcriptRow {
	return transcriptRow{
		kind:       rowPermission,
		id:         event.ToolCallID,
		text:       permissionRowText(event),
		tool:       event.ToolName,
		detail:     permissionDetailText(event),
		permission: &event,
	}
}

func permissionEventIsNoteworthy(event agent.PermissionEvent) bool {
	switch event.Action {
	case agent.PermissionActionPrompt, agent.PermissionActionDeny, agent.PermissionActionCancel:
		return true
	}
	if strings.TrimSpace(string(event.DecisionAction)) != "" {
		return true
	}
	if event.Block != nil {
		return true
	}
	return false
}

func permissionEventFromRequest(request agent.PermissionRequest) agent.PermissionEvent {
	return agent.PermissionEvent{
		ToolCallID:     request.ToolCallID,
		ToolName:       request.ToolName,
		Action:         request.Action,
		Permission:     request.Permission,
		PermissionMode: request.PermissionMode,
		Autonomy:       request.Autonomy,
		SideEffect:     request.SideEffect,
		Reason:         request.Reason,
		Scope:          request.Scope,
		Risk:           request.Risk,
		Block:          request.Block,
		GrantMatched:   request.GrantMatched,
		Grant:          request.Grant,
	}
}

func permissionRowText(event agent.PermissionEvent) string {
	parts := []string{"permission:"}
	if event.ToolName != "" {
		parts = append(parts, event.ToolName)
	}
	if event.Action != "" {
		parts = append(parts, string(event.Action))
	}
	return strings.Join(parts, " ")
}

func permissionDetailText(event agent.PermissionEvent) string {
	parts := []string{}
	if event.DecisionAction != "" {
		parts = append(parts, permissionDecisionDetail(event.DecisionAction))
	}
	if event.GrantMatched {
		parts = append(parts, "aprovado por permissão salva")
	}
	if event.Action == agent.PermissionActionPrompt {
		if reason := permissionDisplayReason(event.Reason); reason != "" {
			parts = append(parts, reason)
		}
	}
	if event.Block != nil {
		parts = append(parts, permissionBlockDetail(event))
	}
	return strings.Join(parts, "  ")
}

func permissionDecisionDetail(decision agent.PermissionDecisionAction) string {
	switch decision {
	case agent.PermissionDecisionAllow:
		return "aprovado uma vez"
	case agent.PermissionDecisionAllowStrict:
		return "aprovado com revisão"
	case agent.PermissionDecisionAllowForSession:
		return "aprovado para esta sessão"
	case agent.PermissionDecisionAllowPrefix:
		return "prefixo de comando aprovado para esta sessão"
	case agent.PermissionDecisionAlwaysAllowPrefix:
		return "prefixo de comando sempre aprovado"
	case agent.PermissionDecisionAlwaysAllow:
		return "sempre aprovado"
	case agent.PermissionDecisionDeny:
		return "negado por você"
	case agent.PermissionDecisionCancel:
		return "cancelado por você"
	default:
		return strings.ReplaceAll(string(decision), "_", " ")
	}
}

func permissionBlockDetail(event agent.PermissionEvent) string {
	if event.Block == nil {
		return ""
	}
	parts := []string{"bloqueado: " + permissionBlockLabel(string(event.Block.Code))}
	if path := strings.TrimSpace(event.Block.Path); path != "" {
		parts = append(parts, "caminho: "+path)
	}
	reason := permissionDisplayReason(event.Block.Reason)
	eventReason := permissionDisplayReason(event.Reason)
	if reason != "" && reason != eventReason {
		parts = append(parts, reason)
	}
	return strings.Join(parts, "  ")
}

func permissionBlockLabel(code string) string {
	switch code {
	case "outside_workspace":
		return "fora da pasta de trabalho"
	case "symlink_traversal":
		return "link simbólico para fora da pasta"
	case "network":
		return "acesso à rede"
	case "destructive_command":
		return "comando destrutivo"
	case "persistent_deny":
		return "negado por regra salva"
	case "denied_permission":
		return "permissão negada"
	case "context_canceled":
		return "pedido cancelado"
	case "denied":
		return "não permitido"
	default:
		return strings.ReplaceAll(code, "_", " ")
	}
}

func permissionDisplayReason(reason string) string {
	return agent.DisplayPermissionReason(reason)
}

func truncateTUIOutput(output string, limit int) string {
	output = strings.TrimSpace(strings.ReplaceAll(output, "\r\n", "\n"))
	output = strings.ReplaceAll(output, "\n", " ")
	if limit <= 0 || len(output) <= limit {
		return output
	}
	return cutRunes(output, limit) + " [truncated]"
}

func cutRunes(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}
