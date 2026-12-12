package oauth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

var ErrNoToken = errors.New("oauth: no stored token")

const defaultRefreshBuffer = 60 * time.Second

const oidcWellKnownPath = "/.well-known/openid-configuration"

type Manager struct {
	store        *Store
	registry     *Registry
	client       *http.Client
	env          map[string]string
	now          func() time.Time
	buffer       time.Duration
	listen       listenFunc
	refreshMu    sync.Mutex
	refreshLocks map[string]*sync.Mutex
}

type ManagerOptions struct {
	Store         *Store
	Registry      *Registry
	HTTPClient    *http.Client
	Env           map[string]string
	AllowPresets  bool
	Now           func() time.Time
	RefreshBuffer time.Duration
}

func NewManager(opts ManagerOptions) (*Manager, error) {
	if opts.Store == nil {
		return nil, fmt.Errorf("oauth: manager requires a store")
	}
	registry := opts.Registry
	if registry == nil {
		registry = NewRegistry()
	}
	client := opts.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	buffer := opts.RefreshBuffer
	if buffer <= 0 {
		buffer = defaultRefreshBuffer
	}
	env := opts.Env
	if opts.AllowPresets {
		env = envWithPresetsAllowed(env)
	}
	return &Manager{
		store: opts.Store, registry: registry, client: client,
		env: env, now: now, buffer: buffer, listen: net.Listen,
	}, nil
}

func (m *Manager) resolveEndpoints(ctx context.Context, cfg Config) (Config, error) {
	if trimmed(cfg.IssuerURL) == "" {
		return cfg, nil
	}
	if cfg.AuthorizationEndpoint != "" && cfg.TokenEndpoint != "" {
		return cfg, nil
	}
	if meta, err := m.discover(ctx, cfg.IssuerURL); err == nil {
		if cfg.AuthorizationEndpoint == "" && meta.AuthorizationEndpoint != "" {
			if err := ValidateEndpointURL(meta.AuthorizationEndpoint); err != nil {
				return cfg, fmt.Errorf("oauth: discovered authorization endpoint: %w", err)
			}
			cfg.AuthorizationEndpoint = meta.AuthorizationEndpoint
		}
		if cfg.TokenEndpoint == "" && meta.TokenEndpoint != "" {
			if err := ValidateEndpointURL(meta.TokenEndpoint); err != nil {
				return cfg, fmt.Errorf("oauth: discovered token endpoint: %w", err)
			}
			cfg.TokenEndpoint = meta.TokenEndpoint
		}
		if cfg.DeviceAuthorizationEndpoint == "" && meta.DeviceAuthorizationEndpoint != "" {
			if err := ValidateEndpointURL(meta.DeviceAuthorizationEndpoint); err != nil {
				return cfg, fmt.Errorf("oauth: discovered device authorization endpoint: %w", err)
			}
			cfg.DeviceAuthorizationEndpoint = meta.DeviceAuthorizationEndpoint
		}
	}
	return cfg, nil
}

func (m *Manager) discover(ctx context.Context, issuer string) (ServerMetadata, error) {
	meta, err := DiscoverAuthorizationServer(ctx, m.client, issuer)
	if err == nil && (meta.AuthorizationEndpoint != "" || meta.TokenEndpoint != "") {
		return meta, nil
	}
	oidcURL := strings.TrimRight(strings.TrimSpace(issuer), "/") + oidcWellKnownPath
	return fetchMetadata(ctx, m.client, oidcURL)
}

func (m *Manager) GetFresh(ctx context.Context, key string) (string, error) {
	token, err := m.loadToken(key)
	if err != nil {
		return "", err
	}
	return m.freshAccess(ctx, key, token)
}

func (m *Manager) GetFreshFor(ctx context.Context, key, baseURL string) (string, error) {
	token, err := m.loadBoundToken(key, baseURL)
	if err != nil {
		return "", err
	}
	return m.freshAccess(ctx, key, token)
}

func (m *Manager) RefreshFor(ctx context.Context, key, baseURL string) (string, error) {
	token, err := m.loadBoundToken(key, baseURL)
	if err != nil {
		return "", err
	}
	return m.refreshAndSave(ctx, key, token)
}

func (m *Manager) BoundResolver(key, baseURL string) func(ctx context.Context, forceRefresh bool) (header string, value string, ok bool, err error) {
	return func(ctx context.Context, forceRefresh bool) (string, string, bool, error) {
		access := m.GetFreshFor
		if forceRefresh {
			access = m.RefreshFor
		}
		token, err := access(ctx, key, baseURL)
		if err != nil {
			return "", "", false, err
		}
		return "Authorization", "Bearer " + token, true, nil
	}
}

func (m *Manager) loadBoundToken(key, baseURL string) (Token, error) {
	token, err := m.loadToken(key)
	if err != nil {
		return Token{}, err
	}
	if token.Binding == nil || trimmed(token.Binding.BaseURL) == "" {
		return Token{}, fmt.Errorf("%w for %q", ErrNoBinding, key)
	}
	if !token.Binding.Allows(baseURL) {
		return Token{}, &BindingMismatchError{Bound: token.Binding.BaseURL}
	}
	return token, nil
}

func (m *Manager) freshAccess(ctx context.Context, key string, token Token) (string, error) {
	if !token.NeedsRefresh(m.now(), m.buffer) {
		return token.AccessToken, nil
	}
	return m.refreshAndSave(ctx, key, token)
}

func (m *Manager) Handle401(ctx context.Context, key string) (string, error) {
	token, err := m.loadToken(key)
	if err != nil {
		return "", err
	}
	return m.refreshAndSave(ctx, key, token)
}

func (m *Manager) refreshAndSave(ctx context.Context, key string, current Token) (string, error) {
	lock := m.keyLock(key)
	lock.Lock()
	defer lock.Unlock()
	unlock, err := m.store.lockRefresh(ctx)
	if err != nil {
		return "", err
	}
	defer unlock()
	stored, err := m.loadToken(key)
	if err != nil {
		return "", err
	}
	if !sameGrant(stored, current) {
		if err := keepsBinding(key, current, stored); err != nil {
			return "", err
		}
		if !stored.NeedsRefresh(m.now(), m.buffer) {
			return stored.AccessToken, nil
		}
	}
	cfg, err := m.resolveConfigForToken(ctx, key, stored)
	if err != nil {
		return "", err
	}
	refreshed, err := Refresh(ctx, m.client, cfg, stored, m.now)
	if err != nil {
		return "", err
	}
	saved, err := m.store.swap(key, stored, refreshed)
	if err != nil {
		return "", err
	}
	if !sameGrant(saved, refreshed) {
		if err := keepsBinding(key, current, saved); err != nil {
			return "", err
		}
	}
	return saved.AccessToken, nil
}

func sameGrant(a, b Token) bool {
	return a.AccessToken == b.AccessToken && a.RefreshToken == b.RefreshToken
}

func keepsBinding(key string, current, stored Token) error {
	if current.Binding == nil || trimmed(current.Binding.BaseURL) == "" {
		return nil
	}
	if stored.Binding == nil || trimmed(stored.Binding.BaseURL) == "" {
		return fmt.Errorf("%w for %q", ErrNoBinding, key)
	}
	if !stored.Binding.Allows(current.Binding.BaseURL) {
		return &BindingMismatchError{Bound: stored.Binding.BaseURL}
	}
	return nil
}

func (m *Manager) keyLock(key string) *sync.Mutex {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	if m.refreshLocks == nil {
		m.refreshLocks = map[string]*sync.Mutex{}
	}
	lock, ok := m.refreshLocks[key]
	if !ok {
		lock = &sync.Mutex{}
		m.refreshLocks[key] = lock
	}
	return lock
}

func (m *Manager) loadToken(key string) (Token, error) {
	if err := ValidateKey(key); err != nil {
		return Token{}, err
	}
	token, ok, err := m.store.Load(key)
	if err != nil {
		return Token{}, err
	}
	if !ok {
		return Token{}, fmt.Errorf("%w for %q", ErrNoToken, key)
	}
	return token, nil
}

func (m *Manager) resolveConfigForToken(ctx context.Context, key string, token Token) (Config, error) {
	if b := token.Binding; b != nil && trimmed(b.ClientID) != "" && trimmed(b.TokenEndpoint) != "" {
		return Config{ClientID: b.ClientID, ClientSecret: b.ClientSecret, TokenEndpoint: b.TokenEndpoint}, nil
	}
	name := strings.TrimPrefix(key, KeyPrefixProvider)
	if name == key {
		return Config{}, fmt.Errorf("oauth: refresh is only supported for provider tokens (got %q)", key)
	}
	cfg, _, err := m.registry.ResolveConfig(name, m.env)
	if err != nil {
		return Config{}, err
	}
	cfg, err = m.resolveEndpoints(ctx, cfg)
	if err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (m *Manager) Logout(name string) (bool, error) {
	return m.store.Delete(ProviderKey(name))
}

func (m *Manager) Reset() error {
	if m == nil || m.store == nil {
		return nil
	}
	return m.store.Reset()
}

func (m *Manager) StatusAll() ([]Status, error) {
	return m.store.Status(KeyPrefixProvider)
}
