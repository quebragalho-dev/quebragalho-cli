package tui

import (
	"regexp"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/i18n"
)

type planUpdateItem struct {
	status  string
	content string
	notes   string
}

var planUpdateLinePattern = regexp.MustCompile(`^\s*\d+\.\s+\[([^\]]+)\]\s*(.+?)\s*$`)

func parsePlanUpdateItems(detail string) ([]planUpdateItem, bool) {
	lines := strings.Split(strings.ReplaceAll(detail, "\r\n", "\n"), "\n")
	items := make([]planUpdateItem, 0, len(lines))
	foundHeader := false
	for _, line := range lines {
		if !foundHeader {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			if trimmed == "Current Plan:" {
				foundHeader = true
				continue
			}
			return nil, false
		}
		if match := planUpdateLinePattern.FindStringSubmatch(line); len(match) == 3 {
			status := strings.ToLower(strings.TrimSpace(match[1]))
			switch status {
			case "pending", "in_progress", "completed", "failed":
			default:
				return nil, false
			}
			items = append(items, planUpdateItem{
				status:  status,
				content: strings.TrimSpace(match[2]),
			})
			continue
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if len(items) > 0 &&
			(strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) &&
			strings.HasPrefix(trimmed, "Notes:") {
			items[len(items)-1].notes = strings.TrimSpace(strings.TrimPrefix(trimmed, "Notes:"))
			continue
		}
		return nil, false
	}
	return items, foundHeader && len(items) > 0
}

func renderPlanUpdateCard(detail string, width int) (string, bool) {
	items, ok := parsePlanUpdateItems(detail)
	if !ok {
		return "", false
	}
	if width < 8 {
		width = 8
	}

	lines := []string{qgTheme.faint.Render("• ") + qgTheme.ink.Bold(true).Render(i18n.T("tui.plan.update.title"))}
	for index, item := range items {
		firstPrefix := "    "
		if index == 0 {
			firstPrefix = "  └ "
		}
		lines = append(lines, renderPlanUpdateItem(item, firstPrefix, width)...)
	}
	return strings.Join(lines, "\n"), true
}

func renderPlanUpdateItem(item planUpdateItem, prefix string, width int) []string {
	marker, style := planUpdateItemStyle(item.status)
	prefixWidth := lipgloss.Width(prefix)
	markerWidth := lipgloss.Width(marker)
	contentWidth := maxInt(1, width-prefixWidth-markerWidth)
	wrapped := wrapPlainText(item.content, contentWidth)
	if len(wrapped) == 0 {
		wrapped = []string{i18n.T("tui.plan.update.unnamed")}
	}

	lines := make([]string, 0, len(wrapped)+1)
	lines = append(lines, prefix+style.Render(marker+wrapped[0]))
	continuation := strings.Repeat(" ", prefixWidth+markerWidth)
	for _, line := range wrapped[1:] {
		lines = append(lines, continuation+style.Render(line))
	}
	if note := strings.TrimSpace(item.notes); note != "" {
		notePrefix := strings.Repeat(" ", prefixWidth) + "  "
		noteWidth := maxInt(1, width-lipgloss.Width(notePrefix))
		for _, line := range wrapPlainText(note, noteWidth) {
			lines = append(lines, notePrefix+qgTheme.faint.Italic(true).Render(line))
		}
	}
	return lines
}

func planUpdateItemStyle(status string) (string, interface{ Render(...string) string }) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed":
		return "✔ ", qgTheme.faint.Strikethrough(true)
	case "in_progress":
		return "□ ", qgTheme.accent.Bold(true)
	case "failed":
		return "✗ ", qgTheme.red
	default:
		return "□ ", qgTheme.faint
	}
}
