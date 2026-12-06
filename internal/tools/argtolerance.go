package tools

import (
	"fmt"
	"strconv"
	"strings"
)

func aliasedStringArg(args map[string]any, keys []string, fallback string, required bool, allowEmpty bool) (string, error) {
	primary := ""
	if len(keys) > 0 {
		primary = keys[0]
	}
	sawPresentKey := false
	for _, key := range keys {
		value, ok := args[key]
		if !ok || value == nil {
			continue
		}
		text, ok := value.(string)
		if !ok {
			return "", fmt.Errorf("%s must be a string", primary)
		}
		if text == "" {
			if !allowEmpty {
				return "", fmt.Errorf("%s must be a non-empty string", primary)
			}
			sawPresentKey = true
			continue
		}
		return text, nil
	}
	if sawPresentKey {
		return "", nil
	}
	if required {
		return "", fmt.Errorf("%s is required", primary)
	}
	return fallback, nil
}

func coerceStringSlice(value any) []string {
	switch v := value.(type) {
	case nil:
		return nil
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s := scalarOrLabelString(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		lines := strings.Split(strings.ReplaceAll(v, "\r\n", "\n"), "\n")
		out := make([]string, 0, len(lines))
		for _, line := range lines {
			if t := strings.TrimSpace(line); t != "" {
				out = append(out, t)
			}
		}
		return out
	default:
		if s := scalarOrLabelString(value); s != "" {
			return []string{s}
		}
		return nil
	}
}

func scalarOrLabelString(item any) string {
	switch v := item.(type) {
	case string:
		return strings.TrimSpace(v)
	case bool:
		return strconv.FormatBool(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case int:
		return strconv.Itoa(v)
	case map[string]any:
		for _, key := range []string{"label", "value", "text", "name", "title", "option"} {
			if s, ok := v[key].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}
