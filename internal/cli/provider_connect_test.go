package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/oauth"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providerconnect"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

type connectValidation struct {
	mu       sync.Mutex
	profiles []config.ProviderProfile
}

func (v *connectValidation) validate(_ context.Context, profile config.ProviderProfile) ([]string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.profiles = append(v.profiles, profile)
	return []string{"listed-model"}, nil
}

func connectTestDeps(t *testing.T, stdin string) (appDeps, *connectValidation) {
	t.Helper()
	isolateCLIUserState(t)
	t.Setenv("QG_OAUTH_STORAGE", "")
	t.Setenv("QG_OAUTH_TOKENS_PATH", filepath.Join(t.TempDir(), "oauth-tokens.json"))
	validation := &connectValidation{}
	workspace := t.TempDir()
	return appDeps{
		getwd:               func() (string, error) { return workspace, nil },
		stdin:               strings.NewReader(stdin),
		userConfigPath:      config.DefaultUserConfigPath,
		validateProviderKey: validation.validate,
		openBrowser: func(context.Context, string) error {
			t.Fatal("the browser was opened")
			return nil
		},
	}, validation
}

func connectConfig(t *testing.T) config.FileConfig {
	t.Helper()
	path, err := config.DefaultUserConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	return readLoginConfig(t, path)
}

func TestProvidersConnectAccountLoginWithoutATerminalNeedsAcceptRisk(t *testing.T) {
	for _, args := range [][]string{{"chatgpt"}, {"google", "--oauth"}} {
		t.Run(args[0], func(t *testing.T) {
			deps, _ := connectTestDeps(t, "")
			var stdout, stderr bytes.Buffer
			code := runWithDeps(append([]string{"providers", "connect"}, args...), &stdout, &stderr, deps)
			if code != exitUsage {
				t.Fatalf("exit = %d, want %d: %s", code, exitUsage, stderr.String())
			}
			if !strings.Contains(stdout.String(), providerconnect.RiskNotice) {
				t.Fatalf("stdout = %q, want the risk notice before refusing", stdout.String())
			}
			if !strings.Contains(stderr.String(), "--accept-risk") {
				t.Fatalf("stderr = %q, want it to ask for --accept-risk", stderr.String())
			}
			path, _ := config.DefaultUserConfigPath()
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("a config was written without accepting the risk (stat err %v)", err)
			}
		})
	}
}

func TestProvidersConnectFallsBackToAnAPIKeyWhenAccountLoginIsUnavailable(t *testing.T) {
	deps, validation := connectTestDeps(t, "sk-ant-secret-value\n")
	var stdout, stderr bytes.Buffer
	code := runWithDeps([]string{"providers", "connect", "anthropic", "--oauth"}, &stdout, &stderr, deps)
	if code != exitSuccess {
		t.Fatalf("exit = %d: %s", code, stderr.String())
	}
	descriptor, _ := providercatalog.Get("anthropic")
	want := "Login com a conta indisponível para Anthropic: " + strings.TrimSuffix(descriptor.OAuthUnavailable, ".") + ". Usando chave de API."
	if !strings.Contains(stdout.String(), want) {
		t.Fatalf("stdout = %q, want the fallback explanation %q", stdout.String(), want)
	}
	if strings.Contains(stdout.String()+stderr.String(), "sk-ant-secret-value") {
		t.Fatal("the key was echoed")
	}
	if len(validation.profiles) != 1 || validation.profiles[0].APIKey != "sk-ant-secret-value" || validation.profiles[0].ProviderKind != config.ProviderKindAnthropic {
		t.Fatalf("validated = %+v, want the pasted key checked against Anthropic", validation.profiles)
	}
	cfg := connectConfig(t)
	if len(cfg.Providers) != 1 || cfg.Providers[0].AuthMethod != config.AuthMethodAPIKey || !cfg.Providers[0].APIKeyStored || cfg.Providers[0].APIKey != "" || cfg.ActiveProvider != "anthropic" {
		t.Fatalf("config = %+v, want an active anthropic profile with the key only in the store", cfg)
	}
	store, err := config.ProviderKeyStore()
	if err != nil {
		t.Fatal(err)
	}
	if key, ok, err := store.Get("anthropic"); err != nil || !ok || key != "sk-ant-secret-value" {
		t.Fatalf("stored key = (%q, %v, %v)", key, ok, err)
	}
}

func TestProvidersConnectRejectsAKeyForAnAccountOnlyProvider(t *testing.T) {
	deps, validation := connectTestDeps(t, "")
	var stdout, stderr bytes.Buffer
	if code := runWithDeps([]string{"providers", "connect", "chatgpt", "--api-key-stdin"}, &stdout, &stderr, deps); code != exitUsage {
		t.Fatalf("exit = %d, want %d: %s", code, exitUsage, stderr.String())
	}
	if !strings.Contains(stderr.String(), "não aceita chave de API") || len(validation.profiles) != 0 {
		t.Fatalf("stderr = %q validated = %+v, want a refusal before anything runs", stderr.String(), validation.profiles)
	}
}

func TestProvidersConnectAccountLoginEndToEnd(t *testing.T) {
	var exchanges atomic.Int32
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		exchanges.Add(1)
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-google", "refresh_token": "rt-google", "token_type": "Bearer", "expires_in": 3600})
	}))
	defer idp.Close()
	deps, _ := connectTestDeps(t, "")
	t.Setenv("QG_OAUTH_GEMINI_AUTHORIZE_URL", "https://idp.example.com/authorize")
	t.Setenv("QG_OAUTH_GEMINI_TOKEN_URL", idp.URL+"/token")
	var opened string
	deps.openBrowser = approvingBrowser(t, &opened)

	var stdout, stderr bytes.Buffer
	code := runWithDeps([]string{"providers", "connect", "google", "--oauth", "--accept-risk"}, &stdout, &stderr, deps)
	if code != exitSuccess {
		t.Fatalf("exit = %d: %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, providerconnect.RiskNotice) || !strings.Contains(out, opened) || !strings.Contains(out, "Provedor google conectado (conta, modelo gemini-2.5-pro) e agora ativo.") {
		t.Fatalf("stdout = %q, want the notice, the link and the connected provider", out)
	}
	if strings.Contains(out+stderr.String(), "at-google") || strings.Contains(out+stderr.String(), "rt-google") {
		t.Fatal("a token was printed")
	}
	token, ok := storedOAuthToken(t, "google")
	if !ok || token.AccessToken != "at-google" || token.Binding == nil || token.Binding.BaseURL != providercatalog.GoogleCodeAssistBaseURL {
		t.Fatalf("stored token = (%+v, %v), want it bound to the Code Assist endpoint", token, ok)
	}
	cfg := connectConfig(t)
	if len(cfg.Providers) != 1 || cfg.Providers[0].AuthMethod != config.AuthMethodOAuth || cfg.Providers[0].APIKeyStored || cfg.ActiveProvider != "google" {
		t.Fatalf("config = %+v, want an active keyless account-login profile", cfg)
	}
	if exchanges.Load() != 1 {
		t.Fatalf("token endpoint hits = %d, want one code exchange", exchanges.Load())
	}
}

func TestProvidersListShowsMethodAndStateAndDisconnectClearsCredentials(t *testing.T) {
	deps, _ := connectTestDeps(t, "sk-openai-value\n")
	store, err := oauth.NewStore(oauth.StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(oauth.ProviderKey("chatgpt"), oauth.Token{
		AccessToken:  "at-chatgpt",
		RefreshToken: "rt-chatgpt",
		ExpiresAt:    time.Now().Add(time.Hour),
		Account:      "acct-1",
		Binding:      &oauth.Binding{BaseURL: providercatalog.ChatGPTCodexBaseURL, ClientID: "client-1", TokenEndpoint: "https://auth.example.com/token"},
	}); err != nil {
		t.Fatal(err)
	}
	path, err := config.DefaultUserConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := config.ReplaceProvider(path, config.ProviderProfile{Name: "chatgpt", CatalogID: "chatgpt", Model: "gpt-5.5", AuthMethod: config.AuthMethodOAuth}, true); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := runWithDeps([]string{"providers", "connect", "openai", "--api-key-stdin"}, &stdout, &stderr, deps); code != exitSuccess {
		t.Fatalf("connect openai exit = %d: %s", code, stderr.String())
	}

	stdout.Reset()
	if code := runWithDeps([]string{"providers", "list", "--json"}, &stdout, &stderr, deps); code != exitSuccess {
		t.Fatalf("providers list exit = %d: %s", code, stderr.String())
	}
	var listed struct {
		Providers []struct {
			Name   string `json:"name"`
			Active bool   `json:"active"`
			Method string `json:"method"`
			State  string `json:"state"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &listed); err != nil {
		t.Fatalf("decode %s: %v", stdout.String(), err)
	}
	got := map[string]string{}
	for _, provider := range listed.Providers {
		got[provider.Name] = fmt.Sprintf("%s/%s/%v", provider.Method, provider.State, provider.Active)
	}
	want := map[string]string{"chatgpt": "oauth/connected/false", "openai": "api-key/connected/true"}
	for name, expected := range want {
		if got[name] != expected {
			t.Fatalf("providers = %v, want %s as %s", got, name, expected)
		}
	}

	stdout.Reset()
	if code := runWithDeps([]string{"providers", "disconnect", "openai"}, &stdout, &stderr, deps); code != exitSuccess {
		t.Fatalf("disconnect exit = %d: %s", code, stderr.String())
	}
	keys, err := config.ProviderKeyStore()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := keys.Get("openai"); ok {
		t.Fatal("the API key survived disconnect")
	}
	stdout.Reset()
	if code := runWithDeps([]string{"providers", "list"}, &stdout, &stderr, deps); code != exitSuccess {
		t.Fatalf("providers list exit = %d: %s", code, stderr.String())
	}
	for _, line := range strings.Split(stdout.String(), "\n") {
		if strings.Contains(line, " openai ") && !strings.Contains(line, "login: chave de API | estado: desconectado") {
			t.Fatalf("openai line = %q, want it listed as a disconnected key profile", line)
		}
		if strings.Contains(line, " chatgpt ") && !strings.Contains(line, "login: conta (OAuth) | estado: conectado") {
			t.Fatalf("chatgpt line = %q, want it listed as a connected account login", line)
		}
	}
	stderr.Reset()
	if code := runWithDeps([]string{"providers", "disconnect", "openai"}, &stdout, &stderr, deps); code != exitCrash || !strings.Contains(stderr.String(), "não está conectado") {
		t.Fatalf("second disconnect exit = %d stderr = %q, want a not-connected error", code, stderr.String())
	}
}

func TestRuntimeOAuthResolverRefreshesPerRequestAndRetriesOnceOn401(t *testing.T) {
	var refreshes atomic.Int32
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("grant_type") != "refresh_token" || r.PostForm.Get("client_id") != "client-1" {
			http.Error(w, "unexpected grant", http.StatusBadRequest)
			return
		}
		n := refreshes.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": fmt.Sprintf("at-r%d", n), "refresh_token": fmt.Sprintf("rt-r%d", n), "token_type": "Bearer", "expires_in": 3600})
	}))
	defer idp.Close()
	var mu sync.Mutex
	var seen []string
	revoked := map[string]bool{}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		mu.Lock()
		seen = append(seen, auth)
		reject := revoked[auth]
		mu.Unlock()
		if reject {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"token revoked"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer gateway.Close()
	revoke := func(tokens ...string) {
		mu.Lock()
		defer mu.Unlock()
		for _, token := range tokens {
			revoked["Bearer "+token] = true
		}
	}
	takeSeen := func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := seen
		seen = nil
		return out
	}

	withAuthStore(t)
	deps, configPath := loginTestDeps(t, strings.NewReader(""))
	clock := time.Now()
	deps.now = func() time.Time { return clock }
	saveBoundLogin(t, deps, "corp", gateway.URL+"/v1", idp.URL+"/token", clock.Add(time.Hour))
	real := fillAppDeps(deps)
	resolved, err := config.Resolve(config.ResolveOptions{UserConfigPath: configPath, Env: map[string]string{}})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	provider, err := real.newProvider(resolved.Provider)
	if err != nil {
		t.Fatalf("newProvider: %v", err)
	}
	stream := func() string {
		events, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{Messages: []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "hi"}}})
		if err != nil {
			return err.Error()
		}
		failure := ""
		for event := range events {
			if event.Type == qgruntime.StreamEventError {
				failure = event.Error
			}
		}
		return failure
	}

	if failure := stream(); failure != "" {
		t.Fatalf("first request failed: %s", failure)
	}
	if got := takeSeen(); len(got) != 1 || got[0] != "Bearer at-live" {
		t.Fatalf("first request sent %q, want the stored token", got)
	}

	clock = clock.Add(2 * time.Hour)
	if failure := stream(); failure != "" {
		t.Fatalf("request after expiry failed: %s", failure)
	}
	if got := takeSeen(); len(got) != 1 || got[0] != "Bearer at-r1" || refreshes.Load() != 1 {
		t.Fatalf("request after expiry sent %q with %d refreshes, want the same provider to renew the token", got, refreshes.Load())
	}

	revoke("at-r1")
	if failure := stream(); failure != "" {
		t.Fatalf("request after a server-side revocation failed: %s", failure)
	}
	if got := takeSeen(); len(got) != 2 || got[0] != "Bearer at-r1" || got[1] != "Bearer at-r2" || refreshes.Load() != 2 {
		t.Fatalf("revoked request sent %q with %d refreshes, want one forced refresh and one retry", got, refreshes.Load())
	}

	revoke("at-r2", "at-r3")
	if failure := stream(); failure == "" {
		t.Fatal("a request rejected after the forced refresh reported success")
	}
	if got := takeSeen(); len(got) != 2 || refreshes.Load() != 3 {
		t.Fatalf("second revocation sent %q with %d refreshes, want exactly one retry", got, refreshes.Load())
	}
	stored, ok := storedOAuthToken(t, "corp")
	if !ok || stored.AccessToken != "at-r3" || stored.Binding == nil || stored.Binding.BaseURL != gateway.URL+"/v1" {
		t.Fatalf("stored token = (%+v, %v), want the last refresh saved with its binding", stored, ok)
	}
}
