package tui

import (
	"fmt"
	"strings"
)

func (m model) toggleDetailedTranscript() model {
	m.transcriptDetailed = !m.transcriptDetailed
	m.clearSuggestions()
	if m.fileView.active {
		m = m.exitFileView()
	}
	m.picker = nil
	return m
}

func (m model) detailedTranscriptView() string {
	width := chatWidth(m.width)
	items := m.transcriptBodyItems(width, "", true)

	header := detailedTranscriptHeader(width) + "\n" + qgTheme.line.Render(strings.Repeat("-", width))
	footer := m.detailedTranscriptFooter(width)

	if m.altScreen && m.height > 0 {
		return m.scrollableTranscriptItemsView(header, items, footer, width, "")
	}
	layout := layoutTranscriptBodyItems(items)
	return header + "\n" + layout.String() + "\n" + footer
}

func (m model) detailedTranscriptFooter(width int) string {
	if copyStatus := strings.TrimSpace(m.copyStatus); copyStatus != "" {
		return rightAlignedLine(qgTheme.ink.Render(copyStatus), width)
	}

	detailKey := labelOr(m.keyBindings.toggleDetailed, "Ctrl+O")
	hint := qgTheme.faint.Render(fmt.Sprintf("Esc close | %s toggle", detailKey))
	if jt := m.jumpToBottomHint(); jt != "" {
		return fitStyledLine(joinHeaderLine(hint, jt, width), width)
	}
	return fitStyledLine(hint, width)
}

func detailedTranscriptHeader(width int) string {
	title := qgTheme.ink.Bold(true).Render("Transcript")
	hint := qgTheme.faint.Render("detailed")
	return fitStyledLine(joinHeaderLine(title, hint, width), width)
}
