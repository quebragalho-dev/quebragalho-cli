package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/oauth"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providerconnect"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodeldiscovery"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/providerio"
	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
)

type providerOAuthLogin struct {
	account  string
	resolver providerio.TokenResolver
}

func (l *providerOAuthLogin) tokenResolver() providerio.TokenResolver {
	if l == nil {
		return nil
	}
	return l.resolver
}

func (l *providerOAuthLogin) providerOptions() providers.Options {
	if l == nil {
		return providers.Options{}
	}
	return providers.Options{OAuthResolver: l.resolver, OAuthAccount: l.account}
}

func resolveProviderOAuth(profile config.ProviderProfile, deps appDeps) (*providerOAuthLogin, error) {
	name := strings.TrimSpace(profile.Name)
	if name == "" || isQGGatewayName(name) || len(profile.OAuthLoginCandidates()) == 0 || oauth.ValidateProviderName(name) != nil {
		if profile.UsesOAuth() {
			return nil, oauthNotConnectedError(profile)
		}
		return nil, nil
	}
	accountLogin := profile.UsesOAuth()
	store, err := newAuthStore(deps)
	if err != nil {
		if accountLogin {
			return nil, oauthStoreError(profile, err)
		}
		return nil, nil
	}
	key := oauth.ProviderKey(name)
	token, ok, err := store.Load(key)
	switch {
	case err != nil:
		if accountLogin {
			return nil, oauthStoreError(profile, err)
		}
		return nil, nil
	case !ok, token.Binding == nil || strings.TrimSpace(token.Binding.BaseURL) == "":
		if accountLogin {
			return nil, oauthNotConnectedError(profile)
		}
		return nil, nil
	}
	baseURL := providerconnect.EffectiveBaseURL(profile)
	if !token.Binding.Allows(baseURL) {
		return nil, oauthMismatchError(profile, token.Binding.BaseURL)
	}
	manager, err := newOAuthManager(deps, store, false)
	if err != nil {
		return nil, err
	}
	bound := manager.BoundResolver(key, baseURL)
	return &providerOAuthLogin{
		account: token.Account,
		resolver: func(ctx context.Context, forceRefresh bool) (string, string, bool, error) {
			header, value, ok, err := bound(ctx, forceRefresh)
			if err != nil {
				return "", "", false, oauthResolveError(ctx, profile, err)
			}
			return header, value, ok, nil
		},
	}, nil
}

func failingTokenResolver(err error) providerio.TokenResolver {
	return func(context.Context, bool) (string, string, bool, error) {
		return "", "", false, err
	}
}

func oauthResolveError(ctx context.Context, profile config.ProviderProfile, err error) error {
	var mismatch *oauth.BindingMismatchError
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.As(err, &mismatch):
		return oauthMismatchError(profile, mismatch.Bound)
	case errors.Is(err, oauth.ErrNoToken), errors.Is(err, oauth.ErrNoBinding):
		return oauthNotConnectedError(profile)
	default:
		name := strings.ToLower(strings.TrimSpace(profile.Name))
		return fmt.Errorf("o login OAuth de %s expirou ou não pôde ser renovado; rode %s de novo. Detalhe: %s", name, oauthReloginCommand(profile), redaction.ErrorMessage(err, redaction.Options{}))
	}
}

func oauthMismatchError(profile config.ProviderProfile, bound string) error {
	name := strings.ToLower(strings.TrimSpace(profile.Name))
	return fmt.Errorf("o login OAuth de %q só vale para %q, mas o perfil aponta para %q; o token não foi enviado. Rode %s de novo, corrija o baseURL do perfil ou remova o login com `qg auth logout %s`", name, bound, profile.BaseURL, oauthReloginCommand(profile), name)
}

func oauthNotConnectedError(profile config.ProviderProfile) error {
	name := strings.TrimSpace(profile.Name)
	return fmt.Errorf("%w: o perfil %s usa login com a conta e não tem login salvo; rode %s", providerconnect.ErrNotConnected, name, oauthReloginCommand(profile))
}

func oauthStoreError(profile config.ProviderProfile, err error) error {
	return fmt.Errorf("não foi possível ler o login com a conta de %s: %s", strings.TrimSpace(profile.Name), redaction.ErrorMessage(err, redaction.Options{}))
}

func oauthReloginCommand(profile config.ProviderProfile) string {
	name := strings.ToLower(strings.TrimSpace(profile.Name))
	if !profile.UsesOAuth() {
		return fmt.Sprintf("`qg login --oauth %s --base-url <url>`", name)
	}
	return "`" + providerconnect.ConnectCommand(profile) + "`"
}

func runtimeCredentialProfile(profile config.ProviderProfile, deps appDeps) config.ProviderProfile {
	if !profile.UsesOAuth() && strings.TrimSpace(profile.APIKey) == "" {
		getenv := deps.getenv
		if getenv == nil {
			getenv = os.Getenv
		}
		profile.APIKey = profile.EnvAPIKey(getenv)
	}
	return applyStoredProviderKeyAt(profile, deps.userConfigPath)
}

func discoverProviderModelsWithCredentials(ctx context.Context, profile config.ProviderProfile, deps appDeps, catalogFallback bool) ([]providermodeldiscovery.Model, error) {
	profile = runtimeCredentialProfile(profile, deps)
	login, err := resolveProviderOAuth(profile, deps)
	if err != nil {
		return nil, err
	}
	options := providermodeldiscovery.Options{UserAgent: userAgent(), OAuthResolver: login.tokenResolver()}
	if descriptor, ok := providercatalog.Get(profile.CatalogID); ok && catalogFallback {
		return providermodeldiscovery.DiscoverCatalog(ctx, descriptor, profile, options)
	}
	return providermodeldiscovery.Discover(ctx, profile, options)
}

func newProviderConnector(deps appDeps) *providerconnect.Service {
	return providerconnect.New(providerconnect.Options{
		ConfigPath: deps.userConfigPath,
		KeyStore:   providerconnect.CredentialKeyStore,
		OAuthStore: func() (*oauth.Store, error) { return newAuthStore(deps) },
		OAuthManager: func(store *oauth.Store, allowPresets bool) (*oauth.Manager, error) {
			return newOAuthManager(deps, store, allowPresets)
		},
		OAuthStorage: os.Getenv("QG_OAUTH_STORAGE"),
		ValidateKey:  deps.validateProviderKey,
		Getenv:       deps.getenv,
		Now:          deps.now,
	})
}
