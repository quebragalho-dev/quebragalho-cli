package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/credstore"
	"github.com/quebragalho-dev/quebragalho-cli/internal/envstr"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
)

func ProviderKeyStoreAt(dir string) (*credstore.Store, error) {
	return credstore.New(credstore.Options{Dir: dir})
}

func ProviderKeyStore() (*credstore.Store, error) {
	configPath, err := DefaultUserConfigPath()
	if err != nil {
		return nil, err
	}
	return ProviderKeyStoreAt(filepath.Dir(configPath))
}

type APIKeyGetter interface {
	Get(provider string) (string, bool, error)
}

type APIKeySetter interface {
	Set(provider, key string) error
}

func SecureProviderProfile(profile ProviderProfile, configPath string) (ProviderProfile, bool) {
	if strings.TrimSpace(profile.APIKey) == "" || strings.TrimSpace(profile.Name) == "" {
		return profile, false
	}
	store, err := ProviderKeyStoreAt(filepath.Dir(configPath))
	if err != nil {
		return profile, true
	}
	if err := store.Set(profile.Name, profile.APIKey); err != nil {
		return profile, true
	}
	secured := profile
	secured.APIKey = ""
	secured.APIKeyStored = true
	return secured, false
}

func ForgetProviderKey(provider string) (bool, error) {
	store, err := ProviderKeyStore()
	if err != nil {
		return false, err
	}
	return store.Delete(provider)
}

func ClearProviderKeyStored(path, provider string) (cleared bool, err error) {
	return mutateProviderProfile(path, provider, func(p *ProviderProfile) bool {
		if !p.APIKeyStored {
			return false
		}
		p.APIKeyStored = false
		return true
	})
}

func ClearProviderInlineKey(path, provider string) (cleared bool, err error) {
	return mutateProviderProfile(path, provider, func(p *ProviderProfile) bool {
		if p.APIKey == "" && !p.APIKeyStored {
			return false
		}
		p.APIKey, p.APIKeyStored = "", false
		return true
	})
}

func mutateProviderProfile(path, provider string, mutate func(*ProviderProfile) bool) (changed bool, err error) {
	path = strings.TrimSpace(path)
	provider = strings.TrimSpace(provider)
	if path == "" || provider == "" {
		return false, nil
	}
	unlock, err := lockConfigFileFn(path)
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("read config %s: %w", path, err)
	}
	var cfg FileConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return false, fmt.Errorf("invalid config JSON %s: %w", path, err)
	}
	for index := range cfg.Providers {
		if strings.EqualFold(strings.TrimSpace(cfg.Providers[index].Name), provider) && mutate(&cfg.Providers[index]) {
			changed = true
		}
	}
	if !changed {
		return false, nil
	}
	return true, writeConfigFile(path, cfg)
}

func MigratePlaintextProviderKeys(path string, store APIKeySetter) (count int, err error) {
	path = strings.TrimSpace(path)
	if path == "" || store == nil {
		return 0, nil
	}
	unlock, err := lockConfigFileFn(path)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("read config %s: %w", path, err)
	}
	var cfg FileConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return 0, fmt.Errorf("invalid config JSON %s: %w", path, err)
	}
	migrated := 0
	for index := range cfg.Providers {
		profile := &cfg.Providers[index]
		key := strings.TrimSpace(profile.APIKey)
		if key == "" || strings.TrimSpace(profile.Name) == "" {
			continue
		}
		if err := store.Set(profile.Name, key); err != nil {
			continue
		}
		profile.APIKey = ""
		profile.APIKeyStored = true
		migrated++
	}
	if migrated == 0 {
		return 0, nil
	}
	if err := writeConfigFile(path, cfg); err != nil {
		return migrated, fmt.Errorf("rewrite config after migration %s: %w", path, err)
	}
	return migrated, nil
}

func (profile ProviderProfile) HasConfiguredCredential() bool {
	return strings.TrimSpace(profile.APIKey) != "" ||
		profile.APIKeyStored ||
		strings.TrimSpace(profile.AuthHeaderValue) != ""
}

func (profile ProviderProfile) MissingCredentialEnv() (string, bool) {
	if profile.HasConfiguredCredential() {
		return "", false
	}
	if profile.UsesOAuth() {
		return "", true
	}
	if catalogID := strings.TrimSpace(profile.CatalogID); catalogID != "" {
		descriptor, err := providercatalog.Require(catalogID)
		if err != nil {
			return "", false
		}
		defaultEnvVar := envstr.FirstNonEmpty(descriptor.AuthEnvVars...)
		if !descriptor.RequiresAuth {
			return "", false
		}
		if envVar := strings.TrimSpace(profile.APIKeyEnv); envVar != "" {
			return envVar, true
		}
		return defaultEnvVar, true
	}

	switch profile.normalizedProviderKind() {
	case ProviderKindOpenAI, ProviderKindOpenAICompatible:
		return envstr.FirstNonEmpty(profile.APIKeyEnv, "OPENAI_API_KEY"), true
	case ProviderKindAnthropic, ProviderKindAnthropicCompat:
		return envstr.FirstNonEmpty(profile.APIKeyEnv, "ANTHROPIC_API_KEY"), true
	case ProviderKindGoogle:
		return envstr.FirstNonEmpty(profile.APIKeyEnv, "GEMINI_API_KEY"), true
	default:
		if envVar := strings.TrimSpace(profile.APIKeyEnv); envVar != "" {
			return envVar, true
		}
		return "", false
	}
}

func (profile ProviderProfile) normalizedProviderKind() ProviderKind {
	if kind := strings.TrimSpace(string(profile.ProviderKind)); kind != "" {
		return ProviderKind(strings.ToLower(kind))
	}
	if provider := strings.TrimSpace(profile.Provider); provider != "" {
		return ProviderKind(strings.ToLower(provider))
	}
	return ""
}

func (profile ProviderProfile) OAuthLoginCandidates() []string {
	switch profile.authMethod() {
	case AuthMethodOAuth:
		if name := strings.TrimSpace(profile.Name); name != "" {
			return []string{name}
		}
		return nil
	case AuthMethodAPIKey:
		return nil
	}
	if profile.HasConfiguredCredential() {
		return nil
	}
	var names []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		for _, existing := range names {
			if existing == s {
				return
			}
		}
		names = append(names, s)
	}
	add(profile.Name)
	add(profile.CatalogID)
	return names
}

func (profile ProviderProfile) EnvAPIKey(env func(string) string) string {
	if profile.targetsQGGateway() {
		if key := strings.TrimSpace(env("QG_API_KEY")); key != "" {
			return key
		}
	}
	if name := strings.TrimSpace(profile.APIKeyEnv); name != "" {
		return strings.TrimSpace(env(name))
	}
	return ""
}

func (profile ProviderProfile) targetsQGGateway() bool {
	if name := strings.TrimSpace(profile.APIKeyEnv); name == "QUEBRAGALHO_API_KEY" || name == "QG_API_KEY" {
		return true
	}
	descriptor, ok := catalogDescriptorForProfile(profile)
	if !ok || descriptor.ID != providercatalog.QGID {
		return false
	}
	return profile.usesQGGatewayBaseURL()
}

func (profile ProviderProfile) IsQGProfile() bool {
	if providercatalog.NormalizeID(profile.CatalogID) != providercatalog.QGID && providercatalog.NormalizeID(profile.Name) != providercatalog.QGID {
		return false
	}
	return profile.usesQGGatewayBaseURL()
}

func (profile ProviderProfile) usesQGGatewayBaseURL() bool {
	baseURL := strings.TrimSpace(profile.BaseURL)
	if baseURL == "" {
		return true
	}
	descriptor, ok := providercatalog.Get(providercatalog.QGID)
	return ok && SameBaseURL(baseURL, descriptor.DefaultBaseURL)
}

func ApplyStoredAPIKey(profile ProviderProfile, store APIKeyGetter) ProviderProfile {
	if store == nil || !profile.APIKeyStored || strings.TrimSpace(profile.APIKey) != "" {
		return profile
	}
	name := strings.TrimSpace(profile.Name)
	if name == "" {
		return profile
	}
	if key, ok, err := store.Get(name); err == nil && ok && strings.TrimSpace(key) != "" {
		profile.APIKey = key
	}
	return profile
}
