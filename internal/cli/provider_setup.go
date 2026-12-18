package cli

import (
	"errors"
	"fmt"
	"github.com/quebragalho-dev/quebragalho-cli/internal/i18n"
	"io"
	"net/http"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/envstr"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providerhealth"
	"github.com/quebragalho-dev/quebragalho-cli/internal/provideronboarding"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgcommands"
)

type providerAddOptions struct {
	catalogID       string
	name            string
	model           string
	baseURL         string
	apiKeyEnv       string
	authHeader      string
	authScheme      string
	authHeaderValue string
	customHeaders   map[string]string
	setActive       bool
	json            bool
}

type providerCheckOptions struct {
	name         string
	json         bool
	connectivity bool
}

func runProvidersAdd(args []string, stdout io.Writer, stderr io.Writer, deps appDeps) int {
	options, help, err := parseProviderAddArgs(args)
	if err != nil {
		return writeExecUsageError(stderr, err.Error())
	}
	if help {
		if err := writeProvidersHelp(stdout); err != nil {
			return exitCrash
		}
		return exitSuccess
	}

	profile, err := providerProfileForAdd(options)
	if err != nil {
		return writeExecUsageError(stderr, err.Error())
	}
	configPath, err := deps.userConfigPath()
	if err != nil {
		return writeAppError(stderr, err.Error(), exitCrash)
	}
	secured, fellBack := config.SecureProviderProfile(profile, configPath)
	cfg, err := config.UpsertProvider(configPath, secured, options.setActive)
	if err != nil {
		return writeAppError(stderr, err.Error(), exitCrash)
	}
	if fellBack {
		warnKeyStoreFallback(stderr, configPath)
	}

	if options.json {
		if err := writePrettyJSON(stdout, map[string]any{
			"configPath":     configPath,
			"activeProvider": cfg.ActiveProvider,
			"provider":       qgcommands.ProviderSnapshotFromProfile(profile, cfg.ActiveProvider == profile.Name),
		}); err != nil {
			return exitCrash
		}
		return exitSuccess
	}
	if _, err := fmt.Fprint(stdout, helpText(i18n.CLIOutputProviderAdded, profile.Name, configPath)); err != nil {
		return exitCrash
	}
	return exitSuccess
}

func runProvidersCheck(args []string, stdout io.Writer, stderr io.Writer, deps appDeps) int {
	options, help, err := parseProviderCheckArgs(args)
	if err != nil {
		return writeExecUsageError(stderr, err.Error())
	}
	if help {
		if err := writeProvidersHelp(stdout); err != nil {
			return exitCrash
		}
		return exitSuccess
	}

	resolved, exitCode := resolveCommandCenterConfig(stderr, deps)
	if exitCode != exitSuccess {
		return exitCode
	}
	profile, err := selectProviderForCheck(resolved, options.name)
	if err != nil {
		return writeExecUsageError(stderr, err.Error())
	}
	var health providerhealth.Result
	if options.connectivity {
		ctx, stop := signalContext()
		defer stop()
		health = deps.probeProviderHealth(ctx, providerhealth.Options{
			Profile:      profile,
			Connectivity: true,
			UserAgent:    userAgent(),
		})
	} else {
		if err := validateProviderRuntimeReady(profile); err != nil {
			return writeAppError(stderr, providerCheckErrorMessage(err, profile), exitProvider)
		}
		if _, err := deps.newProvider(profile); err != nil {
			return writeAppError(stderr, err.Error(), exitProvider)
		}
	}

	snapshot := qgcommands.ProviderSnapshotFromProfile(profile, profile.Name == resolved.ActiveProvider)
	if options.json {
		payload := map[string]any{"provider": snapshot, "status": "ok"}
		if options.connectivity {
			payload["health"] = health
			payload["status"] = providerHealthStatusLabel(health.Status)
		}
		if nextActions := providerCheckNextActions(profile, options.connectivity, health); len(nextActions) > 0 {
			payload["nextActions"] = nextActions
		}
		if err := writePrettyJSON(stdout, payload); err != nil {
			return exitCrash
		}
		if options.connectivity && health.Status == providerhealth.StatusFail {
			return exitProvider
		}
		return exitSuccess
	}
	status := "ok"
	if options.connectivity {
		status = providerHealthStatusLabel(health.Status)
	}
	if _, err := fmt.Fprint(stdout, helpText(i18n.CLIOutputProviderCheckReport, snapshot.Name, status, snapshot.ProviderKind, snapshot.Model, snapshot.APIModel)); err != nil {
		return exitCrash
	}
	if options.connectivity {
		if _, err := fmt.Fprint(stdout, helpText(i18n.CLIOutputProviderConnectivityLine, health.Status)); err != nil {
			return exitCrash
		}
		if check := health.PrimaryCheck(); check != nil {
			if _, err := fmt.Fprintf(stdout, "%s: %s\n", check.ID, check.Message); err != nil {
				return exitCrash
			}
		}
	}
	for _, nextAction := range providerCheckNextActionsHuman(profile, options.connectivity, health) {
		if _, err := fmt.Fprint(stdout, helpText(i18n.CLIOutputProviderNextLine, nextAction)); err != nil {
			return exitCrash
		}
	}
	if options.connectivity && health.Status == providerhealth.StatusFail {
		return exitProvider
	}
	return exitSuccess
}

func providerHealthStatusLabel(status providerhealth.Status) string {
	switch status {
	case providerhealth.StatusFail:
		return "fail"
	case providerhealth.StatusWarn:
		return "warn"
	default:
		return "ok"
	}
}

func providerCheckErrorMessage(err error, profile config.ProviderProfile) string {
	message := err.Error()
	if nextAction := providerCheckMissingKeyNextAction(profile); nextAction != "" {
		message = helpText(i18n.CLIErrorProviderCheckNext, message, nextAction)
	}
	return message
}

func providerCheckNextActions(profile config.ProviderProfile, connectivity bool, health providerhealth.Result) []string {
	name := providerCheckName(profile)
	checkCommand := providerCheckCommandOrActive(name, true)
	if !connectivity {
		return []string{"run " + checkCommand}
	}
	switch health.Status {
	case providerhealth.StatusFail:
		if _, missing := profile.MissingCredentialEnv(); missing && !profile.HasConfiguredCredential() {
			return []string{fmt.Sprintf("set %s in your environment or run `qg login`, then rerun %s", providercatalog.KeyEnvHint, checkCommand)}
		}
		return []string{"verify the API key, base URL, and model, then rerun " + checkCommand}
	case providerhealth.StatusWarn:
		return []string{"review the warning, then rerun " + checkCommand}
	default:
		model := strings.TrimSpace(profile.Model)
		if model == "" {
			return []string{"provider is ready"}
		}
		if command := providerExecModelCommand(model); command != "" {
			return []string{"run " + command}
		}
		return []string{"provider is ready"}
	}
}

func humanKeyEnvHint() string {
	return strings.Replace(providercatalog.KeyEnvHint, "(or ", "(ou ", 1)
}

func providerCheckNextActionsHuman(profile config.ProviderProfile, connectivity bool, health providerhealth.Result) []string {
	if i18n.Language() != i18n.PTBR {
		return providerCheckNextActions(profile, connectivity, health)
	}
	name := providerCheckName(profile)
	checkCommand := providerCheckCommandOrActive(name, true)
	if !connectivity {
		return []string{"rode " + checkCommand}
	}
	switch health.Status {
	case providerhealth.StatusFail:
		if _, missing := profile.MissingCredentialEnv(); missing && !profile.HasConfiguredCredential() {
			return []string{fmt.Sprintf("defina %s no seu ambiente ou rode `qg login`, depois rode de novo %s", humanKeyEnvHint(), checkCommand)}
		}
		return []string{"confira a chave de API, a URL base e o modelo, depois rode de novo " + checkCommand}
	case providerhealth.StatusWarn:
		return []string{"reveja o aviso, depois rode de novo " + checkCommand}
	default:
		model := strings.TrimSpace(profile.Model)
		if model == "" {
			return []string{"provedor pronto"}
		}
		if command := providerExecModelCommand(model); command != "" {
			return []string{"rode " + command}
		}
		return []string{"provedor pronto"}
	}
}

func providerCheckMissingKeyNextAction(profile config.ProviderProfile) string {
	if profile.HasConfiguredCredential() {
		return ""
	}
	apiKeyEnv := providerCheckAPIKeyEnv(profile)
	if apiKeyEnv == "" {
		return ""
	}
	return helpText(i18n.CLIErrorProviderCheckMissingKeyNext, providercatalog.DisplayKeyEnv(apiKeyEnv), providerCheckCommandOrActive(providerCheckName(profile), false))
}

func providerCheckCommandOrActive(name string, connectivity bool) string {
	if command := providerCheckCommand(name, connectivity); command != "" {
		return command
	}
	if connectivity {
		return "qg providers check --connectivity"
	}
	return "qg providers check"
}

func providerExecModelCommand(model string) string {
	quoted := provideronboarding.QuoteCommandArg(model)
	if quoted == "" {
		return ""
	}
	return fmt.Sprintf("qg exec %q --model %s", "hello", quoted)
}

func providerCheckAPIKeyEnv(profile config.ProviderProfile) string {
	if apiKeyEnv := strings.TrimSpace(profile.APIKeyEnv); apiKeyEnv != "" {
		return apiKeyEnv
	}
	if strings.TrimSpace(profile.CatalogID) == "" {
		return ""
	}
	descriptor, err := providercatalog.Require(profile.CatalogID)
	if err != nil || !descriptor.RequiresAuth || !providercatalog.RuntimeSupported(descriptor) {
		return ""
	}
	for _, envVar := range descriptor.AuthEnvVars {
		if envVar = strings.TrimSpace(envVar); envVar != "" {
			return envVar
		}
	}
	return ""
}

func providerCheckName(profile config.ProviderProfile) string {
	if name := strings.TrimSpace(profile.Name); name != "" {
		return name
	}
	if catalogID := strings.TrimSpace(profile.CatalogID); catalogID != "" {
		return catalogID
	}
	if provider := strings.TrimSpace(profile.Provider); provider != "" {
		return provider
	}
	if kind := strings.TrimSpace(string(profile.ProviderKind)); kind != "" {
		return kind
	}
	return "provider"
}

func parseProviderAddArgs(args []string) (providerAddOptions, bool, error) {
	values, help, err := parseProviderSetupFlagValues(args, providerSetupFlagParseOptions{
		valueFlags: providerSetupValueFlagSpecs(
			valueProviderSetupFlag("--auth-header", func(flags *providerSetupFlagValues, value string) error {
				flags.authHeader = value
				return nil
			}),
			providerSetupValueFlagSpec{
				name:             "--auth-scheme",
				allowEmptyInline: true,
				set: func(flags *providerSetupFlagValues, value string) error {
					flags.authScheme = value
					return nil
				},
			},
			valueProviderSetupFlag("--auth-header-value", func(flags *providerSetupFlagValues, value string) error {
				flags.authHeaderValue = value
				return nil
			}),
			valueProviderSetupFlag("--header", setProviderSetupCustomHeader),
		),
		boolFlags:        providerSetupBoolFlagSpecs(setActiveProviderSetupBoolFlagSpec()),
		requireCatalogID: true,
	})
	return providerAddOptions{
		catalogID:       values.catalogID,
		name:            values.name,
		model:           values.model,
		baseURL:         values.baseURL,
		apiKeyEnv:       values.apiKeyEnv,
		authHeader:      values.authHeader,
		authScheme:      values.authScheme,
		authHeaderValue: values.authHeaderValue,
		customHeaders:   values.customHeaders,
		setActive:       values.setActive,
		json:            values.json,
	}, help, err
}

func parseProviderCheckArgs(args []string) (providerCheckOptions, bool, error) {
	options := providerCheckOptions{}
	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == "-h" || arg == "--help" || arg == "help":
			return options, true, nil
		case arg == "--json":
			options.json = true
		case arg == "--connectivity":
			options.connectivity = true
		case strings.HasPrefix(arg, "-"):
			return options, false, execUsageError{fmt.Sprintf("unknown flag %q", arg)}
		default:
			if options.name != "" {
				return options, false, execUsageError{fmt.Sprintf("unexpected argument %q", arg)}
			}
			options.name = arg
		}
	}
	return options, false, nil
}

func providerProfileForAdd(options providerAddOptions) (config.ProviderProfile, error) {
	descriptor, err := providercatalog.Require(options.catalogID)
	if err != nil {
		return config.ProviderProfile{}, err
	}
	if !providercatalog.RuntimeSupported(descriptor) {
		return config.ProviderProfile{}, fmt.Errorf("provider %q uses transport %q: %s", descriptor.ID, descriptor.Transport, providercatalog.RuntimeUnsupportedReason(descriptor))
	}
	name := strings.TrimSpace(options.name)
	if name == "" {
		name = descriptor.ID
	}
	apiKeyEnv := strings.TrimSpace(options.apiKeyEnv)
	if apiKeyEnv == "" && len(descriptor.AuthEnvVars) > 0 {
		apiKeyEnv = descriptor.AuthEnvVars[0]
	}
	baseURL := envstr.FirstNonEmpty(options.baseURL, descriptor.DefaultBaseURL)
	var catalogHeaders map[string]string
	if sameProviderSetupBaseURL(baseURL, descriptor.DefaultBaseURL) {
		catalogHeaders = descriptor.CustomHeaders
	}
	profile := config.ProviderProfile{
		Name:            name,
		ProviderKind:    providerKindForDescriptor(descriptor),
		CatalogID:       descriptor.ID,
		BaseURL:         baseURL,
		APIKeyEnv:       apiKeyEnv,
		APIFormat:       firstAPIFormat(descriptor),
		AuthHeader:      strings.TrimSpace(options.authHeader),
		AuthScheme:      normalizeAuthScheme(options.authScheme),
		AuthHeaderValue: strings.TrimSpace(options.authHeaderValue),
		CustomHeaders:   mergeProviderHeaders(catalogHeaders, options.customHeaders),
		Model:           envstr.FirstNonEmpty(options.model, descriptor.DefaultModel),
	}
	return profile, nil
}

func sameProviderSetupBaseURL(left string, right string) bool {
	return strings.EqualFold(
		strings.TrimRight(strings.TrimSpace(left), "/"),
		strings.TrimRight(strings.TrimSpace(right), "/"),
	)
}

func selectProviderForCheck(resolved config.ResolvedConfig, name string) (config.ProviderProfile, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		if config.HasProviderProfile(resolved.Provider) {
			return resolved.Provider, nil
		}
		return config.ProviderProfile{}, errors.New(helpText(i18n.CLIErrorProviderCheckNoActive))
	}
	for _, profile := range resolved.Providers {
		if profile.Name == name {
			return profile, nil
		}
	}
	return config.ProviderProfile{}, errors.New(helpText(i18n.CLIErrorProviderProfileNotFound, name))
}

func validateProviderRuntimeReady(profile config.ProviderProfile) error {
	if profile.CatalogID != "" {
		descriptor, err := providercatalog.Require(profile.CatalogID)
		if err != nil {
			return err
		}
		if !providercatalog.RuntimeSupported(descriptor) {
			return fmt.Errorf("provider %q uses transport %q: %s", descriptor.ID, descriptor.Transport, providercatalog.RuntimeUnsupportedReason(descriptor))
		}
	}
	if providerHasOAuthLogin(profile, oauthLoggedInProviders()) {
		return nil
	}
	if profile.UsesOAuth() {
		return oauthNotConnectedError(profile)
	}
	if envVar, missing := profile.MissingCredentialEnv(); missing {
		if envVar != "" {
			return errors.New(helpText(i18n.CLIErrorProviderAPINeedsKeySet, profile.Name, providercatalog.DisplayKeyEnv(envVar)))
		}
		return errors.New(helpText(i18n.CLIErrorProviderAPINeedsKey, profile.Name))
	}
	return nil
}

func providerKindForDescriptor(descriptor providercatalog.Descriptor) config.ProviderKind {
	switch descriptor.Transport {
	case providercatalog.TransportOpenAI:
		return config.ProviderKindOpenAI
	case providercatalog.TransportOpenAICompatible:
		return config.ProviderKindOpenAICompatible
	default:
		return config.ProviderKind(strings.ToLower(string(descriptor.Transport)))
	}
}

func firstAPIFormat(descriptor providercatalog.Descriptor) string {
	if descriptor.Transport == providercatalog.TransportOpenAI || descriptor.Transport == providercatalog.TransportOpenAICompatible {
		return string(providercatalog.APIFormatOpenAIChatCompletions)
	}
	if len(descriptor.SupportedAPIFormats) == 0 {
		return ""
	}
	return string(descriptor.SupportedAPIFormats[0])
}

func normalizeAuthScheme(value string) string {
	value = strings.TrimSpace(value)
	if strings.EqualFold(value, "none") || strings.EqualFold(value, "raw") {
		return ""
	}
	return value
}

func copyProviderHeaders(headers map[string]string) map[string]string {
	if headers == nil {
		return nil
	}
	copied := make(map[string]string, len(headers))
	for key, value := range headers {
		copied[key] = value
	}
	return copied
}

func mergeProviderHeaders(base map[string]string, overrides map[string]string) map[string]string {
	merged := copyProviderHeaders(base)
	if len(overrides) == 0 {
		return merged
	}
	if merged == nil {
		merged = map[string]string{}
	}
	for key, value := range overrides {
		if existing, ok := headerKeyFold(merged, key); ok {
			merged[existing] = value
			continue
		}
		merged[key] = value
	}
	return merged
}

func headerKeyFold(headers map[string]string, key string) (string, bool) {
	if _, ok := headers[key]; ok {
		return key, true
	}
	canonical := http.CanonicalHeaderKey(key)
	for existing := range headers {
		if http.CanonicalHeaderKey(existing) == canonical {
			return existing, true
		}
	}
	return "", false
}
