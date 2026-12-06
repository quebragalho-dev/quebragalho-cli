package providers

import (
	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

func OptimizedTurnSessions(profile config.ProviderProfile, provider qgruntime.Provider, options Options) (qgruntime.TurnSessionProvider, bool) {
	if _, err := resolveProfile(profile, options); err != nil {
		return nil, false
	}
	return nil, false
}

func DefaultTurnSessions(profile config.ProviderProfile, provider qgruntime.Provider, options Options) qgruntime.TurnSessionProvider {
	caps, err := resolveCapabilities(profile, options)
	if err != nil {
		caps = qgruntime.ProviderCapabilities{}
	}
	return qgruntime.NewProviderTurnSessionProvider(provider, caps)
}
