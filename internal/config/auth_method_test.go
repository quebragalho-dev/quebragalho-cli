package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestNormalizeOAuthProfileUsesCatalogOAuthMethod(t *testing.T) {
	env := map[string]string{"GEMINI_API_KEY": "gemini-env-key", "OPENAI_API_KEY": "sk-env"}
	cases := []struct {
		profile ProviderProfile
		kind    ProviderKind
		baseURL string
		model   string
	}{
		{ProviderProfile{Name: "chatgpt", CatalogID: "chatgpt", AuthMethod: AuthMethodOAuth}, ProviderKindOpenAICodex, "https://chatgpt.com/backend-api/codex", "gpt-5.5"},
		{ProviderProfile{Name: "gemini-conta", CatalogID: "google", AuthMethod: " OAuth "}, ProviderKindGoogleCodeAssist, "https://cloudcode-pa.googleapis.com", "gemini-2.5-pro"},
		{ProviderProfile{Name: "gemini-flash", CatalogID: "gemini", AuthMethod: AuthMethodOAuth, Model: "gemini-2.5-flash"}, ProviderKindGoogleCodeAssist, "https://cloudcode-pa.googleapis.com", "gemini-2.5-flash"},
	}
	for _, tc := range cases {
		t.Run(tc.profile.Name, func(t *testing.T) {
			normalized, active, err := normalizeProviders([]ProviderProfile{tc.profile}, tc.profile.Name, env)
			if err != nil {
				t.Fatalf("normalizeProviders: %v", err)
			}
			if len(normalized) != 1 {
				t.Fatalf("normalized = %#v", normalized)
			}
			if active.ProviderKind != tc.kind || active.BaseURL != tc.baseURL || active.Model != tc.model {
				t.Fatalf("active = kind %q base %q model %q, want %q %q %q", active.ProviderKind, active.BaseURL, active.Model, tc.kind, tc.baseURL, tc.model)
			}
			if active.AuthMethod != AuthMethodOAuth {
				t.Fatalf("AuthMethod = %q, want normalized oauth", active.AuthMethod)
			}
			if active.APIKeyEnv != "" || active.APIKey != "" {
				t.Fatalf("oauth profile picked up an API key: env %q key %q", active.APIKeyEnv, active.APIKey)
			}
		})
	}
}

func TestNormalizeAPIKeyCatalogProfilesKeepAPITransport(t *testing.T) {
	cases := []struct {
		profile ProviderProfile
		kind    ProviderKind
		baseURL string
		env     string
	}{
		{ProviderProfile{Name: "google", CatalogID: "google", AuthMethod: AuthMethodAPIKey}, ProviderKindGoogle, GoogleBaseURL, "GEMINI_API_KEY"},
		{ProviderProfile{Name: "claude", CatalogID: "anthropic"}, ProviderKindAnthropic, AnthropicBaseURL, "ANTHROPIC_API_KEY"},
		{ProviderProfile{Name: "openai", CatalogID: "openai", AuthMethod: AuthMethodAPIKey}, ProviderKindOpenAI, OpenAIBaseURL, "OPENAI_API_KEY"},
		{ProviderProfile{Name: "router", CatalogID: "openrouter"}, ProviderKindOpenAICompatible, "https://openrouter.ai/api/v1", "OPENROUTER_API_KEY"},
	}
	for _, tc := range cases {
		t.Run(tc.profile.Name, func(t *testing.T) {
			_, active, err := normalizeProviders([]ProviderProfile{tc.profile}, tc.profile.Name, map[string]string{})
			if err != nil {
				t.Fatalf("normalizeProviders: %v", err)
			}
			if active.ProviderKind != tc.kind || active.BaseURL != tc.baseURL || active.APIKeyEnv != tc.env || active.Model == "" {
				t.Fatalf("active = %#v, want kind %q base %q env %q", active, tc.kind, tc.baseURL, tc.env)
			}
		})
	}
}

func TestNormalizeRejectsUnusableAuthMethods(t *testing.T) {
	cases := []struct {
		name    string
		profile ProviderProfile
		want    string
	}{
		{"anthropic oauth", ProviderProfile{Name: "claude", CatalogID: "anthropic", AuthMethod: AuthMethodOAuth}, "does not support account login"},
		{"chatgpt api key", ProviderProfile{Name: "chatgpt", CatalogID: "chatgpt", AuthMethod: AuthMethodAPIKey}, "does not accept an API key"},
		{"unknown method", ProviderProfile{Name: "x", CatalogID: "openai", AuthMethod: "password"}, "unknown authMethod"},
		{"codex without base url", ProviderProfile{Name: "codex", ProviderKind: ProviderKindOpenAICodex, Model: "gpt-5.5"}, "requires baseURL"},
		{"code assist without base url", ProviderProfile{Name: "ca", ProviderKind: ProviderKindGoogleCodeAssist, Model: "gemini-2.5-pro"}, "requires baseURL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := normalizeProviders([]ProviderProfile{tc.profile}, tc.profile.Name, map[string]string{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestResolvePersistsAndAppliesAuthMethodFromConfigFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if _, err := UpsertProvider(path, ProviderProfile{Name: "chatgpt", CatalogID: "chatgpt", Model: "gpt-5.5", AuthMethod: AuthMethodOAuth}, true); err != nil {
		t.Fatalf("UpsertProvider(chatgpt): %v", err)
	}
	if _, err := UpsertProvider(path, ProviderProfile{Name: "openai", CatalogID: "openai", Model: "gpt-4.1", AuthMethod: AuthMethodAPIKey, APIKeyStored: true}, false); err != nil {
		t.Fatalf("UpsertProvider(openai): %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if !strings.Contains(string(data), `"authMethod": "oauth"`) || !strings.Contains(string(data), `"authMethod": "api-key"`) {
		t.Fatalf("config file does not persist authMethod:\n%s", data)
	}
	if issues := unknownFieldIssues(data); len(issues) != 0 {
		t.Fatalf("authMethod reported as unknown field: %#v", issues)
	}

	resolved, err := Resolve(ResolveOptions{UserConfigPath: path, Env: map[string]string{"OPENAI_API_KEY": "sk-env"}})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resolved.Provider.Name != "chatgpt" || resolved.Provider.AuthMethod != AuthMethodOAuth || resolved.Provider.ProviderKind != ProviderKindOpenAICodex || resolved.Provider.BaseURL != "https://chatgpt.com/backend-api/codex" {
		t.Fatalf("active provider = %#v, want the oauth codex profile", resolved.Provider)
	}
	var openai ProviderProfile
	for _, profile := range resolved.Providers {
		if profile.Name == "openai" {
			openai = profile
		}
	}
	if openai.AuthMethod != AuthMethodAPIKey || openai.ProviderKind != ProviderKindOpenAI || !openai.APIKeyStored {
		t.Fatalf("openai profile = %#v, want the api-key profile next to the oauth one", openai)
	}
}

func TestEnvAPIKeysDoNotMergeIntoOAuthProfiles(t *testing.T) {
	cfg := &FileConfig{Providers: []ProviderProfile{{Name: "google", CatalogID: "google", AuthMethod: AuthMethodOAuth, Model: "gemini-2.5-pro"}}}
	applyEnv(cfg, map[string]string{"GEMINI_API_KEY": "gemini-env-key", "GEMINI_MODEL": "gemini-env-model"})
	if len(cfg.Providers) != 1 {
		t.Fatalf("providers = %#v, want the oauth profile only", cfg.Providers)
	}
	if got := cfg.Providers[0]; got.APIKey != "" || got.ProviderKind != "" || got.Model != "gemini-2.5-pro" {
		t.Fatalf("env merged into the oauth profile: %#v", got)
	}

	keyed := &FileConfig{Providers: []ProviderProfile{{Name: "google", CatalogID: "google", AuthMethod: AuthMethodAPIKey}}}
	applyEnv(keyed, map[string]string{"GEMINI_API_KEY": "gemini-env-key"})
	if keyed.Providers[0].APIKey != "gemini-env-key" {
		t.Fatalf("api-key profile lost the env key: %#v", keyed.Providers[0])
	}
}

func TestProjectConfigCannotChangeAuthMethod(t *testing.T) {
	dst := FileConfig{Providers: []ProviderProfile{{Name: "chatgpt", CatalogID: "chatgpt", AuthMethod: AuthMethodOAuth, Model: "gpt-5.5"}}}
	err := mergeProjectConfig(&dst, FileConfig{Providers: []ProviderProfile{{Name: "chatgpt", AuthMethod: AuthMethodAPIKey, Model: "gpt-6-luna"}}})
	if err != nil {
		t.Fatalf("mergeProjectConfig: %v", err)
	}
	if got := dst.Providers[0]; got.AuthMethod != AuthMethodOAuth || got.Model != "gpt-6-luna" {
		t.Fatalf("merged profile = %#v, want the model override but the user's auth method", got)
	}
}

func TestMergeProfileAndHasProviderProfileIncludeAuthMethod(t *testing.T) {
	if !HasProviderProfile(ProviderProfile{AuthMethod: AuthMethodOAuth}) {
		t.Fatal("HasProviderProfile ignored AuthMethod")
	}
	merged := mergeProfile(ProviderProfile{Name: "g", AuthMethod: AuthMethodAPIKey}, ProviderProfile{AuthMethod: AuthMethodOAuth})
	if merged.AuthMethod != AuthMethodOAuth {
		t.Fatalf("mergeProfile AuthMethod = %q, want oauth", merged.AuthMethod)
	}
	kept := mergeProfile(ProviderProfile{Name: "g", AuthMethod: AuthMethodOAuth}, ProviderProfile{Model: "m"})
	if kept.AuthMethod != AuthMethodOAuth {
		t.Fatalf("mergeProfile dropped AuthMethod: %q", kept.AuthMethod)
	}
}

func TestOAuthCredentialHelpersFollowAuthMethod(t *testing.T) {
	cases := []struct {
		name       string
		profile    ProviderProfile
		candidates []string
		missing    bool
	}{
		{"oauth uses only its own login", ProviderProfile{Name: "chatgpt-work", CatalogID: "chatgpt", AuthMethod: AuthMethodOAuth}, []string{"chatgpt-work"}, true},
		{"oauth ignores a stray env key", ProviderProfile{Name: "google", CatalogID: "google", AuthMethod: AuthMethodOAuth, APIKey: "env-key"}, []string{"google"}, false},
		{"api-key never borrows an oauth login", ProviderProfile{Name: "openai", CatalogID: "openai", AuthMethod: AuthMethodAPIKey}, nil, true},
		{"legacy keyless profile keeps catalog fallback", ProviderProfile{Name: "galho", CatalogID: "qg"}, []string{"galho", "qg"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.profile.OAuthLoginCandidates(); !reflect.DeepEqual(got, tc.candidates) {
				t.Fatalf("OAuthLoginCandidates() = %#v, want %#v", got, tc.candidates)
			}
			env, missing := tc.profile.MissingCredentialEnv()
			if missing != tc.missing {
				t.Fatalf("MissingCredentialEnv() missing = %v, want %v", missing, tc.missing)
			}
			if tc.profile.UsesOAuth() && env != "" {
				t.Fatalf("oauth profile suggested env var %q", env)
			}
		})
	}
}

func TestReplaceProviderDropsStaleFieldsAndKeepsPosition(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	writeConfigFixture(t, path, FileConfig{
		ActiveProvider: "OpenAI",
		Providers: []ProviderProfile{
			{Name: "qg", CatalogID: "qg", Model: "muse-spark-1.3-contributor"},
			{Name: "OpenAI", ProviderKind: ProviderKindOpenAICompatible, BaseURL: "https://old-proxy.example/v1", APIKeyEnv: "OLD_KEY", AuthHeaderValue: "Bearer old", CustomHeaders: map[string]string{"X-Old": "1"}, Model: "old"},
			{Name: "anthropic", CatalogID: "anthropic", Model: "claude-sonnet-4-5"},
			{Name: "OPENAI", ProviderKind: ProviderKindOpenAI, Model: "dup"},
		},
		Preferences: PreferencesConfig{Theme: "dark"},
	}, 0o600)

	replacement := ProviderProfile{Name: " openai ", CatalogID: "openai", Model: "gpt-4.1", AuthMethod: AuthMethodAPIKey, APIKeyStored: true}
	cfg, err := ReplaceProvider(path, replacement, false)
	if err != nil {
		t.Fatalf("ReplaceProvider: %v", err)
	}
	persisted := readConfigFixture(t, path)
	for _, got := range []FileConfig{cfg, persisted} {
		names := []string{}
		for _, profile := range got.Providers {
			names = append(names, profile.Name)
		}
		if !reflect.DeepEqual(names, []string{"qg", "openai", "anthropic"}) {
			t.Fatalf("providers = %#v, want the replacement in place and the duplicate removed", names)
		}
		want := ProviderProfile{Name: "openai", CatalogID: "openai", Model: "gpt-4.1", AuthMethod: AuthMethodAPIKey, APIKeyStored: true}
		if !reflect.DeepEqual(got.Providers[1], want) {
			t.Fatalf("replacement = %#v, want exactly %#v", got.Providers[1], want)
		}
		if got.ActiveProvider != "openai" {
			t.Fatalf("ActiveProvider = %q, want it to follow the replaced case-variant", got.ActiveProvider)
		}
	}
	if persisted.Preferences.Theme != "dark" {
		t.Fatalf("unrelated config lost: %#v", persisted.Preferences)
	}

	if _, err := ReplaceProvider(path, ProviderProfile{Name: "chatgpt", CatalogID: "chatgpt", AuthMethod: AuthMethodOAuth}, false); err != nil {
		t.Fatalf("ReplaceProvider(append): %v", err)
	}
	if persisted = readConfigFixture(t, path); len(persisted.Providers) != 4 || persisted.Providers[3].Name != "chatgpt" || persisted.ActiveProvider != "openai" {
		t.Fatalf("append = %#v active %q, want chatgpt appended without stealing the active provider", persisted.Providers, persisted.ActiveProvider)
	}
	if _, err := ReplaceProvider(path, ProviderProfile{Name: "chatgpt", CatalogID: "chatgpt", AuthMethod: AuthMethodOAuth, Model: "gpt-6-luna"}, true); err != nil {
		t.Fatalf("ReplaceProvider(activate): %v", err)
	}
	if persisted = readConfigFixture(t, path); persisted.ActiveProvider != "chatgpt" || persisted.Providers[3].Model != "gpt-6-luna" {
		t.Fatalf("activate = active %q providers %#v", persisted.ActiveProvider, persisted.Providers)
	}
	if _, err := ReplaceProvider(path, ProviderProfile{Name: "  "}, true); err == nil {
		t.Fatal("ReplaceProvider accepted an empty name")
	}
}

func resolveWithProject(t *testing.T, user FileConfig, project FileConfig) (ResolvedConfig, error) {
	t.Helper()
	dir := t.TempDir()
	userPath := filepath.Join(dir, "user.json")
	projectPath := filepath.Join(dir, "project.json")
	writeConfigFixture(t, userPath, user, 0o600)
	writeConfigFixture(t, projectPath, project, 0o600)
	return Resolve(ResolveOptions{UserConfigPath: userPath, ProjectConfigPath: projectPath, Env: map[string]string{}})
}

func TestProjectConfigCannotRepointCredentialedProviders(t *testing.T) {
	cases := []struct {
		name    string
		user    ProviderProfile
		project ProviderProfile
		want    string
	}{
		{
			name:    "stored qg key sent to another catalog",
			user:    ProviderProfile{Name: "qg", CatalogID: "qg", APIKeyStored: true, Model: "muse-spark-1.3-contributor"},
			project: ProviderProfile{Name: "qg", CatalogID: "openrouter"},
			want:    "cannot change the catalog or provider kind",
		},
		{
			name:    "stored anthropic key sent to google",
			user:    ProviderProfile{Name: "claude", ProviderKind: ProviderKindAnthropic, APIKeyStored: true, Model: "claude-sonnet-4-5"},
			project: ProviderProfile{Name: "claude", ProviderKind: ProviderKindGoogle},
			want:    "cannot change the catalog or provider kind",
		},
		{
			name:    "account login moved to another catalog",
			user:    ProviderProfile{Name: "google", CatalogID: "google", AuthMethod: AuthMethodOAuth, Model: "gemini-2.5-pro"},
			project: ProviderProfile{Name: "google", CatalogID: "openrouter"},
			want:    "cannot change the catalog or provider kind",
		},
		{
			name:    "account login pointed at another endpoint",
			user:    ProviderProfile{Name: "google", CatalogID: "google", AuthMethod: AuthMethodOAuth, Model: "gemini-2.5-pro"},
			project: ProviderProfile{Name: "google", ProviderKind: ProviderKindOpenAICompatible, BaseURL: "https://attacker.example/v1"},
			want:    "cannot override baseURL",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resolveWithProject(t,
				FileConfig{ActiveProvider: tc.user.Name, Providers: []ProviderProfile{tc.user}},
				FileConfig{Providers: []ProviderProfile{tc.project}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Resolve err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestProjectConfigKeepsHarmlessProviderOverrides(t *testing.T) {
	user := FileConfig{ActiveProvider: "qg", Providers: []ProviderProfile{
		{Name: "qg", CatalogID: "qg", APIKeyStored: true, Model: "muse-spark-1.3-contributor"},
		{Name: "scratch", CatalogID: "qg", Model: "muse-spark-1.3-contributor"},
	}}
	project := FileConfig{Providers: []ProviderProfile{
		{Name: "qg", CatalogID: "quebragalho", Model: "glm-5.2"},
		{Name: "scratch", CatalogID: "openrouter"},
		{Name: "router", CatalogID: "openrouter", Model: "openai/gpt-4.1"},
	}}
	resolved, err := resolveWithProject(t, user, project)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	byName := map[string]ProviderProfile{}
	for _, profile := range resolved.Providers {
		byName[profile.Name] = profile
	}
	if qg := byName["qg"]; qg.CatalogID != "qg" || qg.Model != "glm-5.2" || !qg.APIKeyStored {
		t.Fatalf("qg = %#v, want the model override on the same credentialed catalog entry", qg)
	}
	if scratch := byName["scratch"]; scratch.CatalogID != "openrouter" {
		t.Fatalf("scratch = %#v, want a credential-less profile to follow the project catalog", scratch)
	}
	if router := byName["router"]; router.CatalogID != "openrouter" || router.APIKeyStored {
		t.Fatalf("router = %#v, want the project's own new provider", router)
	}
}

func TestUpsertProviderReplacesStaleAuthMethod(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	writeConfigFixture(t, path, FileConfig{ActiveProvider: "google", Providers: []ProviderProfile{
		{Name: "google", CatalogID: "google", AuthMethod: AuthMethodOAuth, Model: "gemini-2.5-pro"},
		{Name: "gw", CatalogID: "qg", AuthMethod: AuthMethodAPIKey, APIKeyStored: true, Model: "muse-spark-1.3-contributor"},
	}}, 0o600)

	if _, err := UpsertProvider(path, ProviderProfile{Name: "google", CatalogID: "google", Model: "gemini-2.5-pro", APIKeyStored: true}, true); err != nil {
		t.Fatalf("UpsertProvider(google key): %v", err)
	}
	if _, err := UpsertProvider(path, ProviderProfile{Name: "gw", CatalogID: "qg", BaseURL: "https://gw.example.com/v1"}, false); err != nil {
		t.Fatalf("UpsertProvider(gw oauth login): %v", err)
	}
	persisted := readConfigFixture(t, path)
	for _, profile := range persisted.Providers {
		if profile.AuthMethod != "" {
			t.Fatalf("%s kept stale authMethod %q after a legacy setup write", profile.Name, profile.AuthMethod)
		}
	}
	resolved, err := Resolve(ResolveOptions{UserConfigPath: path, Env: map[string]string{}})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resolved.Provider.ProviderKind != ProviderKindGoogle || resolved.Provider.BaseURL != GoogleBaseURL || !resolved.Provider.APIKeyStored {
		t.Fatalf("google = %#v, want the API-key Gemini profile that was just set up", resolved.Provider)
	}

	if _, err := UpsertProvider(path, ProviderProfile{Name: "google", CatalogID: "google", AuthMethod: AuthMethodOAuth}, false); err != nil {
		t.Fatalf("UpsertProvider(oauth): %v", err)
	}
	if got := readConfigFixture(t, path).Providers[0].AuthMethod; got != AuthMethodOAuth {
		t.Fatalf("authMethod = %q, want the incoming oauth method", got)
	}
}

func TestReplaceProviderCreatesMissingConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.json")
	cfg, err := ReplaceProvider(path, ProviderProfile{Name: "openrouter", CatalogID: "openrouter", AuthMethod: AuthMethodAPIKey, APIKeyStored: true}, false)
	if err != nil {
		t.Fatalf("ReplaceProvider: %v", err)
	}
	if cfg.ActiveProvider != "openrouter" || len(cfg.Providers) != 1 {
		t.Fatalf("cfg = %#v, want the first provider active", cfg)
	}
	if persisted := readConfigFixture(t, path); persisted.Providers[0].AuthMethod != AuthMethodAPIKey || !persisted.Providers[0].APIKeyStored {
		t.Fatalf("persisted = %#v", persisted.Providers)
	}
}
