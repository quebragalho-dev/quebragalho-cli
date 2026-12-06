package tui

import "strings"

const diffViewerContextLines = 3

type diffViewerLine struct {
	text          string
	rawIndex      int
	hiddenContext int
}

func compactDiffViewerContext(raw []string) []diffViewerLine {
	lines := make([]diffViewerLine, 0, len(raw))
	hunk := diffHunkState{}
	for index := 0; index < len(raw); {
		if parsed, ok := parseDiffHunkHeader(raw[index]); ok {
			lines = append(lines, diffViewerLine{text: raw[index], rawIndex: index})
			hunk = parsed
			index++
			continue
		}
		if !hunk.active() || !strings.HasPrefix(raw[index], " ") {
			lines = append(lines, diffViewerLine{text: raw[index], rawIndex: index})
			if hunk.active() && isDiffHunkBodyLine(raw[index]) {
				hunk.consume(raw[index])
			}
			index++
			continue
		}

		start := index
		for index < len(raw) && hunk.active() && strings.HasPrefix(raw[index], " ") {
			hunk.consume(raw[index])
			index++
		}
		count := index - start
		if count <= diffViewerContextLines*2+1 {
			for i := start; i < index; i++ {
				lines = append(lines, diffViewerLine{text: raw[i], rawIndex: i})
			}
			continue
		}

		for i := start; i < start+diffViewerContextLines; i++ {
			lines = append(lines, diffViewerLine{text: raw[i], rawIndex: i})
		}
		lines = append(lines, diffViewerLine{rawIndex: -1, hiddenContext: count - diffViewerContextLines*2})
		for i := index - diffViewerContextLines; i < index; i++ {
			lines = append(lines, diffViewerLine{text: raw[i], rawIndex: i})
		}
	}
	return lines
}
