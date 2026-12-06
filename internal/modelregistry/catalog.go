package modelregistry

import (
	"fmt"
	"strings"
)

const DefaultModelID = "muse-spark-1.3-contributor"

const FallbackContextWindow = 200_000

func AgentContextWindow(resolved int) int {
	if resolved <= 0 {
		return FallbackContextWindow
	}
	return resolved
}

const sourceLastVerified = "2026-11-02"

const qgPricingSource = "https://api.quebragalho.dev/v1"

type ListOptions struct {
	IncludeDeprecated bool
	Provider          ProviderKind
	Capability        ModelCapability
}

func DefaultRegistry() (Registry, error) {
	return NewRegistry(DefaultModelEntries())
}

func DefaultModelEntries() []ModelEntry {
	entries := []ModelEntry{
		qgModel("muse-spark-1.3-contributor", "Muse Spark", 1_000_000, []ModelCapability{ModelCapabilityVision, ModelCapabilityReasoning}, ModelCost{InputPerMillion: 0.09, OutputPerMillion: 0.18, CachedInputPerMillion: 0.0018}, []string{"muse-spark"}),
		qgModel("muse-wonder", "Muse Wonder", 1_000_000, []ModelCapability{ModelCapabilityVision, ModelCapabilityReasoning}, ModelCost{InputPerMillion: 2.40, OutputPerMillion: 12.00, CachedInputPerMillion: 0.12}, nil),
		qgModel("claude-haiku-5.5", "Claude Haiku 5.5", 1_000_000, []ModelCapability{ModelCapabilityVision, ModelCapabilityReasoning}, ModelCost{InputPerMillion: 0.25, OutputPerMillion: 1.25, CachedInputPerMillion: 0.025}, nil),
		qgModel("deepseek-v4-pro", "DeepSeek V4 Pro", 1_000_000, []ModelCapability{ModelCapabilityReasoning}, ModelCost{InputPerMillion: 0.32, OutputPerMillion: 0.97, CachedInputPerMillion: 0.033}, nil),
		qgModel("deepseek-v4.1-flash", "DeepSeek V4.1 Flash", 1_000_000, []ModelCapability{ModelCapabilityVision, ModelCapabilityReasoning}, ModelCost{InputPerMillion: 0.14, OutputPerMillion: 0.56, CachedInputPerMillion: 0.0028}, nil),
		qgModel("gemini-4-argon", "Gemini 4 Argon", 1_000_000, []ModelCapability{ModelCapabilityVision, ModelCapabilityReasoning}, ModelCost{InputPerMillion: 1.60, OutputPerMillion: 8.00, CachedInputPerMillion: 0.08}, nil),
		qgModel("glm-5.2", "GLM 5.2", 1_000_000, []ModelCapability{ModelCapabilityReasoning}, ModelCost{InputPerMillion: 0.54, OutputPerMillion: 1.70, CachedInputPerMillion: 0.08}, nil),
		qgModel("glm-5.3", "GLM 5.3", 1_000_000, []ModelCapability{ModelCapabilityReasoning}, ModelCost{InputPerMillion: 0.54, OutputPerMillion: 1.70, CachedInputPerMillion: 0.08}, nil),
		qgModel("glm-5.3-flash", "GLM 5.3 Flash", 1_000_000, []ModelCapability{ModelCapabilityVision, ModelCapabilityReasoning}, ModelCost{InputPerMillion: 0.05, OutputPerMillion: 0.17, CachedInputPerMillion: 0.009}, nil),
		qgModel("gpt-6-luna", "GPT 6 Luna", 1_000_000, []ModelCapability{ModelCapabilityVision, ModelCapabilityReasoning}, ModelCost{InputPerMillion: 0.03, OutputPerMillion: 0.15, CachedInputPerMillion: 0.003}, nil),
		qgModel("gpt-6.1-terra", "GPT 6.1 Terra", 1_000_000, []ModelCapability{ModelCapabilityVision, ModelCapabilityReasoning}, ModelCost{InputPerMillion: 0.40, OutputPerMillion: 2.00, CachedInputPerMillion: 0.02}, nil),
		qgModel("grok-4.7", "Grok 4.7", 500_000, []ModelCapability{ModelCapabilityVision, ModelCapabilityReasoning}, ModelCost{InputPerMillion: 0.80, OutputPerMillion: 2.40, CachedInputPerMillion: 0.08}, nil),
		qgDecisionModel("jev-1.13", "Jev 1.13", 32_000, ModelCost{InputPerMillion: 0.0378, OutputPerMillion: 0, CachedInputPerMillion: 0}),
		qgDecisionModel("jev-1.14", "Jev 1.14", 32_000, ModelCost{InputPerMillion: 0.042, OutputPerMillion: 0, CachedInputPerMillion: 0}),
		qgModel("kimi-k3", "Kimi K3", 1_000_000, []ModelCapability{ModelCapabilityVision, ModelCapabilityReasoning}, ModelCost{InputPerMillion: 1.19, OutputPerMillion: 6.20, CachedInputPerMillion: 0.15}, nil),
		qgModel("kimi-k3.1-pro", "Kimi K3.1 Pro", 1_000_000, []ModelCapability{ModelCapabilityVision, ModelCapabilityReasoning}, ModelCost{InputPerMillion: 0.80, OutputPerMillion: 4.00, CachedInputPerMillion: 0.08}, nil),
		qgModel("mimo-v2.6-flash", "Mimo V2.6 Flash", 1_000_000, []ModelCapability{ModelCapabilityVision, ModelCapabilityReasoning}, ModelCost{InputPerMillion: 0.07, OutputPerMillion: 0.14, CachedInputPerMillion: 0.0014}, nil),
		qgModel("qwen3.8-omni-flash", "Qwen 3.8 Omni Flash", 1_000_000, []ModelCapability{ModelCapabilityVision, ModelCapabilityReasoning}, ModelCost{InputPerMillion: 0.063, OutputPerMillion: 0.198, CachedInputPerMillion: 0.0102}, nil),
	}
	decorateModelDepth(entries)
	return cloneModelEntries(entries)
}

func decorateModelDepth(entries []ModelEntry) {
	depth := map[string]struct {
		defaultEffort ReasoningEffort
		patterns      []string
		deprecation   *DeprecationRule
		upgradeTarget string
		efforts       []ReasoningEffort
	}{
		"muse-spark-1.3-contributor": {
			patterns: []string{`(?i)^muse[^a-z0-9]*spark$`},
		},
		"deepseek-v4.1-flash": {upgradeTarget: "deepseek-v4-pro"},
		"glm-5.2": {
			upgradeTarget: "glm-5.3",
			efforts:       []ReasoningEffort{ReasoningEffortMinimal, ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh},
		},
		"glm-5.3-flash": {upgradeTarget: "glm-5.3"},
		"gpt-6-luna": {
			upgradeTarget: "gpt-6.1-terra",
			efforts:       []ReasoningEffort{ReasoningEffortMinimal, ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh},
		},
	}
	for index := range entries {
		extra, ok := depth[entries[index].ID]
		if !ok {
			continue
		}
		if extra.defaultEffort != "" {
			entries[index].DefaultReasoningEffort = extra.defaultEffort
		}
		if len(extra.patterns) > 0 {
			entries[index].MatchPatterns = append(entries[index].MatchPatterns, extra.patterns...)
		}
		if extra.deprecation != nil {
			entries[index].Deprecation = extra.deprecation.Clone()
		}
		if extra.upgradeTarget != "" {
			entries[index].UpgradeTargetID = extra.upgradeTarget
		}
		if len(extra.efforts) > 0 {
			entries[index].ReasoningEfforts = append([]ReasoningEffort{}, extra.efforts...)
		}
	}
}

func (registry Registry) List(options ListOptions) []ModelEntry {
	models := make([]ModelEntry, 0, len(registry.models))
	for _, model := range registry.models {
		if !options.IncludeDeprecated && model.Status == ModelStatusDeprecated {
			continue
		}
		if options.Provider != "" && model.Provider != options.Provider {
			continue
		}
		if options.Capability != "" && !model.Supports(options.Capability) {
			continue
		}
		models = append(models, cloneModelEntry(model))
	}
	return models
}

func (registry Registry) ListByProvider(provider ProviderKind) []ModelEntry {
	return registry.List(ListOptions{Provider: provider})
}

func (registry Registry) ListByCapability(capability ModelCapability) []ModelEntry {
	return registry.List(ListOptions{Capability: capability})
}

func (registry Registry) ResolveID(pattern string) (string, bool) {
	model, ok := registry.Get(pattern)
	if !ok {
		return "", false
	}
	return model.ID, true
}

func (registry Registry) Require(pattern string) (ModelEntry, error) {
	model, ok := registry.Get(pattern)
	if !ok {
		return ModelEntry{}, fmt.Errorf("unknown QG model %q", pattern)
	}
	return model, nil
}

func (registry Registry) SupportsCapability(pattern string, capability ModelCapability) bool {
	model, ok := registry.Get(pattern)
	return ok && model.Supports(capability)
}

func (registry Registry) ReasoningEfforts(pattern string) []ReasoningEffort {
	if model, ok := registry.Get(pattern); ok {
		return append([]ReasoningEffort{}, effectiveReasoningEfforts(model)...)
	}
	return reasoningEffortsForModelName(pattern)
}

func reasoningEffortsForModelName(name string) []ReasoningEffort {
	n := strings.ToLower(strings.TrimSpace(name))
	if i := strings.IndexByte(n, ':'); i >= 0 {
		n = n[i+1:]
	}
	if i := strings.LastIndexByte(n, '/'); i >= 0 {
		n = n[i+1:]
	}
	switch {
	case strings.HasPrefix(n, "gpt-5") || strings.HasPrefix(n, "gpt5"):
		return []ReasoningEffort{ReasoningEffortMinimal, ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh}
	case strings.Contains(n, "codex") || isOSeriesModelName(n):
		return []ReasoningEffort{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh}
	case strings.HasPrefix(n, "hy3") || strings.Contains(n, "hunyuan"):
		return []ReasoningEffort{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh}
	case strings.Contains(n, "deepseek"):
		return []ReasoningEffort{ReasoningEffortLow, ReasoningEffortHigh, ReasoningEffortMax}
	default:
		return nil
	}
}

func isOSeriesModelName(n string) bool {
	for _, prefix := range []string{"o1", "o3", "o4"} {
		if n == prefix || strings.HasPrefix(n, prefix+"-") || strings.HasPrefix(n, prefix+"mini") {
			return true
		}
	}
	return false
}

func (registry Registry) RequireProvider(pattern string, provider ProviderKind) (ModelEntry, error) {
	model, err := registry.Require(pattern)
	if err != nil {
		return ModelEntry{}, err
	}
	if model.Provider != provider {
		return ModelEntry{}, fmt.Errorf("qg model %s belongs to %s, not %s", model.ID, model.Provider, provider)
	}
	return model, nil
}

func qgModel(id string, displayName string, window int, extraCapabilities []ModelCapability, cost ModelCost, extraAliases []string) ModelEntry {
	cost.Currency = "USD"
	cost.Unit = "per_1m_tokens"
	cost.Source = qgPricingSource
	cost.SourceLastVerified = sourceLastVerified
	aliases := append([]string{"qg:" + id}, extraAliases...)
	return ModelEntry{
		ID:            id,
		DisplayName:   displayName,
		APIModel:      id,
		Provider:      ProviderQG,
		APIProviders:  []ProviderKind{ProviderQG, ProviderOpenAICompatible},
		ContextLimits: ContextLimits{ContextWindow: window},
		Capabilities:  withBaseCapabilities(extraCapabilities...),
		Cost:          cost,
		Status:        ModelStatusActive,
		Aliases:       aliases,
		Description:   "QG model served by " + qgPricingSource + ".",
	}
}

func qgDecisionModel(id string, displayName string, window int, cost ModelCost) ModelEntry {
	entry := qgModel(id, displayName, window, nil, cost, nil)
	entry.Type = ModelTypeDecision
	return entry
}

func withBaseCapabilities(extra ...ModelCapability) []ModelCapability {
	capabilities := []ModelCapability{
		ModelCapabilityChat,
		ModelCapabilityStreaming,
		ModelCapabilityToolCalling,
		ModelCapabilitySystemPrompt,
	}
	return append(capabilities, extra...)
}

func cloneModelEntries(entries []ModelEntry) []ModelEntry {
	cloned := make([]ModelEntry, len(entries))
	for index, entry := range entries {
		cloned[index] = cloneModelEntry(entry)
	}
	return cloned
}

func cloneModelEntry(entry ModelEntry) ModelEntry {
	entry.APIProviders = append([]ProviderKind{}, entry.APIProviders...)
	entry.ReasoningEfforts = append([]ReasoningEffort{}, entry.ReasoningEfforts...)
	entry.Capabilities = append([]ModelCapability{}, entry.Capabilities...)
	entry.Aliases = append([]string{}, entry.Aliases...)
	entry.MatchPatterns = append([]string{}, entry.MatchPatterns...)
	entry.Deprecation = entry.Deprecation.Clone()
	entry.Cost.Tiers = append([]ModelCostTier{}, entry.Cost.Tiers...)
	entry.Cost.Notes = append([]string{}, entry.Cost.Notes...)
	return entry
}
