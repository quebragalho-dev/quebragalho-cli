package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/i18n"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
)

type qgAccountAPI interface {
	Balance(ctx context.Context) (qgaccount.Balance, error)
	Key(ctx context.Context) (qgaccount.KeyInfo, error)
	Usage(ctx context.Context, params qgaccount.UsageParams) (qgaccount.UsageReport, error)
	Models(ctx context.Context) ([]qgaccount.ModelInfo, error)
}

func resolveQGAccountClient(stderr io.Writer, deps appDeps, quiet bool) (qgAccountAPI, int) {
	if quiet {
		stderr = io.Discard
	}
	if deps.newQGAccountClient != nil {
		client, err := deps.newQGAccountClient()
		if err != nil {
			return nil, writeAppError(stderr, err.Error(), exitProvider)
		}
		return client, exitSuccess
	}
	resolved, code := resolveCommandCenterConfig(stderr, deps)
	if code != exitSuccess {
		return nil, code
	}
	profile, err := findQGProfile(resolved)
	if err != nil {
		return nil, codeForQuiet(quiet, exitProvider, writeExecUsageError(stderr, err.Error()))
	}
	authed := discoveryCredentialProfile(profile)
	if strings.TrimSpace(authed.APIKey) == "" {
		return nil, codeForQuiet(quiet, exitProvider, writeExecUsageError(stderr, helpText(i18n.CLIErrorAccountNoAPIKey)))
	}
	return qgaccount.NewClient(authed.APIKey), exitSuccess
}

func codeForQuiet(quiet bool, fallbackExit int, writtenExit int) int {
	if quiet {
		return fallbackExit
	}
	return writtenExit
}

func findQGProfile(resolved config.ResolvedConfig) (config.ProviderProfile, error) {
	for _, profile := range resolved.Providers {
		if profile.IsQGProfile() {
			return profile, nil
		}
	}
	if resolved.Provider.IsQGProfile() {
		return resolved.Provider, nil
	}
	return config.ProviderProfile{}, errors.New(helpText(i18n.CLIErrorAccountNoQGProvider))
}

func runBalance(args []string, stdout io.Writer, stderr io.Writer, deps appDeps) int {
	jsonOutput, help, err := parseAccountJSONArgs(args, "balance")
	if err != nil {
		return writeExecUsageError(stderr, err.Error())
	}
	if help {
		if _, err := fmt.Fprint(stdout, helpText(i18n.CLIHelpBalance)); err != nil {
			return exitCrash
		}
		return exitSuccess
	}
	client, code := resolveQGAccountClient(stderr, deps, false)
	if code != exitSuccess {
		return code
	}
	ctx, stop := signalContext()
	defer stop()
	balance, err := client.Balance(ctx)
	if err != nil {
		return writeAppError(stderr, redaction.ErrorMessage(err, redaction.Options{}), exitProvider)
	}
	if jsonOutput {
		if err := writePrettyJSON(stdout, map[string]string{
			"currency":  balance.Currency,
			"available": balance.Available,
			"default":   balance.Default,
			"bonus":     balance.Bonus,
		}); err != nil {
			return exitCrash
		}
		return exitSuccess
	}
	available, err := qgaccount.FormatBRL(balance.Available)
	if err != nil {
		return writeAppError(stderr, err.Error(), exitCrash)
	}
	def, err := qgaccount.FormatBRL(balance.Default)
	if err != nil {
		return writeAppError(stderr, err.Error(), exitCrash)
	}
	bonus, err := qgaccount.FormatBRL(balance.Bonus)
	if err != nil {
		return writeAppError(stderr, err.Error(), exitCrash)
	}
	_, err = fmt.Fprint(stdout, helpText(i18n.CLIOutputAccountBalance, available, def, bonus, balance.Currency))
	if err != nil {
		return exitCrash
	}
	return exitSuccess
}

func runKey(args []string, stdout io.Writer, stderr io.Writer, deps appDeps) int {
	jsonOutput, help, err := parseAccountJSONArgs(args, "key")
	if err != nil {
		return writeExecUsageError(stderr, err.Error())
	}
	if help {
		if _, err := fmt.Fprint(stdout, helpText(i18n.CLIHelpKey)); err != nil {
			return exitCrash
		}
		return exitSuccess
	}
	client, code := resolveQGAccountClient(stderr, deps, false)
	if code != exitSuccess {
		return code
	}
	ctx, stop := signalContext()
	defer stop()
	info, err := client.Key(ctx)
	if err != nil {
		return writeAppError(stderr, redaction.ErrorMessage(err, redaction.Options{}), exitProvider)
	}
	if jsonOutput {
		if err := writePrettyJSON(stdout, info); err != nil {
			return exitCrash
		}
		return exitSuccess
	}
	models := helpText(i18n.CLIOutputAccountModelsAll)
	if info.AllowedModels != nil {
		models = strings.Join(info.AllowedModels, ", ")
	}
	_, err = fmt.Fprint(stdout, helpText(i18n.CLIOutputAccountKeyInfo,
		info.Name, info.KeyPrefix, info.ID, info.CreatedAt, info.Plan.Code, info.Plan.Type, models))
	if err != nil {
		return exitCrash
	}
	return exitSuccess
}

func parseAccountJSONArgs(args []string, command string) (bool, bool, error) {
	jsonOutput := false
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; arg {
		case "-h", "--help", "help":
			return false, true, nil
		case "--json":
			jsonOutput = true
		default:
			return false, false, execUsageError{fmt.Sprintf("unknown %s flag %q", command, arg)}
		}
	}
	return jsonOutput, false, nil
}

func formatCount(value int64) string {
	return i18n.FormatInt(value)
}
