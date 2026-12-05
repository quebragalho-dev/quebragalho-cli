package tui

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const fileViewMaxLines = 4000

const (
	fileViewDiff = iota
	fileViewFull
)

type fileViewState struct {
	active             bool
	path               string // workspace-relative, as carried by changedFiles
	mode               int    // fileViewDiff | fileViewFull
	parentScrollOffset int
}

func (m model) exitFileView() model {
	if !m.fileView.active {
		return m
	}
	m.chatScrollOffset = m.fileView.parentScrollOffset
	m.fileView = fileViewState{}
	m = m.clearHover()
	return m
}

func (m model) setFileViewMode(mode int) model {
	if !m.fileView.active || m.fileView.mode == mode {
		return m
	}
	m.fileView.mode = mode
	m.chatScrollOffset = 0
	return m
}

func (m model) fileViewNavBar(width int) string {
	mode := "diff"
	other := "f completo"
	if m.fileView.mode == fileViewFull {
		mode = "completo"
		other = "d diff"
	}
	left := qgTheme.accent.Render("← "+truncatePathLeft(m.fileView.path, maxInt(8, width/2))) +
		qgTheme.faint.Render("  ·  "+mode)
	right := qgTheme.faint.Render("esc voltar · " + other)
	return fitStyledLine(joinHeaderLine(left, right, width), width)
}

func (m model) fileViewBodyItems(width int) []transcriptBodyItem {
	var block string
	if m.fileView.mode == fileViewFull {
		block = m.renderFileViewFull(width)
	} else {
		block = m.renderFileViewDiff(width)
	}
	return []transcriptBodyItem{transcriptBlockBodyItem(transcriptBodyItemRow, -1, block)}
}

func (m model) fileViewResultRows() []transcriptRow {
	var rows []transcriptRow
	for _, row := range m.transcript {
		if row.kind != rowToolResult {
			continue
		}
		for _, p := range row.changedFiles {
			if p == m.fileView.path {
				rows = append(rows, row)
				break
			}
		}
	}
	return rows
}

func (m model) renderFileViewDiff(width int) string {
	rows := m.fileViewResultRows()
	if len(rows) == 0 {
		return qgTheme.faint.Render("No recorded edits for this file in this session.")
	}
	rc := buildRowContext(m.transcript)
	opts := cardRenderOptions{bodyCap: 0, cwd: m.cwd}
	var b strings.Builder
	for i, row := range rows {
		if i > 0 {
			b.WriteString("\n\n")
		}
		if len(rows) > 1 {
			b.WriteString(qgTheme.faint.Render(fmt.Sprintf("edit %d of %d", i+1, len(rows))))
			b.WriteString("\n")
		}
		b.WriteString(m.renderRowModeUncached(row, width, rc, opts))
	}
	return b.String()
}

func (m model) renderFileViewFull(width int) string {
	target := m.fileView.path
	if !filepath.IsAbs(target) {
		target = filepath.Join(m.cwd, target)
	}
	file, err := os.Open(target)
	if err != nil {
		return qgTheme.faint.Render("Não foi possível ler o arquivo: " + err.Error())
	}
	defer file.Close()
	var lines []string
	truncated := false
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		if len(lines) == fileViewMaxLines {
			truncated = true
			break
		}
		lines = append(lines, scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		if len(lines) == 0 {
			return qgTheme.faint.Render("Não foi possível ler o arquivo: " + err.Error())
		}
		truncated = true // e.g. a single over-long line mid-file: show what we have
	}

	changed := m.fileViewChangedLines()
	gutterW := len(fmt.Sprintf("%d", len(lines)))
	textBudget := maxInt(8, width-gutterW-3) // gutter + space + marker column
	display, ok := highlightCodeForPath(lines, m.fileView.path, 1<<20, nil)
	if !ok || len(display) != len(lines) {
		display = lines // no lexer for this path: render plain
	}

	var b strings.Builder
	for i, line := range display {
		line = fitStyledLine(line, textBudget)
		if i > 0 {
			b.WriteString("\n")
		}
		marker := " "
		if changed[strings.TrimSpace(lines[i])] {
			marker = qgTheme.accent.Render("▎")
		}
		b.WriteString(qgTheme.faintest.Render(fmt.Sprintf("%*d ", gutterW, i+1)))
		b.WriteString(marker)
		b.WriteString(line)
	}
	if truncated {
		b.WriteString("\n")
		b.WriteString(qgTheme.faint.Render(fmt.Sprintf("… more lines (file truncated at %d for display)", len(lines))))
	}
	return b.String()
}

func (m model) fileViewChangedLines() map[string]bool {
	changed := map[string]bool{}
	for _, row := range m.fileViewResultRows() {
		for _, line := range strings.Split(row.detail, "\n") {
			if !strings.HasPrefix(line, "+") || strings.HasPrefix(line, "+++") {
				continue
			}
			if text := strings.TrimSpace(strings.TrimPrefix(line, "+")); len(text) >= 4 {
				changed[text] = true
			}
		}
	}
	return changed
}
