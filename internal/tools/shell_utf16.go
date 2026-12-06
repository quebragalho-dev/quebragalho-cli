package tools

import (
	"strings"
	"unicode/utf8"
)

const minUTF16Units = 4

func normalizeWindowsProcessOutputForGOOS(output string, goos string) string {
	if goos != "windows" {
		return output
	}
	return decodeUTF16LESegments(output)
}

func isPlausibleUTF16Low(b byte) bool {
	if b == 0x09 || b == 0x0A || b == 0x0D {
		return true
	}
	if b >= 0x20 && b <= 0x7E {
		return true
	}
	if b >= 0xA0 {
		return true
	}
	return false
}

func decodeUTF16LESegments(s string) string {
	raw := []byte(s)
	if len(raw) == 0 {
		return s
	}
	hasNUL := false
	for _, b := range raw {
		if b == 0 {
			hasNUL = true
			break
		}
	}
	if !hasNUL {
		return s
	}
	var out strings.Builder
	out.Grow(len(raw))
	i := 0
	if len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE {
		i = 2
	}
	for i < len(raw) {
		j := i
		for j+1 < len(raw) && raw[j+1] == 0 && isPlausibleUTF16Low(raw[j]) {
			j += 2
		}
		units := (j - i) / 2
		if units >= minUTF16Units {
			for k := i; k < j; k += 2 {
				r := rune(raw[k])
				if r < utf8.RuneSelf {
					out.WriteByte(byte(r))
				} else {
					out.WriteRune(r)
				}
			}
			i = j
			continue
		}
		out.WriteByte(raw[i])
		i++
	}
	return out.String()
}

func normalizeBashStreamForGOOS(stream string, total int, goos string) (string, int) {
	converted := normalizeWindowsProcessOutputForGOOS(stream, goos)
	if converted == stream {
		return stream, total
	}
	if total <= len(stream) {
		return converted, len(converted)
	}
	return converted, total
}
