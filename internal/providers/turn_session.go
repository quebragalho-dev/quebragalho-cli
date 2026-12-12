package providers

import (
	"os"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/envbool"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/openai"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

const chatGPTTurnSessionEnv = "QG_CHATGPT_TURN_SESSION"

func OptimizedTurnSessions(profile config.ProviderProfile, provider qgruntime.Provider, options Options) (qgruntime.TurnSessionProvider, bool) {
	resolved, err := resolveProfile(profile, options)
	if err != nil || resolved.providerKind != config.ProviderKindOpenAICodex {
		return nil, false
	}
	if !envbool.Parse(os.Getenv(chatGPTTurnSessionEnv), true) {
		return nil, false
	}
	codex, ok := provider.(*openai.CodexProvider)
	if !ok {
		return nil, false
	}
	caps, err := resolveCapabilities(profile, options)
	if err != nil {
		return nil, false
	}
	return openai.NewCodexTurnSessionProvider(codex, caps), true
}

func DefaultTurnSessions(profile config.ProviderProfile, provider qgruntime.Provider, options Options) qgruntime.TurnSessionProvider {
	caps, err := resolveCapabilities(profile, options)
	if err != nil {
		caps = qgruntime.ProviderCapabilities{}
	}
	return qgruntime.NewProviderTurnSessionProvider(provider, caps)
}
