package envbool

import "strings"

func Parse(raw string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return def
	}
}

func Loose(raw string) bool {
	if strings.TrimSpace(raw) == "" {
		return false
	}
	return Parse(raw, true)
}
