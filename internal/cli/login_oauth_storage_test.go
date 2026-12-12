package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/oauth"
)

func TestOAuthLoggedInProvidersMatchesAuthManagerBackend(t *testing.T) {
	for _, storage := range []string{"", "encrypted-file", "file", "Encrypted-File", "FILE"} {
		t.Run("storage="+storage, func(t *testing.T) {
			t.Setenv("QG_OAUTH_TOKENS_PATH", filepath.Join(t.TempDir(), "oauth-tokens.json"))
			t.Setenv("QG_OAUTH_STORAGE", storage)
			manager, err := newAuthManager(appDeps{})
			if err != nil {
				t.Fatalf("newAuthManager: %v", err)
			}
			if err := manager.Save("demo", oauth.Token{AccessToken: "at"}); err != nil {
				t.Fatalf("Save: %v", err)
			}
			if !oauthLoggedInProviders()["demo"] {
				t.Fatal("oauthLoggedInProviders does not see a login saved through the auth manager")
			}
		})
	}
}

func TestOAuthLoggedInProvidersIsEmptyForAnInvalidBackend(t *testing.T) {
	t.Setenv("QG_OAUTH_TOKENS_PATH", filepath.Join(t.TempDir(), "oauth-tokens.json"))
	t.Setenv("QG_OAUTH_STORAGE", "file")
	manager, err := newAuthManager(appDeps{})
	if err != nil {
		t.Fatalf("newAuthManager: %v", err)
	}
	if err := manager.Save("demo", oauth.Token{AccessToken: "at"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if !oauthLoggedInProviders()["demo"] {
		t.Fatal("precondition: the saved login must be visible with a valid backend")
	}
	t.Setenv("QG_OAUTH_STORAGE", "bogus")
	if logins := oauthLoggedInProviders(); len(logins) != 0 {
		t.Fatalf("logins = %v, want none for an invalid QG_OAUTH_STORAGE", logins)
	}
	if _, err := newAuthManager(appDeps{}); err == nil || !strings.Contains(err.Error(), "QG_OAUTH_STORAGE") {
		t.Fatalf("newAuthManager err = %v, want it to name QG_OAUTH_STORAGE", err)
	}
}

func TestOAuthLoginDefaultStorageIsEncrypted(t *testing.T) {
	idp := oauthTestEnv(t)
	t.Setenv("QG_OAUTH_STORAGE", "")
	deps, _ := loginTestDeps(t, strings.NewReader(""))
	var opened string
	deps.openBrowser = approvingBrowser(t, &opened)
	deps.validateEndpointKey = func(context.Context, string, string) error { return nil }

	var stdout, stderr bytes.Buffer
	if code := runWithDeps([]string{"login", "--oauth", "my-gw", "--base-url", boundGW}, &stdout, &stderr, deps); code != exitSuccess {
		t.Fatalf("login exit = %d: %s", code, stderr.String())
	}
	path := os.Getenv("QG_OAUTH_TOKENS_PATH")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if json.Valid(raw) {
		t.Fatalf("the token file is plaintext JSON: %s", raw)
	}
	for _, secret := range []string{"at-1", "rt-1", "client-1", idp.URL, "gw.example.com"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("the token file contains %q in the clear", secret)
		}
	}
	if _, err := os.Stat(path + ".secret"); err != nil {
		t.Fatalf("the per-user secret is missing: %v", err)
	}
	if !oauthLoggedInProviders()["my-gw"] {
		t.Fatal("oauthLoggedInProviders does not see the encrypted login")
	}
	stdout.Reset()
	if code := runWithDeps([]string{"auth", "status"}, &stdout, &stderr, deps); code != exitSuccess || !strings.Contains(stdout.String(), "my-gw") {
		t.Fatalf("auth status exit=%d stdout=%q, want it to list my-gw", code, stdout.String())
	}
}

func TestProviderOAuthSkipsWhenTheStoreIsUnusable(t *testing.T) {
	deps, _ := loginTestDeps(t, strings.NewReader(""))
	profile := config.ProviderProfile{Name: "ollama", CatalogID: "ollama", BaseURL: "http://127.0.0.1:11434/v1", Model: "m"}

	t.Setenv("QG_OAUTH_TOKENS_PATH", filepath.Join(t.TempDir(), "oauth-tokens.json"))
	t.Setenv("QG_OAUTH_STORAGE", "bogus")
	if login, err := resolveProviderOAuth(profile, deps); err != nil || login != nil {
		t.Fatalf("invalid storage: OAuth login = (%+v, %v), want the keyless profile left alone", login, err)
	}

	t.Setenv("QG_OAUTH_STORAGE", "file")
	if err := os.WriteFile(os.Getenv("QG_OAUTH_TOKENS_PATH"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if login, err := resolveProviderOAuth(profile, deps); err != nil || login != nil {
		t.Fatalf("corrupt store: OAuth login = (%+v, %v), want the keyless profile left alone", login, err)
	}
	account := config.ProviderProfile{Name: "chatgpt", CatalogID: "chatgpt", Model: "gpt-5.5", AuthMethod: config.AuthMethodOAuth}
	if _, err := resolveProviderOAuth(account, deps); err == nil || !strings.Contains(err.Error(), "chatgpt") {
		t.Fatalf("corrupt store with an account-login profile: err = %v, want a clear error instead of an unauthenticated provider", err)
	}
}

func TestAuthHelpDescribesEncryptedStorage(t *testing.T) {
	var auth bytes.Buffer
	if err := writeAuthHelp(&auth); err != nil {
		t.Fatal(err)
	}
	flat := strings.Join(strings.Fields(auth.String()), " ")
	for _, want := range []string{"criptografados em repouso por padrão", "QG_OAUTH_STORAGE=file grava em texto puro", "criptografado na próxima gravação", "QG_OAUTH_STORAGE=encrypted-file"} {
		if !strings.Contains(flat, want) {
			t.Errorf("auth help lacks %q", want)
		}
	}
}

func TestAuthHelpDoesNotClaimOAuthLoginIsGone(t *testing.T) {
	var auth bytes.Buffer
	if err := writeAuthHelp(&auth); err != nil {
		t.Fatal(err)
	}
	flat := strings.Join(strings.Fields(auth.String()), " ")
	if strings.Contains(flat, "O login OAuth saiu") {
		t.Error("auth help still says the OAuth login is gone")
	}
	for _, want := range []string{"`qg login --oauth <perfil> --base-url <url>`", "gerenciam esses logins"} {
		if !strings.Contains(flat, want) {
			t.Errorf("auth help lacks %q", want)
		}
	}
}
