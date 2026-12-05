package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

const maxSidebarFiles = 6

type touchedFile struct {
	path         string
	adds         int  // total added lines across its diffs
	dels         int  // total removed lines across its diffs
	edits        int  // number of mutations
	created      bool // first touch created the file (write_file "Created …")
	failed       bool // the latest touch errored
	summarized   bool // generated tree summary; never selectable as a file
	changeKind   string
	lastRowIndex int // transcript index of the most recent result touching it
}

func (m model) hasTouchedFiles() bool {
	if len(m.gitTouched) > 0 {
		return true
	}
	for _, row := range m.transcript {
		if row.kind != rowToolResult {
			continue
		}
		for _, path := range row.changedFiles {
			if path != "" {
				return true
			}
		}
		for _, summary := range row.changeSummaries {
			if summary.Path != "" {
				return true
			}
		}
	}
	return false
}

func (m model) touchedFiles() []touchedFile {
	var files []touchedFile
	index := map[string]int{}
	for i, row := range m.transcript {
		if row.kind != rowToolResult || (len(row.changedFiles) == 0 && len(row.changeSummaries) == 0) {
			continue
		}
		adds, dels := planDiffStat(row.detail)
		var perFile map[string][2]int
		if len(row.changedFiles) > 1 {
			perFile = perFileDiffStats(row.detail)
		}
		for _, path := range row.changedFiles {
			if path == "" {
				continue
			}
			at, seen := index[path]
			if !seen {
				index[path] = len(files)
				files = append(files, touchedFile{
					path:         path,
					created:      resultRowCreatedFile(row),
					lastRowIndex: i,
				})
				at = len(files) - 1
			}
			fileAdds, fileDels := adds, dels
			if perFile != nil {
				counts := perFile[path]
				fileAdds, fileDels = counts[0], counts[1]
			}
			files[at].adds += fileAdds
			files[at].dels += fileDels
			files[at].edits++
			files[at].failed = row.status == tools.StatusError
			files[at].lastRowIndex = i
		}
		for _, summary := range row.changeSummaries {
			if summary.Path == "" {
				continue
			}
			at, seen := index[summary.Path]
			if !seen {
				index[summary.Path] = len(files)
				files = append(files, touchedFile{path: summary.Path, summarized: true, lastRowIndex: i})
				at = len(files) - 1
			}
			files[at].summarized = true
			files[at].changeKind = string(summary.Kind)
			files[at].edits++
			files[at].failed = row.status == tools.StatusError
			files[at].lastRowIndex = i
		}
	}
	sort.SliceStable(files, func(i, j int) bool {
		return files[i].lastRowIndex > files[j].lastRowIndex
	})
	for _, f := range m.gitTouchedFiles() {
		if _, seen := index[f.path]; seen {
			continue
		}
		files = append(files, f)
	}
	return files
}

func perFileDiffStats(detail string) map[string][2]int {
	stats := map[string][2]int{}
	current, oldPath := "", ""
	normalize := func(line string, prefix string) string {
		path := strings.TrimSpace(line[4:])
		if tab := strings.IndexByte(path, '\t'); tab >= 0 {
			path = path[:tab] // unified-diff convention: optional timestamp after a tab
		}
		path = unquoteGitPath(path)
		if path == "/dev/null" {
			return ""
		}
		return strings.TrimPrefix(path, prefix)
	}
	for _, line := range strings.Split(detail, "\n") {
		switch {
		case strings.HasPrefix(line, "--- "):
			oldPath = normalize(line, "a/")
		case strings.HasPrefix(line, "+++ "):
			current = normalize(line, "b/")
			if current == "" {
				current = oldPath // deletion: charge the removed lines to the old path
			}
		case current == "":
		case strings.HasPrefix(line, "+"):
			counts := stats[current]
			counts[0]++
			stats[current] = counts
		case strings.HasPrefix(line, "-"):
			counts := stats[current]
			counts[1]++
			stats[current] = counts
		}
	}
	if len(stats) == 0 {
		return nil
	}
	return stats
}

func resultRowCreatedFile(row transcriptRow) bool {
	return strings.Contains(row.text, " Created ")
}

func (m model) liveEditingPath() string {
	if m.streamCallDecoder == nil {
		return ""
	}
	switch m.streamCallName {
	case "write_file", "edit_file", "apply_patch":
		return m.streamCallDecoder.path
	}
	return ""
}

type fileHit struct {
	lineOffset int
	path       string
}

func (m model) sidebarFilesHeader(width int) string {
	n := len(m.touchedFiles())
	if n == 0 {
		return sidebarHeader("ARQUIVOS", width)
	}
	return sidebarHeaderWithCount("ARQUIVOS", fmt.Sprintf("%d", n), qgTheme.muted, width)
}

func (m model) sidebarFileLines(width int) ([]string, []fileHit) {
	files := m.touchedFiles()
	live := m.liveEditingPath()
	if len(files) == 0 && live == "" {
		return nil, nil
	}
	room := maxInt(4, width-3)
	var lines []string
	var hits []fileHit

	if live != "" {
		lines = append(lines, " "+qgTheme.accent.Render("●")+" "+
			qgTheme.ink.Render(truncatePathLeft(live, room)))
	}

	visible := files[:0:0]
	for _, f := range files {
		if f.path != live {
			visible = append(visible, f)
		}
	}
	shown := 0
	for _, f := range visible {
		if shown >= maxSidebarFiles {
			lines = append(lines, "   "+qgTheme.faint.Render(fmt.Sprintf("+%d more", len(visible)-shown)))
			break
		}
		shown++
		if !f.summarized {
			hits = append(hits, fileHit{lineOffset: len(lines), path: f.path})
		}
		lines = append(lines, m.renderFileRow(f, room))
	}
	return lines, hits
}

func (m model) renderFileRow(f touchedFile, room int) string {
	badge := qgTheme.muted.Render("M")
	switch {
	case f.summarized:
		badge = qgTheme.muted.Render("Σ")
	case f.failed:
		badge = qgTheme.red.Render("✗")
	case f.created:
		badge = qgTheme.green.Render("A")
	}
	stat := ""
	if f.adds > 0 || f.dels > 0 {
		stat = fmt.Sprintf(" +%d −%d", f.adds, f.dels)
	}
	pathRoom := maxInt(4, room-len(stat))
	pathStyle := qgTheme.muted
	lead := " "
	if m.selectedFile == f.path {
		lead = qgTheme.accent.Render("▸")
		pathStyle = qgTheme.ink
	}
	line := lead + badge + " " + pathStyle.Render(truncatePathLeft(f.path, pathRoom))
	if stat != "" {
		line += qgTheme.faintest.Render(stat)
	}
	return line
}

func (m model) rowTouchesSelectedFile(row transcriptRow) bool {
	if m.selectedFile == "" || row.kind != rowToolResult {
		return false
	}
	for _, path := range row.changedFiles {
		if path == m.selectedFile {
			return true
		}
	}
	return false
}

func (m *model) setSelectedFile(path string) {
	if m.selectedFile == path {
		return
	}
	oldPath := m.selectedFile
	m.selectedFile = path
	for i := 0; i < m.flushed && i < len(m.transcript); i++ {
		for _, changedPath := range m.transcript[i].changedFiles {
			if changedPath == oldPath || changedPath == path {
				m.altScreenSettledWidth = 0
				return
			}
		}
	}
}

func truncatePathLeft(path string, room int) string {
	if room <= 0 {
		return ""
	}
	if len(path) <= room {
		return path
	}
	const ellipsis = "…/"
	parts := strings.Split(path, "/")
	for start := 1; start < len(parts); start++ {
		candidate := ellipsis + strings.Join(parts[start:], "/")
		if len(candidate) <= room {
			return candidate
		}
	}
	return truncateRunes(ellipsis+parts[len(parts)-1], room)
}
