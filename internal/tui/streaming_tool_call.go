package tui

import (
	"fmt"
	"strings"
)

const streamingTailLines = 6

func isFileWritingTool(name string) bool {
	switch name {
	case "write_file", "edit_file", "apply_patch":
		return true
	}
	return false
}

func decodeStreamingJSONString(args, key string) (string, bool) {
	keyMarker := `"` + key + `"`
	idx := strings.Index(args, keyMarker)
	if idx < 0 {
		return "", false
	}
	i := skipJSONSpace(args, idx+len(keyMarker))
	if i >= len(args) || args[i] != ':' {
		return "", false
	}
	i = skipJSONSpace(args, i+1)
	if i >= len(args) || args[i] != '"' {
		return "", false
	}
	rest := args[i+1:]
	var b strings.Builder
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if c == '\\' {
			if i+1 >= len(rest) {
				break
			}
			i++
			switch rest[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
			case '"':
				b.WriteByte('"')
			case '\\':
				b.WriteByte('\\')
			case '/':
				b.WriteByte('/')
			case 'u':
				if i+4 < len(rest) {
					i += 4
				} else {
					i = len(rest)
				}
			default:
				b.WriteByte(rest[i])
			}
			continue
		}
		if c == '"' {
			break
		}
		b.WriteByte(c)
	}
	return b.String(), true
}

func skipJSONSpace(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	return i
}

func streamingFilePath(args string) string {
	for _, key := range []string{"path", "file", "file_path", "filepath", "filename"} {
		if v, ok := decodeStreamingJSONString(args, key); ok && v != "" {
			return v
		}
	}
	return ""
}

func (m model) streamingToolCallView(width int) string {
	if m.streamCallID == "" || !isFileWritingTool(m.streamCallName) || m.streamCallDecoder == nil {
		return ""
	}
	d := m.streamCallDecoder

	headTag := ""
	switch {
	case d.hasContent():
		if m.streamCallName == "write_file" {
			headTag = diffCountTag(d.lineTotal(), 0)
		} else {
			headTag = fmt.Sprintf("%d lines", d.lineTotal())
		}
	case d.rawLen > 0:
		headTag = fmt.Sprintf("receiving %.1f KB", float64(d.rawLen)/1024)
	}
	head := toolCardHead(m.streamCallName, d.path, "", headTag, "", "", true, qgTheme.ink, false, width, cardRenderOptions{cwd: m.cwd})
	return renderLeftRuleCard(width, []string{head}, qgTheme.cardRun)
}
