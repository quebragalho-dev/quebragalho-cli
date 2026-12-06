package secrets

import (
	"strings"
	"testing"
)

func TestAuditScannerCatchesGitLabAndTemporaryAWSKeys(t *testing.T) {
	cases := map[string]string{
		"gitlab_token":      "glpat-abcdefghijklmnop1234",
		"aws_access_key_id": "ASIAIOSFODNN7EXAMPLE",
	}
	for wantType, secret := range cases {
		findings := Scan("log line before " + secret + " and after")
		found := false
		for _, f := range findings {
			if f.Match == secret && f.Type == wantType {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: expected a finding for %q, got %#v", wantType, secret, findings)
		}
		if redacted, _ := Redact("token " + secret); strings.Contains(redacted, secret) {
			t.Errorf("%s: Redact left %q visible: %q", wantType, secret, redacted)
		}
	}
	if findings := Scan("log AKIAIOSFODNN7EXAMPLE end"); len(findings) == 0 {
		t.Errorf("expected a finding for AKIAIOSFODNN7EXAMPLE, got %#v", findings)
	}
}

func TestAuditScannerLeavesOrdinaryProseAlone(t *testing.T) {
	for _, clean := range []string{
		"updated the task-list yesterday",
		"sk-learn-machine-learning-model",
		"sk-abcdefghijklmnop",
	} {
		if redacted, findings := Redact(clean); len(findings) != 0 || redacted != clean {
			t.Errorf("over-redacted %q -> %q (findings=%#v)", clean, redacted, findings)
		}
	}
}
