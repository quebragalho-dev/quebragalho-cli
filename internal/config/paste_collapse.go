package config

import (
	"strconv"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/envstr"
)

const (
	PasteCollapseLinesEnv     = "QG_PASTE_COLLAPSE_LINES"
	PasteCollapseCharsEnv     = "QG_PASTE_COLLAPSE_CHARS"
	DefaultPasteCollapseLines = 10
	DefaultPasteCollapseChars = 1000
	MaxPasteCollapseLines     = 1_000_000
	MaxPasteCollapseChars     = 100_000_000
)

type PasteCollapse struct {
	Lines int `json:"lines,omitempty"`
	Chars int `json:"chars,omitempty"`
}

func (p PasteCollapse) Limits() (lines, chars int) {
	lines, chars = DefaultPasteCollapseLines, DefaultPasteCollapseChars
	if p.Lines > 0 {
		lines = min(p.Lines, MaxPasteCollapseLines)
	}
	if p.Chars > 0 {
		chars = min(p.Chars, MaxPasteCollapseChars)
	}
	return lines, chars
}

func (p PasteCollapse) merge(src PasteCollapse) PasteCollapse {
	if src.Lines > 0 {
		p.Lines = src.Lines
	}
	if src.Chars > 0 {
		p.Chars = src.Chars
	}
	return p
}

func positiveEnvInt(env map[string]string, name string) int {
	n, err := strconv.Atoi(strings.TrimSpace(envstr.Value(env, name)))
	if err != nil || n <= 0 {
		return 0
	}
	return n
}
