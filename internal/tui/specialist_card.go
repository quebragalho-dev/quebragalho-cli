package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/streamjson"
)

type specialistStatus int

const (
	specialistRunning specialistStatus = iota
	specialistCompleted
	specialistError
)

type specialistInfo struct {
	name           string
	description    string
	childSessionID string
	status         specialistStatus
	startedAt      time.Time
	completedAt    time.Time
	exitCode       int
	errorMsg       string
	toolCount      int
	tokenCount     int
	currentTool    string
	currentDetail  string
}

type specialistTracker struct {
	specialists []specialistInfo
	revision    int
}

func (t *specialistTracker) start(name, description, childSessionID string, now time.Time) {
	for index := range t.specialists {
		if t.specialists[index].childSessionID == childSessionID {
			t.specialists[index].name = name
			t.specialists[index].description = description
			t.specialists[index].status = specialistRunning
			t.specialists[index].startedAt = now
			t.specialists[index].completedAt = time.Time{}
			t.specialists[index].exitCode = 0
			t.specialists[index].errorMsg = ""
			t.revision++
			return
		}
	}
	t.specialists = append(t.specialists, specialistInfo{
		name:           name,
		description:    description,
		childSessionID: childSessionID,
		status:         specialistRunning,
		startedAt:      now,
	})
	t.revision++
}

func (t *specialistTracker) complete(childSessionID string, status specialistStatus, exitCode int, errorMsg string, now time.Time) {
	for index := range t.specialists {
		if t.specialists[index].childSessionID == childSessionID {
			t.specialists[index].status = status
			t.specialists[index].exitCode = exitCode
			t.specialists[index].errorMsg = errorMsg
			t.specialists[index].completedAt = now
			t.revision++
			return
		}
	}
}

func (t *specialistTracker) incrementToolCount(childSessionID string) {
	for index := range t.specialists {
		if t.specialists[index].childSessionID == childSessionID {
			t.specialists[index].toolCount++
			return
		}
	}
}

func (t *specialistTracker) setCurrentTool(childSessionID, toolName, detail string) {
	for index := range t.specialists {
		if t.specialists[index].childSessionID == childSessionID {
			t.specialists[index].currentTool = toolName
			t.specialists[index].currentDetail = detail
			return
		}
	}
}

func (t *specialistTracker) clear() {
	t.specialists = nil
	t.revision++
}

func (t *specialistTracker) reconcileSessionID(oldID, newID string) {
	for index := range t.specialists {
		if t.specialists[index].childSessionID == oldID {
			t.specialists[index].childSessionID = newID
			t.revision++
			return
		}
	}
}

func (t *specialistTracker) getBySessionID(childSessionID string) (specialistInfo, bool) {
	for index := range t.specialists {
		if t.specialists[index].childSessionID == childSessionID {
			return t.specialists[index], true
		}
	}
	return specialistInfo{}, false
}

func (t *specialistTracker) all() []specialistInfo {
	if len(t.specialists) == 0 {
		return nil
	}
	out := make([]specialistInfo, len(t.specialists))
	copy(out, t.specialists)
	return out
}

func specialistStatusString(s specialistStatus) string {
	switch s {
	case specialistRunning:
		return "running"
	case specialistCompleted:
		return "completed"
	case specialistError:
		return "error"
	default:
		return "error"
	}
}

func parseSpecialistStatus(s string) specialistStatus {
	switch s {
	case "running":
		return specialistRunning
	case "completed":
		return specialistCompleted
	default:
		return specialistError
	}
}

func parseTaskCallArgs(rawArgs string) (name, description string) {
	name = firstArgValue(rawArgs, []string{"name"})
	description = firstArgValue(rawArgs, []string{"description", "prompt"})
	return name, description
}

func formatTokenCount(n int) string {
	if n < 0 {
		n = -n
	}
	digits := strconv.Itoa(n)
	if len(digits) <= 3 {
		return digits
	}
	var b strings.Builder
	first := len(digits) % 3
	if first > 0 {
		b.WriteString(digits[:first])
		if len(digits) > first {
			b.WriteByte(',')
		}
	}
	for i := first; i < len(digits); i += 3 {
		b.WriteString(digits[i : i+3])
		if i+3 < len(digits) {
			b.WriteByte(',')
		}
	}
	return b.String()
}

func formatSpecialistElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	seconds := int(d.Seconds())
	if seconds < 1 {
		return "1s"
	}
	if seconds < 60 {
		return strconv.Itoa(seconds) + "s"
	}
	minutes := seconds / 60
	remainder := seconds % 60
	if remainder == 0 {
		return strconv.Itoa(minutes) + "m"
	}
	return strconv.Itoa(minutes) + "m" + strconv.Itoa(remainder) + "s"
}

func (m model) renderSpecialistCard(info specialistInfo, width int) string {
	if width < 30 {
		width = 30
	}

	var elapsed time.Duration
	if info.status == specialistRunning {
		elapsed = m.now().Sub(info.startedAt)
	} else if !info.completedAt.IsZero() {
		elapsed = info.completedAt.Sub(info.startedAt)
	} else {
		elapsed = m.now().Sub(info.startedAt)
	}
	elapsedStr := formatSpecialistElapsed(elapsed)

	descMax := width - len(info.name) - 25
	if descMax < 0 {
		descMax = 0
	}
	description := truncateRunes(info.description, descMax)

	var header string
	switch info.status {
	case specialistRunning:
		icon := m.spinnerGlyph()
		header = qgTheme.accent.Render(fmt.Sprintf("%s%s · %s · %s", icon, info.name, description, elapsedStr))
	case specialistCompleted:
		header = qgTheme.green.Render(fmt.Sprintf("✓ %s · %s · %s", info.name, description, elapsedStr))
	case specialistError:
		header = qgTheme.red.Render(fmt.Sprintf("✗ %s · %s · %s", info.name, description, elapsedStr))
	default:
		header = qgTheme.accent.Render(fmt.Sprintf("• %s · %s · %s", info.name, description, elapsedStr))
	}

	toolLabel := "tool calls"
	statusLabel := specialistStatusString(info.status)
	if info.status == specialistError {
		statusLabel = fmt.Sprintf("error (exit code %d)", info.exitCode)
	}
	bodyText := fmt.Sprintf("  %s · %d %s", statusLabel, info.toolCount, toolLabel)
	if info.tokenCount > 0 {
		bodyText += fmt.Sprintf(" · %s tokens", formatTokenCount(info.tokenCount))
	}
	var body string
	if info.status == specialistError {
		body = qgTheme.red.Render(bodyText)
	} else {
		body = qgTheme.muted.Render(bodyText)
	}
	body += qgTheme.faint.Render("   · enter to open")

	lines := []string{header, body}

	if info.status == specialistRunning && info.currentTool != "" {
		progressLine := fmt.Sprintf("  ↳ %s", info.currentTool)
		if info.currentDetail != "" {
			progressLine += " " + info.currentDetail
		}
		lines = append(lines, qgTheme.muted.Render(progressLine))
	}

	if info.status == specialistError && strings.TrimSpace(info.errorMsg) != "" {
		errMax := width - 4
		if errMax < 1 {
			errMax = 1
		}
		errMsg := truncateRunes(strings.TrimSpace(info.errorMsg), errMax)
		lines = append(lines, qgTheme.red.Render("  "+errMsg))
	}

	rule := specialistBorderStyle(info.status)
	return renderLeftRuleCard(width, lines, rule)
}

func specialistBorderStyle(status specialistStatus) lipgloss.Style {
	switch status {
	case specialistRunning:
		return qgTheme.cardRun
	case specialistError:
		return qgTheme.cardErr
	default:
		return qgTheme.line
	}
}

func (m model) specialistTitleFor(childSessionID string) string {
	info, ok := m.specialists.getBySessionID(childSessionID)
	if ok {
		return info.name + " · " + info.description
	}
	for _, row := range m.transcript {
		if row.kind == rowSpecialist && row.specialistInfo != nil && row.specialistInfo.childSessionID == childSessionID {
			return row.specialistInfo.name + " · " + row.specialistInfo.description
		}
	}
	return ""
}

func toolCallSummary(event streamjson.Event) string {
	args, ok := event.Args.(map[string]any)
	if !ok {
		return ""
	}
	switch event.Name {
	case "read_file", "read_minified_file", "list_directory", "write_file", "edit_file":
		if path, ok := args["path"].(string); ok {
			return truncateRunes(path, 50)
		}
	case "grep":
		if pattern, ok := args["pattern"].(string); ok {
			return truncateRunes(pattern, 40)
		}
	case "glob":
		if pattern, ok := args["pattern"].(string); ok {
			return truncateRunes(pattern, 40)
		}
	case "bash", "exec_command":
		if cmd, ok := args["command"].(string); ok {
			return truncateRunes(singleLineToolHeadText(cmd), 40)
		}
		if cmd, ok := args["cmd"].(string); ok {
			return truncateRunes(singleLineToolHeadText(cmd), 40)
		}
	case "write_stdin":
		sessionID := toolCallIntArg(args, "session_id")
		chars, _ := args["chars"].(string)
		switch chars {
		case "":
			return fmt.Sprintf("consultar sessão %d", sessionID)
		case "\x03":
			return fmt.Sprintf("interromper sessão %d", sessionID)
		default:
			return fmt.Sprintf("enviar entrada para a sessão %d", sessionID)
		}
	case "update_plan":
		return "plan"
	}
	return ""
}

func toolCallIntArg(args map[string]any, key string) int {
	switch value := args[key].(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	case string:
		parsed, _ := strconv.Atoi(value)
		return parsed
	default:
		return 0
	}
}

func renderLeftRuleCard(width int, lines []string, ruleStyle lipgloss.Style) string {
	if width < 4 {
		width = 4
	}
	inner := width - 2
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		fitted := fitStyledLine(line, inner)
		pad := strings.Repeat(" ", maxInt(0, inner-lipgloss.Width(fitted)))
		out = append(out, ruleStyle.Render("│ ")+fitted+pad)
	}
	return strings.Join(out, "\n")
}

func renderSpecialistSummary(specialists []specialistInfo, spinnerView string) string {
	if len(specialists) == 0 {
		return ""
	}
	running, completed, errors, totalTokens := 0, 0, 0, 0
	for _, sp := range specialists {
		totalTokens += sp.tokenCount
		switch sp.status {
		case specialistRunning:
			running++
		case specialistCompleted:
			completed++
		case specialistError:
			errors++
		}
	}
	summary := fmt.Sprintf("  %s %d specialists · %d running · %d done",
		spinnerView, len(specialists), running, completed)
	if errors > 0 {
		summary += fmt.Sprintf(" · %d error", errors)
		if errors > 1 {
			summary += "s"
		}
	}
	summary += " · " + formatTokenCount(totalTokens) + " tokens"
	tailStart := 2 + len(spinnerView)
	return qgTheme.accent.Render(spinnerView) + qgTheme.muted.Render(summary[tailStart:])
}
