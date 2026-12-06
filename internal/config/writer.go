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
	if profile.APIKeyStored {
		for index := range cfg.Providers {
			if cfg.Providers[index].Name == profile.Name {
				cfg.Providers[index].APIKeyStored = true
				cfg.Providers[index].APIKey = ""
				break
			}
		}
	}
	if setActive || strings.TrimSpace(cfg.ActiveProvider) == "" {
		cfg.ActiveProvider = profile.Name
	}

	if err := writeConfigFile(path, cfg); err != nil {
		return FileConfig{}, err
	}
	return cfg, nil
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
	keyMigrated := false
	if cfg.Providers[index].APIKeyStored {
		if err := migrateStoredProviderKey(path, previousName, newName); err != nil {
			return FileConfig{}, fmt.Errorf("migrate stored key for %q: %w", oldName, err)
		}
		keyMigrated = true
	}
	if strings.EqualFold(strings.TrimSpace(cfg.ActiveProvider), strings.TrimSpace(previousName)) {
		cfg.ActiveProvider = newName
	}
	cfg.Providers[index].Name = newName
	if err := writeConfigFile(path, cfg); err != nil {
		if keyMigrated {
			_ = migrateStoredProviderKey(path, newName, previousName)
		}
		return FileConfig{}, err
	}
	return cfg, nil
}

func migrateStoredProviderKey(configPath string, oldName string, newName string) error {
	if strings.EqualFold(strings.TrimSpace(oldName), strings.TrimSpace(newName)) {
		return nil
	}
	store, err := ProviderKeyStoreAt(filepath.Dir(configPath))
	if err != nil {
		return err
	}
	key, ok, err := store.Get(oldName)
	if err != nil {
		return err
	}
	if !ok || strings.TrimSpace(key) == "" {
		return nil
	}
	if err := store.Set(newName, key); err != nil {
		return err
	}
	_, _ = store.Delete(oldName)
	return nil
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

func SetRecapsEnabled(path string, enabled bool) (FileConfig, error) {
	return updateConfigFile(path, func(cfg *FileConfig) error {
		v := enabled
		cfg.Preferences.Recaps = &v
		return nil
	})
}

func SetCacheWarmupEnabled(path string, enabled bool) (FileConfig, error) {
	return updateConfigFile(path, func(cfg *FileConfig) error {
		v := enabled
		cfg.Preferences.CacheWarmup = &v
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
