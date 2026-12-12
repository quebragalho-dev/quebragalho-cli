package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/oauth"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tui"
)

func TestQGLogoutLeavesCustomEndpointOAuthLogin(t *testing.T) {
	deps, configPath := logoutEnv(t)
	saveBoundLogin(t, deps, "corp", boundGW, "https://idp.example.com/token", time.Now().Add(time.Hour))
	if _, err := saveSetupProvider(deps, tui.SetupSelection{CatalogID: providercatalog.QGID, Name: "qg", APIKey: "sk-qg"}, setupSaveOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := credentialStore(t, configPath).Get("qg"); !ok {
		t.Fatal("precondition: the qg key must be in the vault")
	}

	result, err := logoutQG(deps, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if !result.KeyRemoved || result.OAuthRemoved {
		t.Fatalf("result = %+v, want the qg key removed and no OAuth login touched", result)
	}
	if _, ok, _ := credentialStore(t, configPath).Get("qg"); ok {
		t.Error("the qg key is still in the vault")
	}
	token, ok := storedOAuthToken(t, "corp")
	if !ok || token.Binding == nil || token.Binding.BaseURL != boundGW || token.AccessToken != "at-live" {
		t.Fatalf("custom endpoint login = (%+v, %v), want it kept with its binding", token, ok)
	}
	if raw, _ := os.ReadFile(configPath); !strings.Contains(string(raw), `"corp"`) {
		t.Fatalf("the corp profile left the config: %s", raw)
	}
}

func TestAuthLogoutRemovesOAuthLoginAndBinding(t *testing.T) {
	isolateCLIUserState(t)
	deps, configPath := logoutEnv(t)
	manager, err := newAuthManager(deps)
	if err != nil {
		t.Fatal(err)
	}
	token := oauth.Token{AccessToken: "at-secret", RefreshToken: "rt-secret", ExpiresAt: time.Now().Add(time.Hour), Binding: &oauth.Binding{BaseURL: boundGW, ClientID: "client-id-secret", ClientSecret: "client-secret-value", TokenEndpoint: "https://idp.example.com/token"}}
	if err := manager.Save("corp", token); err != nil {
		t.Fatal(err)
	}
	if _, err := saveSetupProvider(deps, tui.SetupSelection{CatalogID: providercatalog.QGID, Name: "corp", BaseURL: boundGW, Model: "m1"}, setupSaveOptions{keyless: true}); err != nil {
		t.Fatal(err)
	}
	if !oauthLoggedInProviders()["corp"] {
		t.Fatal("precondition: the login must be visible")
	}

	var stdout, stderr bytes.Buffer
	if code := runWithDeps([]string{"auth", "logout", "corp"}, &stdout, &stderr, deps); code != exitSuccess {
		t.Fatalf("auth logout exit = %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Desconectado de corp") {
		t.Fatalf("stdout = %q, want the removal message", stdout.String())
	}
	if _, ok := storedOAuthToken(t, "corp"); ok {
		t.Fatal("the OAuth login survived auth logout")
	}
	if oauthLoggedInProviders()["corp"] {
		t.Fatal("oauthLoggedInProviders still lists corp")
	}
	raw, _ := os.ReadFile(os.Getenv("QG_OAUTH_TOKENS_PATH"))
	for _, leftover := range []string{"at-secret", "rt-secret", "client-id-secret", "client-secret-value", "idp.example.com"} {
		if bytes.Contains(raw, []byte(leftover)) {
			t.Fatalf("the token file still holds %q after auth logout: %s", leftover, raw)
		}
	}
	if cfg, _ := os.ReadFile(configPath); !strings.Contains(string(cfg), `"corp"`) || !strings.Contains(string(cfg), "gw.example.com") {
		t.Fatalf("the keyless profile should stay in the config: %s", cfg)
	}
}

func TestAuthResetClearsBoundLogins(t *testing.T) {
	deps, _ := logoutEnv(t)
	saveBoundLogin(t, deps, "corp", boundGW, "https://idp.example.com/token", time.Now().Add(time.Hour))
	var stdout, stderr bytes.Buffer
	if code := runWithDeps([]string{"auth", "reset", "--confirm"}, &stdout, &stderr, deps); code != exitSuccess {
		t.Fatalf("auth reset exit = %d: %s", code, stderr.String())
	}
	if _, ok := storedOAuthToken(t, "corp"); ok || oauthLoggedInProviders()["corp"] {
		t.Fatal("auth reset left the bound login behind")
	}
}

func TestLoginRejectsGatewayAliasNames(t *testing.T) {
	for _, args := range [][]string{
		{"--oauth", "quebragalho", "--base-url", boundGW},
		{"--oauth", "quebra_galho", "--base-url", boundGW},
		{"--oauth", "Quebra-Galho", "--base-url", boundGW},
		{"--oauth", "QG", "--base-url", boundGW},
		{"--name", "quebragalho", "--base-url", boundGW},
		{"--name", "quebra_galho", "--base-url", boundGW},
		{"--name", "qg", "--base-url", boundGW},
	} {
		if _, err := parseLoginArgs(args); err == nil || !strings.Contains(err.Error(), "reserved") {
			t.Errorf("parseLoginArgs(%v) err = %v, want a reserved-name error", args, err)
		}
	}
	if _, err := parseLoginArgs([]string{"--oauth", "corp-qg", "--base-url", boundGW}); err != nil {
		t.Errorf("a name merely containing qg was rejected: %v", err)
	}
}

func TestAuthStatusNeverPrintsBindingMaterial(t *testing.T) {
	deps, _ := logoutEnv(t)
	manager, err := newAuthManager(deps)
	if err != nil {
		t.Fatal(err)
	}
	bound := oauth.Token{AccessToken: "at-secret", RefreshToken: "rt-secret", ExpiresAt: time.Now().Add(time.Hour), Binding: &oauth.Binding{BaseURL: boundGW, ClientID: "client-id-secret", ClientSecret: "client-secret-value", TokenEndpoint: "https://idp.example.com/token"}}
	if err := manager.Save("corp", bound); err != nil {
		t.Fatal(err)
	}
	if err := manager.Save("legacy", oauth.Token{AccessToken: "at-legacy"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"auth", "status"}, {"auth", "status", "--json"}} {
		var stdout, stderr bytes.Buffer
		if code := runWithDeps(args, &stdout, &stderr, deps); code != exitSuccess {
			t.Fatalf("%v exit = %d: %s", args, code, stderr.String())
		}
		out := stdout.String()
		if !strings.Contains(out, "corp") || !strings.Contains(out, "legacy") {
			t.Fatalf("%v output lacks the logins: %s", args, out)
		}
		for _, hidden := range []string{"at-secret", "rt-secret", "client-id-secret", "client-secret-value", "idp.example.com", "gw.example.com", "binding"} {
			if strings.Contains(out, hidden) {
				t.Fatalf("%v output exposes %q: %s", args, hidden, out)
			}
		}
	}
}

func TestLoginOAuthOverExistingKeyProfileUsesTheToken(t *testing.T) {
	good := newAuthRecorder(t)
	newCountingIDP(t, "corp")
	deps, configPath := loginTestDeps(t, strings.NewReader(""))
	deps.validateEndpointKey = func(context.Context, string, string) error { return nil }
	var opened string
	deps.openBrowser = approvingBrowser(t, &opened)

	var stdout, stderr bytes.Buffer
	if code := runWithDeps([]string{"login", "--base-url", good.URL + "/v1", "--name", "corp", "--api-key", "old-key"}, &stdout, &stderr, deps); code != exitSuccess {
		t.Fatalf("key login exit = %d: %s", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := runWithDeps([]string{"login", "--oauth", "corp", "--base-url", good.URL + "/v1"}, &stdout, &stderr, deps); code != exitSuccess {
		t.Fatalf("oauth login exit = %d: %s", code, stderr.String())
	}

	resolved, err := config.Resolve(config.ResolveOptions{UserConfigPath: configPath, Env: map[string]string{}})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	wrapped, capture := captureDeps(deps)
	if _, err := wrapped.newProvider(resolved.Provider); err != nil {
		t.Fatalf("newProvider: %v", err)
	}
	if len(capture.built) != 1 || capture.built[0].credential(t) != "at-1" {
		t.Fatalf("built profile key = %+v, want the OAuth token and not the earlier key", capture.built)
	}
}

func TestLoginHelpDescribesBindingAndRenewal(t *testing.T) {
	var login bytes.Buffer
	if err := writeLoginHelp(&login); err != nil {
		t.Fatal(err)
	}
	flat := strings.Join(strings.Fields(login.String()), " ")
	for _, want := range []string{"sem precisar das variáveis QG_OAUTH_*", "só é usado na URL passada em --base-url", "`qg auth logout <perfil>` remove o login"} {
		if !strings.Contains(flat, want) {
			t.Errorf("login help lacks %q", want)
		}
	}
}

func TestProvidersRemoveDeletesTheOAuthLogin(t *testing.T) {
	for _, jsonOutput := range []bool{false, true} {
		t.Run(map[bool]string{false: "text", true: "json"}[jsonOutput], func(t *testing.T) {
			isolateCLIUserState(t)
			deps, configPath := logoutEnv(t)
			saveBoundLogin(t, deps, "corp", boundGW, "https://idp.example.com/token", time.Now().Add(time.Hour))
			saveBoundLogin(t, deps, "other", "https://other.example.com/v1", "https://idp.example.com/token", time.Now().Add(time.Hour))

			args := []string{"providers", "remove", "CORP"}
			if jsonOutput {
				args = append(args, "--json")
			}
			var stdout, stderr bytes.Buffer
			if code := runWithDeps(args, &stdout, &stderr, deps); code != exitSuccess {
				t.Fatalf("providers remove exit = %d: %s", code, stderr.String())
			}
			if jsonOutput {
				var payload struct {
					OAuthRemoved bool   `json:"oauthRemoved"`
					OAuthError   string `json:"oauthError"`
				}
				if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil || !payload.OAuthRemoved || payload.OAuthError != "" {
					t.Fatalf("payload = %+v (%v), want oauthRemoved from %s", payload, err, stdout.String())
				}
			} else if !strings.Contains(stdout.String(), "Login OAuth apagado.") {
				t.Fatalf("stdout = %q, want the OAuth removal reported", stdout.String())
			}
			if _, ok := storedOAuthToken(t, "corp"); ok || oauthLoggedInProviders()["corp"] {
				t.Fatal("the OAuth login survived providers remove")
			}
			raw, _ := os.ReadFile(os.Getenv("QG_OAUTH_TOKENS_PATH"))
			if bytes.Contains(raw, []byte("gw.example.com")) {
				t.Fatalf("the token file still holds the removed login's binding: %s", raw)
			}
			if _, ok := storedOAuthToken(t, "other"); !ok {
				t.Fatal("providers remove deleted another profile's login")
			}
			if cfg, _ := os.ReadFile(configPath); strings.Contains(string(cfg), `"corp"`) {
				t.Fatalf("the corp profile is still in the config: %s", cfg)
			}
		})
	}
}

func TestProvidersRemoveWarnsWhenTheOAuthStoreIsUnusable(t *testing.T) {
	isolateCLIUserState(t)
	deps, configPath := logoutEnv(t)
	saveBoundLogin(t, deps, "corp", boundGW, "https://idp.example.com/token", time.Now().Add(time.Hour))
	t.Setenv("QG_OAUTH_STORAGE", "bogus")

	var stdout, stderr bytes.Buffer
	if code := runWithDeps([]string{"providers", "remove", "corp"}, &stdout, &stderr, deps); code != exitSuccess {
		t.Fatalf("providers remove exit = %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Provedor corp removido") || strings.Contains(stdout.String(), "Login OAuth apagado.") {
		t.Fatalf("stdout = %q, want the profile removed and no claim about the login", stdout.String())
	}
	if !strings.Contains(stderr.String(), "aviso") || !strings.Contains(stderr.String(), "qg auth logout corp") {
		t.Fatalf("stderr = %q, want a warning that names qg auth logout corp", stderr.String())
	}
	if cfg, _ := os.ReadFile(configPath); strings.Contains(string(cfg), `"corp"`) {
		t.Fatalf("the corp profile is still in the config: %s", cfg)
	}
	t.Setenv("QG_OAUTH_STORAGE", "file")
	if _, ok := storedOAuthToken(t, "corp"); !ok {
		t.Fatal("the login should still be stored after the failed cleanup")
	}
}

func TestProvidersRenameMovesTheOAuthLogin(t *testing.T) {
	isolateCLIUserState(t)
	deps, configPath := logoutEnv(t)
	saveBoundLogin(t, deps, "corp", boundGW, "https://idp.example.com/token", time.Now().Add(time.Hour))

	var stdout, stderr bytes.Buffer
	if code := runWithDeps([]string{"providers", "rename", "corp", "prod"}, &stdout, &stderr, deps); code != exitSuccess {
		t.Fatalf("providers rename exit = %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Login OAuth movido") || stderr.Len() != 0 {
		t.Fatalf("stdout = %q stderr = %q, want the move reported without warnings", stdout.String(), stderr.String())
	}
	if _, ok := storedOAuthToken(t, "corp"); ok {
		t.Fatal("the old login name survived the rename")
	}
	moved, ok := storedOAuthToken(t, "prod")
	if !ok || moved.AccessToken != "at-live" || moved.Binding == nil || moved.Binding.BaseURL != boundGW {
		t.Fatalf("moved login = (%+v, %v), want the same token and binding under prod", moved, ok)
	}

	resolved, err := config.Resolve(config.ResolveOptions{UserConfigPath: configPath, Env: map[string]string{}})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	wrapped, capture := captureDeps(deps)
	if _, err := wrapped.newProvider(resolved.Provider); err != nil {
		t.Fatalf("newProvider: %v", err)
	}
	if resolved.Provider.Name != "prod" || len(capture.built) != 1 || capture.built[0].credential(t) != "at-live" {
		t.Fatalf("renamed profile %q built as %+v, want it to keep authenticating with the OAuth token", resolved.Provider.Name, capture.built)
	}
}

func TestProvidersRenameKeepsTheLoginOnACaseOnlyRename(t *testing.T) {
	isolateCLIUserState(t)
	deps, _ := logoutEnv(t)
	saveBoundLogin(t, deps, "corp", boundGW, "https://idp.example.com/token", time.Now().Add(time.Hour))

	var stdout, stderr bytes.Buffer
	if code := runWithDeps([]string{"providers", "rename", "corp", "Corp"}, &stdout, &stderr, deps); code != exitSuccess {
		t.Fatalf("providers rename exit = %d: %s", code, stderr.String())
	}
	if stderr.Len() != 0 || strings.Contains(stdout.String(), "Login OAuth") {
		t.Fatalf("stdout = %q stderr = %q, want a case-only rename to leave the login out of the report", stdout.String(), stderr.String())
	}
	if token, ok := storedOAuthToken(t, "corp"); !ok || token.AccessToken != "at-live" {
		t.Fatalf("login after a case-only rename = (%+v, %v), want it untouched", token, ok)
	}
}

func TestProvidersRenameNeverOverwritesAnExistingLogin(t *testing.T) {
	isolateCLIUserState(t)
	deps, _ := logoutEnv(t)
	saveBoundLogin(t, deps, "corp", boundGW, "https://idp.example.com/token", time.Now().Add(time.Hour))
	manager, err := newAuthManager(deps)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Save("prod", oauth.Token{AccessToken: "at-prod"}); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if code := runWithDeps([]string{"providers", "rename", "corp", "prod"}, &stdout, &stderr, deps); code != exitSuccess {
		t.Fatalf("providers rename exit = %d: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "aviso") || !strings.Contains(stderr.String(), "já existe um login OAuth chamado prod") {
		t.Fatalf("stderr = %q, want a warning that the target login exists", stderr.String())
	}
	if strings.Contains(stdout.String(), "Login OAuth movido") {
		t.Fatalf("stdout = %q claims a move that did not happen", stdout.String())
	}
	if token, ok := storedOAuthToken(t, "prod"); !ok || token.AccessToken != "at-prod" {
		t.Fatalf("prod login = (%+v, %v), want it left alone", token, ok)
	}
	if token, ok := storedOAuthToken(t, "corp"); !ok || token.AccessToken != "at-live" {
		t.Fatalf("corp login = (%+v, %v), want it kept under the old name", token, ok)
	}
}
