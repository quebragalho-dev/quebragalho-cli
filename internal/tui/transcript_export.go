package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (m model) lastAssistantAnswer() string {
	lastAny := ""
	for i := len(m.transcript) - 1; i >= 0; i-- {
		row := m.transcript[i]
		if row.kind != rowAssistant {
			continue
		}
		if row.final {
			return row.text
		}
		if lastAny == "" {
			lastAny = row.text
		}
	}
	return lastAny
}

func (m model) plainTranscriptText() string {
	var b strings.Builder
	for _, row := range m.transcript {
		var prefix string
		switch row.kind {
		case rowUser:
			prefix = "you: "
		case rowAssistant:
			prefix = "qg: "
		case rowSystem:
			prefix = "· "
		case rowError:
			prefix = "error: "
		default:
			continue
		}
		text := strings.TrimRight(row.text, "\n")
		if strings.TrimSpace(text) == "" {
			continue
		}
		b.WriteString(prefix)
		b.WriteString(text)
		b.WriteString("\n\n")
	}
	return b.String()
}

func (m model) handleExportCommand(args string) string {
	body := m.plainTranscriptText()
	if strings.TrimSpace(body) == "" {
		return "Export\nnothing to export yet."
	}

	path := strings.TrimSpace(args)
	if path == "" {
		stamp := m.now().Format("20060102-150405")
		path = fmt.Sprintf("qg-transcript-%s.txt", stamp)
	}
	if !filepath.IsAbs(path) && m.cwd != "" {
		path = filepath.Join(m.cwd, path)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		return "Export\nfailed to write " + path + ": " + err.Error()
	}
	return "Export\nwrote transcript to " + path
}
