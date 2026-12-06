package minify

import "strings"

type commentStyle struct {
	name       string
	line       []string
	blockOpen  string
	blockClose string
	triples    []string
	fStrings   bool
}

var commentStyles = map[string]commentStyle{
	".c":    {name: "c", line: []string{"//"}, blockOpen: "/*", blockClose: "*/"},
	".java": {name: "java", line: []string{"//"}, blockOpen: "/*", blockClose: "*/", triples: []string{`"""`}},
	".css":  {name: "css", blockOpen: "/*", blockClose: "*/"},
	".scss": {name: "scss", line: []string{"//"}, blockOpen: "/*", blockClose: "*/"},
	".less": {name: "less", line: []string{"//"}, blockOpen: "/*", blockClose: "*/"},
	".py":   {name: "python", line: []string{"#"}, triples: []string{`"""`, `'''`}, fStrings: true},
	".pyi":  {name: "python", line: []string{"#"}, triples: []string{`"""`, `'''`}, fStrings: true},
}

func stripComments(src string, style commentStyle) string {
	var out strings.Builder
	out.Grow(len(src))
	i, n := 0, len(src)
	for i < n {
		if d, ok := longestPrefix(src[i:], style.triples); ok {
			j := scanDelimited(src, i+len(d), d)
			out.WriteString(src[i:j])
			i = j
			continue
		}
		if style.blockOpen != "" && strings.HasPrefix(src[i:], style.blockOpen) {
			rest := src[i+len(style.blockOpen):]
			if end := strings.Index(rest, style.blockClose); end >= 0 {
				i += len(style.blockOpen) + end + len(style.blockClose)
			} else {
				i = n
			}
			continue
		}
		if _, ok := longestPrefix(src[i:], style.line); ok {
			if nl := strings.IndexByte(src[i:], '\n'); nl >= 0 {
				i += nl
			} else {
				i = n
			}
			continue
		}
		if c := src[i]; c == '"' || c == '\'' {
			j := scanString(src, i, style.fStrings)
			out.WriteString(src[i:j])
			i = j
			continue
		}
		out.WriteByte(src[i])
		i++
	}
	return out.String()
}

func longestPrefix(s string, candidates []string) (string, bool) {
	best := ""
	for _, c := range candidates {
		if len(c) > len(best) && strings.HasPrefix(s, c) {
			best = c
		}
	}
	return best, best != ""
}

func scanDelimited(src string, bodyStart int, delim string) int {
	j, n := bodyStart, len(src)
	for j < n {
		if src[j] == '\\' {
			j += 2
			continue
		}
		if strings.HasPrefix(src[j:], delim) {
			return j + len(delim)
		}
		j++
	}
	return n
}

func scanString(src string, i int, fStrings bool) int {
	quote := src[i]
	isF := fStrings && hasFStringPrefix(src, i)
	j, n := i+1, len(src)
	brace := 0
	for j < n {
		c := src[j]
		if c == '\\' {
			j += 2
			continue
		}
		if isF {
			switch c {
			case '{':
				if j+1 < n && src[j+1] == '{' {
					j += 2
					continue
				}
				brace++
				j++
				continue
			case '}':
				if j+1 < n && src[j+1] == '}' {
					j += 2
					continue
				}
				if brace > 0 {
					brace--
				}
				j++
				continue
			case '"', '\'':
				if brace > 0 {
					j = scanString(src, j, false)
					continue
				}
			}
		}
		if c == quote && brace == 0 {
			return j + 1
		}
		j++
	}
	return n
}

func hasFStringPrefix(src string, i int) bool {
	k := i - 1
	sawF := false
	for k >= 0 {
		switch src[k] {
		case 'f', 'F':
			sawF = true
		case 'r', 'R', 'b', 'B', 'u', 'U':
		default:
			goto bounded
		}
		k--
	}
bounded:
	return sawF && (k < 0 || !isIdentByte(src[k]))
}

func isIdentByte(b byte) bool {
	return b == '_' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}
