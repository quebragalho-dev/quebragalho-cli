package redaction

import (
	"strings"
	"testing"
)

func TestIsSensitiveKeyCamelCaseCompoundsProperty(t *testing.T) {
	sensitiveWords := [][]string{
		{"access", "token"},
		{"refresh", "token"},
		{"auth", "token"},
		{"session", "token"},
		{"csrf", "token"},
		{"vault", "token"},
		{"github", "token"},
		{"client", "secret"},
		{"db", "password"},
		{"stripe", "secret", "key"},
		{"smtp", "password"},
		{"service", "api", "key"},
		{"ssh", "private", "key"},
		{"aws", "credential"},
	}
	prefixes := []string{"", "service", "runtime", "backup", "tenant"}
	for _, base := range sensitiveWords {
		for _, prefix := range prefixes {
			words := append([]string{}, base...)
			if prefix != "" {
				words = append([]string{prefix}, words...)
			}
			key := camelCaseWords(words)
			if !IsSensitiveKey(key, Options{}) {
				t.Fatalf("%q normalized from %#v must be sensitive", key, words)
			}
		}
	}
}

func TestIsSensitiveKeyCamelCaseTokenCountsStayPublicProperty(t *testing.T) {
	publicWords := [][]string{
		{"max", "tokens"},
		{"prompt", "tokens"},
		{"completion", "tokens"},
		{"total", "tokens"},
		{"input", "tokens"},
		{"output", "tokens"},
		{"reasoning", "tokens"},
		{"token", "count"},
		{"token", "usage"},
		{"tokens", "used"},
	}
	for _, words := range publicWords {
		key := camelCaseWords(words)
		if IsSensitiveKey(key, Options{}) {
			t.Fatalf("token-count key %q normalized from %#v must not be sensitive", key, words)
		}
	}
}

func camelCaseWords(words []string) string {
	var out strings.Builder
	for index, word := range words {
		if index == 0 {
			out.WriteString(word)
			continue
		}
		out.WriteString(strings.ToUpper(word[:1]))
		out.WriteString(word[1:])
	}
	return out.String()
}
