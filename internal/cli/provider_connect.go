package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providerconnect"
	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
)

type providersConnectArgs struct {
	catalogID      string
	oauth          bool
	apiKey         string
	apiKeyStdin    bool
	apiKeyFromArgv bool
	baseURL        string
	name           string
	model          string
	acceptRisk     bool
	noBrowser      bool
	help           bool
}

func runProvidersConnect(args []string, stdout io.Writer, stderr io.Writer, deps appDeps) int {
	parsed, err := parseProvidersConnectArgs(args)
	if err != nil {
		return writeExecUsageError(stderr, err.Error())
	}
	if parsed.help {
		if err := writeProvidersHelp(stdout); err != nil {
			return exitCrash
		}
		return exitSuccess
	}
	descriptor, ok := providercatalog.Get(parsed.catalogID)
	if !ok || (!descriptor.APIKey && descriptor.OAuth == nil) {
		return writeExecUsageError(stderr, fmt.Sprintf("provedor %q não está no catálogo; veja `qg providers catalog`", parsed.catalogID))
	}
	if parsed.apiKeyFromArgv {
		warnAPIKeyArgv(stderr)
	}
	useOAuth := parsed.oauth || !descriptor.APIKey
	if useOAuth && descriptor.OAuth == nil {
		reason := strings.TrimRight(strings.TrimSpace(providerconnect.OAuthUnavailableReason(descriptor)), ".")
		if _, err := fmt.Fprintf(stdout, "Login com a conta indisponível para %s: %s. Usando chave de API.\n", descriptor.Name, reason); err != nil {
			return exitCrash
		}
		useOAuth = false
	}
	if useOAuth {
		return runProvidersConnectOAuth(parsed, descriptor, stdout, stderr, deps)
	}
	return runProvidersConnectAPIKey(parsed, descriptor, stdout, stderr, deps)
}

func runProvidersConnectOAuth(parsed providersConnectArgs, descriptor providercatalog.Descriptor, stdout io.Writer, stderr io.Writer, deps appDeps) int {
	switch {
	case strings.TrimSpace(parsed.apiKey) != "" || parsed.apiKeyStdin:
		if !descriptor.APIKey {
			return writeExecUsageError(stderr, fmt.Sprintf("%s não aceita chave de API: a conexão é feita com o login da conta", descriptor.Name))
		}
		return writeExecUsageError(stderr, "--oauth e --api-key/--api-key-stdin não combinam: escolha o login com a conta ou a chave de API")
	case parsed.baseURL != "":
		return writeExecUsageError(stderr, "--base-url não vale para o login com a conta")
	}
	if _, err := fmt.Fprintf(stdout, "Aviso: %s\n", providerconnect.RiskNotice); err != nil {
		return exitCrash
	}
	if !parsed.acceptRisk {
		if !stdinIsTTY(deps.stdin) {
			return writeExecUsageError(stderr, "o login com a conta exige aceitar o aviso de risco acima; rode de novo com --accept-risk")
		}
		if _, err := fmt.Fprint(stdout, "Continuar? [s/N] "); err != nil {
			return exitCrash
		}
		accepted, err := readRiskConfirmation(deps.stdin)
		if err != nil {
			return writeAppError(stderr, err.Error(), exitCrash)
		}
		if !accepted {
			return writeExecUsageError(stderr, "aviso de risco não aceito; nada foi salvo")
		}
	}
	ctx, stop := signalContext()
	defer stop()
	result, err := newProviderConnector(deps).ConnectOAuth(ctx, providerconnect.OAuthRequest{
		CatalogID:  descriptor.ID,
		Name:       parsed.name,
		Model:      parsed.model,
		AcceptRisk: true,
		Activate:   true,
		Open:       oauthLinkOpener(ctx, stdout, stderr, deps, parsed.noBrowser),
	})
	if err != nil {
		return writeProviderConnectError(stderr, err, "")
	}
	if _, err := fmt.Fprintf(stdout, "Login com a conta concluído.\n%s\n", connectedProviderLine(result)); err != nil {
		return exitCrash
	}
	return exitSuccess
}

func runProvidersConnectAPIKey(parsed providersConnectArgs, descriptor providercatalog.Descriptor, stdout io.Writer, stderr io.Writer, deps appDeps) int {
	switch {
	case descriptor.CustomBaseURL && parsed.baseURL == "":
		return writeExecUsageError(stderr, fmt.Sprintf("%s precisa de --base-url <url> (ex.: https://gateway.example.com/v1)", descriptor.Name))
	case !descriptor.CustomBaseURL && parsed.baseURL != "":
		return writeExecUsageError(stderr, fmt.Sprintf("--base-url não vale para %s; para outro endpoint compatível com OpenAI use `qg providers connect custom --base-url <url>`", descriptor.Name))
	}
	if parsed.baseURL != "" {
		if err := providerconnect.ValidateBaseURL(parsed.baseURL); err != nil {
			return writeExecUsageError(stderr, "--base-url: "+err.Error())
		}
	}
	key := strings.TrimSpace(parsed.apiKey)
	if parsed.apiKeyStdin {
		var err error
		key, err = readAPIKeyStdin(deps.stdin, stderr)
		if err != nil {
			return writeExecUsageError(stderr, err.Error())
		}
	}
	if key == "" {
		var err error
		key, err = readLoginKeyPrompt(stdout, deps.stdin, "Chave de API de "+descriptor.Name+": ")
		if err != nil {
			return writeExecUsageError(stderr, err.Error())
		}
	}
	if key == "" {
		return writeExecUsageError(stderr, "Chave de API obrigatória: cole quando for pedido ou use --api-key-stdin")
	}
	ctx, stop := signalContext()
	defer stop()
	result, err := newProviderConnector(deps).ConnectAPIKey(ctx, providerconnect.APIKeyRequest{
		CatalogID: descriptor.ID,
		Name:      parsed.name,
		BaseURL:   parsed.baseURL,
		Key:       key,
		Model:     parsed.model,
		Activate:  true,
	})
	if err != nil {
		return writeProviderConnectError(stderr, err, key)
	}
	if _, err := fmt.Fprintf(stdout, "Chave de API validada e guardada no cofre de credenciais.\n%s\n", connectedProviderLine(result)); err != nil {
		return exitCrash
	}
	return exitSuccess
}

func runProvidersDisconnect(args []string, stdout io.Writer, stderr io.Writer, deps appDeps) int {
	options, help, err := parseProviderNamesArgs(args, 1, "uso: qg providers disconnect <nome>")
	if err != nil {
		return writeExecUsageError(stderr, err.Error())
	}
	if help {
		if err := writeProvidersHelp(stdout); err != nil {
			return exitCrash
		}
		return exitSuccess
	}
	name := strings.TrimSpace(options.names[0])
	if err := newProviderConnector(deps).Disconnect(name); err != nil {
		if errors.Is(err, providerconnect.ErrNotConnected) {
			return writeAppError(stderr, fmt.Sprintf("%s não está conectado; nada foi removido", name), exitCrash)
		}
		return writeAppError(stderr, redaction.ErrorMessage(err, redaction.Options{}), exitCrash)
	}
	if options.json {
		if err := writePrettyJSON(stdout, map[string]any{"disconnected": name}); err != nil {
			return exitCrash
		}
		return exitSuccess
	}
	if _, err := fmt.Fprintf(stdout, "Desconectado de %s: login e chave apagados. O perfil continua salvo; conecte de novo com `qg providers connect`.\n", name); err != nil {
		return exitCrash
	}
	return exitSuccess
}

func parseProvidersConnectArgs(args []string) (providersConnectArgs, error) {
	var parsed providersConnectArgs
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help" || arg == "help":
			return providersConnectArgs{help: true}, nil
		case arg == "--oauth":
			parsed.oauth = true
		case arg == "--accept-risk":
			parsed.acceptRisk = true
		case arg == "--no-browser":
			parsed.noBrowser = true
		case arg == "--api-key-stdin":
			parsed.apiKeyStdin = true
		case arg == "--api-key" || arg == "--base-url" || arg == "--name" || arg == "--model":
			value, next, err := nextFlagValue(args, i, arg)
			if err != nil {
				return providersConnectArgs{}, err
			}
			parsed.setValue(arg, value)
			i = next
		case strings.HasPrefix(arg, "--api-key=") || strings.HasPrefix(arg, "--base-url=") || strings.HasPrefix(arg, "--name=") || strings.HasPrefix(arg, "--model="):
			flag, _, _ := strings.Cut(arg, "=")
			value, err := requiredInlineFlagValue(arg, flag)
			if err != nil {
				return providersConnectArgs{}, err
			}
			parsed.setValue(flag, value)
		case strings.HasPrefix(arg, "-"):
			return providersConnectArgs{}, execUsageError{fmt.Sprintf("unknown flag %q", arg)}
		case parsed.catalogID != "":
			return providersConnectArgs{}, execUsageError{fmt.Sprintf("unexpected argument %q", arg)}
		default:
			parsed.catalogID = strings.TrimSpace(arg)
		}
	}
	if parsed.catalogID == "" {
		return providersConnectArgs{}, execUsageError{"uso: qg providers connect <catálogo> [flags] (veja `qg providers catalog`)"}
	}
	if parsed.apiKeyFromArgv && parsed.apiKeyStdin {
		return providersConnectArgs{}, execUsageError{"use --api-key ou --api-key-stdin, não os dois"}
	}
	return parsed, nil
}

func (a *providersConnectArgs) setValue(flag string, value string) {
	value = strings.TrimSpace(value)
	switch flag {
	case "--api-key":
		a.apiKey = value
		a.apiKeyFromArgv = true
	case "--base-url":
		a.baseURL = value
	case "--name":
		a.name = value
	case "--model":
		a.model = value
	}
}

func readRiskConfirmation(stdin io.Reader) (bool, error) {
	var answer strings.Builder
	for {
		var b [1]byte
		n, err := stdin.Read(b[:])
		if n > 0 {
			if b[0] == '\n' {
				break
			}
			answer.WriteByte(b[0])
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return false, fmt.Errorf("ler a confirmação: %w", err)
		}
	}
	switch strings.ToLower(strings.TrimSpace(answer.String())) {
	case "s", "sim", "y", "yes":
		return true, nil
	default:
		return false, nil
	}
}

func oauthLinkOpener(ctx context.Context, stdout io.Writer, stderr io.Writer, deps appDeps, noBrowser bool) func(string) error {
	return func(authURL string) error {
		if _, err := fmt.Fprintf(stdout, "Autorize o acesso em:\n  %s\n\nAguardando aprovação…\n", authURL); err != nil {
			return err
		}
		if noBrowser || deps.openBrowser == nil {
			return nil
		}
		openCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := deps.openBrowser(openCtx, authURL); err != nil {
			_, _ = fmt.Fprintf(stderr, "não foi possível abrir o navegador (%v); abra o link acima manualmente\n", err)
		}
		return nil
	}
}

func connectedProviderLine(result providerconnect.Result) string {
	method := "chave de API"
	if result.Method == providerconnect.MethodOAuth {
		method = "conta"
	}
	line := fmt.Sprintf("Provedor %s conectado (%s, modelo %s)", result.Name, method, result.Model)
	if result.Active {
		return line + " e agora ativo."
	}
	return line + "."
}

func writeProviderConnectError(stderr io.Writer, err error, key string) int {
	message := redaction.RedactString(err.Error(), redaction.Options{ExtraSecretValues: []string{key}})
	var baseURLErr *providerconnect.BaseURLError
	switch {
	case errors.Is(err, context.Canceled):
		return writeAppError(stderr, "conexão cancelada; nada foi salvo", exitCrash)
	case errors.Is(err, providerconnect.ErrKeyValidation):
		return writeAppError(stderr, "Não foi possível conectar. Detalhe: "+message, exitProvider)
	case errors.Is(err, providerconnect.ErrSecureStoreRequired):
		return writeAppError(stderr, message, exitCrash)
	case errors.As(err, &baseURLErr),
		errors.Is(err, providerconnect.ErrInvalidName),
		errors.Is(err, providerconnect.ErrEmptyKey),
		errors.Is(err, providerconnect.ErrModelRequired),
		errors.Is(err, providerconnect.ErrBaseURLRequired),
		errors.Is(err, providerconnect.ErrBaseURLNotAllowed),
		errors.Is(err, providerconnect.ErrAPIKeyUnavailable),
		errors.Is(err, providerconnect.ErrOAuthUnavailable),
		errors.Is(err, providerconnect.ErrUnknownProvider),
		errors.Is(err, providerconnect.ErrRiskNotAccepted):
		return writeExecUsageError(stderr, message)
	default:
		return writeAppError(stderr, "Não foi possível conectar. Detalhe: "+message, exitProvider)
	}
}
