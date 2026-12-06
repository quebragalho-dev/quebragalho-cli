package redaction

import (
	"strings"
	"testing"
)

func fuzzPrintableSecret(data []byte) string {
	if len(data) == 0 {
		return "secret-value-1"
	}
	var b strings.Builder
	for i, c := range data {
		b.WriteByte('a' + c%26)
		b.WriteByte('0' + data[len(data)-1-i]%10)
		if b.Len() >= 48 {
			break
		}
	}
	return b.String()
}

func FuzzInvariantExactExtraSecretNeverSurvives(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4})
	f.Add([]byte{255, 254, 253})
	f.Fuzz(func(t *testing.T, data []byte) {
		secret := fuzzPrintableSecret(data)
		input := "prefix " + secret + " suffix"
		got := RedactString(input, Options{ExtraSecretValues: []string{secret}})
		if strings.Contains(got, secret) {
			t.Fatalf("exact extra secret survived redaction: secret=%q output=%q", secret, got)
		}
	})
}

func FuzzInvariantShapedSecretNeverSurvives(f *testing.F) {
	f.Add(byte(0), byte(1), byte(2))
	f.Fuzz(func(t *testing.T, a, b, c byte) {
		body := string(rune('a'+a%26)) + string(rune('0'+b%10)) + strings.Repeat(string(rune('a'+c%26)), 24)
		secret := "glpat-" + body
		input := "log " + secret + " end"
		got := RedactString(input, Options{})
		if strings.Contains(got, secret) {
			t.Fatalf("shaped secret survived redaction: secret=%q output=%q", secret, got)
		}
	})
}
