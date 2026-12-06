package tui

import (
	"image/color"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

var (
	lexerCacheMu sync.RWMutex
	lexerCache   = map[string]chroma.Lexer{}

	extWinnersOnce sync.Once
	extWinners     map[string]chroma.Lexer
	extPatterns    []string

	extCompetitorsMu sync.RWMutex
	extCompetitors   = map[string][]string{}
)

func cachedLexer(lang string) chroma.Lexer {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if lang == "" {
		return nil
	}
	lexerCacheMu.RLock()
	lexer, ok := lexerCache[lang]
	lexerCacheMu.RUnlock()
	if ok {
		return lexer
	}
	lexer = lexers.Get(lang)
	lexerCacheMu.Lock()
	lexerCache[lang] = lexer
	lexerCacheMu.Unlock()
	return lexer
}

func cachedLexerForPath(path string) chroma.Lexer {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	base := filepath.Base(path)
	if entry, ok := extLexerForBase(base); ok {
		return entry
	}
	key := "path:" + base
	lexerCacheMu.RLock()
	lexer, ok := lexerCache[key]
	lexerCacheMu.RUnlock()
	if ok {
		return lexer
	}
	lexer = lexers.Match(path)
	lexerCacheMu.Lock()
	lexerCache[key] = lexer
	lexerCacheMu.Unlock()
	return lexer
}

func extLexerForBase(base string) (chroma.Lexer, bool) {
	extWinnersOnce.Do(buildExtWinners)
	ext, ok := baseExtension(base)
	if !ok {
		return nil, false
	}
	winner, ok := extWinners[ext]
	if !ok || winner == nil {
		return nil, false
	}
	extCompetitorsMu.RLock()
	competitors, ok := extCompetitors[ext]
	extCompetitorsMu.RUnlock()
	if !ok {
		competitors = extCompetitorPatterns(ext)
		extCompetitorsMu.Lock()
		extCompetitors[ext] = competitors
		extCompetitorsMu.Unlock()
	}
	for _, glob := range competitors {
		matched, err := filepath.Match(glob, base)
		if err != nil || matched {
			return nil, false
		}
	}
	return winner, true
}

func baseExtension(base string) (string, bool) {
	dot := strings.LastIndexByte(base, '.')
	if dot <= 0 || dot == len(base)-1 {
		return "", false
	}
	return base[dot+1:], true
}

var chromaIgnoredSuffixes = []string{
	"~", ".bak", ".old", ".orig",
	".dpkg-dist", ".dpkg-old", ".ucf-dist", ".ucf-new", ".ucf-old",
	".rpmnew", ".rpmorig", ".rpmsave",
	".in",
}

func buildExtWinners() {
	registry := lexers.GlobalLexerRegistry
	claimants := map[string][]chroma.Lexer{}
	for _, lexer := range registry.Lexers {
		for _, glob := range lexer.Config().Filenames {
			rest, ok := simpleExtensionGlob(glob)
			if !ok {
				continue
			}
			claimants[rest] = append(claimants[rest], lexer)
		}
	}
	var patterns []string
	for _, lexer := range registry.Lexers {
		config := lexer.Config()
		patterns = append(patterns, config.Filenames...)
		patterns = append(patterns, config.AliasFilenames...)
		for _, glob := range config.Filenames {
			for _, suffix := range chromaIgnoredSuffixes {
				patterns = append(patterns, glob+suffix)
			}
		}
	}
	extPatterns = patterns
	winners := make(map[string]chroma.Lexer, len(claimants))
	for ext, lexers := range claimants {
		sorted := append([]chroma.Lexer(nil), lexers...)
		sort.Sort(chroma.PrioritisedLexers(sorted))
		winners[ext] = sorted[0]
	}
	extWinners = winners
}

func extCompetitorPatterns(ext string) []string {
	seen := map[string]bool{}
	var competitors []string
	for _, pattern := range extPatterns {
		if pattern == "*."+ext || seen[pattern] {
			continue
		}
		seen[pattern] = true
		if globCanMatchExtension(pattern, ext) {
			competitors = append(competitors, pattern)
		}
	}
	sort.Strings(competitors)
	return competitors
}

func simpleExtensionGlob(glob string) (string, bool) {
	if !strings.HasPrefix(glob, "*.") {
		return "", false
	}
	rest := glob[2:]
	if rest == "" || strings.ContainsRune(rest, '/') || globHasWildcard(rest) {
		return "", false
	}
	return rest, true
}

func globHasWildcard(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '*', '?':
			return true
		case '[':
			return true
		}
	}
	return false
}

func globCanMatchExtension(glob, ext string) bool {
	if strings.ContainsRune(glob, '/') {
		return false
	}
	if strings.ContainsRune(glob, '\\') {
		return true
	}
	end, found, ok := lastWildcardEnd(glob)
	if !ok {
		return true
	}
	if !found {
		dot := strings.LastIndexByte(glob, '.')
		if dot <= 0 {
			return false
		}
		return glob[dot+1:] == ext
	}
	tail := glob[end:]
	if dot := strings.LastIndexByte(tail, '.'); dot >= 0 {
		return tail[dot+1:] == ext
	}
	tail, dotted := tail, "."+ext
	return strings.HasSuffix(tail, dotted) || strings.HasSuffix(dotted, tail)
}

func lastWildcardEnd(glob string) (end int, found, ok bool) {
	for i := 0; i < len(glob); i++ {
		switch glob[i] {
		case '\\':
			i++
		case '*', '?':
			end, found = i+1, true
		case '[':
			j := i + 1
			if j < len(glob) && glob[j] == ']' {
				j++
			}
			for j < len(glob) && glob[j] != ']' {
				if glob[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(glob) {
				return 0, true, false
			}
			end, found = j+1, true
			i = j
		}
	}
	return end, found, true
}

type codeSyntaxStyle struct {
	foreground string
	bold       bool
	italic     bool
}

type codeSyntaxTheme struct {
	text         codeSyntaxStyle
	keyword      codeSyntaxStyle
	typeName     codeSyntaxStyle
	function     codeSyntaxStyle
	name         codeSyntaxStyle
	string       codeSyntaxStyle
	number       codeSyntaxStyle
	comment      codeSyntaxStyle
	preprocessor codeSyntaxStyle
	operator     codeSyntaxStyle
	punctuation  codeSyntaxStyle
}

func codeStyle(foreground string) codeSyntaxStyle { return codeSyntaxStyle{foreground: foreground} }

func boldCodeStyle(foreground string) codeSyntaxStyle {
	return codeSyntaxStyle{foreground: foreground, bold: true}
}

func italicCodeStyle(foreground string) codeSyntaxStyle {
	return codeSyntaxStyle{foreground: foreground, italic: true}
}

func codeThemeForMode(mode themeMode) *codeSyntaxTheme {
	theme, ok := codeThemes[mode]
	if !ok {
		return nil
	}
	return &theme
}

func (theme codeSyntaxTheme) styleFor(tt chroma.TokenType) (codeSyntaxStyle, bool) {
	var style codeSyntaxStyle
	switch {
	case tt == chroma.CommentPreproc:
		style = theme.preprocessor
	case tt.InCategory(chroma.Comment):
		style = theme.comment
	case tt == chroma.KeywordType:
		style = theme.typeName
	case tt.InCategory(chroma.Keyword):
		style = theme.keyword
	case tt == chroma.NameFunction:
		style = theme.function
	case tt == chroma.NameClass || tt == chroma.NameBuiltin || tt == chroma.NameNamespace || tt == chroma.NameDecorator || tt == chroma.NameAttribute || tt == chroma.NameTag:
		style = theme.name
	case tt.InSubCategory(chroma.LiteralString):
		style = theme.string
	case tt.InSubCategory(chroma.LiteralNumber):
		style = theme.number
	case tt.InCategory(chroma.Operator):
		style = theme.operator
	case tt.InCategory(chroma.Punctuation):
		style = theme.punctuation
	default:
		style = theme.text
	}
	return style, style.foreground != ""
}

func tokenStyle(tt chroma.TokenType) lipgloss.Style {
	return tokenStyleForTheme(qgTheme, tt)
}

func tokenStyleForTheme(theme tuiTheme, tt chroma.TokenType) lipgloss.Style {
	if syntax := theme.codeTheme; syntax != nil {
		if entry, ok := syntax.styleFor(tt); ok {
			return codeSyntaxLipglossStyle(entry)
		}
	}
	return fallbackTokenStyle(theme, tt)
}

func codeSyntaxLipglossStyle(entry codeSyntaxStyle) lipgloss.Style {
	style := lipgloss.NewStyle().Foreground(lipgloss.Color(entry.foreground))
	if entry.bold {
		style = style.Bold(true)
	}
	if entry.italic {
		style = style.Italic(true)
	}
	return style
}

func inlineCodeStyle() lipgloss.Style {
	if syntax := qgTheme.codeTheme; syntax != nil && syntax.function.foreground != "" {
		return codeSyntaxLipglossStyle(syntax.function)
	}
	return qgTheme.blue
}

func fallbackTokenStyle(theme tuiTheme, tt chroma.TokenType) lipgloss.Style {
	switch {
	case tt.InCategory(chroma.Keyword):
		return theme.accent
	case tt.InCategory(chroma.Comment):
		return theme.faint
	case tt.InSubCategory(chroma.LiteralString):
		return theme.green
	case tt.InSubCategory(chroma.LiteralNumber):
		return theme.amber
	case tt == chroma.NameFunction || tt == chroma.NameClass || tt == chroma.NameBuiltin || tt == chroma.NameNamespace || tt == chroma.NameDecorator:
		return theme.blue
	case tt.InCategory(chroma.Operator), tt.InCategory(chroma.Punctuation):
		return theme.muted
	default:
		return theme.ink
	}
}

func highlightCode(code []string, lang string, measure int) ([]string, bool) {
	return highlightCodeWithLexer(cachedLexer(lang), code, measure, nil)
}

func highlightCodeAuto(code []string, lang string, measure int) ([]string, bool) {
	if strings.TrimSpace(lang) == "" {
		lang = inferCodeLanguage(code)
	}
	return highlightCode(code, lang, measure)
}

func highlightCodeForPath(code []string, path string, measure int, bg color.Color) ([]string, bool) {
	return highlightCodeWithLexer(cachedLexerForPath(path), code, measure, bg)
}

type highlightSpan struct {
	line       int
	start, end int
	background color.Color
}

func highlightCodeForPathWithLineBackgrounds(code []string, path string, measure int, backgrounds []color.Color, spans []highlightSpan) ([]string, bool) {
	return highlightCodeWithLexerAndLineBackgrounds(cachedLexerForPath(path), code, measure, backgrounds, spans)
}

func inferCodeLanguage(code []string) string {
	for _, line := range code {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		switch {
		case strings.HasPrefix(trimmed, "from ") && strings.Contains(trimmed, " import "):
			return "python"
		case strings.HasPrefix(trimmed, "import ") && !strings.Contains(trimmed, " from "):
			return "python"
		case strings.HasPrefix(trimmed, "def ") && strings.HasSuffix(trimmed, ":"):
			return "python"
		case strings.HasPrefix(trimmed, "class ") && strings.HasSuffix(trimmed, ":"):
			return "python"
		case strings.HasPrefix(trimmed, "if ") && strings.HasSuffix(trimmed, ":"):
			return "python"
		case strings.HasPrefix(trimmed, "elif ") && strings.HasSuffix(trimmed, ":"):
			return "python"
		case trimmed == "else:" || trimmed == "try:" || trimmed == "finally:":
			return "python"
		case strings.HasPrefix(trimmed, "for ") && strings.HasSuffix(trimmed, ":"):
			return "python"
		case strings.HasPrefix(trimmed, "while ") && strings.HasSuffix(trimmed, ":"):
			return "python"
		case strings.HasPrefix(trimmed, "with ") && strings.HasSuffix(trimmed, ":"):
			return "python"
		case strings.HasPrefix(trimmed, "except") && strings.HasSuffix(trimmed, ":"):
			return "python"
		case strings.HasPrefix(trimmed, "return "):
			return "python"
		case strings.HasPrefix(trimmed, "print("):
			return "python"
		case strings.HasPrefix(trimmed, "package "):
			return "go"
		case strings.HasPrefix(trimmed, "func ") && strings.Contains(trimmed, "{"):
			return "go"
		case strings.HasPrefix(trimmed, "const "), strings.HasPrefix(trimmed, "let "), strings.HasPrefix(trimmed, "var "):
			return "javascript"
		case strings.HasPrefix(trimmed, "function ") && strings.Contains(trimmed, "{"):
			return "javascript"
		case strings.HasPrefix(trimmed, "<!DOCTYPE "), strings.HasPrefix(trimmed, "<html"), strings.HasPrefix(trimmed, "<div"), strings.HasPrefix(trimmed, "<span"):
			return "html"
		}
		break
	}
	return ""
}

func highlightCodeWithLexer(lexer chroma.Lexer, code []string, measure int, bg color.Color) ([]string, bool) {
	return highlightCodeWithLexerAndSpans(lexer, code, measure, bg, nil)
}

func highlightCodeWithLexerAndSpans(lexer chroma.Lexer, code []string, measure int, bg color.Color, spans []highlightSpan) ([]string, bool) {
	backgrounds := make([]color.Color, len(code))
	for index := range backgrounds {
		backgrounds[index] = bg
	}
	return highlightCodeWithLexerAndLineBackgrounds(lexer, code, measure, backgrounds, spans)
}

func highlightCodeWithLexerAndLineBackgrounds(lexer chroma.Lexer, code []string, measure int, backgrounds []color.Color, spans []highlightSpan) ([]string, bool) {
	if measure < 4 {
		return nil, false
	}
	if lexer == nil {
		return nil, false
	}
	iterator, err := lexer.Tokenise(nil, strings.Join(code, "\n"))
	if err != nil {
		return nil, false
	}

	lines := []string{}
	spansByLine := make(map[int][]highlightSpan, len(spans))
	for _, span := range spans {
		spansByLine[span.line] = append(spansByLine[span.line], span)
	}
	var cur strings.Builder
	curWidth := 0
	flushLine := func() {
		lines = append(lines, cur.String())
		cur.Reset()
		curWidth = 0
	}
	emit := func(style lipgloss.Style, s string, line, column int) {
		var chunk strings.Builder
		var chunkStyle lipgloss.Style
		var chunkBackground color.Color
		var haveChunkStyle bool
		var styledBackground color.Color
		var styleWithBackground lipgloss.Style
		var haveStyledBackground bool
		flushChunk := func() {
			if chunk.Len() > 0 {
				cur.WriteString(chunkStyle.Render(chunk.String()))
				chunk.Reset()
				haveChunkStyle = false
				chunkBackground = nil
			}
		}
		for offset, r := range []rune(s) {
			var background color.Color
			if line < len(backgrounds) {
				background = backgrounds[line]
			}
			for _, span := range spansByLine[line] {
				if column+offset >= span.start && column+offset < span.end {
					background = span.background
					break
				}
			}
			if !haveStyledBackground || !sameHighlightColor(background, styledBackground) {
				styleWithBackground = style
				if background != nil {
					styleWithBackground = styleWithBackground.Background(background)
				}
				styledBackground = background
				haveStyledBackground = true
			}
			runeStyle := styleWithBackground
			if !haveChunkStyle {
				chunkStyle = runeStyle
				chunkBackground = background
				haveChunkStyle = true
			} else if !sameHighlightColor(background, chunkBackground) {
				flushChunk()
				chunkStyle = runeStyle
				chunkBackground = background
				haveChunkStyle = true
			}
			rw := lipgloss.Width(string(r))
			if curWidth+rw > measure {
				flushChunk()
				flushLine()
			}
			chunk.WriteString(string(r))
			curWidth += rw
		}
		flushChunk()
	}

	line, column := 0, 0
	for _, token := range iterator.Tokens() {
		style := tokenStyle(token.Type)
		for index, part := range strings.Split(token.Value, "\n") {
			if index > 0 {
				flushLine()
				line++
				column = 0
			}
			emit(style, part, line, column)
			column += len([]rune(part))
		}
	}
	flushLine()
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	return lines, true
}

func sameHighlightColor(a, b color.Color) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	ar, ag, ab, aa := a.RGBA()
	br, bg, bb, ba := b.RGBA()
	return ar == br && ag == bg && ab == bb && aa == ba
}
