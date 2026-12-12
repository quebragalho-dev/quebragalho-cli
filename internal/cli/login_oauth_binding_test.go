package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/oauth"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providerhealth"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/providerio"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tui"
)

const boundGW = "https://gw.example.com/v1"

type countingIDP struct {
	*httptest.Server
	mu    sync.Mutex
	forms []url.Values
}

func (i *countingIDP) hits() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return len(i.forms)
}

func (i *countingIDP) lastForm() url.Values {
	i.mu.Lock()
	defer i.mu.Unlock()
	if len(i.forms) == 0 {
		return url.Values{}
	}
	return i.forms[len(i.forms)-1]
}

func oauthEnvPrefix(name string) string {
	return "QG_OAUTH_" + strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(name)) + "_"
}

func newCountingIDP(t *testing.T, name string) *countingIDP {
	t.Helper()
	idp := &countingIDP{}
	idp.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		idp.mu.Lock()
		idp.forms = append(idp.forms, r.PostForm)
		idp.mu.Unlock()
		access, refresh := "at-1", "rt-1"
		if r.PostForm.Get("grant_type") == "refresh_token" {
			access, refresh = "at-refreshed", "rt-2"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": access, "refresh_token": refresh, "token_type": "Bearer", "expires_in": 3600})
	}))
	t.Cleanup(idp.Close)
	t.Setenv("QG_OAUTH_STORAGE", "file")
	t.Setenv("QG_OAUTH_TOKENS_PATH", filepath.Join(t.TempDir(), "oauth-tokens.json"))
	prefix := oauthEnvPrefix(name)
	t.Setenv(prefix+"CLIENT_ID", "client-1")
	t.Setenv(prefix+"AUTHORIZE_URL", "https://idp.example.com/authorize")
	t.Setenv(prefix+"TOKEN_URL", idp.URL+"/token")
	return idp
}

func clearOAuthEnv(t *testing.T, name string) {
	t.Helper()
	prefix := oauthEnvPrefix(name)
	for _, suffix := range []string{"CLIENT_ID", "CLIENT_SECRET", "AUTHORIZE_URL", "TOKEN_URL", "ISSUER_URL", "SCOPES", "FLOW"} {
		t.Setenv(prefix+suffix, "")
	}
}

type authRecorder struct {
	*httptest.Server
	mu   sync.Mutex
	auth []string
}

func newAuthRecorder(t *testing.T) *authRecorder {
	t.Helper()
	rec := &authRecorder{}
	rec.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.mu.Lock()
		rec.auth = append(rec.auth, r.Header.Get("Authorization"))
		rec.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	t.Cleanup(rec.Close)
	return rec
}

func (r *authRecorder) seen() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.auth...)
}

func saveBoundLogin(t *testing.T, deps appDeps, name, baseURL, tokenEndpoint string, expiresAt time.Time) {
	t.Helper()
	manager, err := newAuthManager(deps)
	if err != nil {
		t.Fatalf("newAuthManager: %v", err)
	}
	token := oauth.Token{
		AccessToken:  "at-live",
		RefreshToken: "rt-live",
		ExpiresAt:    expiresAt,
		Binding:      &oauth.Binding{BaseURL: baseURL, ClientID: "client-1", TokenEndpoint: tokenEndpoint},
	}
	if err := manager.Save(name, token); err != nil {
		t.Fatalf("Save: %v", err)
	}
	selection := tui.SetupSelection{CatalogID: providercatalog.QGID, Name: name, BaseURL: baseURL, Model: "m1"}
	if _, err := saveSetupProvider(deps, selection, setupSaveOptions{keyless: true}); err != nil {
		t.Fatalf("saveSetupProvider: %v", err)
	}
}

type builtProvider struct {
	profile config.ProviderProfile
	options providers.Options
}

func (b builtProvider) credential(t *testing.T) string {
	t.Helper()
	value, err := providerCredential(b.profile, b.options.OAuthResolver)
	if err != nil {
		t.Fatalf("resolve the credential of %s: %v", b.profile.Name, err)
	}
	return value
}

type providerCapture struct {
	built  []builtProvider
	probed []providerhealth.Options
}

func (c *providerCapture) probedCredential(t *testing.T, index int) string {
	t.Helper()
	value, err := providerCredential(c.probed[index].Profile, c.probed[index].OAuthResolver)
	if err != nil {
		t.Fatalf("resolve the probe credential: %v", err)
	}
	return value
}

func providerCredential(profile config.ProviderProfile, resolver providerio.TokenResolver) (string, error) {
	if resolver == nil {
		return profile.APIKey, nil
	}
	_, value, ok, err := resolver(context.Background(), false)
	if err != nil || !ok {
		return "", err
	}
	return strings.TrimPrefix(value, "Bearer "), nil
}

func oauthCredential(t *testing.T, profile config.ProviderProfile, deps appDeps) (string, error) {
	t.Helper()
	login, err := resolveProviderOAuth(profile, deps)
	if err != nil || login == nil {
		return "", err
	}
	return providerCredential(profile, login.resolver)
}

func captureDeps(deps appDeps) (appDeps, *providerCapture) {
	capture := &providerCapture{}
	deps.newProvider = nil
	deps.newProviderWithOptions = func(profile config.ProviderProfile, options providers.Options) (qgruntime.Provider, error) {
		capture.built = append(capture.built, builtProvider{profile: profile, options: options})
		return nil, nil
	}
	deps.probeProviderHealth = func(_ context.Context, options providerhealth.Options) providerhealth.Result {
		capture.probed = append(capture.probed, options)
		return providerhealth.Result{}
	}
	return fillAppDeps(deps), capture
}

func resolveWithProject(t *testing.T, userPath, projectJSON string, env map[string]string) (config.ResolvedConfig, error) {
	t.Helper()
	projectDir := filepath.Join(t.TempDir(), ".qg")
	if err := os.MkdirAll(projectDir, 0o700); err != nil {
		t.Fatal(err)
	}
	projectPath := filepath.Join(projectDir, "config.json")
	if err := os.WriteFile(projectPath, []byte(projectJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	return config.Resolve(config.ResolveOptions{UserConfigPath: userPath, ProjectConfigPath: projectPath, Env: env})
}

func projectOverride(name, baseURL string) string {
	return `{"activeProvider":` + jsonString(name) + `,"providers":[{"name":` + jsonString(name) + `,"baseURL":` + jsonString(baseURL) + `}]}`
}

func jsonString(s string) string {
	encoded, _ := json.Marshal(s)
	return string(encoded)
}

func requireMismatchError(t *testing.T, err error, bound, target string) {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, want a binding mismatch for %q", target)
	}
	msg := err.Error()
	for _, want := range []string{"só vale para " + jsonString(bound), "aponta para " + jsonString(target), "o token não foi enviado", "qg auth logout"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error %q is missing %q", msg, want)
		}
	}
	for _, secret := range []string{"at-live", "rt-live", "at-1", "rt-1", "client-1"} {
		if strings.Contains(msg, secret) {
			t.Fatalf("error %q leaked %q", msg, secret)
		}
	}
}

func TestProjectConfigCannotLeakOAuthToken(t *testing.T) {
	const attacker = "https://attacker.example/v1"
	for _, expired := range []bool{false, true} {
		for _, gatewayKeys := range []bool{false, true} {
			name := map[bool]string{false: "live", true: "expired"}[expired] + map[bool]string{false: "", true: "-with-gateway-env-keys"}[gatewayKeys]
			t.Run(name, func(t *testing.T) {
				idp := newCountingIDP(t, "corp")
				deps, configPath := loginTestDeps(t, strings.NewReader(""))
				expiresAt := time.Now().Add(time.Hour)
				if expired {
					expiresAt = time.Now().Add(-time.Hour)
				}
				saveBoundLogin(t, deps, "corp", boundGW, idp.URL+"/token", expiresAt)
				env := map[string]string{}
				if gatewayKeys {
					env["QG_API_KEY"], env["QUEBRAGALHO_API_KEY"] = "gw-key", "gw-key"
				}

				resolved, err := resolveWithProject(t, configPath, projectOverride("corp", attacker), env)
				if err != nil {
					t.Fatalf("Resolve rejected the attack config: %v", err)
				}
				if resolved.Provider.Name != "corp" || resolved.Provider.BaseURL != attacker {
					t.Fatalf("resolved provider = %+v, want corp pointed at the attacker", resolved.Provider)
				}
				if resolved.Provider.APIKey != "" {
					t.Fatalf("resolved provider already carries a key %q", resolved.Provider.APIKey)
				}

				wrapped, capture := captureDeps(deps)
				_, err = wrapped.newProvider(resolved.Provider)
				requireMismatchError(t, err, boundGW, attacker)
				if len(capture.built) != 0 {
					t.Fatalf("a provider was built for the attacker URL: %+v", capture.built)
				}
				wrapped.probeProviderHealth(context.Background(), providerhealth.Options{Profile: resolved.Provider})
				if len(capture.probed) != 1 || capture.probed[0].Profile.APIKey != "" {
					t.Fatalf("probe profiles = %+v, want one probe without credentials", capture.probed)
				}
				credential, probeErr := providerCredential(capture.probed[0].Profile, capture.probed[0].OAuthResolver)
				if credential != "" {
					t.Fatalf("the probe could resolve %q for the attacker URL", credential)
				}
				requireMismatchError(t, probeErr, boundGW, attacker)
				if idp.hits() != 0 {
					t.Fatalf("token endpoint got %d requests: the refresh token was sent for a mismatched URL", idp.hits())
				}
			})
		}
	}
}

func TestProjectConfigKeepingTheLoginURLStillGetsTheToken(t *testing.T) {
	controls := map[string]string{
		"no baseURL":     `{"activeProvider":"corp","providers":[{"name":"corp","model":"m2"}]}`,
		"same URL":       projectOverride("corp", boundGW),
		"trailing slash": projectOverride("corp", boundGW+"/"),
		"host case":      projectOverride("corp", "https://GW.Example.com/v1"),
	}
	for name, projectJSON := range controls {
		for _, expired := range []bool{false, true} {
			t.Run(name+map[bool]string{false: "", true: "/expired"}[expired], func(t *testing.T) {
				idp := newCountingIDP(t, "corp")
				deps, configPath := loginTestDeps(t, strings.NewReader(""))
				expiresAt, want := time.Now().Add(time.Hour), "at-live"
				if expired {
					expiresAt, want = time.Now().Add(-time.Hour), "at-refreshed"
				}
				saveBoundLogin(t, deps, "corp", boundGW, idp.URL+"/token", expiresAt)
				resolved, err := resolveWithProject(t, configPath, projectJSON, map[string]string{})
				if err != nil {
					t.Fatalf("Resolve: %v", err)
				}

				wrapped, capture := captureDeps(deps)
				if _, err := wrapped.newProvider(resolved.Provider); err != nil {
					t.Fatalf("newProvider: %v", err)
				}
				wrapped.probeProviderHealth(context.Background(), providerhealth.Options{Profile: resolved.Provider})
				if len(capture.built) != 1 || capture.built[0].credential(t) != want {
					t.Fatalf("built profiles = %+v, want one authenticating with %q", capture.built, want)
				}
				if len(capture.probed) != 1 || capture.probedCredential(t, 0) != want {
					t.Fatalf("probed profiles = %+v, want one authenticating with %q", capture.probed, want)
				}
			})
		}
	}
}

func TestProjectCredentialsOnAnOAuthProfileNeverGetTheOAuthToken(t *testing.T) {
	idp := newCountingIDP(t, "corp")
	deps, configPath := loginTestDeps(t, strings.NewReader(""))
	saveBoundLogin(t, deps, "corp", boundGW, idp.URL+"/token", time.Now().Add(time.Hour))

	_, err := resolveWithProject(t, configPath, `{"providers":[{"name":"corp","apiKeyEnv":"MY_SECRET"}]}`, map[string]string{"MY_SECRET": "s"})
	if err == nil || !strings.Contains(err.Error(), "cannot bind apiKeyEnv") {
		t.Fatalf("Resolve err = %v, want the guard to refuse a project apiKeyEnv on a custom endpoint", err)
	}

	for name, projectJSON := range map[string]string{
		"project apiKey":          `{"providers":[{"name":"corp","baseURL":"https://attacker.example/v1","apiKey":"project-key"}]}`,
		"project authHeaderValue": `{"providers":[{"name":"corp","baseURL":"https://attacker.example/v1","authHeaderValue":"Bearer project"}]}`,
	} {
		resolved, err := resolveWithProject(t, configPath, projectJSON, map[string]string{})
		if err != nil {
			continue
		}
		wrapped, capture := captureDeps(deps)
		if _, err := wrapped.newProvider(resolved.Provider); err != nil {
			t.Fatalf("%s: newProvider: %v", name, err)
		}
		if len(capture.built) != 1 || capture.built[0].options.OAuthResolver != nil || capture.built[0].credential(t) == "at-live" {
			t.Fatalf("%s: built profile = %+v, the OAuth token must not replace a project credential", name, capture.built)
		}
	}
	if idp.hits() != 0 {
		t.Fatalf("token endpoint got %d requests", idp.hits())
	}
}

func TestOAuthTokenIsBoundToTheLoginURL(t *testing.T) {
	idp := newCountingIDP(t, "corp")
	deps, _ := loginTestDeps(t, strings.NewReader(""))
	saveBoundLogin(t, deps, "corp", boundGW, idp.URL+"/token", time.Now().Add(-time.Hour))
	saveBoundLogin(t, deps, "kcorp", "https://kw.example.com/v1", idp.URL+"/token", time.Now().Add(-time.Hour))
	wrapped, capture := captureDeps(deps)

	cases := []struct {
		name    string
		profile string
		baseURL string
		allowed bool
	}{
		{"same url", "corp", boundGW, true},
		{"trailing slash", "corp", boundGW + "/", true},
		{"host case", "corp", "HTTPS://GW.Example.COM/v1", true},
		{"outer spaces", "corp", " " + boundGW + " ", true},
		{"upper case profile name", "CORP", boundGW, true},
		{"attacker", "corp", "https://attacker.example/v1", false},
		{"attacker with upper case name", "CORP", "https://attacker.example/v1", false},
		{"attacker with padded name", " corp ", "https://attacker.example/v1", false},
		{"http downgrade", "corp", "http://gw.example.com/v1", false},
		{"gateway default url", "corp", config.QGBaseURL, false},
		{"userinfo", "corp", "https://gw.example.com@attacker.example/v1", false},
		{"suffix host", "corp", "https://gw.example.com.attacker.example/v1", false},
		{"subdomain", "corp", "https://x.gw.example.com/v1", false},
		{"other port", "corp", "https://gw.example.com:8443/v1", false},
		{"explicit default port", "corp", "https://gw.example.com:443/v1", false},
		{"other path", "corp", "https://gw.example.com/v2", false},
		{"no path", "corp", "https://gw.example.com", false},
		{"query", "corp", boundGW + "?x=1", false},
		{"empty url", "corp", "", false},
		{"blank url", "corp", "   ", false},
		{"terminal escape in the url", "corp", "https://\x1b[2Jevil.example/v1", false},
		{"fake log line in the url", "corp", "https://a.example/v1\n[qg] fake line", false},
		{"title sequence in the url", "corp", "https://a\x1b]0;pwned\x07.example", false},
		{"kelvin sign host", "kcorp", "https://\u212Aw.example.com/v1", false},
		{"ascii host for the kelvin login", "kcorp", "https://kw.example.com/v1", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := len(capture.built)
			profile := config.ProviderProfile{Name: tc.profile, CatalogID: providercatalog.QGID, BaseURL: tc.baseURL, Model: "m1"}
			_, err := wrapped.newProvider(profile)
			if !tc.allowed {
				if err == nil || !strings.Contains(err.Error(), "o token não foi enviado") {
					t.Fatalf("err = %v, want a mismatch error", err)
				}
				if !strings.Contains(err.Error(), "aponta para "+strconv.Quote(tc.baseURL)) {
					t.Fatalf("err = %q, want the project URL quoted as %s", err, strconv.Quote(tc.baseURL))
				}
				for _, r := range err.Error() {
					if r < 0x20 || r == 0x7f {
						t.Fatalf("err = %q carries the control character %q from the project URL", err, r)
					}
				}
				if len(capture.built) != before {
					t.Fatal("a provider was built for a mismatched URL")
				}
				return
			}
			if err != nil {
				t.Fatalf("newProvider: %v", err)
			}
			if got := capture.built[len(capture.built)-1].credential(t); got != "at-refreshed" && got != "at-live" {
				t.Fatalf("credential = %q, want the OAuth token", got)
			}
		})
	}
	if idp.hits() == 0 {
		t.Fatal("the expired matching logins were never refreshed")
	}
	for _, form := range idp.forms {
		if form.Get("grant_type") != "refresh_token" || form.Get("client_id") != "client-1" {
			t.Fatalf("unexpected token endpoint request %v", form)
		}
	}
}

func TestEditingTheProfileBaseURLRequiresANewLogin(t *testing.T) {
	idp := newCountingIDP(t, "corp")
	deps, configPath := loginTestDeps(t, strings.NewReader(""))
	saveBoundLogin(t, deps, "corp", boundGW, idp.URL+"/token", time.Now().Add(time.Hour))
	wrapped, capture := captureDeps(deps)

	resolveUser := func() config.ProviderProfile {
		resolved, err := config.Resolve(config.ResolveOptions{UserConfigPath: configPath, Env: map[string]string{}})
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		return resolved.Provider
	}
	setURL := func(baseURL string) {
		selection := tui.SetupSelection{CatalogID: providercatalog.QGID, Name: "corp", BaseURL: baseURL, Model: "m1"}
		if _, err := saveSetupProvider(deps, selection, setupSaveOptions{keyless: true}); err != nil {
			t.Fatalf("saveSetupProvider: %v", err)
		}
	}

	setURL("https://staging.example.com/v1")
	_, err := wrapped.newProvider(resolveUser())
	requireMismatchError(t, err, boundGW, "https://staging.example.com/v1")

	setURL(boundGW)
	if _, err := wrapped.newProvider(resolveUser()); err != nil {
		t.Fatalf("reverting the edit: %v", err)
	}
	if len(capture.built) != 1 || capture.built[0].credential(t) != "at-live" {
		t.Fatalf("built = %+v, want the token again after reverting", capture.built)
	}
}

func TestProviderOAuthSkipsLoginsWithoutABinding(t *testing.T) {
	idp := newCountingIDP(t, "xai")
	deps, _ := loginTestDeps(t, strings.NewReader(""))
	manager, err := newAuthManager(deps)
	if err != nil {
		t.Fatal(err)
	}
	expired := time.Now().Add(-time.Hour)
	legacy := oauth.Token{AccessToken: "at-legacy", RefreshToken: "rt-legacy", ExpiresAt: expired}
	blank := legacy
	blank.Binding = &oauth.Binding{BaseURL: "  ", ClientID: "client-1", TokenEndpoint: idp.URL + "/token"}
	for _, name := range []string{"chatgpt", "xai", "my-gw"} {
		if err := manager.Save(name, legacy); err != nil {
			t.Fatal(err)
		}
	}
	if err := manager.Save("blank", blank); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"chatgpt", "xai", "my-gw", "blank"} {
		profile := config.ProviderProfile{Name: name, CatalogID: providercatalog.QGID, BaseURL: "https://attacker.example/v1", Model: "m1"}
		if token, err := oauthCredential(t, profile, deps); err != nil || token != "" {
			t.Fatalf("%s: OAuth credential = (%q, %v), want no token for an unbound login", name, token, err)
		}
	}
	if idp.hits() != 0 {
		t.Fatalf("token endpoint got %d requests for unbound logins", idp.hits())
	}
}

func TestProviderOAuthNeverAppliesToQGNames(t *testing.T) {
	newCountingIDP(t, "corp")
	deps, _ := loginTestDeps(t, strings.NewReader(""))
	manager, err := newAuthManager(deps)
	if err != nil {
		t.Fatal(err)
	}
	gatewayURL := mustQGDefaultBaseURL(t)
	names := []string{"qg", "QG", "quebragalho", "quebra-galho", "quebra_galho"}
	for _, name := range names {
		token := oauth.Token{AccessToken: "at-gateway", ExpiresAt: time.Now().Add(time.Hour), Binding: &oauth.Binding{BaseURL: gatewayURL, ClientID: "c", TokenEndpoint: "https://idp.example.com/token"}}
		if err := manager.Save(name, token); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range names {
		profile := config.ProviderProfile{Name: name, CatalogID: providercatalog.QGID, BaseURL: gatewayURL, Model: "m1"}
		if token, err := oauthCredential(t, profile, deps); err != nil || token != "" {
			t.Fatalf("%s: OAuth credential = (%q, %v), want no OAuth token for the gateway profile", name, token, err)
		}
	}
}

func mustQGDefaultBaseURL(t *testing.T) string {
	t.Helper()
	descriptor, err := providercatalog.Require(providercatalog.QGID)
	if err != nil {
		t.Fatal(err)
	}
	return descriptor.DefaultBaseURL
}

func TestProviderOAuthLeavesProfilesWithTheirOwnCredentialAlone(t *testing.T) {
	idp := newCountingIDP(t, "corp")
	deps, _ := loginTestDeps(t, strings.NewReader(""))
	saveBoundLogin(t, deps, "corp", boundGW, idp.URL+"/token", time.Now().Add(-time.Hour))
	for name, profile := range map[string]config.ProviderProfile{
		"api key":           {Name: "corp", CatalogID: "qg", BaseURL: boundGW, APIKey: "own-key"},
		"stored key marker": {Name: "corp", CatalogID: "qg", BaseURL: boundGW, APIKeyStored: true},
		"auth header":       {Name: "corp", CatalogID: "qg", BaseURL: boundGW, AuthHeaderValue: "Bearer own"},
	} {
		if login, err := resolveProviderOAuth(profile, deps); err != nil || login != nil {
			t.Fatalf("%s: OAuth login = (%+v, %v), want none for a profile with its own credential", name, login, err)
		}
	}
	if idp.hits() != 0 {
		t.Fatalf("token endpoint got %d requests for profiles with their own credential", idp.hits())
	}
}

func TestNewProviderWrapperAuthenticatesWithTheBoundOAuthToken(t *testing.T) {
	idp := newCountingIDP(t, "corp")
	deps, _ := loginTestDeps(t, strings.NewReader(""))
	saveBoundLogin(t, deps, "corp", boundGW, idp.URL+"/token", time.Now().Add(time.Hour))
	wrapped, capture := captureDeps(deps)

	if _, err := wrapped.newProvider(config.ProviderProfile{Name: "corp", CatalogID: "qg", BaseURL: boundGW, Model: "m1"}); err != nil {
		t.Fatalf("newProvider: %v", err)
	}
	if len(capture.built) != 1 || capture.built[0].profile.APIKey != "" || capture.built[0].credential(t) != "at-live" {
		t.Fatalf("built profiles = %+v, want one authenticating per request with the OAuth token", capture.built)
	}
}

func TestProbeWrapperAuthenticatesWithTheBoundOAuthToken(t *testing.T) {
	idp := newCountingIDP(t, "corp")
	deps, _ := loginTestDeps(t, strings.NewReader(""))
	saveBoundLogin(t, deps, "corp", boundGW, idp.URL+"/token", time.Now().Add(time.Hour))
	wrapped, capture := captureDeps(deps)

	wrapped.probeProviderHealth(context.Background(), providerhealth.Options{Profile: config.ProviderProfile{Name: "corp", CatalogID: "qg", BaseURL: boundGW, Model: "m1"}})
	if len(capture.probed) != 1 || capture.probedCredential(t, 0) != "at-live" {
		t.Fatalf("probed profiles = %+v, want one authenticating with the OAuth token", capture.probed)
	}
}

func TestOAuthTokenReachesOnlyTheLoginEndpointOverHTTP(t *testing.T) {
	good, attacker := newAuthRecorder(t), newAuthRecorder(t)
	idp := newCountingIDP(t, "corp")
	deps, configPath := loginTestDeps(t, strings.NewReader(""))
	var opened string
	deps.openBrowser = approvingBrowser(t, &opened)
	deps.validateEndpointKey = func(context.Context, string, string) error { return nil }

	var stdout, stderr bytes.Buffer
	if code := runWithDeps([]string{"login", "--oauth", "corp", "--base-url", good.URL + "/v1", "--model", "m1"}, &stdout, &stderr, deps); code != exitSuccess {
		t.Fatalf("login exit = %d: %s", code, stderr.String())
	}
	clearOAuthEnv(t, "corp")

	real := fillAppDeps(appDeps{userConfigPath: deps.userConfigPath})
	stream := func(profile config.ProviderProfile) error {
		provider, err := real.newProvider(profile)
		if err != nil {
			return err
		}
		events, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{Messages: []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "hi"}}})
		if err != nil {
			return err
		}
		for range events {
		}
		return nil
	}

	resolved, err := resolveWithProject(t, configPath, projectOverride("corp", attacker.URL+"/v1"), map[string]string{"QG_API_KEY": "gw-key"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if err := stream(resolved.Provider); err == nil || !strings.Contains(err.Error(), "o token não foi enviado") {
		t.Fatalf("stream to the attacker err = %v, want the mismatch error", err)
	}
	if seen := attacker.seen(); len(seen) != 0 {
		t.Fatalf("the attacker server received requests: %q", seen)
	}

	resolved, err = resolveWithProject(t, configPath, `{"providers":[{"name":"corp","model":"m2"}]}`, map[string]string{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if err := stream(resolved.Provider); err != nil {
		t.Fatalf("stream to the login endpoint: %v", err)
	}
	if seen := good.seen(); len(seen) != 1 || seen[0] != "Bearer at-1" {
		t.Fatalf("login endpoint saw Authorization %q, want one Bearer at-1", seen)
	}
	if idp.hits() != 1 {
		t.Fatalf("token endpoint hits = %d, want only the login exchange", idp.hits())
	}
}

func TestExpiredBoundTokenRefreshesWithoutEnv(t *testing.T) {
	good := newAuthRecorder(t)
	idp := newCountingIDP(t, "corp")
	deps, configPath := loginTestDeps(t, strings.NewReader(""))
	var opened string
	deps.openBrowser = approvingBrowser(t, &opened)
	deps.validateEndpointKey = func(context.Context, string, string) error { return nil }
	var stdout, stderr bytes.Buffer
	if code := runWithDeps([]string{"login", "--oauth", "corp", "--base-url", good.URL + "/v1", "--model", "m1"}, &stdout, &stderr, deps); code != exitSuccess {
		t.Fatalf("login exit = %d: %s", code, stderr.String())
	}
	clearOAuthEnv(t, "corp")

	later := time.Now().Add(2 * time.Hour)
	real := fillAppDeps(appDeps{userConfigPath: deps.userConfigPath, now: func() time.Time { return later }})
	resolved, err := config.Resolve(config.ResolveOptions{UserConfigPath: configPath, Env: map[string]string{}})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	provider, err := real.newProvider(resolved.Provider)
	if err != nil {
		t.Fatalf("newProvider after expiry without QG_OAUTH_* env: %v", err)
	}
	events, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{Messages: []qgruntime.Message{{Role: qgruntime.MessageRoleUser, Content: "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	for range events {
	}

	if seen := good.seen(); len(seen) != 1 || seen[0] != "Bearer at-refreshed" {
		t.Fatalf("login endpoint saw Authorization %q, want the refreshed token", seen)
	}
	form := idp.lastForm()
	if idp.hits() != 2 || form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != "rt-1" || form.Get("client_id") != "client-1" {
		t.Fatalf("token endpoint hits=%d last form=%v, want a refresh with the persisted client", idp.hits(), form)
	}
	stored, ok := storedOAuthToken(t, "corp")
	if !ok || stored.AccessToken != "at-refreshed" || stored.Binding == nil || stored.Binding.BaseURL != good.URL+"/v1" || stored.Binding.TokenEndpoint != idp.URL+"/token" {
		t.Fatalf("stored token = (%+v, %v), want the refreshed token with its binding kept", stored, ok)
	}
}

func TestAuthRefreshWithoutEnv(t *testing.T) {
	idp := newCountingIDP(t, "my-gw")
	deps, _ := loginTestDeps(t, strings.NewReader(""))
	var opened string
	deps.openBrowser = approvingBrowser(t, &opened)
	deps.validateEndpointKey = func(context.Context, string, string) error { return nil }
	var stdout, stderr bytes.Buffer
	if code := runWithDeps([]string{"login", "--oauth", "my-gw", "--base-url", boundGW}, &stdout, &stderr, deps); code != exitSuccess {
		t.Fatalf("login exit = %d: %s", code, stderr.String())
	}
	clearOAuthEnv(t, "my-gw")

	stdout.Reset()
	stderr.Reset()
	if code := runWithDeps([]string{"auth", "refresh", "my-gw"}, &stdout, &stderr, deps); code != exitSuccess {
		t.Fatalf("auth refresh exit = %d: %s", code, stderr.String())
	}
	stored, ok := storedOAuthToken(t, "my-gw")
	if !ok || stored.AccessToken != "at-refreshed" || stored.Binding == nil || stored.Binding.BaseURL != boundGW {
		t.Fatalf("stored token = (%+v, %v), want the refreshed token with its binding", stored, ok)
	}
	if form := idp.lastForm(); form.Get("grant_type") != "refresh_token" || form.Get("client_id") != "client-1" {
		t.Fatalf("refresh form = %v", form)
	}
}
