package tui

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

type fileLinkSpan struct {
	start int
	end   int
	raw   string
	abs   string
}

const fileLinkCacheTTL = 5 * time.Second

type fileLinkCacheEntry struct {
	exists bool
	at     time.Time
}

var fileLinkExistsCache = struct {
	sync.Mutex
	entries map[string]fileLinkCacheEntry
}{entries: map[string]fileLinkCacheEntry{}}

var fileLinkCacheNow = time.Now

func fileLinkExists(path string) bool {
	now := fileLinkCacheNow()
	fileLinkExistsCache.Lock()
	defer fileLinkExistsCache.Unlock()
	if entry, ok := fileLinkExistsCache.entries[path]; ok && now.Sub(entry.at) < fileLinkCacheTTL {
		return entry.exists
	}
	_, err := os.Stat(path)
	entry := fileLinkCacheEntry{exists: err == nil, at: now}
	fileLinkExistsCache.entries[path] = entry
	return entry.exists
}

func resolveFileLink(raw string, cwd string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.Trim(trimmed, `"'`+"`")
	trimmed = strings.TrimSpace(trimmed)
	if trimmed == "" {
		return "", false
	}
	var abs string
	switch {
	case trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, `~\`):
		home, err := userHomeDir()
		if err != nil || strings.TrimSpace(home) == "" {
			return "", false
		}
		rest := strings.TrimPrefix(trimmed, "~")
		rest = strings.TrimLeft(rest, `/\`)
		abs = filepath.Join(home, rest)
	case filepath.IsAbs(trimmed):
		abs = filepath.Clean(trimmed)
	default:
		if strings.TrimSpace(cwd) == "" {
			return "", false
		}
		abs = filepath.Join(cwd, trimmed)
	}
	if !fileLinkExists(abs) {
		return "", false
	}
	return abs, true
}

func looksLikeFilePathToken(token string) bool {
	if token == "" {
		return false
	}
	if strings.ContainsAny(token, `/\`) || strings.HasPrefix(token, "~") {
		return true
	}
	if len(token) >= 2 && token[1] == ':' && isASCIILetter(token[0]) {
		return true
	}
	if index := strings.LastIndex(token, "."); index > 0 && index < len(token)-1 {
		suffix := token[index+1:]
		if len(suffix) <= 6 && isFileExtensionChars(suffix) {
			return true
		}
	}
	return false
}

func isASCIILetter(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

func isFileExtensionChars(suffix string) bool {
	for i := 0; i < len(suffix); i++ {
		c := suffix[i]
		if (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return len(suffix) > 0
}

func findFileLinks(line string, cwd string) []fileLinkSpan {
	var spans []fileLinkSpan
	claimed := func(start, end int) bool {
		for _, span := range spans {
			if start < span.end && end > span.start {
				return true
			}
		}
		return false
	}
	claim := func(start, end int, raw string) {
		if start >= end || claimed(start, end) {
			return
		}
		abs, ok := resolveFileLink(raw, cwd)
		if !ok {
			return
		}
		spans = append(spans, fileLinkSpan{start: start, end: end, raw: raw, abs: abs})
	}

	for index := 0; index < len(line); {
		open := strings.IndexByte(line[index:], '[')
		if open < 0 {
			break
		}
		open += index
		mid := strings.Index(line[open:], "](")
		if mid < 0 {
			break
		}
		mid += open
		close := strings.IndexByte(line[mid+2:], ')')
		if close < 0 {
			break
		}
		close += mid + 2
		target := strings.TrimSpace(line[mid+2 : close])
		target = strings.Trim(target, "<>")
		if looksLikeFilePathToken(target) {
			claim(open, close+1, target)
		}
		index = close + 1
	}

	scanDelimited := func(line string, quote byte) {
		for index := 0; index < len(line); {
			open := strings.IndexByte(line[index:], quote)
			if open < 0 {
				return
			}
			open += index
			close := strings.IndexByte(line[open+1:], quote)
			if close < 0 {
				index = open + 1
				continue
			}
			close += open + 1
			content := strings.TrimSpace(line[open+1 : close])
			if content == "" {
				index = close + 1
				continue
			}
			claim(open, close+1, content)
			index = close + 1
		}
	}
	scanDelimited(line, '`')
	scanDelimited(line, '"')
	scanDelimited(line, '\'')

	chunks := splitLinkChunks(line)
	const maxLinkChunks = 12
	for end := range chunks {
		anchor := stripLinkPunctuation(chunks[end].text)
		if !looksLikeFilePathToken(anchor) {
			continue
		}
		anchorOffset := strings.Index(chunks[end].text, anchor)
		if anchorOffset < 0 {
			continue
		}
		anchorStart := chunks[end].start + anchorOffset
		anchorEnd := anchorStart + len(anchor)
		bestStart, bestEnd, bestRaw := anchorStart, anchorEnd, anchor
		if _, ok := resolveFileLink(anchor, cwd); !ok {
			bestRaw = ""
		}
		probe := anchor
		for begin := end - 1; begin >= 0 && end-begin <= maxLinkChunks; begin-- {
			raw := chunks[begin].text
			core := stripLinkPunctuation(raw)
			if core == "" {
				break
			}
			stop := false
			if trimmed := strings.TrimLeft(raw, " \"'`([{<"); trimmed != raw {
				stop = true
			}
			core = stripLinkBoundaryPrefix(core)
			if core == "" {
				break
			}
			probe = core + " " + probe
			if len([]rune(probe)) > maxLinkRunes {
				break
			}
			if _, ok := resolveFileLink(probe, cwd); ok {
				bestStart = chunks[begin].start + strings.Index(raw, core)
				bestEnd = anchorEnd
				bestRaw = probe
			}
			if stop {
				break
			}
		}
		if bestRaw == "" {
			continue
		}
		claim(bestStart, bestEnd, bestRaw)
	}
	return spans
}

const maxLinkRunes = 200

type linkChunk struct {
	start int
	end   int
	text  string
}

func splitLinkChunks(line string) []linkChunk {
	var chunks []linkChunk
	for index := 0; index < len(line); {
		r, size := utf8.DecodeRuneInString(line[index:])
		if unicode.IsSpace(r) {
			index += size
			continue
		}
		start := index
		for index < len(line) {
			r, size := utf8.DecodeRuneInString(line[index:])
			if unicode.IsSpace(r) {
				break
			}
			index += size
		}
		chunks = append(chunks, linkChunk{start: start, end: index, text: line[start:index]})
	}
	return chunks
}

func stripGutterPrefix(s string) string {
	for {
		trimmed := strings.TrimLeft(s, " \t")
		stripped := trimmed
		for _, bar := range []string{"\u2502", "\u2503", "|"} {
			if rest, found := strings.CutPrefix(stripped, bar); found {
				stripped = rest
				break
			}
		}
		if stripped == trimmed {
			return trimmed
		}
		s = stripped
	}
}

func stripLinkPunctuation(chunk string) string {
	trimmed := strings.Trim(chunk, "\"'`")
	trimmed = strings.TrimLeft(trimmed, "([{<")
	if len(trimmed) != 2 || trimmed[1] != ':' || !isASCIILetter(trimmed[0]) {
		trimmed = strings.TrimRight(trimmed, ".,;:!?")
	}
	trimmed = strings.TrimRight(trimmed, ")]}>")
	return trimmed
}

func stripLinkBoundaryPrefix(chunk string) string {
	return strings.TrimLeft(chunk, "\"'`([{<")
}

func linkifyStyledLine(styled string, cwd string) string {
	plain, byteOffsets, inLink := scanStyledRow(styled)
	return spliceLinkSpans(styled, plain, byteOffsets, inLink, findFileLinks(string(plain), cwd))
}

func scanStyledRow(styled string) (plain []rune, byteOffsets []int, inLink []bool) {
	link := false
	for index := 0; index < len(styled); {
		if styled[index] == '\x1b' {
			end := ansiSequenceEnd(styled, index)
			if end > index {
				sequence := styled[index:end]
				if strings.HasPrefix(sequence, "\x1b]8;") {
					link = sequence != "\x1b]8;;\x1b\\" && sequence != "\x1b]8;;\a"
				}
				index = end
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(styled[index:])
		if r == utf8.RuneError && size == 0 {
			break
		}
		plain = append(plain, r)
		byteOffsets = append(byteOffsets, index)
		inLink = append(inLink, link)
		index += size
	}
	return plain, byteOffsets, inLink
}

func spliceLinkSpans(styled string, plain []rune, byteOffsets []int, inLink []bool, spans []fileLinkSpan) string {
	plainBytes := make([]int, len(plain)+1)
	for i, r := range plain {
		plainBytes[i+1] = plainBytes[i] + utf8.RuneLen(r)
	}
	type positioned struct {
		byteStart int
		byteEnd   int
		url       string
	}
	var positionedSpans []positioned
	for _, span := range spans {
		rs, re, ok := runeRangeForByteRange(plainBytes, span.start, span.end)
		if !ok {
			continue
		}
		blocked := false
		for _, linked := range inLink[rs:re] {
			if linked {
				blocked = true
				break
			}
		}
		if blocked {
			continue
		}
		abs, ok := spanAbs(span)
		if !ok {
			continue
		}
		lastStart := byteOffsets[re-1]
		_, size := utf8.DecodeRuneInString(styled[lastStart:])
		positionedSpans = append(positionedSpans, positioned{
			byteStart: byteOffsets[rs],
			byteEnd:   lastStart + size,
			url:       fileLinkURL(abs),
		})
	}
	sort.Slice(positionedSpans, func(i, j int) bool { return positionedSpans[i].byteStart > positionedSpans[j].byteStart })
	accepted := positionedSpans[:0]
	for _, span := range positionedSpans {
		overlap := false
		for _, kept := range accepted {
			if span.byteStart < kept.byteEnd && kept.byteStart < span.byteEnd {
				overlap = true
				break
			}
		}
		if !overlap {
			accepted = append(accepted, span)
		}
	}
	out := styled
	for _, span := range accepted {
		out = out[:span.byteEnd] + "\x1b]8;;\x1b\\" + out[span.byteEnd:]
		out = out[:span.byteStart] + "\x1b]8;;" + span.url + "\x1b\\" + out[span.byteStart:]
	}
	return out
}

func runeRangeForByteRange(plainBytes []int, start, end int) (int, int, bool) {
	rs, re := -1, -1
	for i, off := range plainBytes {
		if off == start {
			rs = i
		}
		if off == end {
			re = i
			break
		}
	}
	if rs < 0 || re < 0 || re <= rs {
		return 0, 0, false
	}
	return rs, re, true
}

func spanAbs(span fileLinkSpan) (string, bool) {
	return span.abs, strings.TrimSpace(span.abs) != ""
}

func linkifyStyledLineSpans(styled string, spans []fileLinkSpan) string {
	plain, byteOffsets, inLink := scanStyledRow(styled)
	return spliceLinkSpans(styled, plain, byteOffsets, inLink, spans)
}

func linkifyTranscriptLines(text string, cwd string) string {
	lines := strings.Split(text, "\n")
	plain := make([]string, len(lines))
	for i, line := range lines {
		plain[i] = string(stripStyledText(line))
	}
	singles, multis := planFileLinks(plain, cwd)
	byLine := map[int][]fileLinkSpan{}
	for line, spans := range singles {
		byLine[line] = append(byLine[line], spans...)
	}
	for _, multi := range multis {
		for _, part := range multi.parts {
			byLine[part.line] = append(byLine[part.line], fileLinkSpan{start: part.start, end: part.end, abs: multi.abs})
		}
	}
	for i, line := range lines {
		lines[i] = linkifyStyledLineSpans(line, byLine[i])
	}

	return strings.Join(lines, "\n")
}

func stripStyledText(styled string) []rune {
	plain, _, _ := scanStyledRow(styled)
	return plain
}

func planFileLinks(lines []string, cwd string) (map[int][]fileLinkSpan, []fileLinkMultiSpan) {
	singles := map[int][]fileLinkSpan{}
	for i, line := range lines {
		if spans := findFileLinks(line, cwd); len(spans) > 0 {
			singles[i] = spans
		}
	}
	var multis []fileLinkMultiSpan
	for start := 0; start < len(lines); start++ {
		if strings.TrimSpace(lines[start]) == "" {
			continue
		}
		for length := maxLinkChainLines; length >= 2; length-- {
			end := start + length - 1
			if end >= len(lines) {
				continue
			}
			if badLinkChainGap(lines, start, end) {
				continue
			}
			abs, parts, ok := joinLinkChain(lines, start, end, cwd)
			if !ok {
				continue
			}
			multis = append(multis, fileLinkMultiSpan{abs: abs, parts: parts})
			start = end
			break
		}
	}
	covered := map[int][]fileLinkSpan{}
	for _, multi := range multis {
		for _, part := range multi.parts {
			covered[part.line] = append(covered[part.line], fileLinkSpan{start: part.start, end: part.end})
		}
	}
	for line := range covered {
		kept := singles[line][:0]
		for _, span := range singles[line] {
			drop := false
			for _, cover := range covered[line] {
				if span.start >= cover.start && span.end <= cover.end {
					drop = true
					break
				}
			}
			if !drop {
				kept = append(kept, span)
			}
		}
		if len(kept) == 0 {
			delete(singles, line)
		} else {
			singles[line] = kept
		}
	}
	return singles, multis
}

func badLinkChainGap(lines []string, start, end int) bool {
	for _, line := range lines[start : end+1] {
		if strings.TrimSpace(line) == "" {
			return true
		}
	}
	return false
}

type fileLinkPiece struct {
	line  int
	start int
	end   int
	raw   string
}

type fileLinkMultiSpan struct {
	abs   string
	parts []fileLinkPiece
}

const maxLinkChainLines = 4

type linkChainFragment struct {
	text       string
	start, end int
}

const (
	maxLinkTailChunks = 8
	maxLinkHeads      = 8
)

func joinLinkChain(lines []string, start, end int, cwd string) (string, []fileLinkPiece, bool) {
	if end-start+1 > maxLinkChainLines {
		return "", nil, false
	}
	middle := make([]linkChainFragment, 0, end-start-1)
	for i := start + 1; i < end; i++ {
		frag, ok := linkMiddleFragment(lines[i])
		if !ok {
			return "", nil, false
		}
		middle = append(middle, frag)
	}
	heads := linkHeadFragments(lines[end])
	if len(heads) == 0 {
		return "", nil, false
	}
	tails := linkTailFragments(lines[start])
	if len(tails) == 0 {
		return "", nil, false
	}
	for _, tail := range tails {
		for _, head := range heads {
			frags := append([]linkChainFragment{tail}, middle...)
			frags = append(frags, head)
			texts := make([]string, 0, len(frags))
			for _, frag := range frags {
				texts = append(texts, frag.text)
			}
			for _, seps := range linkSeparatorCombos(len(texts) - 1) {
				candidate := texts[0]
				for j, text := range texts[1:] {
					candidate += seps[j] + text
					if len([]rune(candidate)) > maxLinkRunes {
						break
					}
				}
				if len([]rune(candidate)) > maxLinkRunes {
					continue
				}
				if abs, ok := resolveFileLink(candidate, cwd); ok {
					parts := make([]fileLinkPiece, 0, len(frags))
					for j, frag := range frags {
						parts = append(parts, fileLinkPiece{line: start + j, start: frag.start, end: frag.end, raw: frag.text})
					}
					return abs, parts, true
				}
			}
		}
	}
	return "", nil, false
}

func linkTailFragments(line string) []linkChainFragment {
	trimmed := strings.TrimRight(line, " \t")
	if stripped := strings.TrimRight(trimmed, ".,;:!?)]}>\"'"); stripped != trimmed {
		trimmed = stripped
	}
	if trimmed == "" {
		return nil
	}
	chunks := splitLinkChunks(trimmed)
	if len(chunks) == 0 {
		return nil
	}
	begin := 0
	if len(chunks) > maxLinkTailChunks {
		begin = len(chunks) - maxLinkTailChunks
	}
	var out []linkChainFragment
	seen := map[int]bool{}
	push := func(text string, off int) {
		if text == "" || len([]rune(text)) > maxLinkRunes || seen[off] {
			return
		}
		seen[off] = true
		out = append(out, linkChainFragment{text: text, start: off, end: off + len(text)})
	}
	for i := begin; i < len(chunks); i++ {
		raw := trimmed[chunks[i].start:]
		core := strings.TrimLeft(raw, " \"'`([{<")
		if core == "" {
			continue
		}
		push(core, chunks[i].start+(len(raw)-len(core)))
	}
	return out
}

func linkMiddleFragment(line string) (linkChainFragment, bool) {
	stripped := stripGutterPrefix(strings.TrimSpace(line))
	if stripped == "" {
		return linkChainFragment{}, false
	}
	start := strings.Index(line, stripped)
	if start < 0 {
		return linkChainFragment{}, false
	}
	if before := line[:start]; strings.Trim(before, " \t\u2502\u2503|") != "" {
		return linkChainFragment{}, false
	}
	return linkChainFragment{text: stripped, start: start, end: start + len(stripped)}, true
}

func linkHeadFragments(line string) []linkChainFragment {
	stripped := stripGutterPrefix(strings.TrimSpace(line))
	if stripped == "" {
		return nil
	}
	lineOff := strings.Index(line, stripped)
	if lineOff < 0 {
		return nil
	}
	chunks := splitLinkChunks(stripped)
	if len(chunks) == 0 {
		return nil
	}
	var heads []linkChainFragment
	seen := map[string]bool{}
	for i := range chunks {
		anchor := stripLinkPunctuation(chunks[i].text)
		if !looksLikeFilePathToken(anchor) {
			continue
		}
		head, rel, ok := expandLinkHeadLeft(chunks, i)
		if !ok || head == "" || seen[head] {
			continue
		}
		start := lineOff + rel
		if before := line[:start]; strings.Trim(before, " \t\u2502\u2503|([{<\"'") != "" {
			continue
		}
		seen[head] = true
		heads = append(heads, linkChainFragment{text: head, start: start, end: start + len(head)})
	}
	sort.SliceStable(heads, func(i, j int) bool { return len(heads[i].text) > len(heads[j].text) })
	if len(heads) > maxLinkHeads {
		heads = heads[:maxLinkHeads]
	}
	return heads
}

func expandLinkHeadLeft(chunks []linkChunk, anchorIndex int) (string, int, bool) {
	raw := chunks[anchorIndex].text
	anchor := stripLinkPunctuation(raw)
	if anchor == "" {
		return "", 0, false
	}
	head := anchor
	start := chunks[anchorIndex].start
	if lead := len(chunks[anchorIndex].text) - len(strings.TrimLeft(chunks[anchorIndex].text, " \"'`([{<")); lead > 0 {
		start += lead
	}
	for i := anchorIndex - 1; i >= 0; i-- {
		raw := chunks[i].text
		prev := stripLinkPunctuation(raw)
		if prev == "" {
			return "", 0, false
		}
		trimmed := strings.TrimLeft(raw, " \"'`([{<")
		if trimmed != raw {
			start = chunks[i].start + (len(raw) - len(trimmed))
			head = trimmed + " " + head
			if len([]rune(head)) > maxLinkRunes {
				return "", 0, false
			}
			return head, start, true
		}
		start = chunks[i].start
		head = prev + " " + head
		if len([]rune(head)) > maxLinkRunes {
			return "", 0, false
		}
	}
	return head, start, true
}

func linkSeparatorCombos(n int) [][]string {
	if n <= 0 {
		return [][]string{{}}
	}
	var combos [][]string
	spaces := make([]string, n)
	for i := range spaces {
		spaces[i] = " "
	}
	combos = append(combos, append([]string(nil), spaces...))
	direct := make([]string, n)
	combos = append(combos, direct)
	var rec func(prefix []string, depth int)
	rec = func(prefix []string, depth int) {
		if depth == n {
			allSpace, allDirect := true, true
			for _, sep := range prefix {
				if sep != " " {
					allSpace = false
				} else {
					allDirect = false
				}
			}
			if !allSpace && !allDirect {
				combos = append(combos, append([]string(nil), prefix...))
			}
			return
		}
		for _, sep := range []string{" ", ""} {
			rec(append(prefix, sep), depth+1)
		}
	}
	rec(nil, 0)
	return combos
}

func fileLinkURL(absPath string) string {
	return fileURL("", absPath)
}
