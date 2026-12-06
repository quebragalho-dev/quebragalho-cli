package tools

import (
	"fmt"
	"strings"
)

const previewBodyLines = 15

func capPreviewDiff(diff string) string {
	lines := strings.Split(strings.TrimRight(diff, "\n"), "\n")
	const headCap = previewBodyLines + 4 // headers + a hunk of body
	if len(lines) <= headCap {
		return strings.Join(lines, "\n")
	}
	out := append([]string{}, lines[:headCap]...)
	return strings.Join(append(out, fmt.Sprintf("… +%d lines", len(lines)-headCap)), "\n")
}
