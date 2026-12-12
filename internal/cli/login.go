package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/oauth"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providerconnect"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tui"
)

func defaultValidateLoginKey(ctx context.Context, key string) error {
	descriptor, err := providercatalog.Require(providercatalog.QGID)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 15 * time.Second}
	return validateQuebraGalhoKey(ctx, descriptor.DefaultBaseURL, key, client)
}

func defaultValidateEndpointKey(ctx context.Context, baseURL, key string) error {
	client := &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return validateQuebraGalhoKey(ctx, baseURL, key, client)
}

func validateQuebraGalhoKey(ctx context.Context, baseURL, key string, client *http.Client) error {
	if strings.TrimSpace(key) == "" {
		return errors.New("API key is empty")
	}
	url := strings.TrimRight(strings.TrimSpace(baseURL), "/") + "/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("build validation request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("reach the gateway: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("the gateway rejected the API key (HTTP %d)", resp.StatusCode)
	}
	return fmt.Errorf("unexpected gateway response (HTTP %d)", resp.StatusCode)
}

func runLogin(args []string, stdout io.Writer, stderr io.Writer, deps appDeps) int {
	parsed, err := parseLoginArgs(args)
	if err != nil {
		return writeExecUsageError(stderr, err.Error())
	}
	if parsed.help {
		if err := writeLoginHelp(stdout); err != nil {
			return exitCrash
		}
		return exitSuccess
	}
	if parsed.apiKeyFromArgv {
		warnAPIKeyArgv(stderr)
	}
	if parsed.device {
		return runLoginDevice(stdout, stderr, deps, parsed.noBrowser)
	}
	if parsed.oauth != "" {
		return runLoginOAuth(parsed, stdout, stderr, deps)
	}
	var key string
	if parsed.apiKeyStdin {
		key, err = readAPIKeyStdin(deps.stdin, stderr)
		if err != nil {
			return writeExecUsageError(stderr, err.Error())
		}
	} else {
		key = strings.TrimSpace(parsed.apiKey)
	}
	keyPrompt := "Chave de API do Quebra Galho: "
	if parsed.baseURL != "" {
		keyPrompt = "Chave de API de " + parsed.name + ": "
	}
	if key == "" {
		key, err = readLoginKeyPrompt(stdout, deps.stdin, keyPrompt)
		if err != nil {
			return writeExecUsageError(stderr, err.Error())
		}
	}
	if key == "" {
		return writeExecUsageError(stderr, "Chave de API obrigatória: cole quando for pedido ou use --api-key-stdin")
	}
	validate := deps.validateLoginKey
	if parsed.baseURL != "" {
		endpointValidate := deps.validateEndpointKey
		if endpointValidate == nil {
			return writeAppError(stderr, "login validator unavailable", exitCrash)
		}
		validate = func(ctx context.Context, key string) error { return endpointValidate(ctx, parsed.baseURL, key) }
	}
	if validate == nil {
		return writeAppError(stderr, "login validator unavailable", exitCrash)
	}
	ctx, stop := signalContext()
	defer stop()
	if validateErr := validate(ctx, key); validateErr != nil {
		msg := redaction.RedactString(validateErr.Error(), redaction.Options{ExtraSecretValues: []string{key}})
		return writeAppError(stderr, "Não foi possível concluir o login. Detalhe: "+msg, exitProvider)
	}
	result, saveErr := saveSetupProvider(deps, tui.SetupSelection{
		CatalogID: providercatalog.QGID,
		Name:      parsed.name,
		BaseURL:   parsed.baseURL,
		Model:     parsed.model,
		APIKey:    key,
	}, setupSaveOptions{})
	if saveErr != nil {
		msg := redaction.RedactString(saveErr.Error(), redaction.Options{ExtraSecretValues: []string{key}})
		return writeAppError(stderr, msg, exitCrash)
	}
	if result.KeyStoreFallback {
		warnKeyStoreFallback(stderr, result.ConfigPath)
	}
	if _, err := fmt.Fprintf(stdout, "Chave de API validada e salva.\nProvedor %s agora ativo (config: %s).\n", result.Provider.Name, result.ConfigPath); err != nil {
		return exitCrash
	}
	return exitSuccess
}

func runLoginOAuth(parsed loginArgs, stdout io.Writer, stderr io.Writer, deps appDeps) int {
	manager, err := newAuthManager(deps)
	if err != nil {
		return writeAppError(stderr, redaction.ErrorMessage(err, redaction.Options{}), exitCrash)
	}
	if deps.validateEndpointKey == nil {
		return writeAppError(stderr, "login validator unavailable", exitCrash)
	}
	ctx, stop := signalContext()
	defer stop()
	token, err := manager.Login(ctx, parsed.oauth, oauthLinkOpener(ctx, stdout, stderr, deps, parsed.noBrowser))
	if err != nil {
		msg := redaction.ErrorMessage(err, redaction.Options{})
		return writeAppError(stderr, "Não foi possível concluir o login OAuth. Detalhe: "+msg, exitProvider)
	}
	token.Binding.BaseURL = parsed.baseURL
	secrets := redaction.Options{ExtraSecretValues: []string{token.AccessToken, token.RefreshToken}}
	if validateErr := deps.validateEndpointKey(ctx, parsed.baseURL, token.AccessToken); validateErr != nil {
		msg := redaction.RedactString(validateErr.Error(), secrets)
		return writeAppError(stderr, "Não foi possível concluir o login. Detalhe: "+msg, exitProvider)
	}
	if err := manager.Save(parsed.oauth, token); err != nil {
		return writeAppError(stderr, redaction.ErrorMessage(err, secrets), exitCrash)
	}
	result, saveErr := saveSetupProvider(deps, tui.SetupSelection{
		CatalogID: providercatalog.QGID,
		Name:      parsed.name,
		BaseURL:   parsed.baseURL,
		Model:     parsed.model,
	}, setupSaveOptions{keyless: true})
	if saveErr != nil {
		return writeAppError(stderr, redaction.ErrorMessage(saveErr, secrets), exitCrash)
	}
	if err := dropProfileKey(result.ConfigPath, result.Provider.Name); err != nil {
		return writeAppError(stderr, redaction.ErrorMessage(err, secrets), exitCrash)
	}
	if _, err := fmt.Fprintf(stdout, "Login OAuth concluído e token validado.\nProvedor %s agora ativo (config: %s).\n", result.Provider.Name, result.ConfigPath); err != nil {
		return exitCrash
	}
	return exitSuccess
}

func dropProfileKey(configPath, name string) error {
	if store, err := config.ProviderKeyStoreAt(filepath.Dir(configPath)); err == nil {
		if _, err := store.Delete(name); err != nil {
			return err
		}
	}
	_, err := config.ClearProviderInlineKey(configPath, name)
	return err
}

func isQGGatewayName(name string) bool {
	descriptor, ok := providercatalog.Get(name)
	return ok && descriptor.ID == providercatalog.QGID
}

type qgDeviceAPI interface {
	RequestDeviceCode(ctx context.Context) (qgaccount.DeviceAuth, error)
	PollDeviceToken(ctx context.Context, auth qgaccount.DeviceAuth, opts qgaccount.DevicePollOptions) (string, error)
}

var _ qgDeviceAPI = (*qgaccount.Client)(nil)

func qgDeviceClient(deps appDeps) (qgDeviceAPI, error) {
	if deps.newQGDeviceClient != nil {
		return deps.newQGDeviceClient()
	}
	return qgaccount.NewClient(""), nil
}

func runLoginDevice(stdout io.Writer, stderr io.Writer, deps appDeps, noBrowser bool) int {
	client, err := qgDeviceClient(deps)
	if err != nil {
		return writeAppError(stderr, err.Error(), exitCrash)
	}
	ctx, stop := signalContext()
	defer stop()
	auth, err := client.RequestDeviceCode(ctx)
	if err != nil {
		msg := redaction.ErrorMessage(err, redaction.Options{})
		return writeAppError(stderr, "Não foi possível concluir o login via dispositivo. Detalhe: "+msg, exitProvider)
	}
	uri := auth.VerificationURIComplete
	if uri == "" {
		uri = auth.VerificationURI
	}
	if _, err := fmt.Fprintf(stdout, "Aprove o acesso em:\n  %s\nCódigo: %s\n\nAguardando aprovação…\n", uri, auth.UserCode); err != nil {
		return exitCrash
	}
	if !noBrowser && deps.openBrowser != nil {
		openCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if err := deps.openBrowser(openCtx, uri); err != nil {
			_, _ = fmt.Fprintf(stderr, "não foi possível abrir o navegador (%v); abra o link acima manualmente\n", err)
		}
		cancel()
	}
	key, err := client.PollDeviceToken(ctx, auth, qgaccount.DevicePollOptions{})
	if err != nil {
		msg := redaction.ErrorMessage(err, redaction.Options{ExtraSecretValues: []string{key}})
		return writeAppError(stderr, "Não foi possível concluir o login via dispositivo. Detalhe: "+msg, exitProvider)
	}
	if deps.validateLoginKey == nil {
		return writeAppError(stderr, "login validator unavailable", exitCrash)
	}
	if validateErr := deps.validateLoginKey(ctx, key); validateErr != nil {
		msg := redaction.RedactString(validateErr.Error(), redaction.Options{ExtraSecretValues: []string{key}})
		return writeAppError(stderr, "Não foi possível concluir o login. Detalhe: "+msg, exitProvider)
	}
	result, saveErr := saveSetupProvider(deps, tui.SetupSelection{
		CatalogID: providercatalog.QGID,
		APIKey:    key,
	}, setupSaveOptions{})
	if saveErr != nil {
		msg := redaction.RedactString(saveErr.Error(), redaction.Options{ExtraSecretValues: []string{key}})
		return writeAppError(stderr, msg, exitCrash)
	}
	if result.KeyStoreFallback {
		warnKeyStoreFallback(stderr, result.ConfigPath)
	}
	if _, err := fmt.Fprintf(stdout, "Chave de API validada e salva.\nProvedor %s agora ativo (config: %s).\n", result.Provider.Name, result.ConfigPath); err != nil {
		return exitCrash
	}
	return exitSuccess
}

type loginArgs struct {
	apiKey                  string
	apiKeyStdin             bool
	apiKeyFromArgv          bool
	baseURL, name, model    string
	oauth                   string
	device, noBrowser, help bool
}

func parseLoginArgs(args []string) (loginArgs, error) {
	var parsed loginArgs
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help" || arg == "help":
			return loginArgs{help: true}, nil
		case arg == "--api-key-stdin":
			parsed.apiKeyStdin = true
		case arg == "--api-key":
			value, next, err := nextFlagValue(args, i, arg)
			if err != nil {
				return loginArgs{}, err
			}
			parsed.apiKey = value
			parsed.apiKeyFromArgv = true
			i = next
		case strings.HasPrefix(arg, "--api-key="):
			value, err := requiredInlineFlagValue(arg, "--api-key")
			if err != nil {
				return loginArgs{}, err
			}
			parsed.apiKey = value
			parsed.apiKeyFromArgv = true
		case arg == "--base-url" || arg == "--name" || arg == "--model" || arg == "--oauth":
			value, next, err := nextFlagValue(args, i, arg)
			if err != nil {
				return loginArgs{}, err
			}
			parsed.setEndpointFlag(arg, value)
			i = next
		case strings.HasPrefix(arg, "--base-url=") || strings.HasPrefix(arg, "--name=") || strings.HasPrefix(arg, "--model=") || strings.HasPrefix(arg, "--oauth="):
			flag, _, _ := strings.Cut(arg, "=")
			value, err := requiredInlineFlagValue(arg, flag)
			if err != nil {
				return loginArgs{}, err
			}
			parsed.setEndpointFlag(flag, value)
		case arg == "--device":
			parsed.device = true
		case arg == "--no-browser":
			parsed.noBrowser = true
		case strings.HasPrefix(arg, "-"):
			return loginArgs{}, execUsageError{fmt.Sprintf("unknown flag %q", arg)}
		default:
			return loginArgs{}, execUsageError{fmt.Sprintf("unexpected argument %q", arg)}
		}
	}
	if parsed.apiKeyFromArgv && parsed.apiKeyStdin {
		return loginArgs{}, execUsageError{"use either --api-key or --api-key-stdin, not both"}
	}
	if parsed.device && strings.TrimSpace(parsed.apiKey) != "" {
		return loginArgs{}, execUsageError{"--device and --api-key are mutually exclusive"}
	}
	if parsed.device && parsed.apiKeyStdin {
		return loginArgs{}, execUsageError{"--device and --api-key-stdin are mutually exclusive"}
	}
	if parsed.noBrowser && !parsed.device && parsed.oauth == "" {
		return loginArgs{}, execUsageError{"--no-browser requires --device or --oauth"}
	}
	if parsed.oauth != "" {
		switch {
		case parsed.baseURL == "":
			return loginArgs{}, execUsageError{"--oauth requires --base-url"}
		case parsed.name != "":
			return loginArgs{}, execUsageError{"--oauth already names the profile; drop --name"}
		case strings.TrimSpace(parsed.apiKey) != "":
			return loginArgs{}, execUsageError{"--oauth and --api-key are mutually exclusive"}
		case parsed.apiKeyStdin:
			return loginArgs{}, execUsageError{"--oauth and --api-key-stdin are mutually exclusive"}
		}
		parsed.name = parsed.oauth
	}
	if err := parsed.validateEndpoint(); err != nil {
		return loginArgs{}, err
	}
	return parsed, nil
}

func (a *loginArgs) setEndpointFlag(flag, value string) {
	value = strings.TrimSpace(value)
	switch flag {
	case "--base-url":
		a.baseURL = value
	case "--name":
		a.name = value
	case "--model":
		a.model = value
	case "--oauth":
		a.oauth = value
	}
}

func (a loginArgs) validateEndpoint() error {
	label := "--name"
	if a.oauth != "" {
		label = "--oauth"
	}
	if a.baseURL == "" {
		if a.name != "" {
			return execUsageError{"--name requires --base-url"}
		}
		if a.model != "" {
			return execUsageError{"--model requires --base-url"}
		}
		return nil
	}
	if a.device {
		return execUsageError{"--device and --base-url are mutually exclusive"}
	}
	if a.name == "" {
		return execUsageError{"--base-url requires --name <profile> (the name of the saved endpoint profile)"}
	}
	if isQGGatewayName(a.name) {
		return execUsageError{fmt.Sprintf("%s %q is reserved for the Quebra Galho gateway; pick another profile name", label, a.name)}
	}
	if oauth.ValidateProviderName(a.name) != nil {
		return execUsageError{fmt.Sprintf("invalid %s %q: use letters, digits, '.', '_' or '-' (max 64)", label, a.name)}
	}
	var problem *providerconnect.BaseURLError
	if errors.As(providerconnect.ValidateBaseURL(a.baseURL), &problem) {
		return execUsageError{loginBaseURLMessage(problem.Problem)}
	}
	return nil
}

func loginBaseURLMessage(problem providerconnect.BaseURLProblem) string {
	switch problem {
	case providerconnect.BaseURLMalformed:
		return "invalid --base-url: not a valid URL (expected e.g. https://gateway.example.com/v1)"
	case providerconnect.BaseURLCredentials:
		return "--base-url must not embed credentials (user:password@); use the prompt or --api-key-stdin"
	case providerconnect.BaseURLNoHost:
		return "--base-url needs a host, e.g. https://gateway.example.com/v1"
	case providerconnect.BaseURLQuery:
		return "--base-url must not contain a query string or fragment"
	default:
		return "--base-url must use https (http is accepted only for localhost and private-network hosts)"
	}
}

func readLoginKeyPrompt(stdout io.Writer, stdin io.Reader, prompt string) (string, error) {
	if stdin == nil {
		return "", nil
	}
	if file, ok := stdin.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		if _, err := fmt.Fprint(stdout, prompt); err != nil {
			return "", err
		}
		hidden, err := term.ReadPassword(int(file.Fd()))
		_, _ = fmt.Fprintln(stdout)
		if err != nil {
			return "", fmt.Errorf("read API key: %w", err)
		}
		return strings.TrimSpace(string(hidden)), nil
	}
	if _, err := fmt.Fprint(stdout, prompt); err != nil {
		return "", err
	}
	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read API key: %w", err)
	}
	return strings.TrimSpace(line), nil
}

func writeLoginHelp(w io.Writer) error {
	_, err := fmt.Fprint(w, `Uso:
  qg login [--api-key-stdin]
  qg login --device [--no-browser]
  qg login --base-url <url> --name <perfil> [--model <modelo>] [--api-key-stdin]
  qg login --oauth <perfil> --base-url <url> [--model <modelo>] [--no-browser]

Valida uma chave de API do Quebra Galho em GET /v1/models e a salva no
cofre de credenciais (provedor qg, ativado). Quando nenhuma chave é passada,
ela é pedida no terminal, oculta em um TTY. --api-key-stdin lê a primeira
linha da entrada padrão sem eco, útil quando ela vem de um cofre ou gerente
de senhas.
Se o cofre de credenciais estiver indisponível, a chave é gravada em
config.json em texto puro e um aviso é mostrado.

Não passe o valor da chave em --api-key: a flag continua aceita por
compatibilidade, mas deixa a chave no histórico do shell e na lista de
processos. Para execuções avulsas, prefira QG_API_KEY (ou
QUEBRAGALHO_API_KEY) no ambiente; para login e setup, prefira a entrada
padrão com --api-key-stdin.

--device inicia o fluxo device no navegador: aprove o código mostrado no
link impresso e a chave de API da conta é buscada e salva automaticamente.
O link abre no seu navegador; --no-browser só o imprime (SSH, headless).

--base-url usa outro endpoint compatível com OpenAI (gateway, proxy,
OpenRouter, LiteLLM, Ollama…): a chave é validada em GET <url>/models e
salva no cofre como o perfil --name, que passa a ficar ativo; o perfil qg
não é alterado. A URL precisa ser https (http só para localhost e redes
privadas) e não pode conter usuário:senha. --model define o modelo padrão
do perfil, já que o modelo padrão do catálogo qg não existe em outro
endpoint. Endpoints locais sem autenticação aceitam qualquer chave.

--oauth faz login OAuth (PKCE, callback em 127.0.0.1) em vez de colar uma
chave: o provedor OAuth <perfil> vem das variáveis QG_OAUTH_<PERFIL>_CLIENT_ID,
_AUTHORIZE_URL e _TOKEN_URL (ou _ISSUER_URL), e opcionalmente _CLIENT_SECRET
e _SCOPES; "-" e "." no nome viram "_". O token é validado em GET
<url>/models, guardado criptografado junto com o client_id e a URL do token, e
renovado quando vence, a cada pedido, sem precisar das variáveis QG_OAUTH_*. O
token só é usado na URL passada em --base-url (mude a URL e faça login de novo);
`+"`qg auth logout <perfil>`"+` remove o login. Só o fluxo loopback é suportado;
--no-browser só imprime o link de autorização. Para entrar com a assinatura do
ChatGPT ou com a conta Google, ou para conectar outros provedores com chave de
API, use `+"`qg providers connect`"+` (veja `+"`qg providers --help`"+`).

Precedência da chave em runtime: uma chave inline no perfil (ou uma chave
passada só ao qg exec com --api-key-stdin) vale mais que QG_API_KEY (ou
QUEBRAGALHO_API_KEY) do ambiente. A chave salva vem por último.
`)
	return err
}
