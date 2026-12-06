package redaction

import (
	"strings"
	"testing"
)

func TestIsSensitiveKey_CompoundAndTokenCounts(t *testing.T) {
	o := Options{}
	sensitive := []string{
		"db_password", "smtp_password", "user_password",
		"session_secret", "webhook_secret", "stripe_secret_key", "client-secret",
		"auth_token", "csrf_token", "vault_token", "my_token", "xsrf-token",
		"ssh_private_key", "rsa_private_key",
		"backup_api_key", "my_apikey", "service_apikey",
		"db_passphrase", "aws_credential", "gcp_credentials",
	}
	for _, k := range sensitive {
		if !IsSensitiveKey(k, o) {
			t.Errorf("expected %q to be sensitive", k)
		}
	}
	notSensitive := []string{
		"max_tokens", "prompt_tokens", "completion_tokens", "total_tokens",
		"input_tokens", "output_tokens", "reasoning_tokens", "tokens",
		"token_count", "token_usage", "tokens_used",
		"primary_key", "public_key", "cache_key", "foreign_key", "sort_key",
		"idempotency_key", "key", "key_name", "api_version", "username", "message",
	}
	for _, k := range notSensitive {
		if IsSensitiveKey(k, o) {
			t.Errorf("expected %q to NOT be sensitive (false positive)", k)
		}
	}
}

func TestRedactString_CompoundKeyForms(t *testing.T) {
	o := Options{}
	cases := []struct{ in, secret string }{
		{"db_password=hunter2supersecret", "hunter2supersecret"},
		{`{"stripe_secret_key": "rk_live_plaintextvalue"}`, "rk_live_plaintextvalue"},
		{"GET /x?session_secret=plainsecretvalue HTTP/1.1", "plainsecretvalue"},
		{"auth_token='opaque-assigned-token-value'", "opaque-assigned-token-value"},
	}
	for _, c := range cases {
		out := RedactString(c.in, o)
		if strings.Contains(out, c.secret) {
			t.Errorf("RedactString(%q) leaked %q: got %q", c.in, c.secret, out)
		}
		if !strings.Contains(out, RedactedSecret) {
			t.Errorf("RedactString(%q) should contain %q: got %q", c.in, RedactedSecret, out)
		}
	}
	for _, c := range []string{"max_tokens: 4096", "prompt_tokens=128", "token_count: 50"} {
		if out := RedactString(c, o); out != c {
			t.Errorf("RedactString(%q) should be unchanged, got %q", c, out)
		}
	}
}

func TestRedactString_OverlappingExtraSecrets(t *testing.T) {
	opts := Options{
		ExtraSecretValues: []string{"secret", "secret_token"},
	}
	out := RedactString("my secret_token value", opts)
	if strings.Contains(out, "_token") {
		t.Fatalf("RedactString left partial fragment '_token': got %q", out)
	}
	if !strings.Contains(out, RedactedSecret) {
		t.Fatalf("expected RedactedSecret in output: got %q", out)
	}
}

func TestRedactString_AuthHeaderSchemes(t *testing.T) {
	o := Options{}
	cases := []struct{ in, secret string }{
		{"Authorization: Bearer opaquebearervalue1234567", "opaquebearervalue1234567"},
		{"Authorization: token opaquetokenvalue1234567", "opaquetokenvalue1234567"},
		{"Authorization: ApiKey opaqueapikeyvalue1234567", "opaqueapikeyvalue1234567"},
		{"Proxy-Authorization: Digest opaquedigestvalue1234", "opaquedigestvalue1234"},
	}
	for _, c := range cases {
		out := RedactString(c.in, o)
		if strings.Contains(out, c.secret) {
			t.Errorf("RedactString(%q) leaked %q: got %q", c.in, c.secret, out)
		}
	}
}

func TestRedactString_MultiPartAuthSchemes(t *testing.T) {
	o := Options{}
	cases := []struct {
		in      string
		leaked  []string
		keepsch string
	}{
		{
			in:      `Authorization: Digest username="alice", realm="api", nonce="abc123", uri="/x", response="deadbeefcafef00ddeadbeefcafef00d", qop=auth`,
			leaked:  []string{"deadbeefcafef00ddeadbeefcafef00d", `nonce="abc123"`, `username="alice"`},
			keepsch: "Digest",
		},
		{
			in:      `Authorization: AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20260618/us-east-1/s3/aws4_request, SignedHeaders=host;x-amz-date, Signature=fe5f80f77d5fa3beca038a248ff027d0445342fe2855ddc963176630326f1024`,
			leaked:  []string{"fe5f80f77d5fa3beca038a248ff027d0445342fe2855ddc963176630326f1024", "SignedHeaders=host;x-amz-date", "AKIAIOSFODNN7EXAMPLE"},
			keepsch: "AWS4-HMAC-SHA256",
		},
	}
	for _, c := range cases {
		out := RedactString(c.in, o)
		for _, secret := range c.leaked {
			if strings.Contains(out, secret) {
				t.Errorf("multi-part header leaked %q\n  in:  %s\n  out: %s", secret, c.in, out)
			}
		}
		if !strings.Contains(out, c.keepsch) {
			t.Errorf("scheme %q should remain visible, got: %s", c.keepsch, out)
		}
		if !strings.Contains(out, RedactedSecret) {
			t.Errorf("expected a redaction marker, got: %s", out)
		}
	}
}

func TestRedactString_PreservesFileLineColons(t *testing.T) {
	o := Options{}
	in := "    secret_test.go:12: token sk-proj-abcdefghijklmnopqrstuvwxyz"
	out := RedactString(in, o)
	if !strings.Contains(out, "secret_test.go:12:") {
		t.Errorf("file:line prefix mangled: %q", out)
	}
	if strings.Contains(out, "sk-proj-abcdefghijklmnopqrstuvwxyz") {
		t.Errorf("secret leaked: %q", out)
	}
	if !strings.Contains(out, RedactedSecret) {
		t.Errorf("expected the token to be redacted: %q", out)
	}
}

func TestRedactString_OpenAIKeyDigitFilterAndVendorPrefixes(t *testing.T) {
	o := Options{}
	for _, secret := range []string{
		"sk-test-secret1234567890",
		"sk-fw-1SENTINEL_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"sk-live-1SENTINELaaaaaaaaaa_bbbbbbbbbb-cccc",
	} {
		out := RedactString("approved with "+secret, o)
		if strings.Contains(out, secret) {
			t.Errorf("RedactString leaked %q: %q", secret, out)
		}
	}
	for _, secret := range []string{
		"sk-proj-abcdefghijklmnopqrstuvwxyz",
		"sk-svcacct-abcdefghijklmnopqrstuvwx",
		"sk-admin-abcdefghijklmnopqrstuvwxyz",
	} {
		out := RedactString("token="+secret, o)
		if strings.Contains(out, secret) {
			t.Errorf("alphabet-only known OpenAI form leaked %q: %q", secret, out)
		}
	}
	phrase := "sk-learn-machine-learning-model"
	out := RedactString("testing "+phrase+" in text", o)
	if !strings.Contains(out, phrase) {
		t.Fatalf("digit filter over-redacted kebab phrase: %q", out)
	}
}

func TestRedactString_LooseJWTForms(t *testing.T) {
	o := Options{}
	for _, token := range []string{
		"eyJhbGciOiJIUzI1NiJ9.U0VOVElORUxwYXlsb2Fk.SENTINELsignature123",
		"eyJhbGciOiJkaXIiLCJlbmMiOiJBMjU2R0NNIn0.SENTINELencryptedkey.SENTINELiv",
	} {
		out := RedactString("auth="+token, o)
		if strings.Contains(out, "eyJhbGci") {
			t.Errorf("RedactString leaked jwt material from %q: %q", token, out)
		}
	}
}

func TestRedactString_TrailingHyphenWithoutTailLeak(t *testing.T) {
	o := Options{}
	cases := []string{
		"xoxb-1234567890-abcdefghi-",
		"AIzaSyA1234567890abcdefghijklmnopqrstu-",
		"sk-proj-abcDEF123_ghiJKL456-mnoPQR789st-",
		"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.SflKxwRJSMeKKF2QT4fw-",
	}
	for _, secret := range cases {
		in := "secret is " + secret + " end"
		out := RedactString(in, o)
		if strings.Contains(out, secret) {
			t.Errorf("RedactString leaked trailing-hyphen secret %q: got %q", secret, out)
		}
		if strings.Contains(out, "-  end") || strings.Contains(out, "-] end") {
			t.Errorf("trailing hyphen leaked for %q: %q", secret, out)
		}
		want := "secret is " + RedactedSecret + " end"
		if out != want {
			t.Errorf("RedactString(%q) = %q, want %q", in, out, want)
		}
	}
}

func TestRedactString_CredentialWithAppendedSuffix(t *testing.T) {
	o := Options{}
	cases := []struct {
		secret string
		suffix string
	}{
		{"AKIAIOSFODNN7EXAMPLE", "EXTRA"},
		{"ghp_1234567890abcdefghijklmnopqrstuvwxyz", "_suffix"},
	}
	for _, tc := range cases {
		in := "token=" + tc.secret + tc.suffix + " end"
		out := RedactString(in, o)
		if strings.Contains(out, tc.secret) {
			t.Errorf("RedactString leaked credential %q: got %q", tc.secret, out)
		}
		if !strings.Contains(out, RedactedSecret) {
			t.Errorf("expected redaction marker for %q: got %q", in, out)
		}
	}
	in := "aws key AKIAIOSFODNN7EXAMPLEEXTRA tail"
	out := RedactString(in, o)
	if strings.Contains(out, "AKIAIOSFODNN7EXAMPLE") {
		t.Fatalf("appended-suffix AWS key leaked: %q", out)
	}
	want := "aws key " + RedactedSecret + "EXTRA tail"
	if out != want {
		t.Fatalf("RedactString(%q) = %q, want %q", in, out, want)
	}
}

func TestRedactValue_CompoundKeys(t *testing.T) {
	o := Options{}
	in := map[string]any{
		"db_password": "plainpw",
		"max_tokens":  4096,
		"nested":      map[string]any{"session_secret": "innersecretvalue"},
	}
	out, ok := RedactValue(in, o).(map[string]any)
	if !ok {
		t.Fatalf("expected map result, got %T", RedactValue(in, o))
	}
	if out["db_password"] != RedactedSecret {
		t.Errorf("db_password not redacted: %v", out["db_password"])
	}
	if out["max_tokens"] != int64(4096) {
		t.Errorf("max_tokens should be preserved as 4096, got %v (%T)", out["max_tokens"], out["max_tokens"])
	}
	inner := out["nested"].(map[string]any)
	if inner["session_secret"] != RedactedSecret {
		t.Errorf("nested session_secret not redacted: %v", inner["session_secret"])
	}
}

func TestNormalizeKey_CamelCaseBoundaries(t *testing.T) {
	tests := []struct{ in, want string }{
		{"accessToken", "access_token"},
		{"refreshToken", "refresh_token"},
		{"apiKey", "api_key"},
		{"access_token", "access_token"},
		{"APIKey", "apikey"},
		{"promptTokens", "prompt_tokens"},
		{"maxTokens", "max_tokens"},
		{"Authorization", "authorization"},
		{"x-api-key", "x_api_key"},
	}
	for _, tc := range tests {
		if got := normalizeKey(tc.in); got != tc.want {
			t.Errorf("normalizeKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestIsSensitiveKey_CamelCaseCredentials(t *testing.T) {
	o := Options{}
	sensitive := []string{
		"accessToken", "refreshToken", "apiKey",
		"clientSecret", "idToken", "sessionToken",
		"AccessToken", "refresh_token", "access_token",
	}
	for _, k := range sensitive {
		if !IsSensitiveKey(k, o) {
			t.Errorf("expected %q to be sensitive", k)
		}
	}
	notSensitive := []string{
		"promptTokens", "maxTokens", "completionTokens",
		"tokenCount", "prompt_tokens", "max_tokens",
		"authConfigured",
	}
	for _, k := range notSensitive {
		if IsSensitiveKey(k, o) {
			t.Errorf("expected %q to NOT be sensitive (false positive)", k)
		}
	}
}

func TestRedactValue_CamelCaseTokenLeak(t *testing.T) {
	const access = "leak-access-token-value"
	const refresh = "leak-refresh-token-value"
	const api = "leak-api-key-value"
	const snake = "leak-snake-access-token"
	in := map[string]any{
		"accessToken":  access,
		"refreshToken": refresh,
		"apiKey":       api,
		"access_token": snake,
		"promptTokens": 12,
	}
	out, ok := RedactValue(in, Options{}).(map[string]any)
	if !ok {
		t.Fatalf("expected map result, got %T", RedactValue(in, Options{}))
	}
	for _, key := range []string{"accessToken", "refreshToken", "apiKey", "access_token"} {
		if out[key] != RedactedSecret {
			t.Errorf("%s = %#v, want %s", key, out[key], RedactedSecret)
		}
	}
	if out["promptTokens"] != int64(12) {
		t.Errorf("promptTokens should stay numeric, got %#v", out["promptTokens"])
	}
}

func TestRedactString_CamelCaseJSONKeys(t *testing.T) {
	o := Options{}
	cases := []struct{ in, secret string }{
		{`{"accessToken":"leak-access-token-value"}`, "leak-access-token-value"},
		{`{"refreshToken":"leak-refresh-token-value"}`, "leak-refresh-token-value"},
		{`{"apiKey":"leak-api-key-value"}`, "leak-api-key-value"},
	}
	for _, c := range cases {
		out := RedactString(c.in, o)
		if strings.Contains(out, c.secret) {
			t.Errorf("RedactString(%q) leaked %q: got %q", c.in, c.secret, out)
		}
	}
	if out := RedactString(`{"promptTokens":12}`, o); out != `{"promptTokens":12}` {
		t.Errorf("promptTokens JSON should be unchanged, got %q", out)
	}
}
