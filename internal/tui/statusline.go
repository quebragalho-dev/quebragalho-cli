package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
)

var statuslineFieldIDs = []string{
	"mode", "effort", "voice", "background", "goal", "loop",
	"context", "branch", "update", "cwd", "cache",
	"model", "speed", "cost", "time",
}

func statuslineFieldKnown(id string) bool {
	for _, known := range statuslineFieldIDs {
		if id == known {
			return true
		}
	}
	return false
}

func unknownStatusLineFields(cfg config.StatusLineConfig) []string {
	var unknown []string
	for _, line := range cfg.Lines {
		for _, id := range append(append([]string{}, line.Left...), line.Right...) {
			if !statuslineFieldKnown(id) {
				unknown = append(unknown, id)
			}
		}
	}
	return unknown
}

func (m model) statuslineSeparator() string {
	if sep := m.statuslineCfg.Separator; sep != "" {
		return qgTheme.line.Render(sep)
	}
	return qgTheme.line.Render(" │ ")
}

func (m model) statusLineCustom(width int) string {
	cfg := m.statuslineCfg
	lines := cfg.Lines
	hasScript := m.statuslineCommandActive() &&
		(strings.TrimSpace(m.statuslineCmdOutput) != "" || strings.TrimSpace(m.statuslineCmdErr) != "")
	maxFields := maxStatusLineRenderLines
	if hasScript {
		maxFields = maxStatusLineRenderLines - 1
	}
	if len(lines) > maxFields {
		lines = lines[:maxFields]
	}
	sep := m.statuslineSeparator()
	var out []string
	for _, line := range lines {
		if len(out) >= maxStatusLineRenderLines {
			break
		}
		left := "  " + joinStatuslineSegments(m, line.Left, sep, width)
		right := joinStatuslineSegments(m, line.Right, sep, width)
		out = append(out, fitStyledLine(joinHeaderLine(left, right, width), width))
	}
	for _, cmdLine := range strings.Split(m.statuslineCmdOutput, "\n") {
		if len(out) >= maxStatusLineRenderLines {
			break
		}
		if strings.TrimSpace(cmdLine) == "" {
			continue
		}
		out = append(out, fitStyledLine("  "+cmdLine, width))
	}
	if m.statuslineCmdErr != "" && strings.TrimSpace(m.statuslineCmdOutput) == "" && len(out) < maxStatusLineRenderLines {
		out = append(out, fitStyledLine("  "+qgTheme.faint.Render(m.statuslineCmdErr), width))
	}
	if hint, ok := m.customConfirmHintLine(width); ok {
		if len(out) == 0 {
			out = []string{hint}
		} else {
			out[0] = hint
		}
	}
	if notice := m.customMissingNoticesLine(lines, sep, width); notice != "" {
		out = append(out, notice)
	}
	return strings.Join(out, "\n")
}

func statuslineHasField(lines []config.StatusLineLine, target string) bool {
	for _, line := range lines {
		for _, id := range line.Left {
			if id == target {
				return true
			}
		}
		for _, id := range line.Right {
			if id == target {
				return true
			}
		}
	}
	return false
}

func (m model) dictationDownloadActive() bool {
	return m.dictation.downloading && (m.dictation.downloadStatus != "" || m.dictation.downloadLabel != "")
}

func (m model) customMissingNoticesLine(lines []config.StatusLineLine, sep string, width int) string {
	var parts []string
	if !statuslineHasField(lines, "voice") && m.dictationDownloadActive() {
		parts = append(parts, qgTheme.accent.Render("⬇ ")+qgTheme.muted.Render(m.dictationDownloadBarText(width, "  ", "")))
	}
	if !statuslineHasField(lines, "loop") && !m.exitConfirmActive && !m.cancelConfirmActive {
		if loopSummary := m.loopFooterSummary(); loopSummary != "" {
			parts = append(parts, qgTheme.accent.Render("↻ ")+qgTheme.muted.Render(loopSummary))
		}
	}
	if !statuslineHasField(lines, "update") {
		used := 2
		if len(parts) > 0 {
			used += lipgloss.Width(strings.Join(parts, sep)) + lipgloss.Width(sep)
		}
		if upd := m.updateNoticeSegment(maxInt(0, width-used)); upd != "" {
			parts = append(parts, upd)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return fitStyledLine("  "+strings.Join(parts, sep), width)
}

func (m model) customConfirmHintLine(width int) (string, bool) {
	prefix := "  "
	btwChip := ""
	if m.btw.active {
		btwChip = qgTheme.amber.Render("BTW") + qgTheme.muted.Render(" · ")
	}
	switch {
	case m.exitConfirmActive:
		text := ctrlCExitConfirmText
		if m.videoJobs != nil {
			if m.videoJobs.Downloading() {
				text = "Download de vídeo em curso — Ctrl+C de novo sai e perde um vídeo já cobrado"
			} else if n := len(m.videoJobs.Active()); n > 0 {
				text = fmt.Sprintf("%d vídeo(s) gerando — Ctrl+C de novo sai e cancela (devolve a reserva)", n)
			}
		}
		return fitStyledLine(prefix+btwChip+qgTheme.amber.Render("●")+" "+qgTheme.amber.Render(text), width), true
	case m.cancelConfirmActive:
		return fitStyledLine(prefix+btwChip+qgTheme.amber.Render("●")+" "+qgTheme.amber.Render(escCancelConfirmText), width), true
	default:
		return "", false
	}
}

const maxStatusLineRenderLines = 3

func joinStatuslineSegments(m model, ids []string, sep string, width int) string {
	var parts []string
	for _, id := range ids {
		if segment := m.statuslineSegment(id, width); strings.TrimSpace(segment) != "" {
			parts = append(parts, segment)
		}
	}
	return strings.Join(parts, sep)
}

func (m model) statuslineSegment(id string, width int) string {
	switch id {
	case "mode":
		modeText, modeStyle := m.modeLabel()
		chip := qgTheme.accent.Render("●") + " " + modeStyle.Render(modeText)
		if m.btw.active {
			chip = qgTheme.amber.Render("BTW") + qgTheme.muted.Render(" · ") + chip
		}
		return chip
	case "effort":
		return qgTheme.accent.Render(m.statusEffort())
	case "voice":
		if m.dictationDownloadActive() {
			return qgTheme.accent.Render("⬇ ") + qgTheme.muted.Render(m.dictationDownloadBarText(width, "  ", ""))
		}
		if chip := m.dictationStatusChip(); chip != "" && m.dictation.active() {
			return chip
		}
		return m.voiceModeIndicator()
	case "background":
		return m.backgroundTerminalSummary()
	case "goal":
		if summary := m.goalFooterSummary(); summary != "" {
			return qgTheme.accent.Render("◎ ") + qgTheme.muted.Render(summary)
		}
		return ""
	case "loop":
		if summary := m.loopFooterSummary(); summary != "" {
			return qgTheme.accent.Render("↻ ") + qgTheme.muted.Render(summary)
		}
		return ""
	case "context":
		return m.contextStatusText(width)
	case "branch":
		if branch := strings.TrimSpace(m.gitBranch); branch != "" {
			return qgTheme.muted.Render(truncateDisplayWidth(branch, 24))
		}
		return ""
	case "update":
		return m.updateNoticeSegment(width)
	case "cwd":
		if cwd := strings.TrimSpace(m.cwd); cwd != "" {
			return qgTheme.faint.Render(truncateDisplayWidth(shortenPath(cwd), maxInt(8, width/3)))
		}
		return ""
	case "cache":
		seg, _ := cacheStatusSegment(m.cacheStatusData())
		return seg
	case "model":
		if name := strings.TrimSpace(m.modelName); name != "" {
			return qgTheme.accent.Render(truncateDisplayWidth(name, 48))
		}
		return ""
	case "speed":
		if rate, live := m.rateText(); rate != "" {
			if live {
				number, _, _ := strings.Cut(rate, " ")
				return qgTheme.accent.Render("●") + " " + qgTheme.accent.Render(number) + qgTheme.faint.Render(" tok/s")
			}
			return qgTheme.faint.Render(rate)
		}
		return ""
	case "cost":
		if total, ok := m.sessionCostBRLRat(); ok {
			return qgTheme.muted.Render(formatBRLRat(total))
		}
		return ""
	case "time":
		if elapsed := m.sessionElapsed(); elapsed != "" {
			return qgTheme.muted.Render(elapsed)
		}
		return ""
	default:
		return ""
	}
}

func (m model) rateText() (string, bool) {
	if m.pending && m.streamLive && m.pendingPermission == nil {
		if exact := usageRate(m.streamUsage); exact != "" {
			return exact, true
		}
		if est := m.liveEstimateRate(); est != "" {
			return est, true
		}
		return "", true
	}
	return strings.TrimSpace(m.lastCompletedRate), false
}

func (m model) sessionElapsed() string {
	created := strings.TrimSpace(m.activeSession.CreatedAt)
	if created == "" {
		return ""
	}
	start, err := time.Parse(time.RFC3339, created)
	if err != nil {
		return ""
	}
	elapsed := m.now().Sub(start)
	if elapsed < 0 {
		elapsed = 0
	}
	seconds := int(elapsed.Seconds())
	hours := seconds / 3600
	minutes := (seconds % 3600) / 60
	secs := seconds % 60
	switch {
	case hours > 0:
		return strconv.Itoa(hours) + "h " + strconv.Itoa(minutes) + "m"
	case minutes > 0:
		return strconv.Itoa(minutes) + "m " + strconv.Itoa(secs) + "s"
	default:
		return strconv.Itoa(secs) + "s"
	}
}
