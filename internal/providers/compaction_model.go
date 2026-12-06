package providers

import (
	"context"
	"os"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

const CompactionModelEnv = "QG_COMPACTION_MODEL"

const compactionMainSentinel = "main"

func CompactionModelID(preference string) string {
	value := strings.TrimSpace(os.Getenv(CompactionModelEnv))
	if value == "" {
		value = strings.TrimSpace(preference)
	}
	if value == "" || strings.EqualFold(value, compactionMainSentinel) {
		return ""
	}
	return value
}

func CompactionSummarizerFactory(base config.ProviderProfile, preference string, newProvider func(config.ProviderProfile) (qgruntime.Provider, error)) func(context.Context, string) (qgruntime.Provider, error) {
	if newProvider == nil {
		return nil
	}
	return func(_ context.Context, mainModelID string) (qgruntime.Provider, error) {
		profile := base
		if strings.TrimSpace(mainModelID) != "" {
			profile.Model = mainModelID
		}
		modelID := CompactionModelID(preference)
		if modelID == "" || strings.EqualFold(modelID, strings.TrimSpace(profile.Model)) {
			return nil, nil
		}
		profile.Model = modelID
		return newProvider(profile)
	}
}
