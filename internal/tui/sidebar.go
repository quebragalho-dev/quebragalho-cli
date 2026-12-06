package tui

import (
	"fmt"
	"image/color"
	"regexp"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func (m model) sidebarHasContent() bool {
	if len(m.sidebarSpecialists()) > 0 || len(m.swarmSpawnedAgents()) > 0 {
		return true
	}
	if m.hasTouchedFiles() || m.liveEditingPath() != "" {
		return true
	}
	return !m.plan.isEmpty()
}

func (m model) chatColumnWidth() int {
	return chatWidth(m.width)
}

func transcriptGutter(columnWidth int) int {
	return 0
}

func transcriptContentWidth(columnWidth int) int {
	cw := columnWidth - transcriptGutter(columnWidth)
	if cw < 24 {
		return columnWidth
	}
	return cw
}

func (m model) sidebarSpecialists() []specialistInfo {
	all := m.specialists.all()
	out := all[:0:0]
	for _, a := range all {
		if a.status == specialistError && strings.Contains(strings.ToLower(a.errorMsg), "not found") {
			continue
		}
		if a.status != specialistRunning && !a.completedAt.IsZero() &&
			m.now().Sub(a.completedAt) >= sidebarAgentLinger {
			continue
		}
		out = append(out, a)
	}
	return out
}

func (m model) sidebarHasAgents() bool {
	return len(m.sidebarSpecialists())+len(m.swarmSpawnedAgents()) > 0
}

func (m model) sidebarAgentHeader(width int) string {
	n := len(m.sidebarSpecialists()) + len(m.swarmSpawnedAgents())
	if n == 0 {
		return sidebarHeader("AGENTS", width)
	}
	return sidebarHeaderWithCount("AGENTS", fmt.Sprintf("%d", n), qgTheme.muted, width)
}

var swarmSpawnRe = regexp.MustCompile(`as task (\S+) on team`)

type swarmAgent struct {
	id         string
	name       string
	state      string
	sessionID  string
	finishing  bool
	finishedAt time.Time
}

func (m model) swarmSpawnedAgents() []swarmAgent {
	seen := map[string]bool{}
	var agents []swarmAgent
	pendingTask := ""
	havePending := false
	for _, row := range m.transcript {
		if row.tool != "swarm_spawn" || row.runID != m.activeRunID {
			continue
		}
		switch row.kind {
		case rowToolCall:
			pendingTask = strings.TrimSpace(row.detail)
			havePending = true
		case rowToolResult:
			match := swarmSpawnRe.FindStringSubmatch(row.detail)
			if match == nil {
				continue
			}
			id := match[1]
			task := ""
			if havePending {
				task = pendingTask
			}
			pendingTask = ""
			havePending = false
			if seen[id] {
				continue
			}
			seen[id] = true
			name := shortTaskName(task)
			if name == "" {
				name = id
			}
			agents = append(agents, swarmAgent{id: id, name: name, sessionID: m.swarmSessionMap[id]})
		}
	}
	if status := m.swarmMemberStatus(); len(status) > 0 {
		live := agents[:0:0]
		for _, a := range agents {
			a.state = status[a.id]
			switch a.state {
			case "done", "failed", "completed", "cancelled":
				a.finishing = true
				doneAt, stamped := m.swarmDoneAt[a.id]
				if stamped && m.now().Sub(doneAt) >= sidebarAgentLinger {
					continue
				}
				a.finishedAt = doneAt
				live = append(live, a)
			default:
				live = append(live, a)
			}
		}
		agents = live
	}
	return agents
}

var swarmStatusRe = regexp.MustCompile(`(?m)^\s*[-–—]?\s*(\S+)\s+\[([a-zA-Z]+)\]`)

func (m model) swarmMemberStatus() map[string]string {
	status := map[string]string{}
	for _, row := range m.transcript {
		if row.kind != rowToolResult || row.runID != m.activeRunID {
			continue
		}
		if row.tool != "swarm_status" && row.tool != "swarm_collect" {
			continue
		}
		latest := map[string]string{}
		for _, mt := range swarmStatusRe.FindAllStringSubmatch(row.detail, -1) {
			latest[mt[1]] = strings.ToLower(mt[2])
		}
		if len(latest) > 0 {
			status = latest
		}
	}
	return status
}

const sidebarAgentLinger = 1500 * time.Millisecond

func (m *model) stampSwarmDone() {
	for id, s := range m.swarmMemberStatus() {
		switch s {
		case "done", "failed", "completed", "cancelled":
			if _, seen := m.swarmDoneAt[id]; !seen {
				m.swarmDoneAt[id] = m.now()
			}
		}
	}
}

type sidebarAgentHit struct {
	lineOffset int
	sessionID  string
	title      string
}

func (m model) sidebarAgentLines(width int) []string {
	lines, _ := m.sidebarAgentRows(width)
	return lines
}

func (m model) sidebarAgentRows(width int) ([]string, []sidebarAgentHit) {
	specialists := m.sidebarSpecialists()
	swarm := m.swarmSpawnedAgents()
	if len(specialists) == 0 && len(swarm) == 0 {
		return nil, nil
	}
	room := maxInt(4, width-3)
	var lines []string
	var hits []sidebarAgentHit
	for _, a := range specialists {
		var icon string
		switch a.status {
		case specialistRunning:
			icon = qgTheme.accent.Render(m.spinnerGlyph())
		case specialistError:
			icon = qgTheme.red.Render("✗")
		default:
			icon = qgTheme.green.Render("✓")
		}
		name := strings.TrimSpace(a.name)
		if name == "" {
			name = "agent"
		}
		nameStyle := qgTheme.ink
		if a.status != specialistRunning && m.agentExitFading(a.completedAt) {
			glyph := "✓"
			if a.status == specialistError {
				glyph = "✗"
			}
			icon = qgTheme.faint.Render(glyph)
			nameStyle = qgTheme.faint
		}
		lines = append(lines, " "+icon+" "+nameStyle.Render(truncateStep(name, room)))
		if a.status != specialistRunning {
			continue
		}
		detail := strings.TrimSpace(a.currentTool)
		if d := strings.TrimSpace(a.currentDetail); d != "" {
			if detail != "" {
				detail += " " + d
			} else {
				detail = d
			}
		}
		if detail == "" && a.toolCount > 0 {
			detail = fmt.Sprintf("%d tools", a.toolCount)
		}
		if detail != "" {
			lines = append(lines, "   "+qgTheme.faint.Render("↳ "+truncateStep(detail, maxInt(2, room-2))))
		}
	}
	style := m.swarmNameStyle()
	for _, a := range swarm {
		if a.sessionID != "" {
			hits = append(hits, sidebarAgentHit{lineOffset: len(lines), sessionID: a.sessionID, title: a.name})
		}
		if a.finishing {
			icon := qgTheme.green.Render("✓")
			nameStyle := qgTheme.muted
			if m.agentExitFading(a.finishedAt) {
				icon = qgTheme.faint.Render("✓")
				nameStyle = qgTheme.faint
			}
			lines = append(lines, " "+icon+" "+nameStyle.Render(truncateStep(a.name, room)))
			continue
		}
		nameRoom := room
		suffix := ""
		if st := strings.TrimSpace(a.state); st != "" && st != "running" {
			suffix = " " + qgTheme.faint.Render(st)
			nameRoom = maxInt(4, room-len(st)-1)
		}
		lines = append(lines, " "+qgTheme.accent.Render("•")+" "+style.Render(truncateStep(a.name, nameRoom))+suffix)
	}
	return lines, hits
}

func (m model) agentExitFading(finishedAt time.Time) bool {
	return !finishedAt.IsZero() && m.now().Sub(finishedAt) >= sidebarAgentLinger/2
}

func (m model) swarmNameStyle() lipgloss.Style {
	if m.reducedMotion {
		return qgTheme.blue
	}
	styles := swarmPulseStyles()
	if len(styles) == 0 {
		return qgTheme.blue
	}
	n := len(styles)
	period := 2 * (n - 1)
	if period <= 0 {
		return styles[0]
	}
	p := (m.spinnerPhase / 5) % period
	idx := p
	if idx >= n {
		idx = period - p
	}
	return styles[idx]
}

func swarmPulseStyles() []lipgloss.Style {
	fg := qgTheme.blue.GetForeground()
	dim := qgTheme.muted.GetForeground()
	if fg == nil || dim == nil {
		return nil
	}
	blend := lipgloss.Blend1D(12, fg, dim)
	if len(blend) > 5 {
		blend = blend[:5]
	}
	out := make([]lipgloss.Style, len(blend))
	for i, c := range blend {
		r, g, b, a := c.RGBA()
		out[i] = lipgloss.NewStyle().Foreground(color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: uint8(a >> 8)})
	}
	return out
}

func shortTaskName(task string) string {
	task = strings.TrimSpace(task)
	if task == "" {
		return ""
	}
	picked := make([]string, 0, 2)
	for _, w := range strings.Fields(task) {
		clean := strings.Trim(w, ".,:;!?\"'`()[]{}")
		if clean == "" {
			continue
		}
		if len(picked) > 0 && nameFillerWords[strings.ToLower(clean)] {
			continue
		}
		picked = append(picked, clean)
		if len(picked) == 2 {
			break
		}
	}
	if len(picked) == 0 {
		return task
	}
	return strings.Join(picked, " ")
}

var nameFillerWords = map[string]bool{
	"the": true, "a": true, "an": true, "to": true, "of": true, "for": true,
	"and": true, "or": true, "on": true, "in": true, "with": true, "any": true,
	"all": true, "its": true, "this": true, "that": true, "into": true, "from": true,
}

func sidebarHeader(label string, _ int) string {
	return qgTheme.muted.Bold(true).Render(strings.ToUpper(label))
}

func sidebarHeaderWithCount(label, count string, countStyle lipgloss.Style, width int) string {
	left := qgTheme.muted.Bold(true).Render(strings.ToUpper(label))
	right := countStyle.Render(count)
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return left
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m model) sidebarPlanHeader(width int) string {
	state := m.plan
	if state.isEmpty() {
		return sidebarHeader("PLAN", width)
	}
	total := len(state.steps)
	done := 0
	for _, step := range state.steps {
		if step.status == "completed" || step.status == "failed" {
			done++
		}
	}
	countStyle := qgTheme.accent
	if done == total {
		countStyle = qgTheme.green
	}
	return sidebarHeaderWithCount("PLAN", fmt.Sprintf("%d/%d", done, total), countStyle, width)
}

func (m model) sidebarPlanLines(width int) []string {
	state := m.plan
	if state.isEmpty() {
		return nil
	}
	room := maxInt(4, width-3)
	lines := make([]string, 0, len(state.steps))
	for _, step := range state.steps {
		var icon, body string
		switch step.status {
		case "completed":
			icon = qgTheme.green.Render("✓")
			body = qgTheme.muted.Render(truncateStep(step.content, room))
		case "in_progress":
			icon = qgTheme.accent.Render("•")
			body = qgTheme.ink.Render(truncateStep(step.content, room))
		case "failed":
			icon = qgTheme.red.Render("✗")
			body = qgTheme.muted.Render(truncateStep(step.content, room))
		default:
			icon = qgTheme.faint.Render("○")
			body = qgTheme.faint.Render(truncateStep(step.content, room))
		}
		lines = append(lines, " "+icon+" "+body)
	}
	return lines
}

const maxSidebarActivityLines = 5

const maxSidebarActivityScan = 200

func (m model) sidebarActivityLines(width, budget int) []string {
	if budget <= 0 {
		return nil
	}
	room := maxInt(4, width-3)
	limit := minInt(maxSidebarActivityLines, budget)
	var work []string
	scanned := 0
	for i := len(m.transcript) - 1; i >= 0 && len(work) < limit && scanned < maxSidebarActivityScan; i-- {
		scanned++
		row := m.transcript[i]
		if row.kind != rowToolResult || !isPlanWorkTool(row.tool) {
			continue
		}
		glyph := qgTheme.green.Render("✓")
		if row.status == tools.StatusError {
			glyph = qgTheme.red.Render("✗")
		}
		work = append(work, " "+glyph+" "+qgTheme.muted.Render(truncateStep(m.activitySummary(row), room)))
	}
	live := ""
	if m.activeRunID != 0 {
		label := m.workingActivity()
		if hint := m.quietGenerationHint(); hint != "" {
			label = hint
		}
		live = " " + qgTheme.accent.Render("›") + " " + qgTheme.faint.Render(truncateStep(label, room))
	}
	lines := make([]string, 0, len(work)+1)
	if live != "" {
		lines = append(lines, live)
	}
	lines = append(lines, work...)
	if len(lines) > budget {
		lines = lines[:budget]
	}
	return lines
}

func (m model) activitySummary(row transcriptRow) string {
	if isPlanCommandTool(row.tool) {
		if cmd := m.activityCommandForRow(row.id, row.runID); cmd != "" {
			return row.tool + " · " + cmd
		}
		return row.tool
	}
	text := strings.TrimSpace(strings.SplitN(row.text, "\n", 2)[0])
	status := row.status
	if status == "" {
		status = tools.StatusOK
	}
	text = strings.TrimPrefix(text, fmt.Sprintf("tool result: %s %s ", row.tool, status))
	if strings.TrimSpace(text) == "" {
		return row.tool
	}
	return text
}

func (m model) activityCommandForRow(id string, runID int) string {
	if id == "" {
		return ""
	}
	for i := len(m.transcript) - 1; i >= 0; i-- {
		row := m.transcript[i]
		if row.kind == rowToolCall && row.id == id && row.runID == runID {
			return row.arg
		}
	}
	return ""
}

func (m model) sidebarTokenText() string {
	if m.usageTracker == nil {
		return ""
	}
	summary := m.usageTracker.Summary()
	used := m.latestUsageTokens(summary)
	if used <= 0 {
		return ""
	}
	if window := m.modelContextWindow(m.modelName); window > 0 {
		return fmt.Sprintf("%s / %s tokens", humanCount(used), humanCount(window))
	}
	return humanCount(used) + " tokens"
}
