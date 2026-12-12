package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/fsutil"
)

func updateConfigFile(path string, mutate func(*FileConfig) error) (FileConfig, error) {
	return updateConfigFileLocked(path, nil, mutate, false)
}

func updateExistingConfigFile(path string, validate func() error, mutate func(*FileConfig) error) (FileConfig, error) {
	return updateConfigFileLocked(path, validate, mutate, true)
}

func updateConfigFileLocked(path string, validate func() error, mutate func(*FileConfig) error, requireExisting bool) (result FileConfig, err error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return FileConfig{}, fmt.Errorf("config path is required")
	}
	unlock, err := lockConfigFileFn(path)
	if err != nil {
		return FileConfig{}, err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	if validate != nil {
		if err := validate(); err != nil {
			return FileConfig{}, err
		}
	}
	cfg := FileConfig{}
	data, err := os.ReadFile(path)
	if err != nil {
		if requireExisting || !os.IsNotExist(err) {
			return FileConfig{}, fmt.Errorf("read config %s: %w", path, err)
		}
	} else if err := json.Unmarshal(data, &cfg); err != nil {
		return FileConfig{}, fmt.Errorf("invalid config JSON %s: %w", path, err)
	}
	if err := mutate(&cfg); err != nil {
		return FileConfig{}, err
	}
	if err := writeConfigFile(path, cfg); err != nil {
		return FileConfig{}, err
	}
	return cfg, nil
}

func UpsertProvider(path string, profile ProviderProfile, setActive bool) (result FileConfig, err error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return FileConfig{}, fmt.Errorf("config path is required")
	}
	unlock, err := lockConfigFileFn(path)
	if err != nil {
		return FileConfig{}, err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	return upsertProviderLocked(path, profile, setActive)
}

func upsertProviderLocked(path string, profile ProviderProfile, setActive bool) (FileConfig, error) {
	profile.Name = strings.TrimSpace(profile.Name)
	if profile.Name == "" {
		return FileConfig{}, fmt.Errorf("provider name is required")
	}

	cfg := FileConfig{}
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &cfg); err != nil {
			return FileConfig{}, fmt.Errorf("invalid config JSON %s: %w", path, err)
		}
	} else if !os.IsNotExist(err) {
		return FileConfig{}, fmt.Errorf("read config %s: %w", path, err)
	}

	mergeProvider(&cfg, profile)
	for index := range cfg.Providers {
		if cfg.Providers[index].Name != profile.Name {
			continue
		}
		cfg.Providers[index].AuthMethod = profile.AuthMethod
		if profile.APIKeyStored {
			cfg.Providers[index].APIKeyStored = true
			cfg.Providers[index].APIKey = ""
		}
		break
	}
	if setActive || strings.TrimSpace(cfg.ActiveProvider) == "" {
		cfg.ActiveProvider = profile.Name
	}

	if err := writeConfigFile(path, cfg); err != nil {
		return FileConfig{}, err
	}
	return cfg, nil
}

func ReplaceProvider(path string, profile ProviderProfile, setActive bool) (FileConfig, error) {
	profile.Name = strings.TrimSpace(profile.Name)
	return updateConfigFileLocked(path, func() error {
		if profile.Name == "" {
			return fmt.Errorf("provider name is required")
		}
		return nil
	}, func(cfg *FileConfig) error {
		providers := make([]ProviderProfile, 0, len(cfg.Providers)+1)
		placed := false
		for _, existing := range cfg.Providers {
			if !strings.EqualFold(strings.TrimSpace(existing.Name), profile.Name) {
				providers = append(providers, existing)
				continue
			}
			if !placed {
				providers = append(providers, profile)
				placed = true
			}
		}
		if !placed {
			providers = append(providers, profile)
		}
		cfg.Providers = providers
		active := strings.TrimSpace(cfg.ActiveProvider)
		if setActive || active == "" || strings.EqualFold(active, profile.Name) {
			cfg.ActiveProvider = profile.Name
		}
		return nil
	}, false)
}

func SetActiveProvider(path string, name string) (FileConfig, error) {
	return updateExistingConfigFile(path, func() error {
		name = strings.TrimSpace(name)
		if name == "" {
			return fmt.Errorf("provider name is required")
		}
		return nil
	}, func(cfg *FileConfig) error {
		for _, provider := range cfg.Providers {
			if strings.EqualFold(provider.Name, name) {
				cfg.ActiveProvider = provider.Name
				return nil
			}
		}
		return fmt.Errorf("provider %q not found", name)
	})
}

func ProviderPersisted(path string, name string) (bool, error) {
	path = strings.TrimSpace(path)
	name = strings.TrimSpace(name)
	if path == "" || name == "" {
		return false, nil
	}
	cfg, err := loadConfigFile(path)
	if err != nil {
		return false, err
	}
	for _, provider := range cfg.Providers {
		if strings.EqualFold(strings.TrimSpace(provider.Name), name) {
			return true, nil
		}
	}
	return false, nil
}

func RemoveProvider(path string, name string) (FileConfig, error) {
	return updateExistingConfigFile(path, func() error {
		name = strings.TrimSpace(name)
		if name == "" {
			return fmt.Errorf("provider name is required")
		}
		return nil
	}, func(cfg *FileConfig) error {
		index := -1
		for i, provider := range cfg.Providers {
			if strings.EqualFold(strings.TrimSpace(provider.Name), name) {
				index = i
				break
			}
		}
		if index < 0 {
			return fmt.Errorf("provider %q not found", name)
		}
		removed := cfg.Providers[index]
		cfg.Providers = append(cfg.Providers[:index], cfg.Providers[index+1:]...)
		if strings.EqualFold(strings.TrimSpace(cfg.ActiveProvider), strings.TrimSpace(removed.Name)) {
			cfg.ActiveProvider = ""
			if len(cfg.Providers) > 0 {
				cfg.ActiveProvider = cfg.Providers[0].Name
			}
		}
		return nil
	})
}

func RenameProvider(path string, oldName string, newName string) (result FileConfig, err error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return FileConfig{}, fmt.Errorf("config path is required")
	}
	unlock, err := lockConfigFileFn(path)
	if err != nil {
		return FileConfig{}, err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	store, err := ProviderKeyStoreAt(filepath.Dir(path))
	if err != nil {
		return FileConfig{}, err
	}
	return renameProviderWithStore(path, oldName, newName, store)
}

type storedCredentialBackend interface {
	Get(provider string) (string, bool, error)
	Set(provider string, key string) error
	Delete(provider string) (bool, error)
}

func renameProviderWithStore(path string, oldName string, newName string, store storedCredentialBackend) (FileConfig, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return FileConfig{}, fmt.Errorf("config path is required")
	}
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if oldName == "" || newName == "" {
		return FileConfig{}, fmt.Errorf("provider names are required")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return FileConfig{}, fmt.Errorf("read config %s: %w", path, err)
	}
	cfg := FileConfig{}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return FileConfig{}, fmt.Errorf("invalid config JSON %s: %w", path, err)
	}

	index := -1
	for i, provider := range cfg.Providers {
		providerName := strings.TrimSpace(provider.Name)
		if strings.EqualFold(providerName, oldName) {
			index = i
			continue
		}
		if strings.EqualFold(providerName, newName) {
			return FileConfig{}, fmt.Errorf("provider %q already exists", newName)
		}
	}
	if index < 0 {
		return FileConfig{}, fmt.Errorf("provider %q not found", oldName)
	}
	if strings.EqualFold(oldName, newName) && cfg.Providers[index].Name == newName {
		return cfg, nil
	}

	previousName := cfg.Providers[index].Name
	if !cfg.Providers[index].APIKeyStored || strings.EqualFold(previousName, newName) {
		applyProviderRename(&cfg, index, previousName, newName)
		if err := writeConfigFile(path, cfg); err != nil {
			return FileConfig{}, err
		}
		return cfg, nil
	}
	if store == nil {
		return FileConfig{}, fmt.Errorf("credential store is required to rename %q", oldName)
	}

	key, ok, err := store.Get(previousName)
	if err != nil {
		return FileConfig{}, err
	}
	if !ok || strings.TrimSpace(key) == "" {
		applyProviderRename(&cfg, index, previousName, newName)
		if err := writeConfigFile(path, cfg); err != nil {
			return FileConfig{}, err
		}
		return cfg, nil
	}

	if err := store.Set(newName, key); err != nil {
		return FileConfig{}, err
	}
	applyProviderRename(&cfg, index, previousName, newName)
	if err := writeConfigFile(path, cfg); err != nil {
		return FileConfig{}, resolveRenameWriteError(path, newName, previousName, store, err)
	}
	if _, err := store.Delete(previousName); err != nil {
		return cfg, fmt.Errorf("provider %q renamed to %q, but the old stored key could not be deleted and remains duplicated: %w", oldName, newName, err)
	}
	return cfg, nil
}

func applyProviderRename(cfg *FileConfig, index int, previousName string, newName string) {
	if strings.EqualFold(strings.TrimSpace(cfg.ActiveProvider), strings.TrimSpace(previousName)) {
		cfg.ActiveProvider = newName
	}
	cfg.Providers[index].Name = newName
}

func resolveRenameWriteError(path string, newName string, previousName string, store storedCredentialBackend, writeErr error) error {
	usesNew, usesOld, verified := diskProviderNames(path, newName, previousName)
	if !verified {
		return errors.Join(writeErr, fmt.Errorf("kept the copied stored key under %q because the on-disk config could not be verified", newName))
	}
	if usesNew && !usesOld {
		if _, err := store.Delete(previousName); err != nil {
			return errors.Join(writeErr, fmt.Errorf("stored key for %q remains duplicated under the old name: %w", previousName, err))
		}
		return writeErr
	}
	if usesNew {
		return errors.Join(writeErr, fmt.Errorf("config on disk references both %q and %q; stored keys were kept under both names", previousName, newName))
	}
	if _, err := store.Delete(newName); err != nil {
		return errors.Join(writeErr, fmt.Errorf("orphaned stored key may remain under %q: %w", newName, err))
	}
	return writeErr
}

func diskProviderNames(path string, newName string, previousName string) (bool, bool, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, false, false
	}
	disk := FileConfig{}
	if err := json.Unmarshal(data, &disk); err != nil {
		return false, false, false
	}
	usesNew := false
	usesOld := false
	for _, provider := range disk.Providers {
		name := strings.TrimSpace(provider.Name)
		if strings.EqualFold(name, newName) {
			usesNew = true
		}
		if strings.EqualFold(name, previousName) {
			usesOld = true
		}
	}
	return usesNew, usesOld, true
}

func SetProviderModel(path string, name string, model string) (FileConfig, error) {
	return updateExistingConfigFile(path, func() error {
		name = strings.TrimSpace(name)
		if name == "" {
			return fmt.Errorf("provider name is required")
		}
		model = strings.TrimSpace(model)
		if model == "" {
			return fmt.Errorf("model is required")
		}
		return nil
	}, func(cfg *FileConfig) error {
		for index := range cfg.Providers {
			if strings.EqualFold(cfg.Providers[index].Name, name) {
				cfg.Providers[index].Model = model
				return nil
			}
		}
		return fmt.Errorf("provider %q not found", name)
	})
}

func SetFavoriteModels(path string, models []string) (FileConfig, error) {
	return updateConfigFile(path, func(cfg *FileConfig) error {
		cfg.Preferences.FavoriteModels = normalizeFavoriteModels(models)
		return nil
	})
}

func SetRecentModels(path string, entries []RecentModelEntry) (FileConfig, error) {
	return updateConfigFile(path, func(cfg *FileConfig) error {
		cfg.Preferences.RecentModels = NormalizeRecentModels(entries)
		return nil
	})
}

func SetSandboxDecisionModel(path string, model string) (FileConfig, error) {
	model = strings.TrimSpace(model)
	if err := ValidateSandboxDecisionModel(model); err != nil {
		return FileConfig{}, err
	}
	return updateConfigFile(path, func(cfg *FileConfig) error {
		cfg.Sandbox.DecisionModel = model
		return nil
	})
}

func SetRecapsEnabled(path string, enabled bool) (FileConfig, error) {
	return updateConfigFile(path, func(cfg *FileConfig) error {
		v := enabled
		cfg.Preferences.Recaps = &v
		return nil
	})
}

func SetDesktopControlEnabled(path string, enabled bool) (FileConfig, error) {
	return setLocalControlToggle(path, func(lc *LocalControlConfig) {
		lc.Desktop.Enabled = enabled
		lc.Desktop.enabledSet = true
	})
}

func SetBrowserControlEnabled(path string, enabled bool) (FileConfig, error) {
	return setLocalControlToggle(path, func(lc *LocalControlConfig) {
		lc.Browser.Enabled = enabled
		lc.Browser.enabledSet = true
	})
}

func setLocalControlToggle(path string, update func(*LocalControlConfig)) (FileConfig, error) {
	return updateConfigFile(path, func(cfg *FileConfig) error {
		update(&cfg.LocalControl)
		return nil
	})
}

func SetAutoCompactLimit(path string, limit int) (FileConfig, error) {
	return updateConfigFile(path, func(cfg *FileConfig) error {
		cfg.Preferences.AutoCompactLimit = NormalizeAutoCompactLimit(limit)
		return nil
	})
}

func SetTheme(path string, theme string) (FileConfig, error) {
	return updateConfigFile(path, func(cfg *FileConfig) error {
		cfg.Preferences.Theme = strings.TrimSpace(theme)
		return nil
	})
}

func SetResponseStyle(path string, style string) (FileConfig, error) {
	return updateConfigFile(path, func(cfg *FileConfig) error {
		cfg.Preferences.ResponseStyle = strings.TrimSpace(style)
		return nil
	})
}

func SetStatusLine(path string, statusline StatusLineConfig) (FileConfig, error) {
	statusline, _ = statusline.Adjusted()
	return updateConfigFile(path, func(cfg *FileConfig) error {
		cfg.StatusLine = statusline
		return nil
	})
}

func SetSTTModel(path string, provider STTProviderKind, model string) (FileConfig, error) {
	return updateConfigFile(path, func(cfg *FileConfig) error {
		if provider != "" {
			cfg.STT.Provider = provider
		}
		model = strings.TrimSpace(model)
		if cfg.STT.STTProvider() == STTProviderLocal {
			cfg.STT.LocalModelPath = model
		} else {
			cfg.STT.Model = model
		}
		return validateSTTConfig(cfg.STT)
	})
}

func SetSTTLocalEngine(path, binary, onlineBinary, modelPath string, streaming bool) (FileConfig, error) {
	return updateConfigFile(path, func(cfg *FileConfig) error {
		cfg.STT.Provider = STTProviderLocal
		cfg.STT.StreamProvider = STTProviderLocal
		cfg.STT.LocalBinary = strings.TrimSpace(binary)
		cfg.STT.LocalOnlineBinary = strings.TrimSpace(onlineBinary)
		cfg.STT.LocalServerBinary = ""
		cfg.STT.LocalModelPath = strings.TrimSpace(modelPath)
		s := streaming
		cfg.STT.Streaming = &s
		return validateSTTConfig(cfg.STT)
	})
}

func SetSTTProvider(path string, provider STTProviderKind) (FileConfig, error) {
	return updateConfigFile(path, func(cfg *FileConfig) error {
		cfg.STT.Provider = provider
		return validateSTTConfig(cfg.STT)
	})
}

func SetSTTVoiceMode(path string, enabled bool) (FileConfig, error) {
	return updateConfigFile(path, func(cfg *FileConfig) error {
		cfg.STT.VoiceMode = enabled
		return nil
	})
}

func normalizeFavoriteModels(models []string) []string {
	seen := map[string]bool{}
	favorites := make([]string, 0, len(models))
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model == "" || seen[model] {
			continue
		}
		seen[model] = true
		favorites = append(favorites, model)
	}
	sort.Strings(favorites)
	return favorites
}

func NormalizeRecentModels(entries []RecentModelEntry) []RecentModelEntry {
	seen := map[string]bool{}
	recent := make([]RecentModelEntry, 0, len(entries))
	for _, entry := range entries {
		provider := strings.TrimSpace(entry.Provider)
		model := strings.TrimSpace(entry.Model)
		if model == "" {
			continue
		}
		key := strings.ToLower(provider) + "\x00" + model
		if seen[key] {
			continue
		}
		seen[key] = true
		recent = append(recent, RecentModelEntry{Provider: provider, Model: model})
		if len(recent) >= MaxRecentModels {
			break
		}
	}
	return recent
}

func writeConfigFile(path string, cfg FileConfig) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config JSON: %w", err)
	}
	return writeConfigData(path, data)
}

func writeConfigData(path string, data []byte) error {
	dir := filepath.Dir(path)
	if dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create config directory %s: %w", dir, err)
		}
	}
	if len(data) == 0 || data[len(data)-1] != '\n' {
		data = append(data, '\n')
	}
	if err := fsutil.WriteFileAtomically(path, data, 0o600); err != nil {
		return fmt.Errorf("write config %s: %w", path, err)
	}
	return nil
}

func SetReasoningEffort(path, key, effort string) (FileConfig, error) {
	return updateConfigFile(path, func(cfg *FileConfig) error {
		if cfg.Preferences.ReasoningEfforts == nil {
			cfg.Preferences.ReasoningEfforts = map[string]string{}
		}
		cfg.Preferences.ReasoningEfforts[key] = effort
		return nil
	})
}
