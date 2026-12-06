package tui

import (
	"fmt"
	"image/color"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/lipgloss/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func displayValue(value string, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func pickerBusyText(name string) string {
	label := strings.TrimPrefix(name, "/")
	return renderCommandOutput(commandOutput{
		Title:  label,
		Status: commandStatusWarning,
		Sections: []commandSection{{
			Title: "Busy",
			Lines: []string{"Can't change " + label + " while a run is in progress."},
		}},
		Hints: []string{"press Esc twice to cancel the run, then try again"},
	})
}

func helpText() string {
	return commandCardTranscriptPrefix + formatGroupedCommandHelp()
}

type rowContext struct {
	resolved map[string]bool
	hints    map[string]string
	args     map[string]string
	auto     map[string]bool
	decided  map[string]bool
}

func rcKey(runID int, id string) string {
	return strconv.Itoa(runID) + ":" + id
}

func buildRowContext(rows []transcriptRow) rowContext {
	if len(rows) == 0 {
		return rowContext{}
	}
	rc := rowContext{
		resolved: map[string]bool{},
		hints:    map[string]string{},
		args:     map[string]string{},
		auto:     map[string]bool{},
		decided:  map[string]bool{},
	}
	prompted := map[string]bool{}
	for _, row := range rows {
		switch row.kind {
		case rowToolCall:
			if row.id != "" {
				rc.hints[rcKey(row.runID, row.id)] = strings.TrimSpace(row.detail)
				rc.args[rcKey(row.runID, row.id)] = strings.TrimSpace(row.arg)
			}
		case rowToolResult:
			if row.id != "" {
				rc.resolved[rcKey(row.runID, row.id)] = true
			}
		case rowPermission:
			event := row.permission
			if event == nil || event.ToolCallID == "" {
				continue
			}
			key := rcKey(row.runID, event.ToolCallID)
			switch event.Action {
			case agent.PermissionActionPrompt:
				prompted[key] = true
				delete(rc.auto, key)
			case agent.PermissionActionAllow:
				rc.decided[key] = true
				if !prompted[key] {
					rc.auto[key] = true
				}
			case agent.PermissionActionDeny:
				rc.decided[key] = true
			case agent.PermissionActionCancel:
				rc.decided[key] = true
			}
		}
	}
	return rc
}

func isHiddenPlumbingTool(name string) bool {
	switch name {
	case "Task", "TaskOutput", "tool_search":
		return true
	}
	return false
}

func toolCallCardSuppressedInTranscript(name string) bool {
	return isHiddenPlumbingTool(name) || name == "update_plan"
}

func (rc rowContext) skip(row transcriptRow) bool {
	switch row.kind {
	case rowToolCall:
		if toolCallCardSuppressedInTranscript(row.tool) {
			return true
		}
		return row.id != "" && rc.resolved[rcKey(row.runID, row.id)]
	case rowToolResult:
		return isHiddenPlumbingTool(row.tool) && row.status != tools.StatusError
	case rowPermission:
		event := row.permission
		if event == nil || event.ToolCallID == "" {
			return false
		}
		key := rcKey(row.runID, event.ToolCallID)
		switch event.Action {
		case agent.PermissionActionPrompt:
			return rc.decided[key]
		case agent.PermissionActionAllow:
			return rc.auto[key]
		}
	}
	return false
}

type cardRenderOptions struct {
	bodyCap      int
	cwd          string
	expanded     bool
	fileSelected bool
}

const flushCardBodyMaxLines = 400

func (m model) renderRow(row transcriptRow, width int, rc rowContext) string {
	return m.renderRowMode(row, width, rc, false)
}

func (m model) renderRowDetailed(row transcriptRow, width int, rc rowContext) string {
	opts := cardRenderOptions{bodyCap: 0, cwd: m.cwd}
	if defaultRenderCache != nil {
		if key, stable := m.renderRowCacheKey(row, width, rc, opts, false); stable {
			return defaultRenderCache.render(key, stable, func() string {
				return m.renderRowModeUncached(row, width, rc, opts)
			})
		}
	}
	return m.renderRowModeUncached(row, width, rc, opts)
}

func (m model) renderRowMode(row transcriptRow, width int, rc rowContext, flush bool) string {
	opts := cardRenderOptions{bodyCap: cardBodyMaxLines, cwd: m.cwd}
	if flush {
		opts.bodyCap = flushCardBodyMaxLines
	}
	if defaultRenderCache != nil {
		if key, stable := m.renderRowCacheKey(row, width, rc, opts, flush); stable {
			return defaultRenderCache.render(key, stable, func() string {
				return m.renderRowModeUncached(row, width, rc, opts)
			})
		}
	}
	return m.renderRowModeUncached(row, width, rc, opts)
}

func (m model) renderRowModeUncached(row transcriptRow, width int, rc rowContext, opts cardRenderOptions) string {
	opts.fileSelected = m.rowTouchesSelectedFile(row)
	switch row.kind {
	case rowUser:
		return renderUserRow(row, width)
	case rowAssistant:
		return linkifyTranscriptLines(renderAssistantRow(row, width), opts.cwd)
	case rowReasoning:
		return renderReasoningRow(row, width)
	case rowSystem:
		if row.tool == "model-usage" {
			return renderCallUsage(row, width)
		}
		if row.tool == "peer" {
			return renderPeerMessageRow(row.text, width)
		}
		if payload, ok := planCardTranscriptPayload(row.text); ok {
			return renderPlanCardRow(payload, width)
		}
		if payload, ok := commandCardTranscriptPayload(row.text); ok {
			return renderCommandCardRow(payload, width)
		}
		if row.tool == "sessions" {
			return renderSessionsCards(row.text, width)
		}
		if row.tool == "mcp" {
			return renderMCPManagerCard(row.text, width)
		}
		if row.id == compactStatusRowID && strings.HasPrefix(strings.TrimSpace(row.text), "Compressing session") {
			return renderCompactRunningCard(row.text, width)
		}
		if row.id == compactStatusRowID && strings.HasPrefix(strings.TrimSpace(row.text), "Compression complete") {
			return renderCompactCompleteCard(row.text, width)
		}
		if row.id == doctorStatusRowID && strings.HasPrefix(strings.TrimSpace(row.text), "Checking provider") {
			return renderDoctorRunningCard(row.text, width)
		}
		if row.id == doctorStatusRowID {
			return renderDoctorResultCard(row.text, width)
		}
		return renderSystemNote(row.text, width)
	case rowError:
		return renderErrorRow(row, width)
	case rowToolCall:
		return m.renderRunningToolCard(row, width, rc, opts)
	case rowToolResult:
		if isInternalToolArgumentError(row) {
			return ""
		}
		if row.tool == "update_plan" && row.status != tools.StatusError {
			if card, ok := renderPlanUpdateCard(row.detail, width); ok {
				return card
			}
		}
		return renderToolResultCard(row, width, rc, opts)
	case rowPermission:
		return renderPermissionRow(row, width)
	case rowAskUser:
		return renderAskUserRow(row, width)
	case rowSpecialist:
		if row.specialistInfo != nil {
			return m.renderSpecialistCard(*row.specialistInfo, width)
		}
		return ""
	case rowMediaImage:
		return m.renderMediaImageRow(row, width)
	case rowRecap:
		return renderRecapRow(row, width)
	default:
		return row.text
	}
}

func renderRecapRow(row transcriptRow, width int) string {
	return fitStyledLine(qgTheme.faint.Render("※ recap: "+strings.TrimSpace(row.text)), width)
}

func isInternalToolArgumentError(row transcriptRow) bool {
	if row.status != tools.StatusError {
		return false
	}
	detail := strings.TrimSpace(row.detail)
	return strings.HasPrefix(detail, "Error: Failed to parse arguments for ") ||
		row.tool == "ask_user" && strings.HasPrefix(detail, "Error: Invalid arguments for ask_user:")
}

func hyperlink(url string, text string) string {
	if url == "" || text == "" {
		return text
	}
	return "\x1b]8;;" + url + "\x1b\\" + text + "\x1b]8;;\x1b\\"
}

func fileURL(cwd string, path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	path = strings.ReplaceAll(path, `\`, "/")
	if len(path) >= 2 && path[1] == ':' && (path[0] >= 'A' && path[0] <= 'Z' || path[0] >= 'a' && path[0] <= 'z') {
		path = "/" + path
	}
	link := url.URL{Scheme: "file", Path: path}
	return link.String()
}

func looksLikePath(value string) bool {
	if value == "" || strings.ContainsAny(value, " \t") {
		return false
	}
	return strings.Contains(value, "/") || filepath.Ext(value) != ""
}

var userHomeDir = os.UserHomeDir

const displayPathTailSegments = 3

func displayPath(cwd string, p string) string {
	p = strings.TrimSpace(p)
	if p == "" || !filepath.IsAbs(p) {
		return filepath.ToSlash(p)
	}
	if cwd = strings.TrimSpace(cwd); cwd != "" {
		if rel, err := filepath.Rel(cwd, p); err == nil && !strings.HasPrefix(rel, "..") && rel != "." {
			return filepath.ToSlash(rel)
		}
	}
	if home, err := userHomeDir(); err == nil && home != "" {
		if rel, err := filepath.Rel(home, p); err == nil && !strings.HasPrefix(rel, "..") && rel != "." {
			return "~/" + filepath.ToSlash(rel)
		}
	}
	slashed := filepath.ToSlash(p)
	segments := strings.Split(strings.Trim(slashed, "/"), "/")
	if len(segments) <= displayPathTailSegments {
		return slashed
	}
	return "…/" + strings.Join(segments[len(segments)-displayPathTailSegments:], "/")
}

func sayMeasure(width int) int {
	measure := width - 4
	if measure > 74 {
		measure = 74
	}
	if measure < 16 {
		measure = 16
	}
	return measure
}

const assistantMeasureCap = 96

func assistantMeasure(width int) int {
	measure := width
	if measure > assistantMeasureCap {
		measure = assistantMeasureCap
	}
	if measure < 16 {
		measure = 16
	}
	return measure
}

func wrapPlainText(text string, measure int) []string {
	if measure < 1 {
		measure = 1
	}
	out := []string{}
	for _, paragraph := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(paragraph) == "" {
			out = append(out, "")
			continue
		}
		body := strings.TrimLeft(paragraph, " \t")
		indent := strings.ReplaceAll(paragraph[:len(paragraph)-len(body)], "\t", "    ")
		if len(indent) >= measure {
			indent = strings.Repeat(" ", measure/2)
		}
		available := measure - len(indent)
		if strings.Contains(body, "  ") {
			for _, segment := range splitPreservingWidth(body, available) {
				out = append(out, indent+segment)
			}
			continue
		}
		line := ""
		for _, word := range strings.Fields(body) {
			for lipgloss.Width(word) > available {
				if line != "" {
					out = append(out, indent+line)
					line = ""
				}
				head, tail := splitAtWidth(word, available)
				out = append(out, indent+head)
				word = tail
			}
			switch {
			case line == "":
				line = word
			case lipgloss.Width(line)+1+lipgloss.Width(word) <= available:
				line += " " + word
			default:
				out = append(out, indent+line)
				line = word
			}
		}
		if line != "" {
			out = append(out, indent+line)
		}
	}
	return out
}

func splitAtWidth(text string, measure int) (string, string) {
	used := 0
	for index, glyph := range text {
		glyphWidth := lipgloss.Width(string(glyph))
		if used+glyphWidth > measure {
			if index == 0 {
				_, size := utf8.DecodeRuneInString(text)
				return text[:size], text[size:]
			}
			return text[:index], text[index:]
		}
		used += glyphWidth
	}
	return text, ""
}

func splitPreservingWidth(text string, measure int) []string {
	if measure < 1 {
		measure = 1
	}
	var segments []string
	for lipgloss.Width(text) > measure {
		head, tail := splitAtWidth(text, measure)
		if head == "" {
			break
		}
		segments = append(segments, head)
		text = tail
	}
	return append(segments, text)
}

func renderUserRow(row transcriptRow, width int) string {
	contentWidth := userPromptContentWidth(width)
	wrapped := wrapPlainText(row.text, maxInt(1, contentWidth))
	lines := make([]string, 0, len(wrapped)+2)
	lines = append(lines, "")
	if attachment := renderUserAttachmentSummary(row.attachments); attachment != "" {
		lines = append(lines, renderUserPromptStyledLine(qgTheme.muted.Render(attachment), contentWidth))
	}
	for _, line := range wrapped {
		lines = append(lines, renderUserPromptStyledLine(qgTheme.ink.Bold(true).Render(line), contentWidth))
	}
	return strings.Join(lines, "\n")
}

func renderUserAttachmentSummary(summary transcriptAttachmentSummary) string {
	visibleImages := min(summary.images, attachmentSummaryVisibleItems)
	visibleVideos := min(len(summary.videos), attachmentSummaryVisibleItems)
	visibleDocuments := min(summary.documents, attachmentSummaryVisibleItems)
	parts := make([]string, 0, visibleImages+visibleVideos+visibleDocuments+1)
	for index := 1; index <= visibleImages; index++ {
		parts = append(parts, fmt.Sprintf("[Image #%d]", index))
	}
	videoNum, gifNum := 0, 0
	for index := 0; index < visibleVideos; index++ {
		video := summary.videos[index]
		if video.gif {
			gifNum++
			parts = append(parts, fmt.Sprintf("[GIF #%d · %s]", gifNum, quadroLabel(video.frames)))
		} else {
			videoNum++
			parts = append(parts, fmt.Sprintf("[Vídeo #%d · %s]", videoNum, quadroLabel(video.frames)))
		}
	}
	for index := 1; index <= visibleDocuments; index++ {
		parts = append(parts, fmt.Sprintf("[Document #%d]", index))
	}
	if hidden := summary.images + len(summary.videos) + summary.documents - visibleImages - visibleVideos - visibleDocuments; hidden > 0 {
		parts = append(parts, fmt.Sprintf("[+%d attachments]", hidden))
	}
	return strings.Join(parts, " ")
}

const userPromptPrefix = "▌  "

func userPromptContentWidth(width int) int {
	if width <= 0 {
		return 0
	}
	prefixWidth := lipgloss.Width(userPromptPrefix)
	return maxInt(0, width-prefixWidth)
}

func renderUserPromptStyledLine(styledText string, contentWidth int) string {
	if contentWidth <= 0 {
		return qgTheme.userPrompt.Render("▌")
	}
	fitted := fitStyledLine(styledText, contentWidth)
	return qgTheme.userPrompt.Render("▌") + "  " + fitted
}

func renderAssistantRow(row transcriptRow, width int) string {
	tableMeasure := width
	if !row.final {
		narr := renderAssistantMarkdownText(row.text, assistantMeasure(width), tableMeasure, true)
		out := make([]string, 0, len(narr))
		for _, line := range narr {
			styled := styleAssistantMarkdownLine(line, qgTheme.ink)
			out = append(out, fitStyledLine(styled, width))
		}
		return strings.Join(out, "\n")
	}
	lines := renderAssistantMarkdownText(row.text, assistantMeasure(width), tableMeasure, true)
	for index := range lines {
		lines[index] = styleAssistantMarkdownLine(lines[index], qgTheme.ink)
	}
	if row.turnElapsed >= longTurnBookend {
		lines = append(lines, doneLine(row))
	}
	return strings.Join(lines, "\n")
}

func renderReasoningRow(row transcriptRow, width int) string {
	return renderReasoningBlock(row.text, row.expanded, width, false, row.turnElapsed, 0)
}

func renderReasoningBlock(text string, expanded bool, width int, running bool, elapsed time.Duration, maxBodyLines int) string {
	text = strings.TrimSpace(text)
	if strings.TrimSpace(text) == "" {
		return ""
	}
	header := reasoningHeaderLine(text, expanded, running, elapsed)
	if !expanded {
		return fitStyledLine(header, width)
	}
	lines := []string{fitStyledLine(header, width)}
	body := renderReasoningBodyLines(text, width)
	if maxBodyLines > 0 && len(body) > maxBodyLines {
		hidden := len(body) - maxBodyLines
		lines = append(lines, fitStyledLine("  "+reasoningHiddenMarker(hidden), width))
		body = body[hidden:]
	}
	for _, line := range body {
		lines = append(lines, fitStyledLine("  "+styleAssistantMarkdownLine(line, qgTheme.sayText), width))
	}
	return strings.Join(lines, "\n")
}

func reasoningHiddenMarker(hidden int) string {
	return qgTheme.faint.Render(fmt.Sprintf("… %d linhas anteriores · Ctrl+O para tudo", hidden))
}

func renderReasoningBodyLines(text string, width int) []string {
	measure := maxInt(16, sayMeasure(width)-2)
	return renderAssistantMarkdownText(strings.TrimSpace(text), measure, measure, false)
}

func reasoningHeaderLine(text string, expanded bool, running bool, elapsed time.Duration) string {
	return qgTheme.faint.Render(reasoningHeaderText(text, expanded, running, elapsed))
}

func reasoningHeaderText(text string, expanded bool, running bool, elapsed time.Duration) string {
	icon, label := reasoningHeaderParts(text, expanded, running, elapsed)
	if icon == "" {
		return label
	}
	return icon + " " + label
}

func reasoningHeaderParts(_ string, expanded bool, running bool, elapsed time.Duration) (string, string) {
	if running {
		return "", "Pensando"
	}
	icon := "▸"
	if expanded {
		icon = "▾"
	}
	label := "Pensamento"
	if elapsed > 0 {
		label = fmt.Sprintf("Pensou por %s", formatElapsedSeconds(elapsed))
	}
	return icon, label
}

func formatElapsedSeconds(elapsed time.Duration) string {
	return fmt.Sprintf("%.1fs", elapsed.Seconds())
}

const longTurnBookend = 60 * time.Second

func doneLine(row transcriptRow) string {
	return qgTheme.faint.Render("durou " + formatElapsedSeconds(row.turnElapsed))
}

func renderSystemNote(text string, width int) string {
	trimmed := strings.TrimSpace(text)
	marker, style := qgTheme.faint.Render("·"), qgTheme.muted
	if isCancellationNotice(trimmed) {
		marker, style = qgTheme.amber.Render("⊘"), qgTheme.amber
	}
	srcLines := strings.Split(trimmed, "\n")
	out := make([]string, 0, len(srcLines))
	for i, line := range srcLines {
		prefix := marker + " "
		if i > 0 {
			prefix = "  "
		}
		out = append(out, fitStyledLine(prefix+style.Render(line), width))
	}
	return strings.Join(out, "\n")
}

func renderPeerMessageRow(text string, width int) string {
	header, body, _ := strings.Cut(strings.TrimSpace(text), "\n")
	lines := []string{fitStyledLine(qgTheme.faint.Render("› "+header), width)}
	if body == "" {
		return strings.Join(lines, "\n")
	}
	for _, line := range wrapPlainText(body, maxInt(16, width-2)) {
		lines = append(lines, fitStyledLine("  "+qgTheme.ink.Render(line), width))
	}
	return strings.Join(lines, "\n")
}

func isCancellationNotice(text string) bool {
	t := strings.ToLower(strings.TrimSpace(text))
	return !strings.Contains(t, "\n") && strings.HasPrefix(t, "run cancelled")
}

func renderCommandCardRow(text string, width int) string {
	raw := strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n")
	if len(raw) == 0 {
		return renderSystemNote(text, width)
	}

	title := strings.TrimSpace(raw[0])
	lines := make([]string, 0, len(raw)-1)
	for _, line := range raw[1:] {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			lines = append(lines, "")
		case isCommandCardStatusLine(trimmed):
			if styled := styledCommandCardStatus(trimmed); styled != "" {
				lines = append(lines, styled)
			}
		case isCommandCardActionsLine(trimmed):
			lines = append(lines, qgTheme.accent.Render("ações: ")+qgTheme.ink.Render(strings.TrimSpace(commandCardActionsContent(trimmed))))
		case isCommandCardHintLine(trimmed):
			lines = append(lines, qgTheme.faint.Render(line))
		case isIndentedCommandCardRow(line):
			lines = append(lines, styleCommandCardContentRow(line))
		default:
			lines = append(lines, qgTheme.accent.Bold(true).Render(line))
		}
	}
	return styledBlockFillTitle(width, title, lines, qgTheme.accent, lipgloss.NewStyle())
}

func renderPlanCardRow(text string, width int) string {
	raw := strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n")
	if len(raw) == 0 {
		return renderSystemNote(text, width)
	}

	title := strings.TrimSpace(raw[0])
	lines := make([]string, 0, len(raw)-1)
	for _, line := range raw[1:] {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			lines = append(lines, "")
		case isCommandCardStatusLine(trimmed):
		case isCommandCardHintLine(trimmed):
			lines = append(lines, qgTheme.faint.Render(line))
		case isIndentedCommandCardRow(line):
			lines = append(lines, styleCommandCardContentRow(line))
		default:
			lines = append(lines, qgTheme.muted.Bold(true).Render(line))
		}
	}
	return styledBlockFillTitleStyled(width, title, lines, qgTheme.faintest, lipgloss.NewStyle(), planCardTitleStyle(title))
}

func planCardTitleStyle(title string) lipgloss.Style {
	switch {
	case strings.HasSuffix(title, "· done"):
		return qgTheme.green
	case strings.HasSuffix(title, "· failed"):
		return qgTheme.red
	case strings.HasSuffix(title, "· in progress"):
		return qgTheme.ink
	default:
		return qgTheme.faint
	}
}

func isIndentedCommandCardRow(line string) bool {
	return strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t")
}

func styleCommandCardContentRow(line string) string {
	indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	body := strings.TrimLeft(line, " \t")

	if strings.HasPrefix(body, "/") {
		if name, desc, ok := strings.Cut(body, " - "); ok {
			return indent + qgTheme.ink.Bold(true).Render(name) + qgTheme.muted.Render(" — "+desc)
		}
		return indent + qgTheme.ink.Bold(true).Render(body)
	}
	if strings.HasPrefix(body, "- ") {
		return indent + qgTheme.ink.Render(body)
	}
	return indent + qgTheme.ink.Render(body)
}

func isCommandCardStatusLine(trimmed string) bool {
	return strings.HasPrefix(trimmed, "status: ")
}

func styledCommandCardStatus(trimmed string) string {
	state := strings.TrimSpace(strings.TrimPrefix(trimmed, "status:"))
	switch state {
	case "warning":
		return qgTheme.amber.Render(trimmed)
	case "blocked":
		return qgTheme.red.Render(trimmed)
	default:
		return ""
	}
}

func isCommandCardActionsLine(trimmed string) bool {
	return strings.HasPrefix(trimmed, "ações:")
}

func commandCardActionsContent(trimmed string) string {
	return strings.TrimPrefix(trimmed, "ações:")
}

func isCommandCardHintLine(trimmed string) bool {
	return strings.HasPrefix(trimmed, "dica:")
}

func renderMCPManagerCard(text string, width int) string {
	raw := strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n")
	lines := make([]string, 0, len(raw))
	for index, line := range raw {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			lines = append(lines, "")
		case index == 0:
			lines = append(lines, qgTheme.accent.Bold(true).Render(line))
		case index == 1:
			lines = append(lines, qgTheme.ink.Bold(true).Render(line))
		case isMCPManagerHeading(trimmed):
			lines = append(lines, qgTheme.accent.Bold(true).Render(line))
		case strings.Contains(trimmed, "qg mcp "):
			lines = append(lines, qgTheme.ink.Render(line))
		case strings.HasPrefix(trimmed, "›") || strings.HasPrefix(trimmed, "- "):
			lines = append(lines, qgTheme.ink.Render(line))
		default:
			lines = append(lines, qgTheme.muted.Render(line))
		}
	}
	return styledBlock(width, lines, qgTheme.accent)
}

func isMCPManagerHeading(value string) bool {
	switch value {
	case "User MCPs", "Built-in MCPs", "Tools", "Permissions", "OAuth", "Actions":
		return true
	default:
		return false
	}
}

func renderCompactRunningCard(text string, width int) string {
	raw := strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n")
	lines := make([]string, 0, len(raw)+1)
	for index, line := range raw {
		switch index {
		case 0:
			lines = append(lines, qgTheme.amber.Bold(true).Render(line))
		case 1:
			lines = append(lines, qgTheme.muted.Render(line))
		case 2:
			lines = append(lines, qgTheme.amber.Bold(true).Render(line))
		default:
			lines = append(lines, qgTheme.faint.Render(line))
		}
		if index == 0 {
			lines = append(lines, "")
		}
	}
	return styledBlock(width, lines, qgTheme.amber)
}

func renderCompactCompleteCard(text string, width int) string {
	raw := strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n")
	lines := make([]string, 0, len(raw)+1)
	for index, line := range raw {
		switch index {
		case 0:
			lines = append(lines, qgTheme.green.Bold(true).Render(line))
		case 1:
			lines = append(lines, qgTheme.ink.Render(line))
		default:
			lines = append(lines, qgTheme.muted.Render(line))
		}
		if index == 0 {
			lines = append(lines, "")
		}
	}
	return styledBlock(width, lines, qgTheme.green)
}

func renderDoctorRunningCard(text string, width int) string {
	raw := strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n")
	lines := make([]string, 0, len(raw)+1)
	for index, line := range raw {
		switch index {
		case 0:
			lines = append(lines, qgTheme.accent.Bold(true).Render(line))
		case 1:
			lines = append(lines, qgTheme.muted.Render(line))
		case 2:
			lines = append(lines, qgTheme.accent.Bold(true).Render(line))
		default:
			lines = append(lines, qgTheme.faint.Render(line))
		}
		if index == 0 {
			lines = append(lines, "")
		}
	}
	return styledBlock(width, lines, qgTheme.accent)
}

func renderDoctorResultCard(text string, width int) string {
	raw := strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n")
	border := doctorResultBorderStyle(text)
	lines := make([]string, 0, len(raw))
	for index, line := range raw {
		trimmed := strings.TrimSpace(line)
		switch {
		case index == 0:
			lines = append(lines, border.Bold(true).Render(line))
		case strings.HasPrefix(trimmed, "status:"):
			lines = append(lines, border.Render(line))
		case isDoctorResultHeading(trimmed):
			lines = append(lines, qgTheme.accent.Bold(true).Render(line))
		case strings.HasPrefix(trimmed, "- [pass]"):
			lines = append(lines, qgTheme.green.Render(line))
		case strings.HasPrefix(trimmed, "- [warn]"):
			lines = append(lines, qgTheme.amber.Render(line))
		case strings.HasPrefix(trimmed, "- [fail]"):
			lines = append(lines, qgTheme.red.Render(line))
		case strings.HasPrefix(trimmed, "dica:"):
			lines = append(lines, qgTheme.faint.Render(line))
		case strings.HasPrefix(trimmed, "/") ||
			strings.HasPrefix(trimmed, "WSL2") ||
			strings.HasPrefix(trimmed, "install "):
			lines = append(lines, qgTheme.ink.Render(line))
		default:
			lines = append(lines, qgTheme.muted.Render(line))
		}
		if index == 0 {
			lines = append(lines, "")
		}
	}
	return styledBlock(width, lines, border)
}

func doctorResultBorderStyle(text string) lipgloss.Style {
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		switch strings.TrimSpace(line) {
		case "status: ok":
			return qgTheme.green
		case "status: blocked":
			return qgTheme.red
		case "status: warning":
			return qgTheme.amber
		}
	}
	return qgTheme.accent
}

func isDoctorResultHeading(value string) bool {
	switch value {
	case "Summary", "Provider", "Platform", "Other", "Backend", "Actions":
		return true
	default:
		return false
	}
}

func renderErrorRow(row transcriptRow, width int) string {
	note := noteBox(row.text, width, qgTheme.cardErr, qgTheme.red)
	if hint := strings.TrimSpace(row.hint); hint != "" {
		for _, line := range wrapPlainText("→ "+hint, maxInt(1, width)) {
			note += "\n" + qgTheme.faint.Render(line)
		}
	}
	return note
}

func noteBox(text string, width int, borderStyle lipgloss.Style, textStyle lipgloss.Style) string {
	inner := noteInnerWidth(width)
	raw := strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n")
	lines := make([]string, 0, len(raw))
	for _, line := range raw {
		for _, wrapped := range wrapPlainText(line, inner) {
			lines = append(lines, textStyle.Render(wrapped))
		}
	}
	return styledBlock(width, lines, borderStyle)
}

func noteInnerWidth(width int) int {
	if width < 4 {
		width = 4
	}
	if widthTier(width) == tierTiny {
		return width
	}
	return width - 4
}

func renderAskUserRow(row transcriptRow, width int) string {
	line := fitStyledLine(qgTheme.accent.Render("ask qg")+"  "+qgTheme.ink.Render(strings.TrimPrefix(row.text, "ask_user: ")), width)
	if detail := strings.TrimSpace(row.detail); detail != "" {
		line += "\n" + wrapDetailBlock(detail, width)
	}
	return line
}

func renderPermissionRow(row transcriptRow, width int) string {
	event := row.permission
	if event == nil {
		return qgTheme.amber.Render("permissão") + "  " + qgTheme.ink.Render(row.text)
	}

	name := event.ToolName
	if name == "" {
		name = row.tool
	}
	displayName := permissionToolDisplayName(name)
	dot := qgTheme.faintest.Render(" · ")

	switch event.Action {
	case agent.PermissionActionAllow:
		label := "permitido uma vez"
		if event.DecisionAction == agent.PermissionDecisionAlwaysAllowPrefix {
			label = "prefixo: sempre"
		} else if event.DecisionAction == agent.PermissionDecisionAllowPrefix {
			label = "prefixo permitido"
		} else if event.DecisionAction == agent.PermissionDecisionAllowForSession ||
			(event.Grant != nil && event.Grant.Session) {
			label = "permitido nesta sessão"
		} else if event.DecisionAction == agent.PermissionDecisionAlwaysAllow ||
			event.Grant != nil || event.GrantMatched {
			label = "sempre"
		}
		line := qgTheme.green.Render(label) + dot + qgTheme.green.Render(displayName)
		if scope := strings.TrimSpace(event.Scope); scope != "" {
			line += dot + qgTheme.muted.Render(permissionEventScopeLabel(event)+":"+scope)
		}
		return fitStyledLine(line, width)
	case agent.PermissionActionDeny:
		line := qgTheme.red.Render("negado") + dot + qgTheme.red.Render(displayName)
		if scope := strings.TrimSpace(event.Scope); scope != "" {
			line += dot + qgTheme.muted.Render(permissionEventScopeLabel(event)+":"+scope)
		}
		if reason := permissionDisplayReason(event.Reason); reason != "" {
			line += qgTheme.faint.Render(" — " + truncateRunes(reason, maxInt(16, width-lipgloss.Width(displayName)-16)))
		}
		out := fitStyledLine(line, width)
		if detail := strings.TrimSpace(row.detail); detail != "" {
			out += "\n" + wrapDetailBlock(detail, width)
		}
		return out
	case agent.PermissionActionCancel:
		line := qgTheme.red.Render("cancelado") + dot + qgTheme.red.Render(displayName)
		if scope := strings.TrimSpace(event.Scope); scope != "" {
			line += dot + qgTheme.muted.Render(permissionEventScopeLabel(event)+":"+scope)
		}
		if reason := permissionDisplayReason(event.Reason); reason != "" {
			line += qgTheme.faint.Render(" — " + truncateRunes(reason, maxInt(16, width-lipgloss.Width(displayName)-16)))
		}
		out := fitStyledLine(line, width)
		if detail := strings.TrimSpace(row.detail); detail != "" {
			out += "\n" + wrapDetailBlock(detail, width)
		}
		return out
	default:
		head := qgTheme.amber.Render("permissão") + "  " + qgTheme.ink.Render(displayName) + "  " + qgTheme.amber.Render("pendente")
		lines := []string{head}
		if scope := strings.TrimSpace(event.Scope); scope != "" {
			scopeText := permissionEventScopeLabel(event) + ":" + scope
			if lipgloss.Width(head+"  "+scopeText) <= width {
				lines[0] += "  " + qgTheme.muted.Render(scopeText)
			} else {
				for _, wrapped := range wrapPlainText(scopeText, maxInt(1, width-2)) {
					lines = append(lines, "  "+qgTheme.muted.Render(wrapped))
				}
			}
		}
		out := fitStyledLine(lines[0], width)
		for _, extra := range lines[1:] {
			out += "\n" + fitStyledLine(extra, width)
		}
		if detail := strings.TrimSpace(row.detail); detail != "" {
			out += "\n" + wrapDetailBlock(detail, width)
		}
		return out
	}
}

func wrapDetailBlock(detail string, width int) string {
	lines := wrapPlainText(detail, maxInt(16, width-2))
	for index := range lines {
		lines[index] = "  " + qgTheme.muted.Render(lines[index])
	}
	return strings.Join(lines, "\n")
}

func renderFocusedPermissionPrompt(request agent.PermissionRequest, cursor int, typing bool, feedback string, width int) (string, []int) {
	name := strings.TrimSpace(request.ToolName)
	if name == "" {
		name = "tool"
	}
	fill := func(style lipgloss.Style) lipgloss.Style { return style }

	top := qgTheme.permBadge.Render(" PERMISSÃO ")

	body := fill(qgTheme.amber).Bold(true).Render(name)
	if request.ToolName == peerPermissionToolName {
		top = qgTheme.permBadge.Render(" MENSAGEM DE AGENTE ")
		body = fill(qgTheme.amber).Bold(true).Render("Mensagem retida de outra sessão")
	} else if request.ToolName == tools.RequestPermissionsToolName {
		body = fill(qgTheme.amber).Bold(true).Render("Conceder as permissões solicitadas?")
	} else if request.SideEffect != "" {
		body += fill(qgTheme.ink).Render("  " + request.SideEffect)
	}
	lines := []string{top, body}
	if reason := permissionDisplayReason(request.Reason); reason != "" {
		reasonWidth := width
		if widthTier(width) != tierTiny {
			reasonWidth = maxInt(1, width-4)
		}
		for _, line := range wrapPlainText(reason, reasonWidth) {
			lines = append(lines, fill(qgTheme.muted).Render(line))
		}
	}
	if scope := strings.TrimSpace(request.Scope); scope != "" {
		lines = append(lines, fill(qgTheme.muted).Render(permissionScopeLine(request, scope)))
	}

	lines = append(lines, "")

	if request.PrefixApprovalEscalates && len(request.CommandPrefix) > 0 {
		lines = append(lines, prefixCommandLines(request, prefixAvailWidth(width))...)
	}

	if typing {
		lines = append(lines, fill(qgTheme.muted).Render("Diga ao QG como fazer:"))
		lines = append(lines, qgTheme.userPrompt.Render("❯ ")+fill(qgTheme.ink).Render(feedback)+fill(qgTheme.accent).Render("▌"))
		lines = append(lines, "")
		lines = append(lines, fill(qgTheme.faint).Render("enter · enviar ao QG    esc · voltar às opções"))
		return styledBlockFill(width, lines, qgTheme.permBorder, qgTheme.permBg), nil
	}

	options := permissionOptions(request)
	cursor = clampPermissionCursor(cursor, request)
	offsets := make([]int, len(options))
	for index, option := range options {
		offsets[index] = 1 + len(lines)
		hotkey := fill(qgTheme.faint).Render(" [" + option.hotkey + "]")
		optionLabel := permissionOptionLabel(option, request)
		if index == cursor {
			marker := fill(qgTheme.accent).Render("▸ ")
			label := qgTheme.onSel(qgTheme.ink).Bold(true).Render(" " + optionLabel + " ")
			lines = append(lines, marker+label+hotkey)
		} else {
			label := fill(qgTheme.ink).Render(optionLabel)
			lines = append(lines, "  "+label+hotkey)
		}
	}

	lines = append(lines, "")
	footer := "↑↓ mover · enter confirmar · [esc] cancelar a execução"
	switch request.ToolName {
	case tools.RequestPermissionsToolName:
		footer = "↑↓ mover · enter confirmar · [esc] continuar sem permissões"
	case peerPermissionToolName:
		footer = "↑↓ mover · enter confirmar · [esc] negar"
	}
	lines = append(lines, fill(qgTheme.faint).Render(footer))

	return styledBlockFill(width, lines, qgTheme.permBorder, lipgloss.NewStyle()), offsets
}

func permissionScopeLine(request agent.PermissionRequest, scope string) string {
	if request.ToolName == peerPermissionToolName {
		return "de: " + scope
	}
	if request.ToolName == tools.RequestPermissionsToolName {
		return "permissões: " + scope
	}
	if request.SideEffect == string(tools.SideEffectNetwork) {
		return "destino: " + scope
	}
	return "escopo: " + scope
}

func permissionOptionLabel(option permissionOption, request agent.PermissionRequest) string {
	if request.ToolName == peerPermissionToolName {
		switch option.choice {
		case permissionDecisionDeny:
			return "Negar — descartar esta mensagem"
		case permissionDecisionAllow:
			return "Entregar esta mensagem ao QG"
		default:
			return option.label
		}
	}
	if request.ToolName == tools.RequestPermissionsToolName {
		switch option.choice {
		case permissionDecisionAllow:
			return "Conceder para esta tarefa"
		case permissionDecisionAllowStrict:
			return "Conceder para esta tarefa e pedir ao modelo que revise os comandos"
		case permissionDecisionAllowForSession:
			return "Conceder para esta sessão"
		case permissionDecisionDeny, permissionDecisionCancel:
			return "Continuar sem permissões"
		default:
			return option.label
		}
	}
	switch option.choice {
	case permissionDecisionAllow:
		if request.SideEffect == string(tools.SideEffectNetwork) {
			return "Sim, só desta vez"
		}
		return "Sim, prosseguir"
	case permissionDecisionAllowForSession:
		if request.SideEffect == string(tools.SideEffectNetwork) {
			return "Sim, e permitir este host nesta conversa"
		}
		if request.SideEffect == string(tools.SideEffectWrite) && strings.TrimSpace(request.Scope) != "" {
			return "Sim, e não perguntar de novo para estes arquivos nesta sessão"
		}
		return "Sim, e não perguntar de novo para este comando nesta sessão"
	case permissionDecisionAllowPrefix:
		if request.PrefixApprovalEscalates {
			return "Fora do ambiente isolado, nesta sessão"
		}
		if len(request.CommandPrefix) > 0 {
			return "Sim, e permitir `" + strings.Join(request.CommandPrefix, " ") + "` nesta sessão"
		}
		return "Sim, e permitir este prefixo de comando nesta sessão"
	case permissionDecisionAlwaysAllowPrefix:
		if request.PrefixApprovalEscalates {
			return "Fora do ambiente isolado, sempre"
		}
		if len(request.CommandPrefix) > 0 {
			return "Sim, e sempre permitir `" + strings.Join(request.CommandPrefix, " ") + "`"
		}
		return "Sim, e sempre permitir este prefixo de comando"
	case permissionDecisionAlwaysAllow:
		if request.SideEffect == string(tools.SideEffectNetwork) {
			return "Sim, e permitir este host no futuro"
		}
		if strings.TrimSpace(request.Scope) != "" {
			return "Sim, e não perguntar de novo neste escopo"
		}
		return option.label
	case permissionDecisionDeny:
		return "Não, continuar sem executar"
	case permissionDecisionCancel:
		return "Não, e dizer ao QG como fazer"
	default:
		return option.label
	}
}

func prefixAvailWidth(width int) int {
	if widthTier(width) == tierTiny {
		return maxInt(1, width)
	}
	return maxInt(1, width-4)
}

func prefixCommandLines(request agent.PermissionRequest, avail int) []string {
	cmd := "`" + strings.Join(request.CommandPrefix, " ") + "`"
	if lipgloss.Width("prefixo de comando: "+cmd) <= avail {
		return []string{qgTheme.muted.Render("prefixo de comando: ") + qgTheme.ink.Render(cmd)}
	}
	lines := []string{qgTheme.muted.Render("prefixo de comando:")}
	for _, wrapped := range wrapPlainText(cmd, maxInt(1, avail-2)) {
		lines = append(lines, qgTheme.ink.Render("  "+wrapped))
	}
	return lines
}

func permissionEventScopeLabel(event *agent.PermissionEvent) string {
	if event != nil && event.SideEffect == string(tools.SideEffectNetwork) {
		return "destino"
	}
	return "escopo"
}

func renderAskUserQuestionnaire(prompt pendingAskUserPrompt, input string, width int) string {
	questions := prompt.request.Questions
	if len(questions) == 0 {
		return styledBlockFill(width, []string{qgTheme.badge.Render(" ASK ")}, qgTheme.lineStrong, lipgloss.NewStyle())
	}
	fill := func(style lipgloss.Style) lipgloss.Style { return style }
	confirm := len(questions)
	active := prompt.active
	if active < 0 {
		active = 0
	}
	if active > confirm {
		active = confirm
	}
	multi := len(questions) > 1

	var lines []string
	lines = append(lines, renderAskUserWaitingState(strings.TrimSpace(prompt.request.Header), width, fill))

	if multi {
		tabs := make([]string, 0, len(questions)+1)
		for index, question := range questions {
			title := askUserTabTitle(question, index)
			switch {
			case index == active:
				tabs = append(tabs, qgTheme.badge.Render(" "+title+" "))
			case prompt.states[index].answered:
				tabs = append(tabs, fill(qgTheme.muted).Render(" ✓ "+title+" "))
			default:
				tabs = append(tabs, fill(qgTheme.faint).Render(" "+title+" "))
			}
		}
		if active == confirm {
			tabs = append(tabs, qgTheme.badge.Render(" Confirmar "))
		} else {
			tabs = append(tabs, fill(qgTheme.faint).Render(" Confirmar "))
		}
		lines = append(lines, strings.Join(tabs, " "))
	}

	if active == confirm {
		lines = append(lines, "")
		lines = append(lines, fill(qgTheme.ink).Render("Revise e envie:"))
		for index, question := range questions {
			answer := strings.TrimSpace(prompt.states[index].answer)
			rendered := fill(qgTheme.ink).Render(answer)
			if answer == "" {
				rendered = fill(qgTheme.faint).Render("(sem resposta)")
			}
			lines = append(lines, "  "+fill(qgTheme.muted).Render(askUserTabTitle(question, index)+": ")+rendered)
		}
		lines = append(lines, "")
		lines = append(lines, fill(qgTheme.faint).Render("⇆ tab · enter enviar · esc fechar"))
		return styledBlockFill(width, lines, qgTheme.lineStrong, lipgloss.NewStyle())
	}

	question := questions[active]
	state := prompt.states[active]
	lines = append(lines, "")
	lines = append(lines, fill(qgTheme.ink).Render(question.Question))

	if len(question.Options) > 0 && !state.typing {
		selectable := askUserSelectableCount(question)
		cursor := clampAskUserCursor(state.cursor, selectable)
		for index, option := range question.Options {
			label := fmt.Sprintf("%d. %s", index+1, option)
			if option == question.Recommended {
				label += "  (recomendado)"
			}
			if index == cursor {
				lines = append(lines, fill(qgTheme.accent).Render("▸ ")+qgTheme.badge.Render(" "+label+" "))
			} else {
				lines = append(lines, "  "+fill(qgTheme.ink).Render(label))
			}
			if index < len(question.OptionDescriptions) && strings.TrimSpace(question.OptionDescriptions[index]) != "" {
				lines = append(lines, "     "+fill(qgTheme.faint).Render(question.OptionDescriptions[index]))
			}
		}
		typeOwn := fmt.Sprintf("%d. %s", len(question.Options)+1, askUserTypeMyOwnLabel)
		if cursor >= len(question.Options) {
			lines = append(lines, fill(qgTheme.accent).Render("▸ ")+qgTheme.badge.Render(" "+typeOwn+" "))
		} else {
			lines = append(lines, "  "+fill(qgTheme.muted).Render(typeOwn))
		}
		lines = append(lines, "")
		footer := "↑↓ mover · enter confirmar · esc fechar"
		if multi {
			footer = "⇆ tab · ↑↓ mover · enter confirmar · esc fechar"
		}
		lines = append(lines, fill(qgTheme.faint).Render(footer))
		return styledBlockFill(width, lines, qgTheme.lineStrong, lipgloss.NewStyle())
	}

	if question.MultiSelect && len(question.Options) > 0 {
		lines = append(lines, fill(qgTheme.muted).Render("sugestões: "+strings.Join(question.Options, ", ")))
	}
	lines = append(lines, qgTheme.userPrompt.Render("❯ ")+fill(qgTheme.ink).Render(input)+fill(qgTheme.accent).Render("▌"))
	footer := "enter enviar · esc fechar"
	switch {
	case !question.MultiSelect && len(question.Options) > 0:
		footer = "enter enviar · esc voltar às opções"
	case multi:
		footer = "⇆ tab · enter enviar · esc fechar"
	}
	lines = append(lines, fill(qgTheme.faint).Render(footer))
	return styledBlockFill(width, lines, qgTheme.lineStrong, lipgloss.NewStyle())
}

func renderAskUserWaitingState(title string, width int, fill func(lipgloss.Style) lipgloss.Style) string {
	state := qgTheme.accent.Render("●") + " " + fill(qgTheme.faint).Render("aguardando sua resposta")
	available := maxInt(1, width-4)
	if title == "" {
		return fitStyledLine(state, available)
	}
	heading := fill(qgTheme.ink).Render(title)
	if gap := available - lipgloss.Width(heading) - lipgloss.Width(state); gap >= 2 {
		return heading + strings.Repeat(" ", gap) + state
	}
	return fitStyledLine(state, available)
}

const cardBodyMaxLines = 16

type cardBody struct {
	lines     []string
	footer    string
	headTag   string
	canToggle bool
}

func (m model) renderRunningToolCard(row transcriptRow, width int, rc rowContext, opts cardRenderOptions) string {
	glyph := qgTheme.faintest.Render("…")
	active := m.pending && row.runID != 0 && row.runID == m.activeRunID
	if active {
		glyph = qgTheme.accent.Render("›")
	}
	hint := strings.TrimSpace(row.detail)
	if hint == "" {
		hint = rc.hints[rcKey(row.runID, row.id)]
	}
	arg := strings.TrimSpace(row.arg)
	if arg == "" {
		arg = rc.args[rcKey(row.runID, row.id)]
	}
	head := toolCardHead(toolRowName(row), hint, arg, "", "", "", true, qgTheme.ink, rc.auto[rcKey(row.runID, row.id)], width, opts)
	if active {
		return renderLeftRuleCard(width, []string{glyph + " " + head}, qgTheme.cardRun)
	}
	return toolCard(head, glyph, nil, "", qgTheme.cardRun, width)
}

func renderToolResultCard(row transcriptRow, width int, rc rowContext, opts cardRenderOptions) string {
	name := toolRowName(row)
	failed := row.status == tools.StatusError
	glyph := qgTheme.green.Render("•")
	nameStyle := qgTheme.green
	borderStyle := qgTheme.line
	if opts.fileSelected {
		borderStyle = qgTheme.accent
	}
	if failed {
		glyph = qgTheme.red.Render("•")
		nameStyle = qgTheme.red
		borderStyle = qgTheme.cardErr
	}
	key := rcKey(row.runID, row.id)
	headTarget := rc.hints[key]
	headArg := rc.args[key]
	if !failed && isExploreTool(name) {
		headTarget = ""
		headArg = ""
	}
	if !failed && opts.bodyCap > 0 && !toolCardAlwaysExpands(name) && looksLikeRedundantConfirmation(row.detail) {
		head := toolCardHead(name, headTarget, headArg, "", row.detail, row.text, false, nameStyle, rc.auto[key], width, opts)
		return toolCard(head, glyph, nil, "", borderStyle, width)
	}
	collapsedFooter := ""
	if opts.bodyCap > 0 && !toolCardAlwaysExpands(name) && (failed || (!isExploreTool(name) && !isLocalControlTool(name))) {
		collapsedFooter = collapsedToolFooter(row.detail)
	}
	if collapsedFooter != "" && !row.expanded {
		head := toolCardHead(name, headTarget, headArg, toolResultBudgetTag(row.meta), row.detail, row.text, false, nameStyle, rc.auto[key], width, opts)
		return toolCard(head, glyph, nil, collapsedFooter, borderStyle, width)
	}
	bodyOpts := opts
	bodyOpts.expanded = row.expanded
	body := toolCardBody(name, rc.hints[key], rc.args[key], row.detail, width, bodyOpts, failed)
	head := toolCardHead(name, headTarget, headArg, joinToolHeadTags(body.headTag, toolResultBudgetTag(row.meta)), row.detail, row.text, false, nameStyle, rc.auto[key], width, opts)
	footer := body.footer
	if collapsedFooter != "" && row.expanded && footer == "" {
		footer = "▾ recolher"
	}
	return toolCard(head, glyph, body.lines, footer, borderStyle, width)
}

func joinToolHeadTags(tags ...string) string {
	var present []string
	for _, tag := range tags {
		if tag = strings.TrimSpace(tag); tag != "" {
			present = append(present, tag)
		}
	}
	return strings.Join(present, " · ")
}

func toolResultBudgetTag(meta map[string]string) string {
	if len(meta) == 0 {
		return ""
	}
	reduced := meta["command_output_reduced"] == "true" || meta["truncated"] == "true"
	if !reduced {
		return ""
	}
	original, originalErr := strconv.Atoi(meta["output_budget_estimated_original_tokens"])
	retained, retainedErr := strconv.Atoi(meta["output_budget_estimated_retained_tokens"])
	if commandOriginal, err := strconv.Atoi(meta["command_output_original_tokens"]); err == nil {
		original, originalErr = commandOriginal, nil
	}
	if commandRetained, err := strconv.Atoi(meta["command_output_retained_tokens"]); err == nil {
		retained, retainedErr = commandRetained, nil
	}
	tag := "saída compactada"
	if originalErr == nil && retainedErr == nil && original > retained {
		tag = fmt.Sprintf("compactada %s→%s tok", compactCount(original), compactCount(retained))
	}
	if strings.TrimSpace(meta["spill_path"]) != "" {
		tag += " · original salvo"
	}
	return tag
}

func compactCount(value int) string {
	if value < 1000 {
		return strconv.Itoa(value)
	}
	return fmt.Sprintf("%.1fk", float64(value)/1000)
}

var confirmationVerbPattern = regexp.MustCompile(`(?i)^(successfully\s+\w+|created|overwrote|wrote|updated|edited|deleted|removed|renamed|moved|copied|appended)\b`)

func looksLikeRedundantConfirmation(detail string) bool {
	trimmed := strings.TrimSpace(detail)
	if trimmed == "" || strings.Contains(trimmed, "\n") {
		return false
	}
	return confirmationVerbPattern.MatchString(trimmed)
}

func toolCardAlwaysExpands(name string) bool {
	switch name {
	case "edit_file", "apply_patch", "write_file":
		return true
	}
	return false
}

func collapsedToolFooter(detail string) string {
	trimmed := strings.TrimRight(detail, "\n")
	if strings.TrimSpace(trimmed) == "" {
		return ""
	}
	n := strings.Count(trimmed, "\n") + 1
	if n <= cardBodyMaxLines {
		return ""
	}
	return fmt.Sprintf("▸ %d linhas — clique para expandir", n)
}

func pluralNoun(n int, singular, plural string) string {
	if n == 1 {
		return "1 " + singular
	}
	return fmt.Sprintf("%d %s", n, plural)
}

func toolRowName(row transcriptRow) string {
	if row.tool != "" {
		return row.tool
	}
	name := strings.TrimPrefix(row.text, "tool call: ")
	return strings.TrimPrefix(name, "tool result: ")
}

func isExploreTool(name string) bool {
	switch name {
	case "read_file", "read_minified_file", "list_directory", "grep", "glob":
		return true
	}
	return false
}

func isLocalControlTool(name string) bool {
	switch name {
	case "browser_install", "browser_launch", "browser_connect", "browser_open", "browser_snapshot",
		"browser_click", "browser_type", "browser_press", "browser_action",
		"desktop_windows", "desktop_snapshot", "desktop_action",
		"terminal_session", "capture_artifact":
		return true
	}
	return false
}

func toolDisplayName(name string) string {
	switch name {
	case "write_file":
		return "Criar"
	case "edit_file":
		return "Editar"
	case "apply_patch":
		return "Patch"
	case "read_file", "read_minified_file":
		return "Ler"
	case "list_directory":
		return "Listar"
	case "grep":
		return "Buscar"
	case "glob":
		return "Encontrar"
	case "bash", "exec_command":
		return "Executar"
	case "write_stdin":
		return "Enviar entrada"
	case "browser_install":
		return "Instalar navegador"
	case "browser_launch":
		return "Iniciar navegador"
	case "browser_connect":
		return "Conectar navegador"
	case "browser_open":
		return "Abrir navegador"
	case "browser_snapshot":
		return "Captura do navegador"
	case "browser_click":
		return "Clicar"
	case "browser_type":
		return "Digitar"
	case "browser_press":
		return "Pressionar tecla"
	case "browser_action":
		return "Ação do navegador"
	case "desktop_windows":
		return "Janelas do desktop"
	case "desktop_snapshot":
		return "Captura do desktop"
	case "desktop_action":
		return "Ação do desktop"
	case "terminal_session":
		return "Sessão de terminal"
	case "capture_artifact":
		return "Capturar"
	case "update_plan":
		return "Plano"
	}
	if !strings.HasPrefix(name, "mcp_") {
		return name
	}
	rest := strings.TrimPrefix(name, "mcp_")
	server := rest
	if i := strings.Index(rest, "_"); i >= 0 {
		server = rest[:i]
		rest = rest[i+1:]
	} else {
		rest = ""
	}
	rest = strings.TrimSuffix(rest, "_"+server)
	if rest == "" {
		rest = server
	}
	return strings.ReplaceAll(rest, "_", " ")
}

func toolCardActionLabel(name string, detail string, running bool) string {
	if running {
		switch name {
		case "write_file":
			return "Adicionando"
		case "edit_file":
			return "Editando"
		case "apply_patch":
			return "Aplicando patch"
		case "read_file", "read_minified_file":
			return "Lendo"
		case "list_directory":
			return "Listando"
		case "grep":
			return "Buscando"
		case "glob":
			return "Encontrando"
		case "bash", "exec_command":
			return "Executando"
		case "write_stdin":
			return "Enviando entrada"
		case "browser_install":
			return "Instalando"
		case "browser_launch":
			return "Iniciando"
		case "browser_connect":
			return "Conectando"
		case "browser_open":
			return "Abrindo"
		case "browser_snapshot", "desktop_snapshot", "capture_artifact":
			return "Capturando"
		case "browser_click":
			return "Clicando"
		case "browser_type":
			return "Digitando"
		case "browser_press":
			return "Pressionando"
		case "browser_action", "desktop_action":
			return "Interagindo"
		case "desktop_windows":
			return "Listando"
		case "terminal_session":
			return "Executando"
		case "update_plan":
			return "Planejando"
		case "tool_search":
			return "Preparando ferramentas"
		case "Task":
			return "Delegando"
		default:
			return toolDisplayName(name)
		}
	}
	switch name {
	case "read_file", "read_minified_file", "list_directory", "grep", "glob":
		return "Explorado"
	case "write_file":
		meta := diffCardMetadata(detail)
		trimmed := strings.TrimSpace(detail)
		switch {
		case strings.Contains(trimmed, "Overwrote "):
			return "Updated"
		case strings.Contains(trimmed, "Created "):
			return "Added"
		case meta.adds > 0 && meta.dels == 0:
			return "Adicionado"
		case meta.adds > 0 || meta.dels > 0:
			return "Atualizado"
		default:
			return "Criar"
		}
	case "edit_file":
		if strings.TrimSpace(detail) != "" {
			return "Editado"
		}
		return "Editar"
	case "apply_patch":
		if strings.TrimSpace(detail) != "" {
			return "Aplicado"
		}
		return "Patch"
	case "bash", "exec_command":
		return "Executado"
	case "write_stdin":
		return "Entrada enviada"
	case "browser_install":
		return "Instalado"
	case "browser_launch":
		return "Iniciado"
	case "browser_connect":
		return "Conectado"
	case "browser_open":
		return "Aberto"
	case "browser_snapshot":
		return "Capturado"
	case "browser_click":
		return "Clicado"
	case "browser_type":
		return "Digitado"
	case "browser_press":
		return "Pressionado"
	case "browser_action":
		return "Ação executada"
	case "desktop_windows":
		return "Listado"
	case "desktop_snapshot":
		return "Capturado"
	case "desktop_action":
		return "Ação de desktop executada"
	case "terminal_session":
		return "Executado"
	case "capture_artifact":
		return "Capturado"
	default:
		return toolDisplayName(name)
	}
}

func toolCardHeadTarget(name string, target string, detail string) string {
	target = strings.TrimSpace(target)
	if target != "" {
		return target
	}
	if name == "write_file" || name == "edit_file" || name == "apply_patch" || looksLikeDiff(detail) {
		if meta := diffCardMetadata(detail); meta.path != "" {
			return meta.path
		}
	}
	if target := localControlHeadTarget(name, detail); target != "" {
		return target
	}
	return ""
}

func localControlHeadTarget(name string, detail string) string {
	switch name {
	case "browser_snapshot":
		return "snapshot"
	case "desktop_windows":
		return "windows"
	case "desktop_snapshot":
		return "desktop"
	case "browser_install":
		return "runtime"
	case "capture_artifact":
		return artifactCapturedPath(detail)
	default:
		return ""
	}
}

func permissionToolDisplayName(name string) string {
	if isLocalControlTool(name) {
		return toolDisplayName(name)
	}
	return name
}

func toolCardHead(name string, target string, arg string, headTag string, detail string, actionDetail string, running bool, nameStyle lipgloss.Style, auto bool, width int, opts cardRenderOptions) string {
	if actionDetail == "" {
		actionDetail = detail
	}
	head := nameStyle.Bold(true).Render(toolCardActionLabel(name, actionDetail, running))
	if target = singleLineToolHeadText(toolCardHeadTarget(name, target, detail)); target != "" {
		shown := target
		if looksLikePath(target) {
			shown = displayPath(opts.cwd, target)
		}
		styled := qgTheme.toolTarget.Render(middleTruncate(shown, maxInt(16, width/2)))
		if looksLikePath(target) {
			styled = hyperlink(fileURL(opts.cwd, target), styled)
		}
		head += " " + styled
	}
	if arg = singleLineToolHeadText(arg); arg != "" && widthTier(width) == tierFull {
		head += "  " + qgTheme.toolArg.Render(truncateRunes(arg, maxInt(12, width/3)))
	}
	if headTag != "" {
		if strings.Contains(headTag, "\x1b") {
			head += "  " + headTag
		} else {
			head += "  " + qgTheme.faint.Render(headTag)
		}
	}
	_ = auto
	return head
}

func singleLineToolHeadText(text string) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" {
		return ""
	}
	parts := []string{}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", "\n"), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return strings.Join(parts, " ")
}

func toolCard(head string, glyph string, body []string, footer string, _ lipgloss.Style, width int) string {
	if width < 24 {
		width = 24
	}
	innerWidth := width

	glyphWidth := lipgloss.Width(glyph)
	leading := ""
	leadingWidth := 0
	if glyphWidth > 0 {
		leading = glyph + " "
		leadingWidth = glyphWidth + 1
	}
	headBudget := maxInt(1, width-leadingWidth)
	head = fitStyledLine(head, headBudget)
	headPad := maxInt(0, width-leadingWidth-lipgloss.Width(head))
	headLine := leading + head + strings.Repeat(" ", headPad)

	lines := make([]string, 0, len(body)+2)
	lines = append(lines, headLine)
	for _, line := range body {
		fitted := fitStyledLine(line, innerWidth)
		pad := strings.Repeat(" ", maxInt(0, width-lipgloss.Width(fitted)))
		lines = append(lines, fitted+pad)
	}

	if strings.TrimSpace(footer) != "" {
		fittedFooter := fitStyledLine(footer, width)
		pad := strings.Repeat(" ", maxInt(0, width-lipgloss.Width(fittedFooter)))
		lines = append(lines, fittedFooter+pad)
	}
	return strings.Join(lines, "\n")
}

func toolCardBody(name string, hint string, arg string, detail string, width int, opts cardRenderOptions, failed bool) cardBody {
	return defaultToolBodyRegistry.render(toolBodyRequest{
		name:   name,
		hint:   hint,
		arg:    arg,
		detail: detail,
		width:  width,
		opts:   opts,
		failed: failed,
	})
}

func capCardLines(lines []string, cap int) []string {
	if cap <= 0 || len(lines) <= cap {
		return lines
	}
	hidden := len(lines) - cap
	lines = lines[:cap]
	return append(lines, qgTheme.faint.Render("… "+pluralNoun(hidden, "linha", "linhas")+" a mais"))
}

func genericCardBody(detail string, opts cardRenderOptions) cardBody {
	raw := strings.Split(detail, "\n")
	lines := make([]string, 0, len(raw))
	for _, line := range raw {
		lines = append(lines, linkifyStyledLine(qgTheme.muted.Render(line), opts.cwd))
	}
	return cardBody{lines: capCardLines(lines, opts.bodyCap)}
}

var hunkHeaderPattern = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

type diffHunkState struct {
	oldLine      int
	newLine      int
	oldRemaining int
	newRemaining int
}

func parseDiffHunkHeader(line string) (diffHunkState, bool) {
	match := hunkHeaderPattern.FindStringSubmatch(line)
	if match == nil {
		return diffHunkState{}, false
	}
	oldLine, oldErr := strconv.Atoi(match[1])
	newLine, newErr := strconv.Atoi(match[3])
	if oldErr != nil || newErr != nil {
		return diffHunkState{}, false
	}
	oldRemaining, newRemaining := 1, 1
	if match[2] != "" {
		oldRemaining, oldErr = strconv.Atoi(match[2])
	}
	if match[4] != "" {
		newRemaining, newErr = strconv.Atoi(match[4])
	}
	if oldErr != nil || newErr != nil || oldRemaining < 0 || newRemaining < 0 {
		return diffHunkState{}, false
	}
	return diffHunkState{oldLine: oldLine, newLine: newLine, oldRemaining: oldRemaining, newRemaining: newRemaining}, true
}

func (state diffHunkState) active() bool {
	return state.oldRemaining > 0 || state.newRemaining > 0
}

func (state *diffHunkState) consume(line string) {
	if len(line) == 0 {
		state.oldRemaining--
		state.newRemaining--
		return
	}
	switch line[0] {
	case ' ':
		state.oldRemaining--
		state.newRemaining--
	case '-':
		state.oldRemaining--
	case '+':
		state.newRemaining--
	}
}

func (state *diffHunkState) consumeContext(count int) {
	state.oldRemaining -= count
	state.newRemaining -= count
	state.oldLine += count
	state.newLine += count
}

func isDiffFileHeader(line string) bool {
	return strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ")
}

type diffMetadata struct {
	path    string
	newFile bool
	adds    int
	dels    int
}

func diffCardMetadata(detail string) diffMetadata {
	meta := diffMetadata{}
	hunk := diffHunkState{}
	for _, line := range strings.Split(detail, "\n") {
		if parsed, ok := parseDiffHunkHeader(line); ok {
			hunk = parsed
			continue
		}
		if hunk.active() && isDiffHunkBodyLine(line) {
			if len(line) > 0 {
				switch line[0] {
				case '+':
					meta.adds++
				case '-':
					meta.dels++
				}
			}
			hunk.consume(line)
			continue
		}
		switch {
		case strings.HasPrefix(line, "+++ "):
			meta.path = diffViewerSourcePath(line)
		case strings.HasPrefix(line, "--- "):
			if strings.TrimSpace(strings.TrimPrefix(line, "--- ")) == "/dev/null" {
				meta.newFile = true
			}
		}
	}
	return meta
}

func diffHeadTag(meta diffMetadata) string {
	return diffCountTag(meta.adds, meta.dels)
}

func diffCountTag(adds int, dels int) string {
	if adds == 0 && dels == 0 {
		return ""
	}
	return qgTheme.faint.Render("(") +
		qgTheme.diffAdd.Render(fmt.Sprintf("+%d", adds)) +
		qgTheme.faint.Render(" ") +
		qgTheme.diffDel.Render(fmt.Sprintf("-%d", dels)) +
		qgTheme.faint.Render(")")
}

func diffCardBody(detail string, width int, opts cardRenderOptions) cardBody {
	rawLines := strings.Split(detail, "\n")
	displayLines := compactDiffViewerContext(rawLines)
	meta := diffCardMetadata(detail)
	innerWidth := width
	lines := []string{}

	gutter := widthTier(width) >= tierMedium
	gutterWidth := 0
	if gutter {
		gutterWidth = 4
	}
	textBudget := maxInt(8, innerWidth-3-gutterWidth)
	highlightedLines := highlightedDiffLines(rawLines, meta)
	hunk := diffHunkState{}
	for i := 0; i < len(displayLines); i++ {
		displayLine := displayLines[i]
		line := displayLine.text
		switch {
		case displayLine.hiddenContext > 0:
			lines = append(lines, qgTheme.diffMeta.Render("… "+pluralNoun(displayLine.hiddenContext, "linha inalterada", "linhas inalteradas")))
			hunk.consumeContext(displayLine.hiddenContext)
		case isDiffFileHeader(line) && !hunk.active():
		case strings.HasPrefix(line, "diff --git ") && !hunk.active():
			hunk = diffHunkState{}
		case strings.HasPrefix(line, "@@"):
			if parsed, ok := parseDiffHunkHeader(line); ok {
				hunk = parsed
			}
		case !hunk.active():
			if !isDiffViewerPreamble(line) {
				lines = append(lines, qgTheme.diffMeta.Render(truncateRunes(line, innerWidth)))
			}
		case strings.HasPrefix(line, `\`):
			lines = append(lines, qgTheme.diffMeta.Render(truncateRunes(line, innerWidth)))
		case strings.HasPrefix(line, "+"):
			if styled, ok := highlightedLines[displayLine.rawIndex]; ok {
				lines = append(lines, diffBodyStyledLine(hunk.newLine, "+", styled, true, textBudget, gutter))
			} else {
				text := truncateRunes(strings.TrimPrefix(line, "+"), textBudget)
				lines = append(lines, diffBodyLine(hunk.newLine, "+", text, true, textBudget, gutter))
			}
			hunk.newLine++
			hunk.consume(line)
		case strings.HasPrefix(line, "-"):
			if styled, ok := highlightedLines[displayLine.rawIndex]; ok {
				lines = append(lines, diffBodyStyledLine(hunk.oldLine, "−", styled, false, textBudget, gutter))
				hunk.oldLine++
				hunk.consume(line)
				continue
			} else if isIsolatedReplacement(rawLines, displayLine.rawIndex) {
				delText := truncateRunes(strings.TrimPrefix(line, "-"), textBudget)
				addText := truncateRunes(strings.TrimPrefix(rawLines[displayLine.rawIndex+1], "+"), textBudget)
				if delRow, addRow, ok := renderWordDiffPair(hunk.oldLine, hunk.newLine, delText, addText, textBudget, gutter); ok {
					lines = append(lines, delRow, addRow)
					hunk.oldLine++
					hunk.newLine++
					hunk.consume(line)
					hunk.consume(rawLines[displayLine.rawIndex+1])
					i++
					continue
				}
			}
			text := truncateRunes(strings.TrimPrefix(line, "-"), textBudget)
			lines = append(lines, diffBodyLine(hunk.oldLine, "−", text, false, textBudget, gutter))
			hunk.oldLine++
			hunk.consume(line)
		default:
			if styled, ok := highlightedLines[displayLine.rawIndex]; ok {
				lines = append(lines, diffContextStyledLine(hunk.newLine, styled, textBudget, gutter))
			} else {
				text := truncateRunes(strings.TrimPrefix(line, " "), textBudget)
				row := "   " + qgTheme.muted.Render(text)
				if gutter {
					row = qgTheme.faintest.Render(fmt.Sprintf("%4d", hunk.newLine)) + row
				}
				lines = append(lines, row)
			}
			hunk.oldLine++
			hunk.newLine++
			hunk.consume(line)
		}
	}
	return cardBody{lines: capCardLines(lines, opts.bodyCap), headTag: diffHeadTag(meta)}
}

func isDiffViewerPreamble(line string) bool {
	for _, prefix := range []string{
		"diff --git ", "index ", "similarity index ", "dissimilarity index ",
	} {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

const (
	diffViewerHighlightMaxLines     = 10_000
	diffViewerHighlightMaxBytes     = 512 * 1024
	diffViewerHighlightMaxLineBytes = 4 * 1024
)

type diffHighlightBudget struct {
	lines int
	bytes int
}

func (budget *diffHighlightBudget) reserve(lines int, bytes int) bool {
	if lines > diffViewerHighlightMaxLines || bytes > diffViewerHighlightMaxBytes ||
		budget.lines+lines > diffViewerHighlightMaxLines || budget.bytes+bytes > diffViewerHighlightMaxBytes {
		return false
	}
	budget.lines += lines
	budget.bytes += bytes
	return true
}

func highlightedDiffLines(rawLines []string, meta diffMetadata) map[int]string {
	highlighted := make(map[int]string)
	budget := diffHighlightBudget{}
	path := ""
	for index := 0; index < len(rawLines); {
		line := rawLines[index]
		switch {
		case isDiffFileHeader(line):
			if candidate := diffViewerSourcePath(line); candidate != "" {
				path = candidate
			}
			index++
			continue
		case !strings.HasPrefix(line, "@@"):
			index++
			continue
		}
		hunk, ok := parseDiffHunkHeader(line)
		if !ok {
			index++
			continue
		}
		start := index + 1
		index = start
		for index < len(rawLines) && hunk.active() && isDiffHunkBodyLine(rawLines[index]) {
			hunk.consume(rawLines[index])
			index++
		}
		hunkPath := path
		if hunkPath == "" {
			hunkPath = meta.path
		}
		if hunkPath == "" || !highlightDiffHunk(rawLines[start:index], start, hunkPath, highlighted, &budget) {
			return nil
		}
	}
	return highlighted
}

func diffViewerSourcePath(line string) string {
	path := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "--- "), "+++ "))
	if tab := strings.IndexByte(path, '\t'); tab >= 0 {
		path = path[:tab]
	}
	if path == "" || path == "/dev/null" {
		return ""
	}
	if strings.HasPrefix(path, "a/") {
		return strings.TrimPrefix(path, "a/")
	}
	return strings.TrimPrefix(path, "b/")
}

func isDiffHunkBodyLine(line string) bool {
	return line == "" || line[0] == ' ' || line[0] == '+' || line[0] == '-' || line[0] == '\\'
}

func highlightDiffHunk(rawLines []string, rawStart int, path string, highlighted map[int]string, budget *diffHighlightBudget) bool {
	content := make([]string, 0, len(rawLines))
	backgrounds := make([]color.Color, 0, len(rawLines))
	rawIndexes := make([]int, 0, len(rawLines))
	contentIndexes := make(map[int]int, len(rawLines))
	bytes := 0
	for offset, line := range rawLines {
		if len(line) == 0 || line[0] == '\\' {
			continue
		}
		prefix := line[0]
		if prefix != ' ' && prefix != '+' && prefix != '-' {
			continue
		}
		contentIndexes[rawStart+offset] = len(content)
		content = append(content, line[1:])
		rawIndexes = append(rawIndexes, rawStart+offset)
		bytes += len(line)
		if len(line) > diffViewerHighlightMaxLineBytes {
			return false
		}
		switch prefix {
		case '+':
			backgrounds = append(backgrounds, qgTheme.addLine.GetBackground())
		case '-':
			backgrounds = append(backgrounds, qgTheme.delLine.GetBackground())
		default:
			backgrounds = append(backgrounds, nil)
		}
	}
	if len(content) == 0 {
		return true
	}
	if !budget.reserve(len(content), bytes) {
		return false
	}

	spans := diffHunkWordSpans(rawLines, rawStart, contentIndexes)
	styled, ok := highlightCodeForPathWithLineBackgrounds(content, path, 1<<20, backgrounds, spans)
	if !ok || len(styled) != len(content) {
		return false
	}
	for contentIndex, text := range styled {
		highlighted[rawIndexes[contentIndex]] = text
	}
	return true
}

func diffHunkWordSpans(rawLines []string, rawStart int, contentIndexes map[int]int) []highlightSpan {
	var spans []highlightSpan
	for offset, line := range rawLines {
		rawIndex := rawStart + offset
		if !isDiffDelContent(line) || offset+1 >= len(rawLines) || !isDiffAddContent(rawLines[offset+1]) {
			continue
		}
		if offset > 0 && isDiffDelContent(rawLines[offset-1]) {
			continue
		}
		if offset+2 < len(rawLines) && isDiffAddContent(rawLines[offset+2]) {
			continue
		}
		before := []rune(line[1:])
		after := []rune(rawLines[offset+1][1:])
		prefix, beforeEnd, afterEnd := changedSpan(before, after)
		changed := maxInt(beforeEnd-prefix, afterEnd-prefix)
		if changed == 0 || float64(changed)/float64(maxInt(len(before), len(after))) > 0.6 {
			continue
		}
		if lineIndex, ok := contentIndexes[rawIndex]; ok {
			spans = append(spans, highlightSpan{line: lineIndex, start: prefix, end: beforeEnd, background: qgTheme.delLineWord.GetBackground()})
		}
		if lineIndex, ok := contentIndexes[rawIndex+1]; ok {
			spans = append(spans, highlightSpan{line: lineIndex, start: prefix, end: afterEnd, background: qgTheme.addLineWord.GetBackground()})
		}
	}
	return spans
}

func diffBodyLine(number int, sign string, text string, added bool, textBudget int, gutter bool) string {
	if pad := textBudget - lipgloss.Width(text); pad > 0 {
		text += strings.Repeat(" ", pad)
	}
	numCol := ""
	if gutter {
		num := fmt.Sprintf("%4d", number)
		if added {
			numCol = qgTheme.addLineNum.Render(num)
		} else {
			numCol = qgTheme.delLineNum.Render(num)
		}
	}
	if added {
		return numCol + qgTheme.addSign.Render(" "+sign+" ") + qgTheme.addLine.Render(text)
	}
	return numCol + qgTheme.delSign.Render(" "+sign+" ") + qgTheme.delLine.Render(text)
}

func diffBodyStyledLine(number int, sign string, styledText string, added bool, textBudget int, gutter bool) string {
	lineStyle, signStyle, numStyle := qgTheme.delLine, qgTheme.delSign, qgTheme.delLineNum
	if added {
		lineStyle, signStyle, numStyle = qgTheme.addLine, qgTheme.addSign, qgTheme.addLineNum
	}
	styledText = fitStyledLine(styledText, textBudget)
	if pad := textBudget - lipgloss.Width(styledText); pad > 0 {
		styledText += lineStyle.Render(strings.Repeat(" ", pad))
	}
	numCol := ""
	if gutter {
		numCol = numStyle.Render(fmt.Sprintf("%4d", number))
	}
	return numCol + signStyle.Render(" "+sign+" ") + styledText
}

func diffContextStyledLine(number int, styledText string, textBudget int, gutter bool) string {
	styledText = fitStyledLine(styledText, textBudget)
	if pad := textBudget - lipgloss.Width(styledText); pad > 0 {
		styledText += qgTheme.muted.Render(strings.Repeat(" ", pad))
	}
	row := "   " + styledText
	if gutter {
		row = qgTheme.faintest.Render(fmt.Sprintf("%4d", number)) + row
	}
	return row
}

func isDiffAddContent(s string) bool {
	return strings.HasPrefix(s, "+") && !strings.HasPrefix(s, "+++ ")
}
func isDiffDelContent(s string) bool {
	return strings.HasPrefix(s, "-") && !strings.HasPrefix(s, "--- ")
}

func isIsolatedReplacement(rawLines []string, i int) bool {
	if i+1 >= len(rawLines) || !isDiffAddContent(rawLines[i+1]) {
		return false
	}
	if i > 0 && isDiffDelContent(rawLines[i-1]) {
		return false
	}
	if i+2 < len(rawLines) && isDiffAddContent(rawLines[i+2]) {
		return false
	}
	return true
}

func changedSpan(a, b []rune) (p, aEnd, bEnd int) {
	n := minInt(len(a), len(b))
	for p < n && a[p] == b[p] {
		p++
	}
	s := 0
	for s < n-p && a[len(a)-1-s] == b[len(b)-1-s] {
		s++
	}
	return p, len(a) - s, len(b) - s
}

func renderWordDiffPair(oldLine, newLine int, delText, addText string, textBudget int, gutter bool) (string, string, bool) {
	del := []rune(delText)
	add := []rune(addText)
	p, delEnd, addEnd := changedSpan(del, add)
	longer := maxInt(len(del), len(add))
	changed := maxInt(delEnd-p, addEnd-p)
	if longer == 0 || changed <= 0 || float64(changed)/float64(longer) > 0.6 {
		return "", "", false
	}
	delRow := diffBodyLineSpanned(oldLine, "−", del, false, p, delEnd, textBudget, gutter)
	addRow := diffBodyLineSpanned(newLine, "+", add, true, p, addEnd, textBudget, gutter)
	return delRow, addRow, true
}

func diffBodyLineSpanned(number int, sign string, text []rune, added bool, spanStart, spanEnd, textBudget int, gutter bool) string {
	if spanStart < 0 {
		spanStart = 0
	}
	if spanEnd > len(text) {
		spanEnd = len(text)
	}
	if spanEnd < spanStart {
		spanEnd = spanStart
	}
	lineStyle, wordStyle, signStyle, numStyle := qgTheme.delLine, qgTheme.delLineWord, qgTheme.delSign, qgTheme.delLineNum
	if added {
		lineStyle, wordStyle, signStyle, numStyle = qgTheme.addLine, qgTheme.addLineWord, qgTheme.addSign, qgTheme.addLineNum
	}
	pre := string(text[:spanStart])
	mid := string(text[spanStart:spanEnd])
	post := string(text[spanEnd:])
	if pad := textBudget - lipgloss.Width(string(text)); pad > 0 {
		post += strings.Repeat(" ", pad)
	}
	body := lineStyle.Render(pre) + wordStyle.Render(mid) + lineStyle.Render(post)
	numCol := ""
	if gutter {
		numCol = numStyle.Render(fmt.Sprintf("%4d", number))
	}
	return numCol + signStyle.Render(" "+sign+" ") + body
}

func exploreCardBody(name string, hint string, arg string, detail string, width int, opts cardRenderOptions, failed bool) cardBody {
	if failed {
		return genericCardBody(detail, opts)
	}
	summary := exploreCardLine(name, hint, arg, detail, width, opts, "└")
	if !opts.expanded && opts.bodyCap > 0 {
		footer := ""
		if strings.TrimSpace(detail) != "" {
			footer = qgTheme.faint.Render("▸ detalhes")
		}
		return cardBody{lines: []string{summary}, footer: footer, canToggle: footer != ""}
	}
	body := exploreDetailCardBody(name, detail, width, opts)
	lines := append([]string{summary}, body.lines...)
	footer := body.footer
	canToggle := body.canToggle
	if opts.expanded && opts.bodyCap > 0 && footer == "" {
		footer = qgTheme.faint.Render("▾ recolher")
		canToggle = true
	}
	return cardBody{lines: lines, footer: footer, canToggle: canToggle}
}

func exploreDetailCardBody(name string, detail string, width int, opts cardRenderOptions) cardBody {
	switch name {
	case "grep":
		return grepCardBody(detail, width, opts)
	default:
		return genericCardBody(detail, opts)
	}
}

func exploreCardLine(name string, hint string, arg string, detail string, width int, opts cardRenderOptions, marker string) string {
	if marker == "" {
		marker = "└"
	}
	action := exploreChildAction(name)
	target := exploreTarget(name, hint, arg, detail)
	line := qgTheme.faint.Render("  "+marker+" ") + qgTheme.green.Render(action)
	if target != "" {
		shown := target
		isPath := exploreTargetLooksLikePath(name, target)
		if isPath {
			shown = displayPath(opts.cwd, target)
		}
		styled := qgTheme.toolTarget.Render(middleTruncate(shown, maxInt(8, width-lipgloss.Width(action)-6)))
		if isPath {
			styled = hyperlink(fileURL(opts.cwd, target), styled)
		}
		line += " " + styled
	}
	return line
}

func exploreChildAction(name string) string {
	switch name {
	case "read_file", "read_minified_file":
		return "Ler"
	case "list_directory":
		return "Listar"
	case "grep":
		return "Buscar"
	case "glob":
		return "Encontrar"
	default:
		return toolDisplayName(name)
	}
}

func exploreTargetLooksLikePath(name string, target string) bool {
	switch name {
	case "read_file", "read_minified_file", "list_directory":
		return looksLikePath(target)
	default:
		return false
	}
}

func exploreTarget(name string, hint string, arg string, detail string) string {
	switch name {
	case "read_file", "read_minified_file":
		if target := strings.TrimSpace(hint); target != "" {
			return target
		}
		return readDetailPath(detail)
	case "grep":
		if target := strings.TrimSpace(arg); target != "" {
			return target
		}
		return strings.TrimSpace(hint)
	case "glob":
		if target := strings.TrimSpace(arg); target != "" {
			return target
		}
		return strings.TrimSpace(hint)
	case "list_directory":
		return strings.TrimSpace(hint)
	default:
		return strings.TrimSpace(hint)
	}
}

func readDetailPath(detail string) string {
	for _, line := range strings.Split(detail, "\n") {
		if strings.HasPrefix(line, "File: ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "File: "))
		}
	}
	return ""
}

func localControlCardBody(name string, hint string, detail string, width int, opts cardRenderOptions, failed bool) cardBody {
	if failed {
		return genericCardBody(detail, opts)
	}
	switch name {
	case "browser_snapshot", "desktop_windows", "desktop_snapshot", "capture_artifact":
		return cardBody{}
	case "browser_open":
		if summary := browserOpenSummary(detail, hint); summary != "" {
			return cardBody{lines: []string{localControlChildLine(summary, width)}}
		}
		return cardBody{}
	default:
		if summary := firstLocalControlSummaryLine(detail); summary != "" {
			return cardBody{lines: []string{localControlChildLine(summary, width)}}
		}
		return cardBody{}
	}
}

func localControlChildLine(text string, width int) string {
	prefix := "  └ "
	budget := maxInt(8, width-lipgloss.Width(prefix))
	return qgTheme.faint.Render(prefix) + qgTheme.muted.Render(truncateDisplayWidth(text, budget))
}

func browserOpenSummary(detail string, target string) string {
	target = strings.TrimRight(strings.TrimSpace(target), "/")
	for _, line := range strings.Split(detail, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "✓"))
		if line == "" {
			continue
		}
		normalized := strings.TrimRight(line, "/")
		if target != "" && normalized == target {
			continue
		}
		if strings.HasPrefix(line, "http://") || strings.HasPrefix(line, "https://") {
			continue
		}
		return line
	}
	return ""
}

func firstLocalControlSummaryLine(detail string) string {
	for _, line := range strings.Split(detail, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "✓"))
		switch {
		case line == "":
			continue
		case strings.HasPrefix(line, "Artifact captured:"):
			continue
		default:
			return line
		}
	}
	return ""
}

func artifactCapturedPath(detail string) string {
	for _, line := range strings.Split(detail, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Artifact captured:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "Artifact captured:"))
		}
	}
	return ""
}

func bashCardBody(command string, detail string, width int, opts cardRenderOptions) cardBody {
	footer := ""
	output := []commandOutputLine{}
	section := "stdout"
	for _, line := range strings.Split(detail, "\n") {
		switch {
		case line == "stdout:":
			section = "stdout"
		case line == "stderr:":
			section = "stderr"
		case strings.HasPrefix(line, "exit_code: "):
			code := strings.TrimPrefix(line, "exit_code: ")
			if code != "0" {
				footer = qgTheme.red.Render("código " + code)
			}
		default:
			style := qgTheme.muted
			if section == "stderr" {
				style = qgTheme.delText
			}
			output = append(output, commandOutputLine{text: line, style: style})
		}
	}
	lines := renderCommandOutputLines(output, width, opts)
	return cardBody{lines: capCardLines(lines, opts.bodyCap), footer: footer}
}

func execCommandCardBody(command string, detail string, width int, opts cardRenderOptions) cardBody {
	footer := ""
	output := []commandOutputLine{}
	section := ""
	interrupted := false
	for _, line := range strings.Split(detail, "\n") {
		switch {
		case line == "output:":
			section = "output"
		case line == "interrupted: true":
			interrupted = true
			footer = qgTheme.green.Render("interrompido")
		case strings.HasPrefix(line, "exit_code: "):
			code := strings.TrimPrefix(line, "exit_code: ")
			if code == "0" {
			} else if interrupted {
				footer = qgTheme.green.Render("interrompido")
			} else {
				footer = qgTheme.red.Render("código " + code)
			}
		case strings.HasPrefix(line, "session_id: "):
			footer = qgTheme.faint.Render("sessão " + strings.TrimSpace(strings.TrimPrefix(line, "session_id: ")))
		case strings.HasPrefix(line, "Use write_stdin "):
			continue
		default:
			style := qgTheme.muted
			if section == "" && strings.HasPrefix(line, "Command is still running.") {
				style = qgTheme.faint
			}
			output = append(output, commandOutputLine{text: line, style: style})
		}
	}
	lines := renderCommandOutputLines(output, width, opts)
	return cardBody{lines: capCardLines(lines, opts.bodyCap), footer: footer}
}

type commandOutputLine struct {
	text  string
	style lipgloss.Style
}

func renderCommandOutputLines(output []commandOutputLine, width int, opts cardRenderOptions) []string {
	output = trimTrailingEmptyCommandOutput(output)
	if len(output) == 0 {
		return nil
	}

	if len(output) == 1 {
		prefix := "  └ "
		budget := maxInt(8, width-lipgloss.Width(prefix))
		text := truncateDisplayWidth(output[0].text, budget)
		line := qgTheme.faint.Render(prefix) + output[0].style.Render(text)
		return capCardLines([]string{linkifyStyledLine(line, opts.cwd)}, opts.bodyCap)
	}

	lines := make([]string, 0, len(output))
	prefix := "  │ "
	budget := maxInt(8, width-lipgloss.Width(prefix))
	for _, item := range output {
		text := truncateDisplayWidth(item.text, budget)
		line := qgTheme.faint.Render(prefix) + item.style.Render(text)
		lines = append(lines, linkifyStyledLine(line, opts.cwd))
	}
	return capCardLines(lines, opts.bodyCap)
}

func trimTrailingEmptyCommandOutput(output []commandOutputLine) []commandOutputLine {
	for len(output) > 0 && strings.TrimSpace(output[len(output)-1].text) == "" {
		output = output[:len(output)-1]
	}
	return output
}

func truncateDisplayWidth(text string, budget int) string {
	if budget <= 0 {
		return ""
	}
	if lipgloss.Width(text) <= budget {
		return text
	}
	if budget <= 1 {
		return "…"
	}
	head, _ := splitAtWidth(text, budget-1)
	return head + "…"
}

func renderSessionsCards(payload string, width int) string {
	blocks := []string{}
	for _, record := range strings.Split(payload, "\n") {
		fields := strings.Split(record, sessionsCardFieldSep)
		if len(fields) < 4 {
			blocks = append(blocks, fitStyledLine(qgTheme.faint.Render(record), width))
			continue
		}
		id, age, title, meta := fields[0], fields[1], fields[2], fields[3]
		innerWidth := width - 4
		top := joinHeaderLine(qgTheme.onPanel(qgTheme.accent).Render(id), qgTheme.onPanel(qgTheme.faint).Render(age), innerWidth)
		metaParts := strings.Split(meta, " · ")
		for index := range metaParts {
			metaParts[index] = qgTheme.onPanel(qgTheme.faint).Render(metaParts[index])
		}
		lines := []string{
			top,
			qgTheme.onPanel(qgTheme.ink).Render(title),
			strings.Join(metaParts, qgTheme.onPanel(qgTheme.faintest).Render(" · ")),
		}
		blocks = append(blocks, styledBlockFill(width, lines, qgTheme.line, qgTheme.panel))
	}
	return strings.Join(blocks, "\n")
}

var grepMatchPattern = regexp.MustCompile(`^(.+?:\d+):\s?(.*)$`)

func grepCardBody(detail string, width int, opts cardRenderOptions) cardBody {
	innerWidth := width
	raw := strings.Split(detail, "\n")
	lines := make([]string, 0, len(raw))
	matches := 0
	for _, line := range raw {
		if match := grepMatchPattern.FindStringSubmatch(line); match != nil {
			matches++
			location := qgTheme.grepLoc.Render(match[1])
			if path, _, ok := strings.Cut(match[1], ":"); ok && path != "" {
				location = hyperlink(fileURL(opts.cwd, path), location)
			}
			budget := maxInt(8, innerWidth-lipgloss.Width(match[1])-2)
			lines = append(lines, location+"  "+qgTheme.muted.Render(truncateDisplayWidth(match[2], budget)))
			continue
		}
		lines = append(lines, qgTheme.muted.Render(line))
	}
	footer := ""
	if matches > 0 {
		footer = qgTheme.faint.Render(fmt.Sprintf("%d matches", matches))
	}
	return cardBody{lines: capCardLines(lines, opts.bodyCap), footer: footer}
}
