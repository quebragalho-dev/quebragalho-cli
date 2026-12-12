package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/provideronboarding"
)

type providerModelsOptions struct {
	name string
	json bool
}

func runProvidersModels(args []string, stdout io.Writer, stderr io.Writer, deps appDeps) int {
	options, help, err := parseProviderModelsArgs(args)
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

	ctx, stop := signalContext()
	defer stop()
	models, err := deps.discoverProviderModels(ctx, profile)
	if err != nil {
		return writeAppError(stderr, err.Error(), exitProvider)
	}

	if options.json {
		items := make([]map[string]any, 0, len(models))
		for _, model := range models {
			entry := map[string]any{"id": model.ID}
			if description := strings.TrimSpace(model.Description); description != "" {
				entry["description"] = description
			}
			if len(model.ReasoningEfforts) > 0 {
				entry["reasoning_efforts"] = append([]string{}, model.ReasoningEfforts...)
			}
			if effort := strings.TrimSpace(model.DefaultReasoningEffort); effort != "" {
				entry["default_reasoning_effort"] = effort
			}
			items = append(items, entry)
		}
		payload := map[string]any{
			"provider": profile.Name,
			"count":    len(items),
			"models":   items,
		}
		if err := writePrettyJSON(stdout, payload); err != nil {
			return exitCrash
		}
		return exitSuccess
	}

	name := strings.TrimSpace(profile.Name)
	if name == "" {
		name = "provider"
	}
	if _, err := fmt.Fprintf(stdout, "Modelos do provedor (%s)\n", name); err != nil {
		return exitCrash
	}
	for _, model := range models {
		line := strings.TrimSpace(model.ID)
		if description := strings.TrimSpace(model.Description); description != "" {
			line += " — " + description
		}
		if _, err := fmt.Fprintln(stdout, line); err != nil {
			return exitCrash
		}
	}
	if _, err := fmt.Fprintf(stdout, "Modelos encontrados: %d\n", len(models)); err != nil {
		return exitCrash
	}
	if len(models) > 0 {
		if model := provideronboarding.QuoteCommandArg(strings.TrimSpace(models[0].ID)); model != "" {
			if _, err := fmt.Fprintf(stdout, "próximo: qg exec %q --model %s\n", "hello", model); err != nil {
				return exitCrash
			}
		}
	}
	return exitSuccess
}

func discoveryCredentialProfile(profile config.ProviderProfile) config.ProviderProfile {
	authed := profile
	if strings.TrimSpace(authed.APIKey) != "" {
		return authed
	}
	if key := authed.EnvAPIKey(os.Getenv); key != "" {
		authed.APIKey = key
		return authed
	}
	if store, err := config.ProviderKeyStore(); err == nil {
		authed = config.ApplyStoredAPIKey(authed, store)
	}
	return authed
}

func parseProviderModelsArgs(args []string) (providerModelsOptions, bool, error) {
	options := providerModelsOptions{}
	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == "-h" || arg == "--help" || arg == "help":
			return options, true, nil
		case arg == "--json":
			options.json = true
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
