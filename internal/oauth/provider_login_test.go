package oauth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testCodexBaseURL = "https://chatgpt.com/backend-api/codex"

func fakeIDToken(t *testing.T, claims map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	return header + "." + base64.RawURLEncoding.EncodeToString(payload) + ".sig"
}

func chatGPTClaims(account string) map[string]any {
	return map[string]any{
		"email":         "user@example.com",
		openAIAuthClaim: map[string]any{chatGPTAccountClaim: account},
	}
}

type providerTokenServer struct {
	*httptest.Server
	calls atomic.Int32
	mu    sync.Mutex
	form  url.Values
}

func newProviderTokenServer(t *testing.T, response map[string]any) *providerTokenServer {
	t.Helper()
	ts := &providerTokenServer{}
	ts.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ts.calls.Add(1)
		_ = r.ParseForm()
		ts.mu.Lock()
		ts.form = r.PostForm
		ts.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(response)
	}))
	t.Cleanup(ts.Close)
	return ts
}

func (ts *providerTokenServer) lastForm() url.Values {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.form
}

func presetManager(t *testing.T, env map[string]string, allowPresets bool) *Manager {
	t.Helper()
	store, err := NewStore(StoreOptions{FilePath: filepath.Join(t.TempDir(), "tok.json")})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	m, err := NewManager(ManagerOptions{Store: store, Env: env, AllowPresets: allowPresets})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	return m
}

type recordingListener struct {
	mu        sync.Mutex
	requested []string
	actual    string
}

func (r *recordingListener) listen(network, address string) (net.Listener, error) {
	listener, err := net.Listen(network, "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.requested = append(r.requested, address)
	r.actual = listener.Addr().String()
	r.mu.Unlock()
	return listener, nil
}

func (r *recordingListener) callback(t *testing.T, authURL string) {
	t.Helper()
	parsed, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("parse auth url: %v", err)
	}
	redirect, err := url.Parse(parsed.Query().Get("redirect_uri"))
	if err != nil {
		t.Fatalf("parse redirect_uri: %v", err)
	}
	r.mu.Lock()
	actual := r.actual
	r.mu.Unlock()
	values := url.Values{"code": {"code-1"}, "state": {parsed.Query().Get("state")}}
	resp, err := http.Get("http://" + actual + redirect.Path + "?" + values.Encode())
	if err != nil {
		t.Fatalf("callback request: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("callback answered %d", resp.StatusCode)
	}
}

func TestResolveConfigGeminiPreset(t *testing.T) {
	cfg, flow, err := NewRegistry().ResolveConfig("gemini", map[string]string{"QG_OAUTH_ALLOW_PRESETS": "1"})
	if err != nil {
		t.Fatalf("ResolveConfig(gemini): %v", err)
	}
	if cfg.ClientID != "681255809395-oo8ft2oprdrnp9e3aqf6av3hmdib135j.apps.googleusercontent.com" || cfg.ClientSecret != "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" {
		t.Fatalf("client = %q / %q, want the gemini-cli installed-app client", cfg.ClientID, cfg.ClientSecret)
	}
	if cfg.AuthorizationEndpoint != "https://accounts.google.com/o/oauth2/v2/auth" || cfg.TokenEndpoint != "https://oauth2.googleapis.com/token" {
		t.Fatalf("endpoints = %q %q", cfg.AuthorizationEndpoint, cfg.TokenEndpoint)
	}
	wantScopes := "https://www.googleapis.com/auth/cloud-platform https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/userinfo.profile"
	if strings.Join(cfg.Scopes, " ") != wantScopes {
		t.Fatalf("scopes = %v", cfg.Scopes)
	}
	if flow != FlowLoopback {
		t.Fatalf("flow = %q, want loopback", flow)
	}
	if cfg.ExtraAuthParams["access_type"] != "offline" || cfg.ExtraAuthParams["prompt"] != "consent" {
		t.Fatalf("extra params = %v", cfg.ExtraAuthParams)
	}
	if cfg.Redirect != (LoopbackRedirect{Host: "127.0.0.1", Path: "/oauth2callback"}) {
		t.Fatalf("redirect = %+v, want 127.0.0.1 on any port", cfg.Redirect)
	}
	if _, _, err := NewRegistry().ResolveConfig("gemini", map[string]string{}); err == nil || !strings.Contains(err.Error(), "QG_OAUTH_ALLOW_PRESETS") {
		t.Fatalf("gemini without opt-in err = %v, want the preset opt-in hint", err)
	}
}

func TestResolveConfigChatGPTPresetCarriesCodexRedirectAndParams(t *testing.T) {
	cfg, _, err := NewRegistry().ResolveConfig("chatgpt", map[string]string{"QG_OAUTH_ALLOW_PRESETS": "1"})
	if err != nil {
		t.Fatalf("ResolveConfig(chatgpt): %v", err)
	}
	if cfg.Redirect != (LoopbackRedirect{Host: "localhost", Port: 1455, Path: "/auth/callback"}) {
		t.Fatalf("redirect = %+v", cfg.Redirect)
	}
	want := map[string]string{"id_token_add_organizations": "true", "codex_cli_simplified_flow": "true", "originator": "codex_cli_rs"}
	for key, value := range want {
		if cfg.ExtraAuthParams[key] != value {
			t.Fatalf("extra params = %v, want %v", cfg.ExtraAuthParams, want)
		}
	}
	cfg.ExtraAuthParams["originator"] = "mutated"
	again, _, _ := NewRegistry().ResolveConfig("chatgpt", map[string]string{"QG_OAUTH_ALLOW_PRESETS": "1"})
	if again.ExtraAuthParams["originator"] != "codex_cli_rs" {
		t.Fatal("ResolveConfig aliased the preset's extra params")
	}
}

func TestLoginBoundChatGPTUsesCodexRedirectAndStoresAccount(t *testing.T) {
	ts := newProviderTokenServer(t, map[string]any{
		"access_token":  "at-chatgpt",
		"refresh_token": "rt-chatgpt",
		"token_type":    "Bearer",
		"expires_in":    3600,
		"id_token":      fakeIDToken(t, chatGPTClaims("acct-123")),
	})
	m := presetManager(t, map[string]string{"QG_OAUTH_CHATGPT_TOKEN_URL": ts.URL + "/token"}, true)
	listener := &recordingListener{}
	m.listen = listener.listen

	var authQuery url.Values
	token, err := m.LoginBound(context.Background(), "chatgpt", testCodexBaseURL, func(authURL string) error {
		parsed, err := url.Parse(authURL)
		if err != nil {
			return err
		}
		if parsed.Host != "auth.openai.com" || parsed.Path != "/oauth/authorize" {
			t.Errorf("authorize URL = %s", authURL)
		}
		authQuery = parsed.Query()
		listener.callback(t, authURL)
		return nil
	})
	if err != nil {
		t.Fatalf("LoginBound: %v", err)
	}
	if got := strings.Join(listener.requested, ","); got != "127.0.0.1:1455" {
		t.Fatalf("listener bound %q, want the fixed Codex port 127.0.0.1:1455", got)
	}
	if got := authQuery.Get("redirect_uri"); got != "http://localhost:1455/auth/callback" {
		t.Fatalf("redirect_uri = %q, want http://localhost:1455/auth/callback", got)
	}
	for key, value := range map[string]string{
		"client_id":                  "app_EMoamEEZ73f0CkXaXp7hrann",
		"id_token_add_organizations": "true",
		"codex_cli_simplified_flow":  "true",
		"originator":                 "codex_cli_rs",
		"code_challenge_method":      "S256",
		"response_type":              "code",
	} {
		if got := authQuery.Get(key); got != value {
			t.Fatalf("authorize %s = %q, want %q", key, got, value)
		}
	}
	if !strings.Contains(authQuery.Get("scope"), "offline_access") {
		t.Fatalf("scope = %q, want offline_access for refresh", authQuery.Get("scope"))
	}
	if form := ts.lastForm(); form.Get("redirect_uri") != "http://localhost:1455/auth/callback" || form.Get("code") != "code-1" {
		t.Fatalf("token exchange form = %v", form)
	}
	if token.AccessToken != "at-chatgpt" || token.Account != "acct-123" {
		t.Fatalf("token = %+v, want the access token and ChatGPT account id", token)
	}
	want := Binding{BaseURL: testCodexBaseURL, ClientID: "app_EMoamEEZ73f0CkXaXp7hrann", TokenEndpoint: ts.URL + "/token"}
	if token.Binding == nil || *token.Binding != want {
		t.Fatalf("binding = %+v, want %+v", token.Binding, want)
	}
	if _, ok, _ := m.store.Load(ProviderKey("chatgpt-work")); ok {
		t.Fatal("LoginBound must not save; the caller saves under the profile name")
	}
	if err := m.Save("chatgpt-work", token); err != nil {
		t.Fatalf("Save: %v", err)
	}
	header, value, ok, err := m.BoundResolver(ProviderKey("chatgpt-work"), testCodexBaseURL)(context.Background(), false)
	if err != nil || !ok || header != "Authorization" || value != "Bearer at-chatgpt" {
		t.Fatalf("BoundResolver = (%q, %q, %v, %v)", header, value, ok, err)
	}
}

func TestLoginBoundGeminiUsesLoopbackOnAnyPortWithOfflineAccess(t *testing.T) {
	ts := newProviderTokenServer(t, map[string]any{
		"access_token":  "ya29.gemini",
		"refresh_token": "1//gemini-refresh",
		"token_type":    "Bearer",
		"expires_in":    3599,
	})
	m := presetManager(t, map[string]string{"QG_OAUTH_GEMINI_TOKEN_URL": ts.URL + "/token"}, true)
	listener := &recordingListener{}
	m.listen = listener.listen

	var authQuery url.Values
	token, err := m.LoginBound(context.Background(), "gemini", "https://cloudcode-pa.googleapis.com", func(authURL string) error {
		parsed, _ := url.Parse(authURL)
		authQuery = parsed.Query()
		listener.callback(t, authURL)
		return nil
	})
	if err != nil {
		t.Fatalf("LoginBound: %v", err)
	}
	if got := strings.Join(listener.requested, ","); got != "127.0.0.1:0" {
		t.Fatalf("listener bound %q, want any 127.0.0.1 port", got)
	}
	_, port, _ := net.SplitHostPort(listener.actual)
	if got, want := authQuery.Get("redirect_uri"), "http://127.0.0.1:"+port+"/oauth2callback"; got != want {
		t.Fatalf("redirect_uri = %q, want %q", got, want)
	}
	if authQuery.Get("access_type") != "offline" || authQuery.Get("prompt") != "consent" {
		t.Fatalf("authorize params = %v, want offline access with consent", authQuery)
	}
	if form := ts.lastForm(); form.Get("client_secret") != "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" {
		t.Fatalf("token exchange must send the installed-app client secret, form = %v", form)
	}
	if token.Binding == nil || token.Binding.BaseURL != "https://cloudcode-pa.googleapis.com" || token.Binding.ClientSecret == "" {
		t.Fatalf("binding = %+v, want Code Assist base URL and the client secret for refresh", token.Binding)
	}
	if token.Account != "" {
		t.Fatalf("account = %q, want empty for a non-ChatGPT login", token.Account)
	}
}

func TestLoginBoundNeedsPresetOptIn(t *testing.T) {
	m := presetManager(t, map[string]string{}, false)
	opened := false
	_, err := m.LoginBound(context.Background(), "chatgpt", testCodexBaseURL, func(string) error { opened = true; return nil })
	if err == nil || !strings.Contains(err.Error(), "QG_OAUTH_ALLOW_PRESETS") {
		t.Fatalf("err = %v, want the preset opt-in hint", err)
	}
	if opened {
		t.Fatal("browser opened without the preset opt-in")
	}
}

func TestLoginBoundRejectsInvalidBaseURLBeforeOpening(t *testing.T) {
	m := presetManager(t, map[string]string{}, true)
	listener := &recordingListener{}
	m.listen = listener.listen
	for _, baseURL := range []string{"", "  ", "http://chatgpt.example.com/codex", "chatgpt.com/backend-api/codex"} {
		opened := false
		if _, err := m.LoginBound(context.Background(), "chatgpt", baseURL, func(string) error { opened = true; return nil }); err == nil {
			t.Fatalf("LoginBound(%q) succeeded, want a base URL error", baseURL)
		}
		if opened {
			t.Fatalf("browser opened for invalid base URL %q", baseURL)
		}
	}
	if len(listener.requested) != 0 {
		t.Fatalf("listener started for invalid base URLs: %v", listener.requested)
	}
}

func TestLoginLoopbackFixedPortInUseNamesThePort(t *testing.T) {
	m := presetManager(t, map[string]string{}, true)
	m.listen = func(string, string) (net.Listener, error) { return nil, errors.New("address already in use") }
	opened := false
	_, err := m.LoginBound(context.Background(), "chatgpt", testCodexBaseURL, func(string) error { opened = true; return nil })
	if err == nil || !strings.Contains(err.Error(), "127.0.0.1:1455") {
		t.Fatalf("err = %v, want it to name the busy callback port", err)
	}
	if opened {
		t.Fatal("browser opened although the callback port was unavailable")
	}
}

func TestLoginLoopbackRefusesNonLoopbackRedirectHost(t *testing.T) {
	cfg := Config{
		ClientID:              "c",
		AuthorizationEndpoint: "https://idp.example.com/authorize",
		TokenEndpoint:         "https://idp.example.com/token",
		Redirect:              LoopbackRedirect{Host: "evil.example", Path: "/cb"},
	}
	opened := false
	if _, err := LoginLoopback(context.Background(), nil, cfg, func(string) error { opened = true; return nil }, nil); err == nil {
		t.Fatal("a non-loopback redirect host must be refused")
	}
	if opened {
		t.Fatal("browser opened for a non-loopback redirect")
	}
}

func TestRefreshKeepsBindingAndUpdatesChatGPTAccount(t *testing.T) {
	cases := []struct {
		name     string
		response map[string]any
		want     string
	}{
		{"new id token", map[string]any{"access_token": "at-new", "expires_in": 3600, "id_token": fakeIDToken(t, chatGPTClaims("acct-new"))}, "acct-new"},
		{"no id token", map[string]any{"access_token": "at-new", "expires_in": 3600}, "acct-old"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := newProviderTokenServer(t, tc.response)
			m := presetManager(t, map[string]string{}, false)
			key := ProviderKey("chatgpt")
			binding := &Binding{BaseURL: testCodexBaseURL, ClientID: "app_EMoamEEZ73f0CkXaXp7hrann", TokenEndpoint: ts.URL + "/token"}
			seed := Token{
				AccessToken:  "at-old",
				RefreshToken: "rt-old",
				ExpiresAt:    time.Now().Add(-time.Minute),
				Account:      "acct-old",
				IDToken:      fakeIDToken(t, chatGPTClaims("acct-old")),
				Binding:      binding,
			}
			if err := m.store.Save(key, seed); err != nil {
				t.Fatalf("seed: %v", err)
			}
			access, err := m.GetFreshFor(context.Background(), key, testCodexBaseURL)
			if err != nil || access != "at-new" {
				t.Fatalf("GetFreshFor = (%q, %v), want the refreshed token", access, err)
			}
			stored, _, _ := m.store.Load(key)
			if stored.Account != tc.want {
				t.Fatalf("stored account = %q, want %q", stored.Account, tc.want)
			}
			if stored.Binding == nil || *stored.Binding != *binding || stored.RefreshToken != "rt-old" {
				t.Fatalf("refresh dropped the binding or refresh token: %+v", stored)
			}
			if form := ts.lastForm(); form.Get("grant_type") != "refresh_token" || form.Get("client_id") != binding.ClientID {
				t.Fatalf("refresh form = %v", form)
			}
		})
	}
}

func TestBoundResolverForcesRefreshOnlyWithinBinding(t *testing.T) {
	ts := newProviderTokenServer(t, map[string]any{"access_token": "at-forced", "expires_in": 3600})
	m := presetManager(t, map[string]string{}, false)
	key := ProviderKey("gemini-work")
	seed := Token{
		AccessToken:  "at-valid",
		RefreshToken: "rt",
		ExpiresAt:    time.Now().Add(time.Hour),
		Binding:      &Binding{BaseURL: "https://cloudcode-pa.googleapis.com", ClientID: "client", ClientSecret: "secret", TokenEndpoint: ts.URL + "/token"},
	}
	if err := m.store.Save(key, seed); err != nil {
		t.Fatalf("seed: %v", err)
	}
	resolve := m.BoundResolver(key, "https://cloudcode-pa.googleapis.com/")
	if _, value, _, err := resolve(context.Background(), false); err != nil || value != "Bearer at-valid" || ts.calls.Load() != 0 {
		t.Fatalf("unforced = (%q, %v) after %d token calls, want the stored token without refresh", value, err, ts.calls.Load())
	}
	if _, value, _, err := resolve(context.Background(), true); err != nil || value != "Bearer at-forced" || ts.calls.Load() != 1 {
		t.Fatalf("forced = (%q, %v) after %d token calls, want one refresh", value, err, ts.calls.Load())
	}
	if form := ts.lastForm(); form.Get("client_secret") != "secret" {
		t.Fatalf("refresh must send the bound client secret, form = %v", form)
	}
	other := m.BoundResolver(key, "https://attacker.example")
	for _, force := range []bool{false, true} {
		if _, _, ok, err := other(context.Background(), force); ok || !errors.Is(err, ErrBindingMismatch) {
			t.Fatalf("force=%v on another URL = (%v, %v), want ErrBindingMismatch", force, ok, err)
		}
	}
	if ts.calls.Load() != 1 {
		t.Fatalf("token endpoint hit %d times, want no refresh for a mismatched URL", ts.calls.Load())
	}
	if _, _, ok, err := m.BoundResolver(ProviderKey("missing"), "https://cloudcode-pa.googleapis.com")(context.Background(), false); ok || !errors.Is(err, ErrNoToken) {
		t.Fatalf("missing login = (%v, %v), want ErrNoToken", ok, err)
	}
}

func TestChatGPTAccountIDReadsNamespacedClaim(t *testing.T) {
	padded := strings.Split(fakeIDToken(t, chatGPTClaims("acct-pad")), ".")
	padded[1] += "=="
	cases := map[string]string{
		fakeIDToken(t, chatGPTClaims("  acct-1 ")):                                "acct-1",
		strings.Join(padded, "."):                                                 "acct-pad",
		fakeIDToken(t, map[string]any{chatGPTAccountClaim: "top-level-only"}):     "",
		fakeIDToken(t, map[string]any{openAIAuthClaim: map[string]any{"x": "y"}}): "",
		fakeIDToken(t, map[string]any{openAIAuthClaim: "not-an-object"}):          "",
		"":          "",
		"not-a-jwt": "",
		"a.%%%.c":   "",
		"a." + base64.RawURLEncoding.EncodeToString([]byte("not json")) + ".c": "",
	}
	for idToken, want := range cases {
		if got := chatGPTAccountID(idToken); got != want {
			t.Fatalf("chatGPTAccountID(%q) = %q, want %q", idToken, got, want)
		}
	}
}
