package tools

import (
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	udiff "github.com/aymanbagabas/go-udiff"
	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
)

const maxToolPreviewBytes = 48 * 1024

const maxToolResultFileDiffBytes = 2 * maxToolPreviewBytes

type FileDiff struct {
	// Path is the canonical absolute path required by ACP diff content. The
	// separate ChangedFiles result remains workspace-relative for local UI use.
	Path string
	// OldExists and NewExists distinguish an empty file from a missing side of a
	// create/delete/move. Empty strings alone cannot encode that difference.
	OldExists bool
	NewExists bool
	OldText   string
	NewText   string
}

func boundedFileDiff(path, oldText, newText string, oldExists, newExists bool) (FileDiff, bool) {
	if !filepath.IsAbs(path) || (!oldExists && !newExists) ||
		(oldExists == newExists && oldText == newText) ||
		!utf8.ValidString(oldText) || !utf8.ValidString(newText) ||
		unsafeDiffText(oldText) || unsafeDiffText(newText) ||
		len(oldText) > maxToolPreviewBytes || len(newText) > maxToolPreviewBytes {
		return FileDiff{}, false
	}
	return FileDiff{Path: path, OldExists: oldExists, NewExists: newExists, OldText: oldText, NewText: newText}, true
}

func unsafeDiffText(text string) bool {
	if !utf8.ValidString(text) {
		return true
	}
	hasCanonicalizableSeparator := false
	for _, r := range text {
		switch r {
		case '\n', '\r', '\t', ' ':
			continue
		}
		if unicode.IsControl(r) {
			return true
		}
		if isDiffCredentialIgnorable(r) {
			hasCanonicalizableSeparator = true
		}
	}
	if !hasCanonicalizableSeparator {
		return false
	}
	return diffTextRevealsObfuscatedSecret(text)
}

func diffTextRevealsObfuscatedSecret(text string) bool {
	if !utf8.ValidString(text) {
		return false
	}
	canonical := strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\t', ' ':
			return r
		}
		if isDiffCredentialIgnorable(r) {
			return -1
		}
		return r
	}, text)
	return canonical != text && redaction.RedactString(canonical, redaction.Options{}) != canonical
}

func isDiffCredentialIgnorable(r rune) bool {
	return unicode.Is(unicode.Cf, r) ||
		unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) ||
		unicode.Is(unicode.Variation_Selector, r) ||
		unicode.IsSpace(r)
}

func boundedUnifiedDiff(path, oldContent, newContent string) string {
	diff := udiff.Unified(path, path, oldContent, newContent)
	if diff == "" || !utf8.ValidString(diff) || unsafeDiffText(diff) || len(diff) > maxToolPreviewBytes {
		return ""
	}
	return diff
}
