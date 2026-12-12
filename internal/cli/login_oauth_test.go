package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/oauth"
)

func oauthTestEnv(t *testing.T) *httptest.Server {
	t.Helper()
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-1", "refresh_token": "rt-1", "token_type": "Bearer", "expires_in": 3600})
	}))
	t.Cleanup(idp.Close)
	tokens := filepath.Join(t.TempDir(), "oauth-tokens.json")
	t.Setenv("QG_OAUTH_STORAGE", "file")
	t.Setenv("QG_OAUTH_TOKENS_PATH", tokens)
	t.Setenv("QG_OAUTH_MY_GW_CLIENT_ID", "client-1")
	t.Setenv("QG_OAUTH_MY_GW_AUTHORIZE_URL", "https://idp.example.com/authorize")
	t.Setenv("QG_OAUTH_MY_GW_TOKEN_URL", idp.URL+"/token")
	return idp
}

func approvingBrowser(t *testing.T, opened *string) func(context.Context, string) error {
	return func(_ context.Context, authURL string) error {
		*opened = authURL
		parsed, err := url.Parse(authURL)
		if err != nil {
			return err
		}
		query := parsed.Query()
		resp, err := http.Get(query.Get("redirect_uri") + "?" + url.Values{"code": {"code-1"}, "state": {query.Get("state")}}.Encode())
		if err != nil {
			return err
		}
		return resp.Body.Close()
	}
}

func storedOAuthToken(t *testing.T, name string) (oauth.Token, bool) {
	t.Helper()
	store, err := oauth.NewStore(oauth.StoreOptions{})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	token, ok, err := store.Load(oauth.ProviderKey(name))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return token, ok
}

func TestLoginOAuthValidatesTokenAndSavesKeylessProfile(t *testing.T) {
	idp := oauthTestEnv(t)
	deps, configPath := loginTestDeps(t, strings.NewReader(""))
	var opened, validatedBase, validatedToken string
	deps.openBrowser = approvingBrowser(t, &opened)
	deps.validateEndpointKey = func(_ context.Context, baseURL, key string) error {
		validatedBase, validatedToken = baseURL, key
		return nil
	}

	var stdout, stderr bytes.Buffer
	code := runWithDeps([]string{"login", "--oauth", "my-gw", "--base-url", "https://gw.example.com/v1", "--model", "m1"}, &stdout, &stderr, deps)
	if code != exitSuccess {
		t.Fatalf("exit = %d, want %d: %s", code, exitSuccess, stderr.String())
	}
	if !strings.HasPrefix(opened, "https://idp.example.com/authorize?") || !strings.Contains(stdout.String(), opened) {
		t.Fatalf("authorization URL not opened and printed: opened=%q stdout=%q", opened, stdout.String())
	}
	if validatedBase != "https://gw.example.com/v1" || validatedToken != "at-1" {
		t.Fatalf("endpoint validated (%q, %q), want the base URL with the OAuth access token", validatedBase, validatedToken)
	}
	token, ok := storedOAuthToken(t, "my-gw")
	if !ok || token.AccessToken != "at-1" || token.RefreshToken != "rt-1" {
		t.Fatalf("stored token = (%+v, %v)", token, ok)
	}
	wantBinding := oauth.Binding{BaseURL: "https://gw.example.com/v1", ClientID: "client-1", TokenEndpoint: idp.URL + "/token"}
	if token.Binding == nil || *token.Binding != wantBinding {
		t.Fatalf("stored binding = %+v, want %+v", token.Binding, wantBinding)
	}

	cfg := readLoginConfig(t, configPath)
	if cfg.ActiveProvider != "my-gw" || len(cfg.Providers) != 1 {
		t.Fatalf("active=%q providers=%#v", cfg.ActiveProvider, cfg.Providers)
	}
	p := cfg.Providers[0]
	if p.BaseURL != "https://gw.example.com/v1" || p.Model != "m1" || p.APIKey != "" || p.APIKeyStored {
		t.Fatalf("profile = %#v, want keyless custom endpoint", p)
	}
	if p.APIKeyEnv != "" {
		t.Fatalf("profile APIKeyEnv = %q: a catalog default here would make the profile read the shared QG_API_KEY and send it to this endpoint", p.APIKeyEnv)
	}
	if strings.Contains(stdout.String()+stderr.String(), "at-1") || strings.Contains(stdout.String()+stderr.String(), "rt-1") {
		t.Fatal("output echoed a token")
	}
}

func TestLoginOAuthRejectedTokenSavesNothing(t *testing.T) {
	oauthTestEnv(t)
	deps, configPath := loginTestDeps(t, strings.NewReader(""))
	var opened string
	deps.openBrowser = approvingBrowser(t, &opened)
	deps.validateEndpointKey = func(_ context.Context, _, key string) error {
		return errors.New("gateway rejected Bearer " + key)
	}

	var stdout, stderr bytes.Buffer
	code := runWithDeps([]string{"login", "--oauth", "my-gw", "--base-url", "https://gw.example.com/v1"}, &stdout, &stderr, deps)
	if code != exitProvider {
		t.Fatalf("exit = %d, want %d: %s", code, exitProvider, stderr.String())
	}
	if strings.Contains(stderr.String(), "at-1") {
		t.Fatalf("stderr leaked the access token: %q", stderr.String())
	}
	if _, ok := storedOAuthToken(t, "my-gw"); ok {
		t.Fatal("a token the endpoint rejected was persisted")
	}
	if data, err := os.ReadFile(configPath); err == nil && strings.Contains(string(data), "my-gw") {
		t.Fatalf("a profile was written for a rejected login: %s", data)
	}
}

func TestLoginOAuthUnconfiguredProviderNamesTheEnvVar(t *testing.T) {
	oauthTestEnv(t)
	deps, _ := loginTestDeps(t, strings.NewReader(""))
	deps.openBrowser = func(context.Context, string) error {
		t.Fatal("browser opened for an unconfigured provider")
		return nil
	}

	var stdout, stderr bytes.Buffer
	code := runWithDeps([]string{"login", "--oauth", "other", "--base-url", "https://gw.example.com/v1"}, &stdout, &stderr, deps)
	if code != exitProvider || !strings.Contains(stderr.String(), "QG_OAUTH_OTHER_CLIENT_ID") {
		t.Fatalf("exit=%d stderr=%q, want a hint naming QG_OAUTH_OTHER_CLIENT_ID", code, stderr.String())
	}
}

func TestLoginOAuthArgValidation(t *testing.T) {
	const gw = "https://gw.example.com/v1"
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"needs a base-url", []string{"--oauth", "my-gw"}, "--oauth requires --base-url"},
		{"conflicts with --name", []string{"--oauth", "my-gw", "--base-url", gw, "--name", "x"}, "--oauth already names the profile"},
		{"conflicts with --api-key", []string{"--oauth", "my-gw", "--base-url", gw, "--api-key", "k"}, "mutually exclusive"},
		{"conflicts with --device", []string{"--oauth", "my-gw", "--base-url", gw, "--device"}, "mutually exclusive"},
		{"cannot reuse the qg name", []string{"--oauth", "qg", "--base-url", gw}, "reserved"},
		{"invalid provider name", []string{"--oauth", "a b", "--base-url", gw}, "invalid"},
		{"remote cleartext http", []string{"--oauth", "my-gw", "--base-url", "http://gw.example.com/v1"}, "https"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseLoginArgs(tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
	if _, err := parseLoginArgs([]string{"--oauth", "my-gw", "--base-url", gw, "--no-browser"}); err != nil {
		t.Fatalf("--no-browser with --oauth rejected: %v", err)
	}
}

func TestProviderOAuthResolvesFreshTokenForKeylessProfile(t *testing.T) {
	oauthTestEnv(t)
	deps, _ := loginTestDeps(t, strings.NewReader(""))
	deps.now = time.Now
	manager, err := newAuthManager(deps)
	if err != nil {
		t.Fatalf("newAuthManager: %v", err)
	}
	if err := manager.Save("my-gw", oauth.Token{AccessToken: "at-live", RefreshToken: "rt", ExpiresAt: time.Now().Add(time.Hour), Binding: &oauth.Binding{BaseURL: "https://gw.example.com/v1", ClientID: "client-1", TokenEndpoint: "https://idp.example.com/token"}}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	token, err := oauthCredential(t, config.ProviderProfile{Name: "my-gw", CatalogID: "qg", BaseURL: "https://gw.example.com/v1"}, deps)
	if err != nil || token != "at-live" {
		t.Fatalf("OAuth credential = (%q, %v), want at-live", token, err)
	}
}

func TestProviderOAuthLeavesOtherProfilesAlone(t *testing.T) {
	oauthTestEnv(t)
	deps, _ := loginTestDeps(t, strings.NewReader(""))
	deps.now = time.Now
	manager, err := newAuthManager(deps)
	if err != nil {
		t.Fatalf("newAuthManager: %v", err)
	}
	if err := manager.Save("my-gw", oauth.Token{AccessToken: "at-live", ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	withKey := config.ProviderProfile{Name: "my-gw", CatalogID: "qg", APIKey: "explicit"}
	if login, err := resolveProviderOAuth(withKey, deps); err != nil || login != nil {
		t.Fatalf("a profile with its own key = (%+v, %v), want no OAuth login", login, err)
	}
	noLogin := config.ProviderProfile{Name: "never-logged-in", CatalogID: "qg"}
	if login, err := resolveProviderOAuth(noLogin, deps); err != nil || login != nil {
		t.Fatalf("a profile without a login = (%+v, %v), want no OAuth login", login, err)
	}
}

func TestProviderOAuthExpiredWithFailedRefreshAsksForRelogin(t *testing.T) {
	idp := oauthTestEnv(t)
	idp.Close()
	deps, _ := loginTestDeps(t, strings.NewReader(""))
	deps.now = time.Now
	manager, err := newAuthManager(deps)
	if err != nil {
		t.Fatalf("newAuthManager: %v", err)
	}
	if err := manager.Save("my-gw", oauth.Token{AccessToken: "at-old", RefreshToken: "rt", ExpiresAt: time.Now().Add(-time.Hour), Binding: &oauth.Binding{BaseURL: "https://gw.example.com/v1", ClientID: "client-1", TokenEndpoint: idp.URL + "/token"}}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	token, err := oauthCredential(t, config.ProviderProfile{Name: "my-gw", CatalogID: "qg", BaseURL: "https://gw.example.com/v1"}, deps)
	if err == nil || !strings.Contains(err.Error(), "qg login --oauth my-gw") {
		t.Fatalf("err = %v, want a relogin hint", err)
	}
	if token != "" || strings.Contains(err.Error(), "at-old") {
		t.Fatalf("expired token leaked (token=%q, err=%v)", token, err)
	}
}

func TestLoginOAuthNoBrowserPrintsTheLinkWithoutOpeningIt(t *testing.T) {
	oauthTestEnv(t)
	deps, _ := loginTestDeps(t, strings.NewReader(""))
	deps.validateEndpointKey = func(context.Context, string, string) error { return nil }
	deps.openBrowser = func(context.Context, string) error {
		t.Error("browser opened despite --no-browser")
		return nil
	}

	var stdout, stderr syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- runWithDeps([]string{"login", "--oauth", "my-gw", "--base-url", "https://gw.example.com/v1", "--no-browser"}, &stdout, &stderr, deps)
	}()

	var authURL string
	deadline := time.Now().Add(10 * time.Second)
	for authURL == "" && time.Now().Before(deadline) {
		for _, line := range strings.Split(stdout.String(), "\n") {
			if line = strings.TrimSpace(line); strings.HasPrefix(line, "https://idp.example.com/authorize?") {
				authURL = line
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if authURL == "" {
		t.Fatalf("the authorization URL was never printed: stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	parsed, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	resp, err := http.Get(query.Get("redirect_uri") + "?" + url.Values{"code": {"code-1"}, "state": {query.Get("state")}}.Encode())
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	select {
	case code := <-done:
		if code != exitSuccess {
			t.Fatalf("exit = %d, want %d: %s", code, exitSuccess, stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("login did not finish after the callback")
	}
	if token, ok := storedOAuthToken(t, "my-gw"); !ok || token.AccessToken != "at-1" {
		t.Fatalf("stored token = (%+v, %v), want the login to complete from the manual callback", token, ok)
	}
}
