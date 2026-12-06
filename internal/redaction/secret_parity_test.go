package redaction_test

import (
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
	"github.com/quebragalho-dev/quebragalho-cli/internal/secrets"
)

func TestAuditSecretsRedactionParity(t *testing.T) {
	mustCatch := []string{
		"glpat-abcdefghijklmnop1234",
		"AKIAIOSFODNN7EXAMPLE",
		"ASIAIOSFODNN7EXAMPLE",
		"sk-proj-abcdefghijklmnopqrstuvwx",
		"sk-abcdefghijklmnopqrstuvwxyz012345",
	}
	for _, secret := range mustCatch {
		text := "log " + secret + " end"
		if findings := secrets.Scan(text); len(findings) == 0 {
			t.Errorf("secrets.Scan missed %q", secret)
		}
		if got := redaction.RedactString(text, redaction.Options{}); strings.Contains(got, secret) {
			t.Errorf("redaction.RedactString missed %q: %q", secret, got)
		}
	}
	mustKeep := []string{
		"updated the task-list yesterday",
		"sk-learn-machine-learning-model",
	}
	for _, clean := range mustKeep {
		if findings := secrets.Scan(clean); len(findings) != 0 {
			t.Errorf("secrets.Scan over-redacted %q: %#v", clean, findings)
		}
		if got := redaction.RedactString(clean, redaction.Options{}); got != clean {
			t.Errorf("redaction.RedactString over-redacted %q: %q", clean, got)
		}
	}
}
