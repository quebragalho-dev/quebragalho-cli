package secrets

import (
	"testing"
)

func TestScanDetectsNonHblJWTAndJWE(t *testing.T) {
	cases := []string{
		"eyJ0eXAiOiJKV1QifQ.eyJzdWIiOiIxIn0.c2lnbmF0dXJlMTIz",
		"eyJ0eXAiOiJKV1QifQ.cGF5bG9hZDEy.c2lnbmF0dXJlMTIz",
		"eyJ0eXAiOiJKV1QifQ.ZW5jcnlwdGVka2V5.aXZ2ZWN0b3IxMg.Y2lwaGVydGV4dDEy.dGFnMTIzNDU2Nzg",
	}
	for _, token := range cases {
		redacted, findings := Redact("auth=" + token)
		if len(findings) == 0 {
			t.Fatalf("expected jwt finding for %q, got none", token)
			continue
		}
		if findings[0].Type != "jwt" {
			t.Fatalf("expected jwt type for %q, got %#v", token, findings)
		}
		if redacted != "auth=[REDACTED:jwt]" {
			t.Fatalf("jwt incompletely redacted for %q: got %q", token, redacted)
		}
	}
}
