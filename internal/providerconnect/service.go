package providerconnect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/oauth"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodeldiscovery"
	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
)

var (
	ErrEmptyKey          = errors.New("a chave de API está vazia")
	ErrKeyValidation     = errors.New("não foi possível validar a chave de API")
	ErrBaseURLRequired   = errors.New("este provedor precisa da URL base do endpoint")
	ErrBaseURLNotAllowed = errors.New("este provedor usa um endereço fixo; para outro endpoint use o provedor custom")
	ErrModelRequired     = errors.New("informe o modelo do perfil")
	ErrInvalidName       = errors.New("nome de perfil inválido")
)

type KeyStore interface {
	Encrypted() bool
	Get(provider string) (string, bool, error)
	Set(provider string, key string) error
	Delete(provider string) (bool, error)
}

type KeyValidator func(ctx context.Context, profile config.ProviderProfile) ([]string, error)

type Options struct {
	ConfigPath   func() (string, error)
	KeyStore     func(dir string) (KeyStore, error)
	OAuthStore   func() (*oauth.Store, error)
	OAuthManager func(store *oauth.Store, allowPresets bool) (*oauth.Manager, error)
	OAuthStorage string
	ValidateKey  KeyValidator
	Getenv       func(string) string
	Now          func() time.Time
}

type Service struct {
	options Options
}

var _ Connector = (*Service)(nil)

func New(options Options) *Service {
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.Getenv == nil {
		options.Getenv = os.Getenv
	}
	if options.ConfigPath == nil {
		options.ConfigPath = config.DefaultUserConfigPath
	}
	if options.KeyStore == nil {
		options.KeyStore = CredentialKeyStore
	}
	now := options.Now
	if options.OAuthStore == nil {
		options.OAuthStore = func() (*oauth.Store, error) {
			return oauth.NewStore(oauth.StoreOptions{Now: now})
		}
	}
	if options.OAuthManager == nil {
		options.OAuthManager = func(store *oauth.Store, allowPresets bool) (*oauth.Manager, error) {
			return oauth.NewManager(oauth.ManagerOptions{
				Store:        store,
				HTTPClient:   &http.Client{Timeout: 30 * time.Second},
				AllowPresets: allowPresets,
				Now:          now,
			})
		}
	}
	if strings.TrimSpace(options.OAuthStorage) == "" {
		options.OAuthStorage = options.Getenv("QG_OAUTH_STORAGE")
	}
	if options.ValidateKey == nil {
		options.ValidateKey = DiscoveryValidator("")
	}
	return &Service{options: options}
}

func CredentialKeyStore(dir string) (KeyStore, error) {
	store, err := config.ProviderKeyStoreAt(dir)
	if err != nil {
		return nil, err
	}
	return store, nil
}

func DiscoveryValidator(userAgent string) KeyValidator {
	client := &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return func(ctx context.Context, profile config.ProviderProfile) ([]string, error) {
		models, err := providermodeldiscovery.Discover(ctx, profile, providermodeldiscovery.Options{HTTPClient: client, UserAgent: userAgent})
		if err != nil {
			return nil, err
		}
		ids := make([]string, 0, len(models))
		for _, model := range models {
			if id := strings.TrimSpace(model.ID); id != "" {
				ids = append(ids, id)
			}
		}
		return ids, nil
	}
}

func (s *Service) Options() []Option {
	descriptors := providercatalog.All()
	options := make([]Option, 0, len(descriptors))
	for _, descriptor := range descriptors {
		if !descriptor.APIKey && descriptor.OAuth == nil {
			continue
		}
		options = append(options, Option{
			CatalogID:        descriptor.ID,
			Name:             descriptor.Name,
			APIKey:           descriptor.APIKey,
			CustomBaseURL:    descriptor.CustomBaseURL,
			DefaultBaseURL:   descriptor.DefaultBaseURL,
			OAuth:            descriptor.OAuth != nil,
			OAuthUnavailable: descriptor.OAuthUnavailable,
			Recommended:      descriptor.Recommended,
		})
	}
	return options
}

func (s *Service) ConnectAPIKey(ctx context.Context, request APIKeyRequest) (Result, error) {
	descriptor, err := lookupDescriptor(request.CatalogID)
	if err != nil {
		return Result{}, err
	}
	if !descriptor.APIKey {
		return Result{}, fmt.Errorf("%w: %s", ErrAPIKeyUnavailable, descriptor.Name)
	}
	name, err := connectProfileName(request.Name, descriptor)
	if err != nil {
		return Result{}, err
	}
	key := strings.TrimSpace(request.Key)
	if key == "" {
		return Result{}, ErrEmptyKey
	}
	baseURL, err := connectBaseURL(descriptor, request.BaseURL)
	if err != nil {
		return Result{}, err
	}
	configPath, err := s.options.ConfigPath()
	if err != nil {
		return Result{}, err
	}
	store, err := s.secureKeyStore(filepath.Dir(configPath))
	if err != nil {
		return Result{}, err
	}
	cfg, err := readUserConfig(configPath)
	if err != nil {
		return Result{}, err
	}
	existing, found := findProfile(cfg.Providers, name)
	models, err := s.options.ValidateKey(ctx, validationProfile(name, descriptor, baseURL, key))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Result{}, ctxErr
		}
		detail := redaction.RedactString(err.Error(), redaction.Options{ExtraSecretValues: []string{key}})
		return Result{}, fmt.Errorf("%w com %s: %s", ErrKeyValidation, descriptor.Name, detail)
	}
	model := strings.TrimSpace(request.Model)
	if model == "" && found && sameConnection(existing, descriptor, config.AuthMethodAPIKey) {
		model = strings.TrimSpace(existing.Model)
	}
	if model == "" {
		model = strings.TrimSpace(descriptor.DefaultModel)
	}
	if model == "" && len(models) > 0 {
		model = models[0]
	}
	if model == "" {
		return Result{}, fmt.Errorf("%w: %s não listou modelos", ErrModelRequired, descriptor.Name)
	}
	previous, hadPrevious, err := store.Get(name)
	if err != nil {
		return Result{}, secureStoreError(err, key)
	}
	if err := store.Set(name, key); err != nil {
		return Result{}, secureStoreError(err, key)
	}
	profile := config.ProviderProfile{
		Name:         name,
		CatalogID:    descriptor.ID,
		BaseURL:      baseURL,
		Model:        model,
		APIKeyStored: true,
		AuthMethod:   config.AuthMethodAPIKey,
	}
	written, err := config.ReplaceProvider(configPath, profile, request.Activate)
	if err != nil {
		return Result{}, errors.Join(err, restoreKey(store, name, previous, hadPrevious))
	}
	if found && legacyOrOAuth(existing) {
		s.dropOAuthLogin(name)
	}
	return Result{
		Name:      name,
		CatalogID: descriptor.ID,
		Method:    MethodAPIKey,
		Model:     model,
		Active:    strings.EqualFold(strings.TrimSpace(written.ActiveProvider), name),
	}, nil
}

func (s *Service) ConnectOAuth(ctx context.Context, request OAuthRequest) (Result, error) {
	descriptor, err := lookupDescriptor(request.CatalogID)
	if err != nil {
		return Result{}, err
	}
	if descriptor.OAuth == nil {
		return Result{}, fmt.Errorf("%w: %s", ErrOAuthUnavailable, OAuthUnavailableReason(descriptor))
	}
	if !request.AcceptRisk {
		return Result{}, ErrRiskNotAccepted
	}
	if strings.EqualFold(strings.TrimSpace(s.options.OAuthStorage), "file") {
		return Result{}, fmt.Errorf("%w: os logins estão configurados para texto puro (QG_OAUTH_STORAGE=file)", ErrSecureStoreRequired)
	}
	name, err := connectProfileName(request.Name, descriptor)
	if err != nil {
		return Result{}, err
	}
	configPath, err := s.options.ConfigPath()
	if err != nil {
		return Result{}, err
	}
	cfg, err := readUserConfig(configPath)
	if err != nil {
		return Result{}, err
	}
	existing, found := findProfile(cfg.Providers, name)
	tokens, err := s.options.OAuthStore()
	if err != nil {
		return Result{}, err
	}
	manager, err := s.options.OAuthManager(tokens, true)
	if err != nil {
		return Result{}, err
	}
	token, err := manager.LoginBound(ctx, descriptor.OAuth.Preset, descriptor.OAuth.BaseURL, request.Open)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Result{}, ctxErr
		}
		return Result{}, fmt.Errorf("o login com a conta de %s não foi concluído: %s", descriptor.Name, redaction.ErrorMessage(err, redaction.Options{}))
	}
	secrets := redaction.Options{ExtraSecretValues: []string{token.AccessToken, token.RefreshToken, token.IDToken}}
	model := strings.TrimSpace(request.Model)
	if model == "" && found && sameConnection(existing, descriptor, config.AuthMethodOAuth) {
		model = strings.TrimSpace(existing.Model)
	}
	if model == "" {
		model = strings.TrimSpace(descriptor.OAuth.DefaultModel)
	}
	key := oauth.ProviderKey(name)
	previous, hadPrevious, err := tokens.Load(key)
	if err != nil {
		return Result{}, errors.New(redaction.ErrorMessage(err, secrets))
	}
	if err := manager.Save(name, token); err != nil {
		return Result{}, errors.New(redaction.ErrorMessage(err, secrets))
	}
	profile := config.ProviderProfile{
		Name:       name,
		CatalogID:  descriptor.ID,
		Model:      model,
		AuthMethod: config.AuthMethodOAuth,
	}
	written, err := config.ReplaceProvider(configPath, profile, request.Activate)
	if err != nil {
		rollback := restoreToken(tokens, key, previous, hadPrevious)
		return Result{}, errors.New(redaction.ErrorMessage(errors.Join(err, rollback), secrets))
	}
	s.dropStoredKey(filepath.Dir(configPath), name)
	return Result{
		Name:      name,
		CatalogID: descriptor.ID,
		Method:    MethodOAuth,
		Model:     model,
		Active:    strings.EqualFold(strings.TrimSpace(written.ActiveProvider), name),
	}, nil
}

func (s *Service) Disconnect(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return ErrNotConnected
	}
	configPath, err := s.options.ConfigPath()
	if err != nil {
		return err
	}
	cfg, err := readUserConfig(configPath)
	if err != nil {
		return err
	}
	profile, found := findProfile(cfg.Providers, name)
	if found {
		name = strings.TrimSpace(profile.Name)
	}
	removed := false
	if oauth.ValidateProviderName(name) == nil {
		if tokens, err := s.options.OAuthStore(); err == nil {
			deleted, err := tokens.Delete(oauth.ProviderKey(name))
			if err != nil {
				return err
			}
			removed = removed || deleted
		} else if found && legacyOrOAuth(profile) {
			return err
		}
	}
	if keys, err := s.options.KeyStore(filepath.Dir(configPath)); err == nil {
		deleted, err := keys.Delete(name)
		if err != nil {
			return err
		}
		removed = removed || deleted
	} else if found && profile.APIKeyStored {
		return err
	}
	if found {
		cleared, err := config.ClearProviderInlineKey(configPath, name)
		if err != nil {
			return err
		}
		removed = removed || cleared
	}
	if !removed {
		return fmt.Errorf("%w: %s", ErrNotConnected, name)
	}
	return nil
}

func (s *Service) Status() ([]ProviderStatus, error) {
	configPath, err := s.options.ConfigPath()
	if err != nil {
		return nil, err
	}
	cfg, err := readUserConfig(configPath)
	if err != nil {
		return nil, err
	}
	return s.statuses(filepath.Dir(configPath), cfg.Providers, activeProfileName(cfg)), nil
}

func (s *Service) ProfileStatuses(profiles []config.ProviderProfile, active string) ([]ProviderStatus, error) {
	configPath, err := s.options.ConfigPath()
	if err != nil {
		return nil, err
	}
	return s.statuses(filepath.Dir(configPath), profiles, active), nil
}

func (s *Service) Profiles() ([]config.ProviderProfile, error) {
	configPath, err := s.options.ConfigPath()
	if err != nil {
		return nil, err
	}
	cfg, err := readUserConfig(configPath)
	if err != nil {
		return nil, err
	}
	saved := namedProfiles(cfg.Providers)
	statuses := s.statuses(filepath.Dir(configPath), saved, activeProfileName(cfg))
	usable := make([]config.ProviderProfile, 0, len(saved))
	for index, profile := range saved {
		if statuses[index].State == StateConnected {
			usable = append(usable, WithCatalogDefaults(profile))
		}
	}
	return usable, nil
}

func (s *Service) statuses(dir string, profiles []config.ProviderProfile, active string) []ProviderStatus {
	view := &credentialView{service: s, dir: dir, tokens: map[string]oauthLookup{}}
	rows := make([]ProviderStatus, 0, len(profiles))
	for _, profile := range namedProfiles(profiles) {
		rows = append(rows, view.status(profile, strings.EqualFold(strings.TrimSpace(profile.Name), strings.TrimSpace(active))))
	}
	return rows
}

func (s *Service) secureKeyStore(dir string) (KeyStore, error) {
	store, err := s.options.KeyStore(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrSecureStoreRequired, redaction.ErrorMessage(err, redaction.Options{}))
	}
	if !store.Encrypted() {
		return nil, fmt.Errorf("%w: o cofre de credenciais está configurado para texto puro (QG_CRED_STORAGE=file)", ErrSecureStoreRequired)
	}
	return store, nil
}

func (s *Service) dropOAuthLogin(name string) {
	if tokens, err := s.options.OAuthStore(); err == nil {
		_, _ = tokens.Delete(oauth.ProviderKey(name))
	}
}

func (s *Service) dropStoredKey(dir string, name string) {
	if store, err := s.options.KeyStore(dir); err == nil {
		_, _ = store.Delete(name)
	}
}

func ConnectCommand(profile config.ProviderProfile) string {
	descriptor, ok := providercatalog.Get(profile.CatalogID)
	if !ok {
		return "qg providers connect <catálogo>"
	}
	command := "qg providers connect " + descriptor.ID
	if profile.UsesOAuth() && descriptor.APIKey {
		command += " --oauth"
	}
	if name := strings.TrimSpace(profile.Name); name != "" && !strings.EqualFold(name, descriptor.ID) {
		if oauth.ValidateProviderName(name) != nil {
			name = "<nome>"
		}
		command += " --name " + name
	}
	return command
}

func OAuthUnavailableReason(descriptor providercatalog.Descriptor) string {
	if reason := strings.TrimSpace(descriptor.OAuthUnavailable); reason != "" {
		return reason
	}
	return ErrOAuthUnavailable.Error()
}

func WithCatalogDefaults(profile config.ProviderProfile) config.ProviderProfile {
	descriptor, ok := providercatalog.Get(profile.CatalogID)
	if !ok {
		return profile
	}
	profile.CatalogID = descriptor.ID
	transport, baseURL, model := descriptor.Transport, descriptor.DefaultBaseURL, descriptor.DefaultModel
	if profile.UsesOAuth() && descriptor.OAuth != nil {
		transport, baseURL, model = descriptor.OAuth.Transport, descriptor.OAuth.BaseURL, descriptor.OAuth.DefaultModel
	}
	explicitBaseURL := strings.TrimSpace(profile.BaseURL) != ""
	if strings.TrimSpace(string(profile.ProviderKind)) == "" && strings.TrimSpace(profile.Provider) == "" {
		profile.ProviderKind = config.ProviderKindForTransport(transport)
	}
	if !explicitBaseURL {
		profile.BaseURL = baseURL
	}
	if strings.TrimSpace(profile.Model) == "" {
		profile.Model = model
	}
	if !profile.UsesOAuth() && strings.TrimSpace(profile.APIKeyEnv) == "" && len(descriptor.AuthEnvVars) > 0 &&
		(!explicitBaseURL || config.SameBaseURL(profile.BaseURL, descriptor.DefaultBaseURL)) {
		profile.APIKeyEnv = descriptor.AuthEnvVars[0]
	}
	return profile
}

func lookupDescriptor(catalogID string) (providercatalog.Descriptor, error) {
	descriptor, ok := providercatalog.Get(catalogID)
	if !ok {
		return providercatalog.Descriptor{}, fmt.Errorf("%w: %q", ErrUnknownProvider, strings.TrimSpace(catalogID))
	}
	return descriptor, nil
}

func connectProfileName(requested string, descriptor providercatalog.Descriptor) (string, error) {
	name := strings.TrimSpace(requested)
	if name == "" {
		name = descriptor.ID
	}
	if oauth.ValidateProviderName(name) != nil {
		return "", fmt.Errorf("%w %q: use letras, números, '.', '_' ou '-' (até 64)", ErrInvalidName, name)
	}
	if reserved, ok := providercatalog.Get(name); ok && reserved.ID != descriptor.ID {
		return "", fmt.Errorf("%w %q: esse nome é de outro provedor do catálogo (%s); escolha outro com --name", ErrInvalidName, name, reserved.Name)
	}
	return name, nil
}

func connectBaseURL(descriptor providercatalog.Descriptor, requested string) (string, error) {
	baseURL := strings.TrimSpace(requested)
	if !descriptor.CustomBaseURL {
		if baseURL != "" && !config.SameBaseURL(baseURL, descriptor.DefaultBaseURL) {
			return "", fmt.Errorf("%w (%s)", ErrBaseURLNotAllowed, descriptor.Name)
		}
		return "", nil
	}
	if baseURL == "" {
		return "", fmt.Errorf("%w (%s)", ErrBaseURLRequired, descriptor.Name)
	}
	if err := ValidateBaseURL(baseURL); err != nil {
		return "", err
	}
	return baseURL, nil
}

func validationProfile(name string, descriptor providercatalog.Descriptor, baseURL string, key string) config.ProviderProfile {
	profile := config.ProviderProfile{
		Name:         name,
		CatalogID:    descriptor.ID,
		ProviderKind: config.ProviderKindForTransport(descriptor.Transport),
		BaseURL:      baseURL,
		APIKey:       key,
		AuthMethod:   config.AuthMethodAPIKey,
	}
	if profile.BaseURL == "" {
		profile.BaseURL = descriptor.DefaultBaseURL
		profile.CustomHeaders = descriptor.CustomHeaders
	}
	return profile
}

func sameConnection(existing config.ProviderProfile, descriptor providercatalog.Descriptor, method string) bool {
	return providercatalog.NormalizeID(existing.CatalogID) == descriptor.ID &&
		strings.EqualFold(strings.TrimSpace(existing.AuthMethod), method)
}

func legacyOrOAuth(profile config.ProviderProfile) bool {
	switch strings.ToLower(strings.TrimSpace(profile.AuthMethod)) {
	case config.AuthMethodOAuth:
		return true
	case config.AuthMethodAPIKey:
		return false
	default:
		return !profile.HasConfiguredCredential()
	}
}

func secureStoreError(err error, key string) error {
	return fmt.Errorf("%w: %s", ErrSecureStoreRequired, redaction.RedactString(err.Error(), redaction.Options{ExtraSecretValues: []string{key}}))
}

func restoreKey(store KeyStore, name string, previous string, hadPrevious bool) error {
	if hadPrevious {
		return store.Set(name, previous)
	}
	_, err := store.Delete(name)
	return err
}

func restoreToken(tokens *oauth.Store, key string, previous oauth.Token, hadPrevious bool) error {
	if hadPrevious {
		return tokens.Save(key, previous)
	}
	_, err := tokens.Delete(key)
	return err
}

func readUserConfig(path string) (config.FileConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return config.FileConfig{}, nil
		}
		return config.FileConfig{}, fmt.Errorf("ler a config %s: %w", path, err)
	}
	var cfg config.FileConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return config.FileConfig{}, fmt.Errorf("config inválida em %s: %w", path, err)
	}
	return cfg, nil
}

func findProfile(profiles []config.ProviderProfile, name string) (config.ProviderProfile, bool) {
	for _, profile := range profiles {
		if strings.EqualFold(strings.TrimSpace(profile.Name), name) {
			return profile, true
		}
	}
	return config.ProviderProfile{}, false
}

func activeProfileName(cfg config.FileConfig) string {
	if active := strings.TrimSpace(cfg.ActiveProvider); active != "" {
		return active
	}
	if named := namedProfiles(cfg.Providers); len(named) == 1 {
		return strings.TrimSpace(named[0].Name)
	}
	return ""
}

func namedProfiles(profiles []config.ProviderProfile) []config.ProviderProfile {
	named := make([]config.ProviderProfile, 0, len(profiles))
	for _, profile := range profiles {
		if strings.TrimSpace(profile.Name) != "" {
			named = append(named, profile)
		}
	}
	return named
}
