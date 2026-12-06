package providerio

import (
	"net/http"
	"strings"
	"testing"
)

func TestRedactDoesNotMangleHelpText(t *testing.T) {
	for _, in := range []string{
		"Incorrect API key provided. Use Bearer authentication with your key.",
		"Send the token as a Bearer token in the Authorization header.",
	} {
		if got := Redact(in); got != in {
			t.Errorf("Redact mangled help text:\n in:  %q\n got: %q", in, got)
		}
	}
	got := Redact("Authorization: Bearer sk-proj-abcdef0123456789ABCDEF")
	if strings.Contains(got, "sk-proj-abcdef0123456789ABCDEF") {
		t.Errorf("Redact failed to scrub a real bearer token: %q", got)
	}
	if !strings.Contains(got, "[REDACTED]") {
		t.Errorf("expected [REDACTED] for a real token, got %q", got)
	}
	if got := Redact("key=topsecretvalue", "topsecretvalue"); strings.Contains(got, "topsecretvalue") {
		t.Errorf("explicit secret not redacted: %q", got)
	}
}

func TestClassifiedErrorCuratesAuthFailure(t *testing.T) {
	msg := ClassifiedError(http.StatusUnauthorized, "Incorrect API key provided: sk-bad. Visit https://platform.openai.com/account/api-keys", "sk-bad")
	if !strings.Contains(msg, "qg setup") || !strings.Contains(msg, "QG_API_KEY") || !strings.Contains(msg, "QUEBRAGALHO_API_KEY") {
		t.Errorf("401 message should point at setup/API key, got %q", msg)
	}
	if strings.Contains(msg, "auth openrouter") {
		t.Errorf("401 message must not point at the removed auth subcommands, got %q", msg)
	}
	if !strings.HasPrefix(msg, "auth error:") {
		t.Errorf("401 message should lead with 'auth error:', got %q", msg)
	}
	if strings.Contains(msg, "sk-bad") {
		t.Errorf("401 message leaked the key: %q", msg)
	}
	if got := ClassifiedError(http.StatusForbidden, "forbidden"); !strings.Contains(got, "qg setup") {
		t.Errorf("403 should also be curated, got %q", got)
	}
}

func TestClassifiedErrorModelNotAllowedIsNotAuth(t *testing.T) {
	realBody := `{"error":{"message":"model not allowed for this account","code":"model_not_allowed"}}`
	for _, message := range []string{realBody, "model not allowed for this account"} {
		got := ClassifiedError(http.StatusForbidden, message)
		if strings.Contains(got, "auth error:") {
			t.Errorf("403 model_not_allowed must not say auth error, got %q", got)
		}
		if !strings.HasPrefix(got, "provider request error:") {
			t.Errorf("403 model_not_allowed must stay a provider request error, got %q", got)
		}
		if !strings.Contains(got, "model not allowed") {
			t.Errorf("403 model_not_allowed must keep the upstream detail, got %q", got)
		}
	}
}
