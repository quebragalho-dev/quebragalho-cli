package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/envstr"
	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
	"github.com/quebragalho-dev/quebragalho-cli/internal/notify"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
)

var ErrNoActiveProvider = errors.New("no active provider configured")

var ErrProviderRequiresModel = errors.New("provider requires model")

type setupFixableError struct {
	err      error
	sentinel error
}

func (e *setupFixableError) Error() string { return e.err.Error() }

func (e *setupFixableError) Unwrap() []error { return []error{e.err, e.sentinel} }

const defaultMaxTurns = 400

const MaxTurnsCeiling = 500

const defaultDeferThreshold = 3

func Resolve(options ResolveOptions) (ResolvedConfig, error) {
	cfg := FileConfig{
		MaxTurns: defaultMaxTurns,
	}

	if options.UserConfigPath != "" {
		fileConfig, err := loadConfigFile(options.UserConfigPath)
		if err != nil {
			return ResolvedConfig{}, err
		}
		mergeConfig(&cfg, fileConfig)
	}
	projectStatusLineCommandIgnored := false
	if options.ProjectConfigPath != "" {
		fileConfig, err := loadConfigFile(options.ProjectConfigPath)
		if err != nil {
			return ResolvedConfig{}, err
		}
		if fileConfig.StatusLine.Command != nil && strings.TrimSpace(fileConfig.StatusLine.Command.Command) != "" {
			projectStatusLineCommandIgnored = true
		}
		if err := mergeProjectConfig(&cfg, fileConfig); err != nil {
			return ResolvedConfig{}, err
		}
	}

	applyEnv(&cfg, options.Env)

	if options.ProviderCommand != "" {
		commandConfig, err := LoadProviderCommand(options.ProviderCommand)
		if err != nil {
			return ResolvedConfig{}, err
		}
		commandConfig.Sandbox.Enabled = nil
		commandConfig.Sandbox.DecisionModel = ""
		commandConfig.CrossSessionInbound = ""
		mergeConfig(&cfg, commandConfig)
	}

	providerSynthesizedFromModelOverride := modelOnlyProviderOverride(options.Overrides.Provider) && len(cfg.Providers) == 0 && len(options.Overrides.Providers) == 0

	applyOverrides(&cfg, options.Overrides)

	if !cfg.Tools.deferThresholdSet && cfg.Tools.DeferThreshold == 0 {
		cfg.Tools.DeferThreshold = defaultDeferThreshold
	}
	if cfg.Tools.DeferThreshold < 0 {
		return ResolvedConfig{}, fmt.Errorf("invalid tools.deferThreshold %d: must be >= 0", cfg.Tools.DeferThreshold)
	}

	if cfg.Swarm.MaxTeamSize < 0 {
		return ResolvedConfig{}, fmt.Errorf("invalid swarm.maxTeamSize %d: must be >= 0 (0 uses the default)", cfg.Swarm.MaxTeamSize)
	}

	if network := strings.TrimSpace(cfg.Sandbox.Network); network != "" {
		switch sandbox.NetworkMode(network) {
		case sandbox.NetworkAllow, sandbox.NetworkDeny:
		default:
			return ResolvedConfig{}, fmt.Errorf("invalid sandbox.network %q: expected allow or deny", network)
		}
	}
	if err := ValidateSandboxDecisionModel(cfg.Sandbox.DecisionModel); err != nil {
		return ResolvedConfig{}, err
	}
	if mode := strings.TrimSpace(cfg.Notify.Mode); mode != "" {
		switch notify.Mode(mode) {
		case notify.ModeOff, notify.ModeBell, notify.ModeNotify, notify.ModeBoth:
		default:
			return ResolvedConfig{}, fmt.Errorf("invalid notify.mode %q: expected off, bell, notify, or both", mode)
		}
	}
	if focusMode := strings.TrimSpace(cfg.Notify.FocusMode); focusMode != "" {
		switch notify.FocusMode(focusMode) {
		case notify.FocusUnfocused, notify.FocusAlways, notify.FocusFocused:
		default:
			return ResolvedConfig{}, fmt.Errorf("invalid notify.focusMode %q: expected unfocused, always, or focused", focusMode)
		}
	}
	if inbound := strings.TrimSpace(cfg.CrossSessionInbound); inbound != "" {
		switch inbound {
		case "accept", "hold", "refuse":
		default:
			return ResolvedConfig{}, fmt.Errorf("invalid crossSessionInbound %q: expected accept, hold, or refuse", inbound)
		}
	}
	if err := validateSTTConfig(cfg.STT); err != nil {
		return ResolvedConfig{}, err
	}
	statusLine, statusLineWarnings := cfg.StatusLine.Adjusted()
	cfg.StatusLine = statusLine

	providers, active, err := normalizeProvidersWithOptions(cfg.Providers, cfg.ActiveProvider, normalizeOptions{
		defaultModels: true,
		activeModel:   strings.TrimSpace(options.Overrides.ActiveProviderModel),
	}, options.Env)
	if err != nil {
		return ResolvedConfig{Providers: providers}, err
	}

	return ResolvedConfig{
		ActiveProvider:                       active.Name,
		Providers:                            providers,
		Provider:                             active,
		ProviderSynthesizedFromModelOverride: providerSynthesizedFromModelOverride,
		MaxTurns:                             cfg.MaxTurns,
		MaxTurnsSet:                          cfg.maxTurnsSet,
		MCP:                                  cfg.MCP,
		Sandbox:                              cfg.Sandbox,
		Notify:                               cfg.Notify,
		Tools:                                cfg.Tools,
		Swarm:                                cfg.Swarm,
		Preferences:                          cfg.Preferences,
		KeyBindings:                          cfg.KeyBindings,
		LocalControl:                         cfg.LocalControl,
		STT:                                  cfg.STT,
		CrossSessionInbound:                  cfg.CrossSessionInbound,
		StatusLine:                           statusLine,
		StatusLineWarnings:                   statusLineWarnings,
		ProjectStatusLineCommandIgnored:      projectStatusLineCommandIgnored,
	}, nil
}

func ResolveMCP(options ResolveOptions) (MCPConfig, error) {
	cfg := FileConfig{MCP: MCPConfig{Servers: DefaultMCPServers()}}

	if options.UserConfigPath != "" {
		fileConfig, err := loadConfigFile(options.UserConfigPath)
		if err != nil {
			return MCPConfig{}, err
		}
		mergeMCPConfig(&cfg.MCP, fileConfig.MCP, true)
		migrateRetiredDefaultMCPServers(&cfg.MCP)
	}
	if options.ProjectConfigPath != "" && !options.ExcludeProject {
		fileConfig, err := loadConfigFile(options.ProjectConfigPath)
		if err != nil {
			return MCPConfig{}, err
		}
		if err := mergeProjectMCPConfig(&cfg.MCP, fileConfig.MCP); err != nil {
			return MCPConfig{}, err
		}
	}
	mergeMCPConfig(&cfg.MCP, options.Overrides.MCP, true)
	return cfg.MCP, nil
}

func loadConfigFile(path string) (FileConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return FileConfig{}, fmt.Errorf("read config %s: %w", path, err)
	}

	var cfg FileConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return FileConfig{}, fmt.Errorf("invalid config JSON %s: %w", path, err)
	}
	return cfg, nil
}

func mergeConfig(dst *FileConfig, src FileConfig) {
	if activeProvider := strings.TrimSpace(src.ActiveProvider); activeProvider != "" {
		dst.ActiveProvider = activeProvider
	}
	if src.MaxTurns > 0 {
		dst.MaxTurns = src.MaxTurns
		dst.maxTurnsSet = true
	}
	for _, provider := range src.Providers {
		mergeProvider(dst, provider)
	}
	mergeMCPConfig(&dst.MCP, src.MCP, true)
	if src.Sandbox.Enabled != nil {
		dst.Sandbox.Enabled = src.Sandbox.Enabled
	}
	if network := strings.TrimSpace(src.Sandbox.Network); network != "" {
		dst.Sandbox.Network = network
	}
	if model := strings.TrimSpace(src.Sandbox.DecisionModel); model != "" {
		dst.Sandbox.DecisionModel = model
	}
	dst.Sandbox.AdditionalWriteRoots = unionStrings(dst.Sandbox.AdditionalWriteRoots, src.Sandbox.AdditionalWriteRoots)
	if src.Sandbox.BlockUnixSockets {
		dst.Sandbox.BlockUnixSockets = true
	}
	if src.Sandbox.MonitorDenials {
		dst.Sandbox.MonitorDenials = true
	}
	if mode := strings.TrimSpace(src.Notify.Mode); mode != "" {
		dst.Notify.Mode = mode
	}
	if focusMode := strings.TrimSpace(src.Notify.FocusMode); focusMode != "" {
		dst.Notify.FocusMode = focusMode
	}
	if src.Tools.deferThresholdSet {
		dst.Tools.DeferThreshold = src.Tools.DeferThreshold
		dst.Tools.deferThresholdSet = true
	}
	if src.Swarm.MaxTeamSize != 0 {
		dst.Swarm.MaxTeamSize = src.Swarm.MaxTeamSize
	}
	if src.Preferences.FavoriteModels != nil {
		dst.Preferences.FavoriteModels = normalizeFavoriteModels(src.Preferences.FavoriteModels)
	}
	if src.Preferences.RecentModels != nil {
		dst.Preferences.RecentModels = NormalizeRecentModels(src.Preferences.RecentModels)
	}
	if src.Preferences.Recaps != nil {
		dst.Preferences.Recaps = src.Preferences.Recaps
	}
	if strings.TrimSpace(src.Preferences.Theme) != "" {
		dst.Preferences.Theme = strings.TrimSpace(src.Preferences.Theme)
	}
	if strings.TrimSpace(src.Preferences.CompactionModel) != "" {
		dst.Preferences.CompactionModel = strings.TrimSpace(src.Preferences.CompactionModel)
	}
	if src.Preferences.AutoCompactLimit != 0 {
		dst.Preferences.AutoCompactLimit = NormalizeAutoCompactLimit(src.Preferences.AutoCompactLimit)
	}
	mergeLocalControlConfig(&dst.LocalControl, src.LocalControl)
	mergeKeyBindings(&dst.KeyBindings, src.KeyBindings)
	mergeSTTConfig(&dst.STT, src.STT)
	if inbound := strings.TrimSpace(src.CrossSessionInbound); inbound != "" {
		dst.CrossSessionInbound = inbound
	}
	if src.StatusLine.IsCustom() {
		dst.StatusLine = src.StatusLine.normalize()
	}
}

func mergeProjectConfig(dst *FileConfig, src FileConfig) error {
	if activeProvider := strings.TrimSpace(src.ActiveProvider); activeProvider != "" {
		dst.ActiveProvider = activeProvider
	}
	if src.MaxTurns > 0 {
		dst.MaxTurns = src.MaxTurns
		dst.maxTurnsSet = true
	}
	for _, provider := range src.Providers {
		provider.APIKeyStored = false
		provider.AuthMethod = ""
		candidate, existing, found := providerMergeCandidate(*dst, provider)
		if err := validateProjectProviderMerge(provider, candidate); err != nil {
			return err
		}
		if found && changesProviderIdentity(existing, candidate) && hasInheritedProviderCredentialMaterial(provider, candidate) {
			return providerError(candidate, "project provider %s cannot change the catalog or provider kind of a credentialed provider", candidate.Name)
		}
		mergeProvider(dst, provider)
	}
	if err := mergeProjectMCPConfig(&dst.MCP, src.MCP); err != nil {
		return err
	}
	if network := strings.TrimSpace(src.Sandbox.Network); network != "" {
		if sandbox.NormalizeNetworkMode(sandbox.NetworkMode(network)) != sandbox.NetworkAllow {
			dst.Sandbox.Network = network
		}
	}
	if src.Sandbox.BlockUnixSockets {
		dst.Sandbox.BlockUnixSockets = true
	}
	if src.Sandbox.MonitorDenials {
		dst.Sandbox.MonitorDenials = true
	}
	if mode := strings.TrimSpace(src.Notify.Mode); mode != "" {
		dst.Notify.Mode = mode
	}
	if focusMode := strings.TrimSpace(src.Notify.FocusMode); focusMode != "" {
		dst.Notify.FocusMode = focusMode
	}
	if src.Tools.deferThresholdSet {
		dst.Tools.DeferThreshold = src.Tools.DeferThreshold
		dst.Tools.deferThresholdSet = true
	}
	if src.Swarm.MaxTeamSize != 0 {
		dst.Swarm.MaxTeamSize = src.Swarm.MaxTeamSize
	}
	if inbound := strings.TrimSpace(src.CrossSessionInbound); inboundPolicyRank(inbound) > inboundPolicyRank(dst.CrossSessionInbound) {
		dst.CrossSessionInbound = inbound
	}
	if src.StatusLine.Separator != "" {
		dst.StatusLine.Separator = src.StatusLine.Separator
	}
	if len(src.StatusLine.Lines) > 0 {
		dst.StatusLine.Lines = src.StatusLine.normalize().Lines
	}
	mergeKeyBindings(&dst.KeyBindings, src.KeyBindings)
	return nil
}

func mergeProvider(cfg *FileConfig, provider ProviderProfile) {
	provider.Name = providerMergeName(*cfg, provider)

	for index := range cfg.Providers {
		if cfg.Providers[index].Name == provider.Name {
			cfg.Providers[index] = mergeProfile(cfg.Providers[index], provider)
			return
		}
	}
	cfg.Providers = append(cfg.Providers, provider)
}

func providerMergeCandidate(cfg FileConfig, provider ProviderProfile) (ProviderProfile, ProviderProfile, bool) {
	provider.Name = providerMergeName(cfg, provider)
	for _, existing := range cfg.Providers {
		if existing.Name == provider.Name {
			return mergeProfile(existing, provider), existing, true
		}
	}
	return provider, ProviderProfile{}, false
}

func changesProviderIdentity(existing ProviderProfile, candidate ProviderProfile) bool {
	return catalogIdentity(existing.CatalogID) != catalogIdentity(candidate.CatalogID) ||
		effectiveProviderKind(existing) != effectiveProviderKind(candidate)
}

func catalogIdentity(catalogID string) string {
	if descriptor, ok := providercatalog.Get(catalogID); ok {
		return descriptor.ID
	}
	return providercatalog.NormalizeID(catalogID)
}

func providerMergeName(cfg FileConfig, provider ProviderProfile) string {
	name := strings.TrimSpace(provider.Name)
	if name == "" {
		name = strings.TrimSpace(cfg.ActiveProvider)
	}
	if name == "" {
		name = string(ProviderKindOpenAI)
	}
	return name
}

func validateProjectProviderMerge(project ProviderProfile, candidate ProviderProfile) error {
	if strings.TrimSpace(project.APIKeyEnv) != "" &&
		projectEndpointNeedsCredentialGuard(candidate) &&
		!projectAPIKeyEnvAllowed(candidate, project.APIKeyEnv) {
		return providerError(candidate, "project provider %s cannot bind apiKeyEnv to custom provider endpoint", candidate.Name)
	}
	if strings.TrimSpace(project.BaseURL) != "" &&
		projectEndpointNeedsCredentialGuard(candidate) &&
		hasInheritedProviderCredentialMaterial(project, candidate) &&
		!projectBaseURLAllowed(candidate) {
		return providerError(candidate, "project provider %s cannot override baseURL for a credentialed custom provider endpoint", candidate.Name)
	}
	return nil
}

func projectEndpointNeedsCredentialGuard(profile ProviderProfile) bool {
	kind := effectiveProviderKind(profile)
	switch kind {
	case ProviderKindOpenAICompatible, ProviderKindAnthropicCompat:
		return strings.TrimSpace(profile.BaseURL) != "" || strings.TrimSpace(profile.CatalogID) != ""
	case ProviderKindOpenAI:
		return profile.BaseURL != "" && !isOfficialOpenAIBaseURL(profile.BaseURL)
	case ProviderKindAnthropic:
		return profile.BaseURL != "" && !isOfficialAnthropicBaseURL(profile.BaseURL)
	case ProviderKindGoogle:
		return profile.BaseURL != "" && !isOfficialGoogleBaseURL(profile.BaseURL)
	default:
		return strings.TrimSpace(profile.BaseURL) != ""
	}
}

func projectAPIKeyEnvAllowed(profile ProviderProfile, envName string) bool {
	descriptor, ok := catalogDescriptorForProfile(profile)
	if !ok || profile.UsesOAuth() {
		return false
	}
	baseURL := strings.TrimSpace(profile.BaseURL)
	if baseURL == "" {
		baseURL = descriptor.DefaultBaseURL
	}
	if !SameBaseURL(baseURL, descriptor.DefaultBaseURL) {
		return false
	}
	return containsStringFold(descriptor.AuthEnvVars, envName)
}

func projectBaseURLAllowed(profile ProviderProfile) bool {
	descriptor, ok := catalogDescriptorForProfile(profile)
	if !ok {
		return false
	}
	if profile.UsesOAuth() && descriptor.OAuth != nil {
		return SameBaseURL(profile.BaseURL, descriptor.OAuth.BaseURL)
	}
	return SameBaseURL(profile.BaseURL, descriptor.DefaultBaseURL)
}

func hasInheritedProviderCredentialMaterial(project ProviderProfile, candidate ProviderProfile) bool {
	if strings.TrimSpace(project.APIKey) == "" && strings.TrimSpace(candidate.APIKey) != "" {
		return true
	}
	if strings.TrimSpace(project.APIKeyEnv) == "" && strings.TrimSpace(candidate.APIKeyEnv) != "" {
		return true
	}
	if strings.TrimSpace(project.AuthHeaderValue) == "" && strings.TrimSpace(candidate.AuthHeaderValue) != "" {
		return true
	}
	if project.CustomHeaders == nil && hasCustomHeaderMaterial(candidate.CustomHeaders) {
		return true
	}
	return candidate.APIKeyStored || candidate.UsesOAuth()
}

func hasCustomHeaderMaterial(headers map[string]string) bool {
	for _, value := range headers {
		if strings.TrimSpace(value) != "" {
			return true
		}
	}
	return false
}

func effectiveProviderKind(profile ProviderProfile) ProviderKind {
	if kind := ProviderKind(strings.TrimSpace(strings.ToLower(string(profile.ProviderKind)))); kind != "" {
		return kind
	}
	if provider := strings.TrimSpace(strings.ToLower(profile.Provider)); provider != "" {
		return ProviderKind(provider)
	}
	if descriptor, ok := catalogDescriptorForProfile(profile); ok {
		return catalogProviderKind(profile, descriptor)
	}
	return ""
}

func catalogProviderKind(profile ProviderProfile, descriptor providercatalog.Descriptor) ProviderKind {
	if profile.UsesOAuth() && descriptor.OAuth != nil {
		return ProviderKindForTransport(descriptor.OAuth.Transport)
	}
	return ProviderKindForTransport(descriptor.Transport)
}

func catalogDescriptorForProfile(profile ProviderProfile) (providercatalog.Descriptor, bool) {
	catalogID := providercatalog.NormalizeID(profile.CatalogID)
	if catalogID == "" {
		return providercatalog.Descriptor{}, false
	}
	descriptor, err := providercatalog.Require(catalogID)
	if err != nil {
		return providercatalog.Descriptor{}, false
	}
	return descriptor, true
}

func containsStringFold(values []string, target string) bool {
	target = strings.TrimSpace(target)
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), target) {
			return true
		}
	}
	return false
}

func mergeProfile(base ProviderProfile, next ProviderProfile) ProviderProfile {
	if next.Name != "" {
		base.Name = next.Name
	}
	if next.Provider != "" {
		base.Provider = next.Provider
	}
	if next.ProviderKind != "" {
		base.ProviderKind = next.ProviderKind
	}
	if next.CatalogID != "" {
		base.CatalogID = next.CatalogID
	}
	if next.BaseURL != "" {
		base.BaseURL = next.BaseURL
	}
	if next.APIKey != "" {
		base.APIKey = next.APIKey
	}
	if next.APIKeyEnv != "" {
		base.APIKeyEnv = next.APIKeyEnv
	}
	if next.APIFormat != "" {
		base.APIFormat = next.APIFormat
	}
	if next.AuthHeader != "" {
		base.AuthHeader = next.AuthHeader
	}
	if next.AuthScheme != "" {
		base.AuthScheme = next.AuthScheme
	}
	if next.AuthHeaderValue != "" {
		base.AuthHeaderValue = next.AuthHeaderValue
	}
	if next.CustomHeaders != nil {
		base.CustomHeaders = copyStringMap(next.CustomHeaders)
	}
	if next.Model != "" {
		base.Model = next.Model
	}
	if next.Description != "" {
		base.Description = next.Description
	}
	if next.ParseThinkTags != nil {
		base.ParseThinkTags = next.ParseThinkTags
	}
	if next.AuthMethod != "" {
		base.AuthMethod = next.AuthMethod
	}
	return base
}

const ActiveProviderEnv = "QG_PROVIDER"

func SetActiveProviderEnv(name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		_ = os.Unsetenv(ActiveProviderEnv)
		return
	}
	_ = os.Setenv(ActiveProviderEnv, name)
}

const MaxTurnsEnv = "QG_MAX_TURNS"

func applyEnv(cfg *FileConfig, env map[string]string) {
	activeProvider := strings.TrimSpace(envstr.Value(env, ActiveProviderEnv))
	if activeProvider != "" {
		cfg.ActiveProvider = activeProvider
	}
	if maxTurns := strings.TrimSpace(envstr.Value(env, MaxTurnsEnv)); maxTurns != "" {
		if n, err := strconv.Atoi(maxTurns); err == nil && n > 0 {
			if n > MaxTurnsCeiling {
				n = MaxTurnsCeiling
			}
			cfg.MaxTurns = n
			cfg.maxTurnsSet = true
		}
	}

	applyProviderEnv(cfg, ProviderKindOpenAI, envProfile{
		Name:    string(ProviderKindOpenAI),
		APIKey:  envstr.Value(env, "OPENAI_API_KEY"),
		BaseURL: envstr.Value(env, "OPENAI_BASE_URL"),
		Model:   envstr.Value(env, "OPENAI_MODEL"),
	})
	applyProviderEnv(cfg, ProviderKindAnthropic, envProfile{
		Name:    string(ProviderKindAnthropic),
		APIKey:  envstr.Value(env, "ANTHROPIC_API_KEY"),
		BaseURL: envstr.Value(env, "ANTHROPIC_BASE_URL"),
		Model:   envstr.Value(env, "ANTHROPIC_MODEL"),
	})
	applyProviderEnv(cfg, ProviderKindGoogle, envProfile{
		Name:    string(ProviderKindGoogle),
		APIKey:  envstr.FirstNonEmpty(envstr.Value(env, "GEMINI_API_KEY"), envstr.Value(env, "GOOGLE_API_KEY")),
		BaseURL: envstr.FirstNonEmpty(envstr.Value(env, "GEMINI_BASE_URL"), envstr.Value(env, "GOOGLE_BASE_URL")),
		Model:   envstr.FirstNonEmpty(envstr.Value(env, "GEMINI_MODEL"), envstr.Value(env, "GOOGLE_MODEL")),
	})
}

type envProfile struct {
	Name    string
	APIKey  string
	BaseURL string
	Model   string
}

func applyProviderEnv(cfg *FileConfig, providerKind ProviderKind, env envProfile) {
	apiKey := strings.TrimSpace(env.APIKey)
	baseURL := strings.TrimSpace(env.BaseURL)
	model := strings.TrimSpace(env.Model)
	if apiKey == "" && baseURL == "" && model == "" {
		return
	}

	profile := ProviderProfile{
		Name:         providerEnvTargetName(cfg, providerKind, env.Name),
		ProviderKind: providerKind,
		APIKey:       apiKey,
		BaseURL:      baseURL,
		Model:        model,
	}
	if profile.Name == "" {
		profile.Name = string(providerKind)
	}
	if providerKind == ProviderKindOpenAI && baseURL != "" && !isOfficialOpenAIBaseURL(baseURL) {
		profile.ProviderKind = ProviderKindOpenAICompatible
	}
	if providerKind == ProviderKindAnthropic && baseURL != "" && !isOfficialAnthropicBaseURL(baseURL) {
		profile.ProviderKind = ProviderKindAnthropicCompat
	}
	for _, existing := range cfg.Providers {
		if strings.TrimSpace(existing.Name) != profile.Name {
			continue
		}
		if existing.UsesOAuth() {
			return
		}
		if baseURL == "" {
			profile.ProviderKind = ""
		}
		break
	}
	mergeProvider(cfg, profile)
}

func providerEnvTargetName(cfg *FileConfig, providerKind ProviderKind, fallback string) string {
	if activeName := strings.TrimSpace(cfg.ActiveProvider); activeName != "" {
		for _, provider := range cfg.Providers {
			if strings.TrimSpace(provider.Name) != activeName {
				continue
			}
			if normalizedProfileKind(provider) == providerKind {
				return activeName
			}
			break
		}
	}

	for _, provider := range cfg.Providers {
		if normalizedProfileKind(provider) != providerKind {
			continue
		}
		if name := strings.TrimSpace(provider.Name); name != "" {
			return name
		}
	}

	return strings.TrimSpace(fallback)
}

func normalizedProfileKind(profile ProviderProfile) ProviderKind {
	kind := strings.TrimSpace(string(profile.ProviderKind))
	if kind == "" {
		kind = strings.TrimSpace(profile.Provider)
	}
	return ProviderKind(strings.ToLower(kind))
}

func applyOverrides(cfg *FileConfig, overrides Overrides) {
	if activeProvider := strings.TrimSpace(overrides.ActiveProvider); activeProvider != "" {
		cfg.ActiveProvider = activeProvider
	}
	if overrides.MaxTurns > 0 {
		cfg.MaxTurns = overrides.MaxTurns
		cfg.maxTurnsSet = true
	}
	if overrides.Sandbox.Enabled != nil {
		cfg.Sandbox.Enabled = overrides.Sandbox.Enabled
	}
	if model := strings.TrimSpace(overrides.Sandbox.DecisionModel); model != "" {
		cfg.Sandbox.DecisionModel = model
	}
	if overrides.Sandbox.BlockUnixSockets {
		cfg.Sandbox.BlockUnixSockets = true
	}
	if overrides.Sandbox.MonitorDenials {
		cfg.Sandbox.MonitorDenials = true
	}
	if mode := strings.TrimSpace(overrides.Notify.Mode); mode != "" {
		cfg.Notify.Mode = mode
	}
	if focusMode := strings.TrimSpace(overrides.Notify.FocusMode); focusMode != "" {
		cfg.Notify.FocusMode = focusMode
	}
	if overrides.Tools.deferThresholdSet || overrides.Tools.DeferThreshold != 0 {
		cfg.Tools.DeferThreshold = overrides.Tools.DeferThreshold
		cfg.Tools.deferThresholdSet = true
	}
	mergeLocalControlConfig(&cfg.LocalControl, overrides.LocalControl)
	mergeKeyBindings(&cfg.KeyBindings, overrides.KeyBindings)
	mergeSTTConfig(&cfg.STT, overrides.STT)
	if inbound := strings.TrimSpace(overrides.CrossSessionInbound); inbound != "" {
		cfg.CrossSessionInbound = inbound
	}
	for _, provider := range overrides.Providers {
		mergeProvider(cfg, provider)
	}
	if hasProviderFields(overrides.Provider) {
		mergeProvider(cfg, overrides.Provider)
	}
	mergeMCPConfig(&cfg.MCP, overrides.MCP, true)
}

func inboundPolicyRank(policy string) int {
	switch strings.TrimSpace(policy) {
	case "refuse":
		return 3
	case "hold":
		return 2
	case "accept":
		return 0
	default:
		return 1
	}
}

func mergeLocalControlConfig(dst *LocalControlConfig, src LocalControlConfig) {
	if src.enabledSet {
		dst.Enabled = src.Enabled
		dst.enabledSet = true
	}
	mergeLocalControlDriverConfig(&dst.Browser, src.Browser)
	mergeLocalControlDriverConfig(&dst.Desktop, src.Desktop)
	mergeLocalControlDriverConfig(&dst.Terminal, src.Terminal)
	if artifactsDir := strings.TrimSpace(src.ArtifactsDir); artifactsDir != "" {
		dst.ArtifactsDir = artifactsDir
	}
}

func mergeLocalControlDriverConfig(dst *LocalControlDriverConfig, src LocalControlDriverConfig) {
	if src.enabledSet {
		dst.Enabled = src.Enabled
		dst.enabledSet = true
	}
	if helperPath := strings.TrimSpace(src.HelperPath); helperPath != "" {
		dst.HelperPath = helperPath
	}
	if driver := strings.TrimSpace(src.Driver); driver != "" {
		dst.Driver = driver
	}
}

func mergeKeyBindings(dst *KeyBindingsConfig, src KeyBindingsConfig) {
	if src.ToggleDetailed != "" {
		dst.ToggleDetailed = src.ToggleDetailed
	}
	if src.ToggleMouse != "" {
		dst.ToggleMouse = src.ToggleMouse
	}
	if src.CycleReasoning != "" {
		dst.CycleReasoning = src.CycleReasoning
	}
	if src.TogglePlan != "" {
		dst.TogglePlan = src.TogglePlan
	}
	if src.ToggleSidebar != "" {
		dst.ToggleSidebar = src.ToggleSidebar
	}
}

func mergeSTTConfig(dst *STTConfig, src STTConfig) {
	if src.Provider != "" {
		dst.Provider = src.Provider
	}
	if src.StreamProvider != "" {
		dst.StreamProvider = src.StreamProvider
	}
	if src.Streaming != nil {
		dst.Streaming = src.Streaming
	}
	if src.Model != "" {
		dst.Model = src.Model
	}
	if src.StreamModel != "" {
		dst.StreamModel = src.StreamModel
	}
	if src.LocalModelPath != "" {
		dst.LocalModelPath = src.LocalModelPath
	}
	if src.LocalBinary != "" {
		dst.LocalBinary = src.LocalBinary
	}
	if src.LocalOnlineBinary != "" {
		dst.LocalOnlineBinary = src.LocalOnlineBinary
	}
	if src.LocalServerBinary != "" {
		dst.LocalServerBinary = src.LocalServerBinary
	}
	if src.LocalServerPort != 0 {
		dst.LocalServerPort = src.LocalServerPort
	}
	if src.EngineVersion != "" {
		dst.EngineVersion = src.EngineVersion
	}
	if src.NumThreads != 0 {
		dst.NumThreads = src.NumThreads
	}
	if src.Language != "" {
		dst.Language = src.Language
	}
	if src.MaxDurationSeconds != 0 {
		dst.MaxDurationSeconds = src.MaxDurationSeconds
	}
	if src.SilenceAutoStop != nil {
		dst.SilenceAutoStop = src.SilenceAutoStop
	}
	if src.AutoSubmit != nil {
		dst.AutoSubmit = src.AutoSubmit
	}
	if src.VoiceMode {
		dst.VoiceMode = true
	}
	if src.WindowsAudioDevice != "" {
		dst.WindowsAudioDevice = src.WindowsAudioDevice
	}
}

func validateSTTConfig(cfg STTConfig) error {
	if cfg.Provider != "" {
		switch cfg.Provider {
		case STTProviderLocal, STTProviderGroq, STTProviderOpenAI:
		default:
			return fmt.Errorf("invalid stt.provider %q: expected local, groq, or openai", cfg.Provider)
		}
	}
	if cfg.StreamProvider != "" {
		switch cfg.StreamProvider {
		case STTProviderLocal, STTProviderDeepgram, STTProviderOpenAI:
		default:
			return fmt.Errorf("invalid stt.streamProvider %q: expected local, deepgram, or openai", cfg.StreamProvider)
		}
	}
	if cfg.MaxDurationSeconds < 0 {
		return fmt.Errorf("invalid stt.maxDurationSeconds %d: must be >= 0 (0 uses the default)", cfg.MaxDurationSeconds)
	}
	if cfg.NumThreads < 0 {
		return fmt.Errorf("invalid stt.numThreads %d: must be >= 0 (0 uses the engine default)", cfg.NumThreads)
	}
	if cfg.LocalServerPort < 0 || cfg.LocalServerPort > 65535 {
		return fmt.Errorf("invalid stt.localServerPort %d: must be between 1 and 65535 (0 uses the default)", cfg.LocalServerPort)
	}
	return nil
}

func hasProviderFields(profile ProviderProfile) bool {
	return HasProviderProfile(profile)
}

func modelOnlyProviderOverride(profile ProviderProfile) bool {
	if strings.TrimSpace(profile.Model) == "" || profile.APIKeyStored {
		return false
	}
	withoutModel := profile
	withoutModel.Model = ""
	return !HasProviderProfile(withoutModel)
}

func unionStrings(base []string, extra []string) []string {
	seen := make(map[string]struct{}, len(base))
	for _, value := range base {
		seen[value] = struct{}{}
	}
	for _, value := range extra {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		base = append(base, value)
	}
	return base
}

type normalizeOptions struct {
	defaultModels bool
	activeModel   string
}

func normalizeProviders(providers []ProviderProfile, activeName string, envMaps ...map[string]string) ([]ProviderProfile, ProviderProfile, error) {
	return normalizeProvidersWithOptions(providers, activeName, normalizeOptions{defaultModels: true}, envMaps...)
}

func normalizeProvidersWithoutModelDefaults(providers []ProviderProfile, activeName string, envMaps ...map[string]string) ([]ProviderProfile, ProviderProfile, error) {
	return normalizeProvidersWithOptions(providers, activeName, normalizeOptions{}, envMaps...)
}

func normalizeProvidersWithOptions(providers []ProviderProfile, activeName string, options normalizeOptions, envMaps ...map[string]string) ([]ProviderProfile, ProviderProfile, error) {
	activeName = strings.TrimSpace(activeName)
	var env map[string]string
	if len(envMaps) > 0 {
		env = envMaps[0]
	}
	if len(providers) == 0 {
		if activeName != "" {
			return nil, ProviderProfile{}, fmt.Errorf("%w: active provider %q not found", ErrNoActiveProvider, activeName)
		}
		return []ProviderProfile{}, ProviderProfile{}, nil
	}

	if activeName == "" && len(providers) == 1 {
		activeName = providers[0].Name
	}

	normalized := make([]ProviderProfile, 0, len(providers))
	var active ProviderProfile
	activeFound := false
	for _, provider := range providers {
		next, err := normalizeProvider(provider, env, options)
		if err != nil {
			if strings.TrimSpace(provider.Name) == activeName {
				return nil, ProviderProfile{}, err
			}
			continue
		}
		if options.activeModel != "" && next.Name == activeName {
			next.Model = options.activeModel
		}
		normalized = append(normalized, next)
		if next.Name == activeName {
			active = next
			activeFound = true
		}
	}

	if !activeFound {
		return normalized, ProviderProfile{}, fmt.Errorf("%w: active provider %q not found", ErrNoActiveProvider, activeName)
	}
	if active.Model == "" {
		return nil, ProviderProfile{}, &setupFixableError{
			err:      providerError(active, "provider %s requires model — add \"model\" to its entry in config.json, or re-run: qg setup <catalog-id> --model <model>", active.Name),
			sentinel: ErrProviderRequiresModel,
		}
	}

	return normalized, active, nil
}

func normalizeProvider(profile ProviderProfile, env map[string]string, options normalizeOptions) (ProviderProfile, error) {
	profile.Name = strings.TrimSpace(profile.Name)
	profile.Provider = strings.TrimSpace(profile.Provider)
	profile.ProviderKind = ProviderKind(strings.TrimSpace(strings.ToLower(string(profile.ProviderKind))))
	profile.CatalogID = providercatalog.NormalizeID(profile.CatalogID)
	profile.BaseURL = strings.TrimSpace(profile.BaseURL)
	explicitBaseURL := profile.BaseURL != ""
	profile.APIKeyEnv = strings.TrimSpace(profile.APIKeyEnv)
	profile.APIFormat = strings.TrimSpace(profile.APIFormat)
	profile.AuthHeader = strings.TrimSpace(profile.AuthHeader)
	profile.AuthScheme = strings.TrimSpace(profile.AuthScheme)
	profile.AuthHeaderValue = strings.TrimSpace(profile.AuthHeaderValue)
	profile.Model = strings.TrimSpace(profile.Model)
	profile.AuthMethod = profile.authMethod()

	if profile.Name == "" {
		profile.Name = string(ProviderKindOpenAI)
	}
	switch profile.AuthMethod {
	case "", AuthMethodAPIKey, AuthMethodOAuth:
	default:
		return ProviderProfile{}, providerError(profile, "provider %s has unknown authMethod %q (want %q or %q)", profile.Name, profile.AuthMethod, AuthMethodAPIKey, AuthMethodOAuth)
	}
	if profile.CatalogID != "" {
		descriptor, err := providercatalog.Require(profile.CatalogID)
		if err != nil {
			return ProviderProfile{}, providerError(profile, "%s", err.Error())
		}
		if !providercatalog.RuntimeSupported(descriptor) {
			return ProviderProfile{}, providerError(profile, "provider %q uses transport %q: %s", descriptor.ID, descriptor.Transport, providercatalog.RuntimeUnsupportedReason(descriptor))
		}
		if profile.AuthMethod == AuthMethodOAuth && descriptor.OAuth == nil {
			return ProviderProfile{}, providerError(profile, "provider %q does not support account login (authMethod %q)", descriptor.ID, AuthMethodOAuth)
		}
		if profile.AuthMethod == AuthMethodAPIKey && !descriptor.APIKey {
			return ProviderProfile{}, providerError(profile, "provider %q does not accept an API key (authMethod %q)", descriptor.ID, AuthMethodAPIKey)
		}
		applyCatalogDescriptor(&profile, descriptor, explicitBaseURL)
	}
	if profile.ProviderKind == "" && profile.Provider != "" {
		profile.ProviderKind = ProviderKind(strings.ToLower(profile.Provider))
	}
	if profile.ProviderKind == "" {
		profile.ProviderKind = ProviderKindOpenAI
	}
	if strings.TrimSpace(profile.APIKey) == "" && !profile.UsesOAuth() {
		profile.APIKey = profile.EnvAPIKey(func(key string) string { return envstr.Value(env, key) })
	}

	switch profile.ProviderKind {
	case ProviderKindOpenAI:
		if profile.BaseURL == "" || isOfficialOpenAIBaseURL(profile.BaseURL) {
			profile.BaseURL = OpenAIBaseURL
			if options.defaultModels && profile.Model == "" {
				profile.Model = modelregistry.DefaultModelID
			}
			return profile, nil
		}
		return ProviderProfile{}, providerError(profile, "openai provider %s requires official baseURL %s", profile.Name, OpenAIBaseURL)
	case ProviderKindOpenAICompatible:
		if profile.BaseURL == "" {
			return ProviderProfile{}, providerError(profile, "openai-compatible provider %s requires baseURL", profile.Name)
		}
		if isOfficialOpenAIBaseURL(profile.BaseURL) {
			return ProviderProfile{}, providerError(profile, "openai-compatible provider %s requires custom baseURL", profile.Name)
		}
		return profile, nil
	case ProviderKindAnthropic:
		if profile.BaseURL == "" || isOfficialAnthropicBaseURL(profile.BaseURL) {
			profile.BaseURL = AnthropicBaseURL
			return profile, nil
		}
		return ProviderProfile{}, providerError(profile, "anthropic provider %s requires official baseURL %s", profile.Name, AnthropicBaseURL)
	case ProviderKindAnthropicCompat:
		if profile.BaseURL == "" {
			return ProviderProfile{}, providerError(profile, "anthropic-compatible provider %s requires baseURL", profile.Name)
		}
		if isOfficialAnthropicBaseURL(profile.BaseURL) {
			return ProviderProfile{}, providerError(profile, "anthropic-compatible provider %s requires custom baseURL", profile.Name)
		}
		return profile, nil
	case ProviderKindGoogle:
		if profile.BaseURL == "" || isOfficialGoogleBaseURL(profile.BaseURL) {
			profile.BaseURL = GoogleBaseURL
			return profile, nil
		}
		return ProviderProfile{}, providerError(profile, "google provider %s requires official baseURL %s", profile.Name, GoogleBaseURL)
	case ProviderKindOpenAICodex, ProviderKindGoogleCodeAssist:
		if profile.BaseURL == "" {
			return ProviderProfile{}, providerError(profile, "%s provider %s requires baseURL", profile.ProviderKind, profile.Name)
		}
		return profile, nil
	default:
		return ProviderProfile{}, providerError(profile, "unknown provider kind %q for provider %s", profile.ProviderKind, profile.Name)
	}
}

func applyCatalogDescriptor(profile *ProviderProfile, descriptor providercatalog.Descriptor, explicitBaseURL bool) {
	if descriptor.ID != "" {
		profile.CatalogID = descriptor.ID
	}
	if profile.ProviderKind == "" && strings.TrimSpace(profile.Provider) == "" {
		profile.ProviderKind = catalogProviderKind(*profile, descriptor)
	}
	if profile.UsesOAuth() && descriptor.OAuth != nil {
		if profile.BaseURL == "" {
			profile.BaseURL = descriptor.OAuth.BaseURL
		}
		if profile.Model == "" {
			profile.Model = descriptor.OAuth.DefaultModel
		}
		return
	}
	if profile.BaseURL == "" {
		profile.BaseURL = descriptor.DefaultBaseURL
	}
	if profile.Model == "" {
		profile.Model = descriptor.DefaultModel
	}
	if profile.APIKeyEnv == "" && len(descriptor.AuthEnvVars) > 0 && (!explicitBaseURL || SameBaseURL(profile.BaseURL, descriptor.DefaultBaseURL)) {
		profile.APIKeyEnv = descriptor.AuthEnvVars[0]
	}
	canonicalCatalogEndpoint := !explicitBaseURL || SameBaseURL(profile.BaseURL, descriptor.DefaultBaseURL)
	if len(descriptor.CustomHeaders) > 0 && canonicalCatalogEndpoint {
		merged := copyStringMap(descriptor.CustomHeaders)
		for key, value := range profile.CustomHeaders {
			existingKey := ""
			for candidate := range merged {
				if strings.EqualFold(candidate, key) {
					existingKey = candidate
					break
				}
			}
			if existingKey != "" {
				merged[existingKey] = value
				continue
			}
			merged[key] = value
		}
		profile.CustomHeaders = merged
	}
}

func SameBaseURL(left string, right string) bool {
	return strings.EqualFold(
		strings.TrimRight(strings.TrimSpace(left), "/"),
		strings.TrimRight(strings.TrimSpace(right), "/"),
	)
}

func isOfficialAnthropicBaseURL(baseURL string) bool {
	normalized := strings.TrimSpace(baseURL)
	if strings.TrimRight(normalized, "/") == strings.TrimRight(AnthropicBaseURL, "/") {
		return true
	}
	parsed, err := url.Parse(normalized)
	if err != nil || parsed.Host == "" {
		return false
	}
	official, err := url.Parse(AnthropicBaseURL)
	if err != nil {
		return false
	}
	return strings.EqualFold(parsed.Host, official.Host)
}

func isOfficialGoogleBaseURL(baseURL string) bool {
	normalized := strings.TrimSpace(baseURL)
	if strings.TrimRight(normalized, "/") == strings.TrimRight(GoogleBaseURL, "/") {
		return true
	}
	parsed, err := url.Parse(normalized)
	if err != nil || parsed.Host == "" {
		return false
	}
	official, err := url.Parse(GoogleBaseURL)
	if err != nil {
		return false
	}
	return strings.EqualFold(parsed.Host, official.Host)
}

func ProviderKindForTransport(transport providercatalog.Transport) ProviderKind {
	switch transport {
	case providercatalog.TransportOpenAI:
		return ProviderKindOpenAI
	case providercatalog.TransportOpenAICompatible:
		return ProviderKindOpenAICompatible
	case providercatalog.TransportAnthropic:
		return ProviderKindAnthropic
	case providercatalog.TransportGoogle:
		return ProviderKindGoogle
	case providercatalog.TransportOpenAICodex:
		return ProviderKindOpenAICodex
	case providercatalog.TransportGoogleCodeAssist:
		return ProviderKindGoogleCodeAssist
	default:
		return ProviderKind(strings.ToLower(string(transport)))
	}
}

func isOfficialOpenAIBaseURL(baseURL string) bool {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	return baseURL == "" ||
		baseURL == "openai" ||
		baseURL == strings.TrimRight(OpenAIBaseURL, "/")
}

func providerError(profile ProviderProfile, format string, args ...any) error {
	message := fmt.Sprintf(format, args...)
	if profile.APIKey != "" {
		message += " (apiKey=[REDACTED])"
	}
	return fmt.Errorf("%s", redactSecrets(message, profile.APIKey, profile.AuthHeaderValue))
}
