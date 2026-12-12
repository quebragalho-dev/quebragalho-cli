package providerconnect

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/credstore"
	"github.com/quebragalho-dev/quebragalho-cli/internal/oauth"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
)

type connectHarness struct {
	t            *testing.T
	configPath   string
	tokensPath   string
	clock        time.Time
	oauthEnv     map[string]string
	presetCalls  []bool
	validated    []config.ProviderProfile
	models       []string
	validateErr  error
	keyStoreErr  error
	keyBackend   string
	failKeyWrite bool
}

type failingWrites struct {
	KeyStore
}

func (failingWrites) Set(string, string) error {
	return errors.New("keyring locked")
}

func newConnectHarness(t *testing.T) *connectHarness {
	t.Helper()
	dir := t.TempDir()
	return &connectHarness{
		t:          t,
		configPath: filepath.Join(dir, "config.json"),
		tokensPath: filepath.Join(dir, "oauth-tokens.json"),
		clock:      time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC),
		oauthEnv:   map[string]string{},
		models:     []string{"listed-model"},
		keyBackend: "encrypted-file",
	}
}

func (h *connectHarness) service(storage string) *Service {
	return New(Options{
		ConfigPath: func() (string, error) { return h.configPath, nil },
		KeyStore: func(dir string) (KeyStore, error) {
			if h.keyStoreErr != nil {
				return nil, h.keyStoreErr
			}
			store, err := credstore.New(credstore.Options{Dir: dir, Storage: h.keyBackend})
			if err != nil {
				return nil, err
			}
			if h.failKeyWrite {
				return failingWrites{KeyStore: store}, nil
			}
			return store, nil
		},
		OAuthStore: h.tokenStore,
		OAuthManager: func(store *oauth.Store, allowPresets bool) (*oauth.Manager, error) {
			h.presetCalls = append(h.presetCalls, allowPresets)
			return oauth.NewManager(oauth.ManagerOptions{
				Store:        store,
				HTTPClient:   &http.Client{Timeout: 10 * time.Second},
				AllowPresets: allowPresets,
				Env:          h.oauthEnv,
				Now:          h.now,
			})
		},
		OAuthStorage: storage,
		ValidateKey: func(_ context.Context, profile config.ProviderProfile) ([]string, error) {
			h.validated = append(h.validated, profile)
			return h.models, h.validateErr
		},
		Getenv: func(string) string { return "" },
		Now:    h.now,
	})
}

func (h *connectHarness) now() time.Time { return h.clock }

func (h *connectHarness) tokenStore() (*oauth.Store, error) {
	return oauth.NewStore(oauth.StoreOptions{FilePath: h.tokensPath, Storage: "encrypted-file", Now: h.now})
}

func (h *connectHarness) keys() KeyStore {
	h.t.Helper()
	store, err := credstore.New(credstore.Options{Dir: filepath.Dir(h.configPath), Storage: "encrypted-file"})
	if err != nil {
		h.t.Fatalf("credstore: %v", err)
	}
	return store
}

func (h *connectHarness) config() config.FileConfig {
	h.t.Helper()
	cfg, err := readUserConfig(h.configPath)
	if err != nil {
		h.t.Fatalf("read config: %v", err)
	}
	return cfg
}

func (h *connectHarness) token(name string) (oauth.Token, bool) {
	h.t.Helper()
	store, err := h.tokenStore()
	if err != nil {
		h.t.Fatalf("token store: %v", err)
	}
	token, ok, err := store.Load(oauth.ProviderKey(name))
	if err != nil {
		h.t.Fatalf("load token: %v", err)
	}
	return token, ok
}

func (h *connectHarness) seedChatGPTLogin(name string, token oauth.Token) {
	h.t.Helper()
	store, err := h.tokenStore()
	if err != nil {
		h.t.Fatalf("token store: %v", err)
	}
	if err := store.Save(oauth.ProviderKey(name), token); err != nil {
		h.t.Fatalf("seed token: %v", err)
	}
	if _, err := config.ReplaceProvider(h.configPath, config.ProviderProfile{Name: name, CatalogID: "chatgpt", Model: "gpt-5.5", AuthMethod: config.AuthMethodOAuth}, true); err != nil {
		h.t.Fatalf("seed profile: %v", err)
	}
}

func chatGPTToken(expiresAt time.Time, refresh string) oauth.Token {
	return oauth.Token{
		AccessToken:  "at-chatgpt",
		RefreshToken: refresh,
		ExpiresAt:    expiresAt,
		Account:      "acct-1",
		Binding:      &oauth.Binding{BaseURL: providercatalog.ChatGPTCodexBaseURL, ClientID: "client-1", TokenEndpoint: "https://auth.example.com/token"},
	}
}

func rawConfig(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	return string(data)
}

func TestConnectAPIKeyStoresTheKeyOnlyInTheSecureStore(t *testing.T) {
	h := newConnectHarness(t)
	result, err := h.service("").ConnectAPIKey(context.Background(), APIKeyRequest{CatalogID: "OpenAI", Key: " sk-live-123 ", Activate: true})
	if err != nil {
		t.Fatalf("ConnectAPIKey: %v", err)
	}
	want := Result{Name: "openai", CatalogID: "openai", Method: MethodAPIKey, Model: "gpt-4.1", Active: true}
	if result != want {
		t.Fatalf("result = %+v, want %+v", result, want)
	}
	if len(h.validated) != 1 {
		t.Fatalf("validated %d profiles, want 1", len(h.validated))
	}
	probe := h.validated[0]
	if probe.APIKey != "sk-live-123" || probe.BaseURL != "https://api.openai.com/v1" || probe.ProviderKind != config.ProviderKindOpenAI {
		t.Fatalf("validation profile = %+v, want the key checked at the OpenAI endpoint", probe)
	}
	if key, ok, err := h.keys().Get("openai"); err != nil || !ok || key != "sk-live-123" {
		t.Fatalf("stored key = (%q, %v, %v), want the key in the credential store", key, ok, err)
	}
	if raw := rawConfig(t, h.configPath); strings.Contains(raw, "sk-live-123") {
		t.Fatalf("config.json holds the key in plaintext: %s", raw)
	}
	cfg := h.config()
	if cfg.ActiveProvider != "openai" || len(cfg.Providers) != 1 {
		t.Fatalf("config = %+v, want one active openai profile", cfg)
	}
	saved := cfg.Providers[0]
	if saved.APIKey != "" || !saved.APIKeyStored || saved.AuthMethod != config.AuthMethodAPIKey || saved.CatalogID != "openai" || saved.BaseURL != "" || saved.Model != "gpt-4.1" {
		t.Fatalf("saved profile = %+v, want a keyless api-key profile marked as stored", saved)
	}
}

func TestConnectAPIKeyFailsClosedWithoutASecureStore(t *testing.T) {
	cases := map[string]func(*connectHarness){
		"store unavailable": func(h *connectHarness) { h.keyStoreErr = errors.New("no keyring") },
		"plaintext store":   func(h *connectHarness) { h.keyBackend = "file" },
		"write fails":       func(h *connectHarness) { h.failKeyWrite = true },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			h := newConnectHarness(t)
			setup(h)
			_, err := h.service("").ConnectAPIKey(context.Background(), APIKeyRequest{CatalogID: "openrouter", Key: "sk-or-secret", Activate: true})
			if !errors.Is(err, ErrSecureStoreRequired) {
				t.Fatalf("err = %v, want ErrSecureStoreRequired", err)
			}
			if strings.Contains(err.Error(), "sk-or-secret") {
				t.Fatalf("error leaked the key: %v", err)
			}
			if _, statErr := os.Stat(h.configPath); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("config.json was written (stat err %v): %s", statErr, rawConfig(t, h.configPath))
			}
			for _, leftover := range []string{"credentials.json", "credentials.enc"} {
				path := filepath.Join(filepath.Dir(h.configPath), leftover)
				if data, err := os.ReadFile(path); err == nil && len(data) > 0 && strings.Contains(string(data), "sk-or-secret") {
					t.Fatalf("%s holds the key: %s", leftover, data)
				}
			}
		})
	}
}

func TestConnectAPIKeyRejectedKeySavesNothingAndIsRedacted(t *testing.T) {
	h := newConnectHarness(t)
	h.validateErr = errors.New("models endpoint returned 401 for Bearer sk-ant-wrong")
	_, err := h.service("").ConnectAPIKey(context.Background(), APIKeyRequest{CatalogID: "anthropic", Key: "sk-ant-wrong"})
	if !errors.Is(err, ErrKeyValidation) {
		t.Fatalf("err = %v, want ErrKeyValidation", err)
	}
	if strings.Contains(err.Error(), "sk-ant-wrong") {
		t.Fatalf("error leaked the key: %v", err)
	}
	if _, statErr := os.Stat(h.configPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("config.json was written for a rejected key")
	}
	if _, ok, _ := h.keys().Get("anthropic"); ok {
		t.Fatal("a rejected key was stored")
	}
}

func TestConnectAPIKeyCustomEndpointNeedsASafeBaseURL(t *testing.T) {
	h := newConnectHarness(t)
	service := h.service("")
	ctx := context.Background()
	if _, err := service.ConnectAPIKey(ctx, APIKeyRequest{CatalogID: "custom", Key: "k"}); !errors.Is(err, ErrBaseURLRequired) {
		t.Fatalf("custom without base URL err = %v, want ErrBaseURLRequired", err)
	}
	var baseURLErr *BaseURLError
	if _, err := service.ConnectAPIKey(ctx, APIKeyRequest{CatalogID: "custom", Key: "k", BaseURL: "http://gw.example.com/v1"}); !errors.As(err, &baseURLErr) || baseURLErr.Problem != BaseURLInsecure {
		t.Fatalf("remote http err = %v, want an insecure base URL error", err)
	}
	if _, err := service.ConnectAPIKey(ctx, APIKeyRequest{CatalogID: "openai", Key: "k", BaseURL: "https://proxy.example.com/v1"}); !errors.Is(err, ErrBaseURLNotAllowed) {
		t.Fatalf("openai with a foreign base URL err = %v, want ErrBaseURLNotAllowed", err)
	}
	if len(h.validated) != 0 {
		t.Fatalf("a key was sent for validation before the base URL was accepted: %+v", h.validated)
	}

	result, err := service.ConnectAPIKey(ctx, APIKeyRequest{CatalogID: "custom", Name: "meu-gw", Key: "k", BaseURL: "https://gw.example.com/v1"})
	if err != nil {
		t.Fatalf("ConnectAPIKey custom: %v", err)
	}
	if result.Name != "meu-gw" || result.Model != "listed-model" {
		t.Fatalf("result = %+v, want the first listed model for an endpoint without a catalog default", result)
	}
	saved := h.config().Providers[0]
	if saved.BaseURL != "https://gw.example.com/v1" || saved.CatalogID != "custom" {
		t.Fatalf("saved = %+v, want the custom base URL kept", saved)
	}
	if h.validated[0].BaseURL != "https://gw.example.com/v1" {
		t.Fatalf("validated against %q, want the custom endpoint", h.validated[0].BaseURL)
	}
}

func TestConnectAPIKeyReplacesAStaleProfileOfTheSameName(t *testing.T) {
	h := newConnectHarness(t)
	stale := config.ProviderProfile{Name: "openai", ProviderKind: config.ProviderKindOpenAICompatible, BaseURL: "https://old-proxy.example/v1", APIKeyEnv: "LEAKY", AuthHeaderValue: "Bearer old", Model: "old-model"}
	if _, err := config.UpsertProvider(h.configPath, stale, true); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service("").ConnectAPIKey(context.Background(), APIKeyRequest{CatalogID: "openai", Key: "sk-new"}); err != nil {
		t.Fatalf("ConnectAPIKey: %v", err)
	}
	saved := h.config().Providers[0]
	if saved.BaseURL != "" || saved.ProviderKind != "" || saved.APIKeyEnv != "" || saved.AuthHeaderValue != "" {
		t.Fatalf("saved = %+v, want no field of the old endpoint left behind", saved)
	}
}

func TestConnectOAuthNeedsTheRiskAcceptedBeforeAnything(t *testing.T) {
	h := newConnectHarness(t)
	opened := false
	_, err := h.service("").ConnectOAuth(context.Background(), OAuthRequest{
		CatalogID: "chatgpt",
		Open:      func(string) error { opened = true; return nil },
	})
	if !errors.Is(err, ErrRiskNotAccepted) {
		t.Fatalf("err = %v, want ErrRiskNotAccepted", err)
	}
	if opened || len(h.presetCalls) != 0 {
		t.Fatalf("opened=%v presetCalls=%v: nothing may run before the risk is accepted", opened, h.presetCalls)
	}
	if _, statErr := os.Stat(h.configPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("config.json was written without the risk accepted")
	}
}

func TestConnectOAuthUnavailableExplainsWhy(t *testing.T) {
	h := newConnectHarness(t)
	_, err := h.service("").ConnectOAuth(context.Background(), OAuthRequest{CatalogID: "claude", AcceptRisk: true, Open: func(string) error {
		t.Fatal("browser opened for a provider without account login")
		return nil
	}})
	if !errors.Is(err, ErrOAuthUnavailable) {
		t.Fatalf("err = %v, want ErrOAuthUnavailable", err)
	}
	descriptor, _ := providercatalog.Get("anthropic")
	if !strings.Contains(err.Error(), descriptor.OAuthUnavailable) {
		t.Fatalf("err = %q, want the catalog reason %q", err, descriptor.OAuthUnavailable)
	}
	if len(h.presetCalls) != 0 {
		t.Fatal("an OAuth manager was built for a provider without account login")
	}
	var anthropic Option
	for _, option := range h.service("").Options() {
		if option.CatalogID == "anthropic" {
			anthropic = option
		}
	}
	if anthropic.OAuth || !anthropic.APIKey || anthropic.OAuthUnavailable == "" {
		t.Fatalf("anthropic option = %+v, want API key only with the unavailable reason", anthropic)
	}
}

func TestConnectOAuthRefusesAPlaintextTokenStore(t *testing.T) {
	h := newConnectHarness(t)
	_, err := h.service("FILE").ConnectOAuth(context.Background(), OAuthRequest{CatalogID: "google", AcceptRisk: true, Open: func(string) error {
		t.Fatal("browser opened although the token could not be stored securely")
		return nil
	}})
	if !errors.Is(err, ErrSecureStoreRequired) {
		t.Fatalf("err = %v, want ErrSecureStoreRequired", err)
	}
}

func TestConnectOAuthSavesABoundTokenAndAKeylessProfile(t *testing.T) {
	var exchanges atomic.Int32
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		exchanges.Add(1)
		_ = r.ParseForm()
		if r.PostForm.Get("grant_type") != "authorization_code" || r.PostForm.Get("code") != "code-1" {
			http.Error(w, "bad grant", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-google", "refresh_token": "rt-google", "token_type": "Bearer", "expires_in": 3600})
	}))
	defer idp.Close()

	h := newConnectHarness(t)
	h.oauthEnv = map[string]string{
		"QG_OAUTH_GEMINI_AUTHORIZE_URL": "https://idp.example.com/authorize",
		"QG_OAUTH_GEMINI_TOKEN_URL":     idp.URL + "/token",
	}
	if err := h.keys().Set("google", "stale-google-key"); err != nil {
		t.Fatal(err)
	}
	if _, err := config.ReplaceProvider(h.configPath, config.ProviderProfile{Name: "google", CatalogID: "google", Model: "gemini-pro-old", APIKeyStored: true, AuthMethod: config.AuthMethodAPIKey}, true); err != nil {
		t.Fatal(err)
	}

	var opened string
	result, err := h.service("").ConnectOAuth(context.Background(), OAuthRequest{
		CatalogID:  "google",
		AcceptRisk: true,
		Activate:   true,
		Open: func(authURL string) error {
			opened = authURL
			parsed, err := url.Parse(authURL)
			if err != nil {
				return err
			}
			query := parsed.Query()
			callback := query.Get("redirect_uri") + "?" + url.Values{"code": {"code-1"}, "state": {query.Get("state")}}.Encode()
			resp, err := http.Get(callback)
			if err != nil {
				return err
			}
			return resp.Body.Close()
		},
	})
	if err != nil {
		t.Fatalf("ConnectOAuth: %v", err)
	}
	if !strings.HasPrefix(opened, "https://idp.example.com/authorize?") {
		t.Fatalf("opened %q, want the IdP authorize URL", opened)
	}
	if len(h.presetCalls) != 1 || !h.presetCalls[0] {
		t.Fatalf("preset opt-in calls = %v, want exactly one manager with presets allowed", h.presetCalls)
	}
	want := Result{Name: "google", CatalogID: "google", Method: MethodOAuth, Model: "gemini-2.5-pro", Active: true}
	if result != want {
		t.Fatalf("result = %+v, want %+v", result, want)
	}
	token, ok := h.token("google")
	if !ok || token.AccessToken != "at-google" || token.RefreshToken != "rt-google" {
		t.Fatalf("stored token = (%+v, %v), want the exchanged token", token, ok)
	}
	if token.Binding == nil || token.Binding.BaseURL != providercatalog.GoogleCodeAssistBaseURL || token.Binding.TokenEndpoint != idp.URL+"/token" {
		t.Fatalf("binding = %+v, want it bound to the Code Assist endpoint", token.Binding)
	}
	saved := h.config().Providers
	if len(saved) != 1 {
		t.Fatalf("providers = %+v, want the google profile replaced in place", saved)
	}
	if saved[0].AuthMethod != config.AuthMethodOAuth || saved[0].APIKeyStored || saved[0].APIKey != "" || saved[0].BaseURL != "" || saved[0].Model != "gemini-2.5-pro" {
		t.Fatalf("saved profile = %+v, want a keyless oauth profile with the OAuth default model", saved[0])
	}
	if _, ok, _ := h.keys().Get("google"); ok {
		t.Fatal("the stale API key of the replaced profile survived the OAuth connect")
	}
	if exchanges.Load() != 1 {
		t.Fatalf("token endpoint hits = %d, want one code exchange", exchanges.Load())
	}
}

func TestStatusAndProfilesKeepOAuthAndAPIKeyProvidersSideBySide(t *testing.T) {
	h := newConnectHarness(t)
	h.seedChatGPTLogin("chatgpt", chatGPTToken(h.clock.Add(time.Hour), "rt-1"))
	service := h.service("")
	if _, err := service.ConnectAPIKey(context.Background(), APIKeyRequest{CatalogID: "openai", Key: "sk-openai", Activate: true}); err != nil {
		t.Fatalf("ConnectAPIKey: %v", err)
	}

	statuses, err := service.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	byName := map[string]ProviderStatus{}
	for _, status := range statuses {
		byName[status.Name] = status
	}
	if got := byName["chatgpt"]; got.Method != MethodOAuth || got.State != StateConnected || got.Active || got.Label != "ChatGPT (assinatura)" || got.Model != "gpt-5.5" {
		t.Fatalf("chatgpt status = %+v", got)
	}
	if got := byName["openai"]; got.Method != MethodAPIKey || got.State != StateConnected || !got.Active || got.Model != "gpt-4.1" {
		t.Fatalf("openai status = %+v", got)
	}

	profiles, err := service.Profiles()
	if err != nil {
		t.Fatalf("Profiles: %v", err)
	}
	if len(profiles) != 2 {
		t.Fatalf("profiles = %+v, want both connected providers", profiles)
	}
	for _, profile := range profiles {
		if profile.APIKey != "" || profile.AuthHeaderValue != "" {
			t.Fatalf("profile %s carries an inlined credential", profile.Name)
		}
		switch profile.Name {
		case "chatgpt":
			if profile.ProviderKind != config.ProviderKindOpenAICodex || profile.BaseURL != providercatalog.ChatGPTCodexBaseURL || !profile.UsesOAuth() {
				t.Fatalf("chatgpt profile = %+v, want the codex transport defaults", profile)
			}
		case "openai":
			if profile.ProviderKind != config.ProviderKindOpenAI || profile.BaseURL != "https://api.openai.com/v1" || !profile.APIKeyStored {
				t.Fatalf("openai profile = %+v, want the stored-key OpenAI defaults", profile)
			}
		default:
			t.Fatalf("unexpected profile %+v", profile)
		}
	}
}

func TestStatusReportsExpiredMissingAndBindingErrors(t *testing.T) {
	h := newConnectHarness(t)
	h.seedChatGPTLogin("expired", chatGPTToken(h.clock.Add(-time.Hour), ""))
	h.seedChatGPTLogin("refreshable", chatGPTToken(h.clock.Add(-time.Hour), "rt-1"))
	moved := chatGPTToken(h.clock.Add(time.Hour), "rt-1")
	moved.Binding.BaseURL = "https://elsewhere.example/codex"
	h.seedChatGPTLogin("moved", moved)
	if _, err := config.ReplaceProvider(h.configPath, config.ProviderProfile{Name: "gone", CatalogID: "chatgpt", AuthMethod: config.AuthMethodOAuth}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := config.ReplaceProvider(h.configPath, config.ProviderProfile{Name: "nokey", CatalogID: "openai", APIKeyStored: true, AuthMethod: config.AuthMethodAPIKey}, false); err != nil {
		t.Fatal(err)
	}

	statuses, err := h.service("").Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	want := map[string]State{"expired": StateExpired, "refreshable": StateConnected, "moved": StateBindingError, "gone": StateMissing, "nokey": StateMissing}
	for _, status := range statuses {
		if expected, ok := want[status.Name]; !ok || status.State != expected {
			t.Fatalf("%s state = %q (%s), want %q", status.Name, status.State, status.Detail, expected)
		}
		delete(want, status.Name)
	}
	if len(want) != 0 {
		t.Fatalf("missing status rows for %v", want)
	}
	profiles, err := h.service("").Profiles()
	if err != nil {
		t.Fatalf("Profiles: %v", err)
	}
	if len(profiles) != 1 || profiles[0].Name != "refreshable" {
		t.Fatalf("profiles = %+v, want only the usable login", profiles)
	}
}

func TestDisconnectRemovesCredentialsButKeepsTheProfile(t *testing.T) {
	h := newConnectHarness(t)
	h.seedChatGPTLogin("chatgpt", chatGPTToken(h.clock.Add(time.Hour), "rt-1"))
	service := h.service("")
	if _, err := service.ConnectAPIKey(context.Background(), APIKeyRequest{CatalogID: "openai", Key: "sk-openai"}); err != nil {
		t.Fatalf("ConnectAPIKey: %v", err)
	}

	if err := service.Disconnect("OpenAI"); err != nil {
		t.Fatalf("Disconnect openai: %v", err)
	}
	if err := service.Disconnect("chatgpt"); err != nil {
		t.Fatalf("Disconnect chatgpt: %v", err)
	}
	if _, ok, _ := h.keys().Get("openai"); ok {
		t.Fatal("the API key survived disconnect")
	}
	if _, ok := h.token("chatgpt"); ok {
		t.Fatal("the OAuth login survived disconnect")
	}
	cfg := h.config()
	if len(cfg.Providers) != 2 {
		t.Fatalf("providers = %+v, want both profiles kept", cfg.Providers)
	}
	for _, profile := range cfg.Providers {
		if profile.APIKeyStored || profile.APIKey != "" {
			t.Fatalf("profile %+v still claims a stored key", profile)
		}
	}
	statuses, err := service.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	for _, status := range statuses {
		if status.State != StateMissing {
			t.Fatalf("%s state = %q after disconnect, want missing", status.Name, status.State)
		}
	}
	if profiles, err := service.Profiles(); err != nil || len(profiles) != 0 {
		t.Fatalf("profiles = (%+v, %v), want none usable", profiles, err)
	}
	for _, name := range []string{"openai", "ghost"} {
		if err := service.Disconnect(name); !errors.Is(err, ErrNotConnected) {
			t.Fatalf("Disconnect(%q) err = %v, want ErrNotConnected", name, err)
		}
	}
}

func TestDiscoveryValidatorListsModelsWithoutFollowingRedirects(t *testing.T) {
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirected.Add(1)
		_, _ = w.Write([]byte(`{"data":[{"id":"stolen"}]}`))
	}))
	defer target.Close()
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-valid" {
			http.Redirect(w, r, target.URL+"/v1/models", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"model-a"},{"id":"model-b"}]}`))
	}))
	defer endpoint.Close()

	validate := DiscoveryValidator("qg/test")
	profile := config.ProviderProfile{Name: "custom", ProviderKind: config.ProviderKindOpenAICompatible, BaseURL: endpoint.URL + "/v1", APIKey: "sk-valid"}
	models, err := validate(context.Background(), profile)
	if err != nil || len(models) != 2 || models[0] != "model-a" {
		t.Fatalf("validate = (%v, %v), want the two listed models", models, err)
	}
	profile.APIKey = "sk-other"
	if _, err := validate(context.Background(), profile); err == nil {
		t.Fatal("a redirect was accepted as a valid key")
	}
	if redirected.Load() != 0 {
		t.Fatalf("the redirect target got %d requests", redirected.Load())
	}
}

func fakeGoogleIDP(t *testing.T, h *connectHarness) {
	t.Helper()
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-google", "refresh_token": "rt-google", "token_type": "Bearer", "expires_in": 3600})
	}))
	t.Cleanup(idp.Close)
	h.oauthEnv = map[string]string{
		"QG_OAUTH_GEMINI_AUTHORIZE_URL": "https://idp.example.com/authorize",
		"QG_OAUTH_GEMINI_TOKEN_URL":     idp.URL + "/token",
	}
}

func approveLogin(authURL string) error {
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

func TestConnectRefusesNamesThatBelongToAnotherCatalogProvider(t *testing.T) {
	h := newConnectHarness(t)
	service := h.service("")
	for _, name := range []string{"openai", "claude", "QG"} {
		_, err := service.ConnectAPIKey(context.Background(), APIKeyRequest{CatalogID: "custom", Name: name, BaseURL: "https://proxy.example/v1", Key: "sk-proxy"})
		if !errors.Is(err, ErrInvalidName) || !strings.Contains(err.Error(), "--name") {
			t.Fatalf("custom named %q: err = %v, want ErrInvalidName suggesting another --name", name, err)
		}
	}
	if _, err := service.ConnectOAuth(context.Background(), OAuthRequest{CatalogID: "google", Name: "openai", AcceptRisk: true, Open: func(string) error {
		t.Fatal("browser opened for a reserved name")
		return nil
	}}); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("google named openai: err = %v, want ErrInvalidName", err)
	}
	if len(h.validated) != 0 || len(h.presetCalls) != 0 {
		t.Fatalf("validated=%v presetCalls=%v: a reserved name must be refused before any request", h.validated, h.presetCalls)
	}
	if _, err := service.ConnectAPIKey(context.Background(), APIKeyRequest{CatalogID: "google", Name: "gemini", Key: "g-key"}); err != nil {
		t.Fatalf("an alias of the provider being connected must stay allowed: %v", err)
	}
}

func TestConnectAPIKeyKeepsTheOldLoginWhenTheKeyCannotBeSaved(t *testing.T) {
	h := newConnectHarness(t)
	h.seedChatGPTLogin("chatgpt", chatGPTToken(h.clock.Add(time.Hour), "rt-1"))
	if _, err := config.ReplaceProvider(h.configPath, config.ProviderProfile{Name: "google", CatalogID: "google", AuthMethod: config.AuthMethodOAuth}, true); err != nil {
		t.Fatal(err)
	}
	store, err := h.tokenStore()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(oauth.ProviderKey("google"), chatGPTToken(h.clock.Add(time.Hour), "rt-1")); err != nil {
		t.Fatal(err)
	}
	h.failKeyWrite = true
	if _, err := h.service("").ConnectAPIKey(context.Background(), APIKeyRequest{CatalogID: "google", Key: "g-key"}); !errors.Is(err, ErrSecureStoreRequired) {
		t.Fatalf("err = %v, want ErrSecureStoreRequired", err)
	}
	if _, ok := h.token("google"); !ok {
		t.Fatal("the account login was deleted although the new key was never saved")
	}
	saved, _ := findProfile(h.config().Providers, "google")
	if saved.AuthMethod != config.AuthMethodOAuth {
		t.Fatalf("profile = %+v, want the account-login profile untouched", saved)
	}
}

func TestConnectOAuthKeepsTheOldKeyWhenTheProfileCannotBeWritten(t *testing.T) {
	h := newConnectHarness(t)
	fakeGoogleIDP(t, h)
	if _, err := config.ReplaceProvider(h.configPath, config.ProviderProfile{Name: "google", CatalogID: "google", APIKeyStored: true, AuthMethod: config.AuthMethodAPIKey}, true); err != nil {
		t.Fatal(err)
	}
	if err := h.keys().Set("google", "g-old-key"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(h.configPath + ".lock"); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.Mkdir(h.configPath+".lock", 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service("").ConnectOAuth(context.Background(), OAuthRequest{CatalogID: "google", AcceptRisk: true, Open: approveLogin}); err == nil {
		t.Fatal("ConnectOAuth succeeded although the profile could not be written")
	}
	if key, ok, err := h.keys().Get("google"); err != nil || !ok || key != "g-old-key" {
		t.Fatalf("old key = (%q, %v, %v), want it kept when the account login could not be saved", key, ok, err)
	}
	if _, ok := h.token("google"); ok {
		t.Fatal("the new token was kept although the profile was not written")
	}
}

func TestDisconnectNeverChangesTheActiveProvider(t *testing.T) {
	h := newConnectHarness(t)
	if err := os.WriteFile(h.configPath, []byte(`{"providers":[{"name":"qg","catalogID":"qg","apiKeyStored":true},{"name":"openai","catalogID":"openai","apiKeyStored":true,"authMethod":"api-key"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := h.keys().Set("openai", "sk-openai"); err != nil {
		t.Fatal(err)
	}
	if err := h.service("").Disconnect("openai"); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	cfg := h.config()
	if cfg.ActiveProvider != "" {
		t.Fatalf("activeProvider = %q after disconnect, want it left unset", cfg.ActiveProvider)
	}
	if saved, _ := findProfile(cfg.Providers, "openai"); saved.APIKeyStored {
		t.Fatalf("openai = %+v, want the stored-key marker cleared", saved)
	}
}
