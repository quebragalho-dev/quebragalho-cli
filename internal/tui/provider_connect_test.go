package tui

import (
	"context"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providerconnect"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodeldiscovery"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

type fakeConnector struct {
	mu           sync.Mutex
	options      []providerconnect.Option
	statuses     []providerconnect.ProviderStatus
	profiles     []config.ProviderProfile
	apiKeyReqs   []providerconnect.APIKeyRequest
	oauthReqs    []providerconnect.OAuthRequest
	disconnected []string
	authURL      string
	release      chan struct{}
	oauthErr     error
	oauthCtx     context.Context
}

func (f *fakeConnector) Options() []providerconnect.Option {
	return f.options
}

func (f *fakeConnector) connect(name string, method providerconnect.Method, profile config.ProviderProfile) providerconnect.Result {
	f.profiles = append(f.profiles, profile)
	f.statuses = append(f.statuses, providerconnect.ProviderStatus{Name: name, CatalogID: profile.CatalogID, Label: name, Method: method, State: providerconnect.StateConnected, Model: profile.Model})
	return providerconnect.Result{Name: name, CatalogID: profile.CatalogID, Method: method, Model: profile.Model, Active: true}
}

func (f *fakeConnector) ConnectAPIKey(ctx context.Context, request providerconnect.APIKeyRequest) (providerconnect.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.apiKeyReqs = append(f.apiKeyReqs, request)
	profile := config.ProviderProfile{Name: request.CatalogID, CatalogID: request.CatalogID, AuthMethod: config.AuthMethodAPIKey, BaseURL: request.BaseURL, Model: firstNonEmptyString(request.Model, "gpt-4.1"), APIKeyStored: true}
	return f.connect(request.CatalogID, providerconnect.MethodAPIKey, profile), nil
}

func (f *fakeConnector) ConnectOAuth(ctx context.Context, request providerconnect.OAuthRequest) (providerconnect.Result, error) {
	f.mu.Lock()
	f.oauthReqs = append(f.oauthReqs, request)
	f.oauthCtx = ctx
	release, oauthErr := f.release, f.oauthErr
	f.mu.Unlock()
	if oauthErr != nil {
		return providerconnect.Result{}, oauthErr
	}
	if err := request.Open(f.authURL); err != nil {
		return providerconnect.Result{}, err
	}
	select {
	case <-release:
	case <-ctx.Done():
		return providerconnect.Result{}, ctx.Err()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	profile := config.ProviderProfile{Name: request.CatalogID, CatalogID: request.CatalogID, AuthMethod: config.AuthMethodOAuth, Model: "gpt-5.5"}
	return f.connect(request.CatalogID, providerconnect.MethodOAuth, profile), nil
}

func (f *fakeConnector) Disconnect(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.disconnected = append(f.disconnected, name)
	f.profiles = removeSavedProvider(f.profiles, name)
	statuses := f.statuses[:0:0]
	for _, status := range f.statuses {
		if status.Name != name {
			statuses = append(statuses, status)
		}
	}
	f.statuses = statuses
	return nil
}

func (f *fakeConnector) Status() ([]providerconnect.ProviderStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]providerconnect.ProviderStatus{}, f.statuses...), nil
}

func (f *fakeConnector) Profiles() ([]config.ProviderProfile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]config.ProviderProfile{}, f.profiles...), nil
}

type connectRecorder struct {
	mu     sync.Mutex
	built  []config.ProviderProfile
	opened []string
}

func (r *connectRecorder) lastBuilt(t *testing.T) config.ProviderProfile {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.built) == 0 {
		t.Fatal("provider factory was never called")
	}
	return r.built[len(r.built)-1]
}

func newConnectTestModel(t *testing.T, connector providerconnect.Connector) (model, *connectRecorder) {
	t.Helper()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(key, t.TempDir())
	}
	recorder := &connectRecorder{}
	m := newModel(context.Background(), Options{
		ProviderName:    "qg",
		ModelName:       "muse-spark-1.3-contributor",
		ProviderProfile: config.ProviderProfile{Name: "qg", CatalogID: "qg", Model: "muse-spark-1.3-contributor", APIKey: "fixture"},
		Connector:       connector,
		OpenBrowser: func(ctx context.Context, url string) error {
			recorder.mu.Lock()
			defer recorder.mu.Unlock()
			recorder.opened = append(recorder.opened, url)
			return nil
		},
		NewProvider: func(profile config.ProviderProfile) (qgruntime.Provider, error) {
			recorder.mu.Lock()
			defer recorder.mu.Unlock()
			recorder.built = append(recorder.built, profile)
			return &fakeProvider{}, nil
		},
	})
	m.width, m.height = 110, 40
	return m, recorder
}

func connectUpdate(t *testing.T, m model, msg tea.Msg) (model, tea.Cmd) {
	t.Helper()
	updated, cmd := m.Update(msg)
	return updated.(model), cmd
}

func connectSubmit(t *testing.T, m model, input string) (model, tea.Cmd) {
	t.Helper()
	m.input.SetValue(input)
	return connectUpdate(t, m, testKey(tea.KeyEnter))
}

func connectView(t *testing.T, m model) string {
	t.Helper()
	return plainRender(t, m.View())
}

func flatConnectView(t *testing.T, m model) string {
	t.Helper()
	return strings.Join(strings.Fields(strings.ReplaceAll(connectView(t, m), "│", " ")), " ")
}

func TestConnectWithoutConnectorExplainsAvailability(t *testing.T) {
	m := newModel(context.Background(), Options{ProviderName: "qg", ModelName: "muse-spark-1.3-contributor"})
	for _, input := range []string{"/connect", "/login", "/providers"} {
		next, cmd := connectSubmit(t, m, input)
		if cmd != nil || next.providerPanel != nil {
			t.Fatalf("%s without a connector must not open the panel", input)
		}
		text := transcriptText(next.transcript)
		assertContains(t, text, "não está disponível nesta sessão")
		assertContains(t, text, "qg login")
		assertNotContains(t, text, "exclusivamente")
	}
}

func TestConnectRiskNoticeDefaultReturnsWithoutConnecting(t *testing.T) {
	connector := &fakeConnector{options: []providerconnect.Option{{CatalogID: "chatgpt", Name: "ChatGPT", OAuth: true}}}
	m, _ := newConnectTestModel(t, connector)
	m, _ = connectSubmit(t, m, "/conectar")
	if m.providerPanel == nil || m.providerPanel.step != providerStepChoose {
		t.Fatalf("expected the provider list, got %#v", m.providerPanel)
	}
	assertContains(t, connectView(t, m), "conta (OAuth)")

	m, _ = connectUpdate(t, m, testKey(tea.KeyEnter))
	if m.providerPanel.step != providerStepRisk {
		t.Fatalf("OAuth-only provider should open the risk notice, got step %v", m.providerPanel.step)
	}
	view := connectView(t, m)
	assertContains(t, view, "Não, voltar")
	assertContains(t, view, "Sim, entendo o risco e quero continuar")
	assertContains(t, flatConnectView(t, m), providerconnect.RiskNotice)

	m, cmd := connectUpdate(t, m, testKey(tea.KeyEnter))
	if cmd != nil {
		t.Fatal("Enter on the default choice must not start a login")
	}
	if m.providerPanel == nil || m.providerPanel.step != providerStepChoose {
		t.Fatalf("Enter on the default choice must go back, got %#v", m.providerPanel)
	}
	if len(connector.oauthReqs) != 0 {
		t.Fatalf("ConnectOAuth called without accepting the risk: %#v", connector.oauthReqs)
	}
}

func TestConnectAcceptingRiskRunsOAuthAndSwitchesProvider(t *testing.T) {
	connector := &fakeConnector{
		options: []providerconnect.Option{{CatalogID: "chatgpt", Name: "ChatGPT", OAuth: true}},
		authURL: "https://auth.example.test/authorize?client_id=qg",
		release: make(chan struct{}),
	}
	m, recorder := newConnectTestModel(t, connector)
	m, _ = connectSubmit(t, m, "/connect chatgpt")
	if m.providerPanel == nil || m.providerPanel.step != providerStepRisk {
		t.Fatalf("/connect chatgpt should go straight to the risk notice, got %#v", m.providerPanel)
	}
	m, _ = connectUpdate(t, m, testKey(tea.KeyDown))
	m, cmd := connectUpdate(t, m, testKey(tea.KeyEnter))
	if cmd == nil || m.providerPanel.step != providerStepOAuthWait {
		t.Fatal("accepting the risk should start the account login")
	}

	msg := execCmd(cmd)
	if _, ok := msg.(providerOAuthURLMsg); !ok {
		t.Fatalf("expected the authorization URL first, got %T", msg)
	}
	m, cmd = connectUpdate(t, m, msg)
	view := connectView(t, m)
	assertContains(t, view, "Aguardando aprovação no navegador")
	assertContains(t, view, connector.authURL)

	close(connector.release)
	m, _ = connectUpdate(t, m, execCmd(cmd))
	if m.providerPanel != nil {
		t.Fatal("a successful login should close the panel")
	}
	request := connector.oauthReqs[0]
	if !request.AcceptRisk || !request.Activate || request.CatalogID != "chatgpt" {
		t.Fatalf("OAuth request = %+v, want AcceptRisk and Activate for chatgpt", request)
	}
	recorder.mu.Lock()
	opened := append([]string{}, recorder.opened...)
	recorder.mu.Unlock()
	if len(opened) != 1 || opened[0] != connector.authURL {
		t.Fatalf("browser opened %#v, want the authorization URL", opened)
	}
	if m.providerName != "chatgpt" || m.modelName != "gpt-5.5" {
		t.Fatalf("active provider = %s/%s, want chatgpt/gpt-5.5", m.providerName, m.modelName)
	}
	if built := recorder.lastBuilt(t); built.Name != "chatgpt" || !built.UsesOAuth() || built.APIKey != "" {
		t.Fatalf("provider built from %#v, want the keyless chatgpt OAuth profile", built)
	}
	assertContains(t, transcriptText(m.transcript), "Provedor conectado: ChatGPT · conta (OAuth) · modelo gpt-5.5")
}

func TestConnectOAuthWaitEscCancelsLogin(t *testing.T) {
	connector := &fakeConnector{
		options: []providerconnect.Option{{CatalogID: "chatgpt", Name: "ChatGPT", OAuth: true}},
		authURL: "https://auth.example.test/authorize",
		release: make(chan struct{}),
	}
	m, _ := newConnectTestModel(t, connector)
	m, _ = connectSubmit(t, m, "/connect chatgpt")
	m, _ = connectUpdate(t, m, testKey(tea.KeyDown))
	m, cmd := connectUpdate(t, m, testKey(tea.KeyEnter))
	m, _ = connectUpdate(t, m, execCmd(cmd))

	m, _ = connectUpdate(t, m, testKey(tea.KeyEsc))
	if m.providerPanel == nil || m.providerPanel.step != providerStepChoose {
		t.Fatalf("Esc while waiting should return to the provider list, got %#v", m.providerPanel)
	}
	connector.mu.Lock()
	ctx := connector.oauthCtx
	connector.mu.Unlock()
	if ctx.Err() == nil {
		t.Fatal("Esc must cancel the login context")
	}
	assertContains(t, connectView(t, m), "Login com a conta cancelado.")
	if m.providerName != "qg" {
		t.Fatalf("cancelled login changed the provider to %q", m.providerName)
	}
}

func TestConnectWithoutViableOAuthFallsBackToAPIKey(t *testing.T) {
	reason := "A Anthropic bloqueia o uso da assinatura fora dos apps dela."
	t.Run("catalog reason", func(t *testing.T) {
		connector := &fakeConnector{options: []providerconnect.Option{{CatalogID: "anthropic", Name: "Anthropic", APIKey: true, OAuthUnavailable: reason}}}
		m, _ := newConnectTestModel(t, connector)
		m, _ = connectSubmit(t, m, "/login")
		m, _ = connectUpdate(t, m, testKey(tea.KeyEnter))
		if m.providerPanel.step != providerStepKey {
			t.Fatalf("provider without OAuth should ask for the key, got step %v", m.providerPanel.step)
		}
		want := "Login com a conta indisponível para Anthropic: " + reason + " Usando chave de API."
		if m.providerPanel.fallback != want {
			t.Fatalf("fallback = %q, want %q", m.providerPanel.fallback, want)
		}
		assertContains(t, flatConnectView(t, m), want)
		assertContains(t, connectView(t, m), "chave de API >")
		if len(connector.oauthReqs) != 0 {
			t.Fatal("no OAuth login may start for a provider without viable OAuth")
		}
	})
	t.Run("connector refusal", func(t *testing.T) {
		connector := &fakeConnector{
			options:  []providerconnect.Option{{CatalogID: "google", Name: "Google Gemini", OAuth: true, APIKey: true}},
			oauthErr: providerconnect.ErrOAuthUnavailable,
		}
		m, _ := newConnectTestModel(t, connector)
		m, _ = connectSubmit(t, m, "/connect google")
		if m.providerPanel.step != providerStepMethod {
			t.Fatalf("provider with OAuth and API key should ask the method, got step %v", m.providerPanel.step)
		}
		m, _ = connectUpdate(t, m, testKey(tea.KeyEnter))
		m, _ = connectUpdate(t, m, testKey(tea.KeyDown))
		m, cmd := connectUpdate(t, m, testKey(tea.KeyEnter))
		m, _ = connectUpdate(t, m, execCmd(cmd))
		if m.providerPanel == nil || m.providerPanel.step != providerStepKey {
			t.Fatalf("refused OAuth should fall back to the key prompt, got %#v", m.providerPanel)
		}
		assertContains(t, m.providerPanel.fallback, "Login com a conta indisponível para Google Gemini")
		assertContains(t, m.providerPanel.fallback, "Usando chave de API.")
	})
}

func TestConnectAPIKeyIsMaskedAndSwitchesActiveProvider(t *testing.T) {
	const secret = "sk-test-secret-123"
	connector := &fakeConnector{options: []providerconnect.Option{{CatalogID: "openai", Name: "OpenAI", APIKey: true}}}
	m, recorder := newConnectTestModel(t, connector)
	m.savedProviders = []config.ProviderProfile{{Name: "env-qg", CatalogID: "qg", Model: "muse-spark-1.3-contributor", APIKeyEnv: "QG_API_KEY"}}
	m, _ = connectSubmit(t, m, "/connect openai")
	if m.providerPanel == nil || m.providerPanel.step != providerStepKey {
		t.Fatalf("API-key provider should open the key prompt, got %#v", m.providerPanel)
	}
	m = typeRunes(t, m, secret[:8])
	m, _ = connectUpdate(t, m, tea.PasteMsg{Content: secret[8:] + "\n"})
	view := connectView(t, m)
	assertNotContains(t, view, secret)
	assertNotContains(t, view, "secret")
	assertContains(t, view, strings.Repeat("*", len(secret)))

	m, cmd := connectUpdate(t, m, testKey(tea.KeyEnter))
	if cmd == nil || m.providerPanel.step != providerStepKeyWait {
		t.Fatal("Enter on the key prompt should start the connection")
	}
	m, _ = connectUpdate(t, m, execCmd(cmd))
	if m.providerPanel != nil {
		t.Fatal("a successful connection should close the panel")
	}
	request := connector.apiKeyReqs[0]
	if request.Key != secret || request.CatalogID != "openai" || !request.Activate {
		t.Fatalf("API key request = CatalogID %q Activate %v, key match %v", request.CatalogID, request.Activate, request.Key == secret)
	}
	if m.providerName != "openai" || m.modelName != "gpt-4.1" {
		t.Fatalf("active provider = %s/%s, want openai/gpt-4.1", m.providerName, m.modelName)
	}
	if built := recorder.lastBuilt(t); built.Name != "openai" {
		t.Fatalf("provider built from %q, want openai", built.Name)
	}
	if _, ok := m.savedProviderByName("openai"); !ok {
		t.Fatal("saved providers were not refreshed from the connector")
	}
	if _, ok := m.savedProviderByName("env-qg"); !ok {
		t.Fatal("a provider the connector does not manage must stay available after the refresh")
	}
	text := transcriptText(m.transcript)
	assertContains(t, text, "Provedor conectado: OpenAI · chave de API · modelo gpt-4.1")
	assertNotContains(t, text, secret)
}

func TestConnectCustomProviderAsksBaseURLFirst(t *testing.T) {
	connector := &fakeConnector{options: []providerconnect.Option{{CatalogID: "custom", Name: "Outro endpoint compatível com OpenAI", APIKey: true, CustomBaseURL: true}}}
	m, _ := newConnectTestModel(t, connector)
	m, _ = connectSubmit(t, m, "/connect")
	m, _ = connectUpdate(t, m, testKey(tea.KeyEnter))
	if m.providerPanel.step != providerStepBaseURL {
		t.Fatalf("custom provider should ask the base URL first, got step %v", m.providerPanel.step)
	}
	assertContains(t, connectView(t, m), "URL base >")

	m = typeRunes(t, m, "ftp://llm.example.test")
	m, cmd := connectUpdate(t, m, testKey(tea.KeyEnter))
	if cmd != nil || m.providerPanel.step != providerStepBaseURL || m.providerPanel.err == "" {
		t.Fatalf("invalid base URL must stay on the step with an error, got step %v err %q", m.providerPanel.step, m.providerPanel.err)
	}

	m, _ = connectUpdate(t, m, testKeyCtrl('u'))
	m = typeRunes(t, m, "https://llm.example.test/v1")
	m, _ = connectUpdate(t, m, testKey(tea.KeyEnter))
	if m.providerPanel.step != providerStepKey {
		t.Fatalf("valid base URL should continue to the key, got step %v", m.providerPanel.step)
	}
	m = typeRunes(t, m, "custom-key")
	m, cmd = connectUpdate(t, m, testKey(tea.KeyEnter))
	m, _ = connectUpdate(t, m, execCmd(cmd))
	if got := connector.apiKeyReqs[0].BaseURL; got != "https://llm.example.test/v1" {
		t.Fatalf("API key request base URL = %q", got)
	}
	if m.providerName != "custom" {
		t.Fatalf("active provider = %q, want custom", m.providerName)
	}
}

func providerPanelTestConnector() *fakeConnector {
	return &fakeConnector{
		statuses: []providerconnect.ProviderStatus{
			{Name: "chatgpt", CatalogID: "chatgpt", Label: "ChatGPT", Method: providerconnect.MethodOAuth, State: providerconnect.StateConnected, Model: "gpt-5.5"},
			{Name: "openrouter", CatalogID: "openrouter", Label: "OpenRouter", Method: providerconnect.MethodAPIKey, State: providerconnect.StateExpired, Model: "openai/gpt-4.1"},
		},
		profiles: []config.ProviderProfile{{Name: "chatgpt", CatalogID: "chatgpt", AuthMethod: config.AuthMethodOAuth, Model: "gpt-5.5"}},
	}
}

func openProvidersPanel(t *testing.T, m model) model {
	t.Helper()
	m, cmd := connectSubmit(t, m, "/providers")
	if m.providerPanel == nil || cmd == nil {
		t.Fatal("/providers should open the panel and load the provider status")
	}
	m, _ = connectUpdate(t, m, execCmd(cmd))
	return m
}

func TestProvidersPanelListsStatusesAndDisconnectsAfterConfirm(t *testing.T) {
	connector := providerPanelTestConnector()
	m, _ := newConnectTestModel(t, connector)
	m = openProvidersPanel(t, m)
	view := connectView(t, m)
	for _, want := range []string{"Provedores", "ChatGPT", "conta (OAuth)", "conectado", "gpt-5.5", "OpenRouter", "chave de API", "expirado"} {
		assertContains(t, view, want)
	}

	m, _ = connectUpdate(t, m, testKey(tea.KeyDown))
	m, _ = connectUpdate(t, m, testKeyText("d"))
	assertContains(t, connectView(t, m), "Desconectar OpenRouter?")
	m, _ = connectUpdate(t, m, testKey(tea.KeyEsc))
	if m.providerPanel == nil || m.providerPanel.confirming || len(connector.disconnected) != 0 {
		t.Fatal("Esc on the confirmation must keep the provider connected")
	}

	m, _ = connectUpdate(t, m, testKeyText("d"))
	m, cmd := connectUpdate(t, m, testKey(tea.KeyEnter))
	if cmd == nil {
		t.Fatal("confirming should start the disconnect")
	}
	m, _ = connectUpdate(t, m, execCmd(cmd))
	if len(connector.disconnected) != 1 || connector.disconnected[0] != "openrouter" {
		t.Fatalf("disconnected %#v, want openrouter", connector.disconnected)
	}
	view = connectView(t, m)
	assertContains(t, view, "OpenRouter desconectado.")
	if len(m.providerPanel.rows) != 1 {
		t.Fatalf("rows after disconnect = %#v", m.providerPanel.rows)
	}
	if m.providerName != "qg" {
		t.Fatalf("disconnecting another provider changed the session to %q", m.providerName)
	}
}

func TestProvidersPanelDisconnectingActiveProviderKeepsSessionAndWarns(t *testing.T) {
	connector := providerPanelTestConnector()
	m, _ := newConnectTestModel(t, connector)
	m.providerName = "chatgpt"
	m.modelName = "gpt-5.5"
	m.providerProfile = config.ProviderProfile{Name: "chatgpt", CatalogID: "chatgpt", AuthMethod: config.AuthMethodOAuth, Model: "gpt-5.5"}
	m = openProvidersPanel(t, m)
	assertContains(t, connectView(t, m), "● ativo")

	m, _ = connectUpdate(t, m, testKeyText("d"))
	m, cmd := connectUpdate(t, m, testKey(tea.KeyEnter))
	m, _ = connectUpdate(t, m, execCmd(cmd))
	if m.providerName != "chatgpt" || m.modelName != "gpt-5.5" {
		t.Fatalf("session should keep running on the disconnected provider, got %s/%s", m.providerName, m.modelName)
	}
	assertContains(t, transcriptText(m.transcript), "escolha outro modelo em /model")
	if !m.activeProviderDisconnected {
		t.Fatal("the active provider should be marked as disconnected")
	}
	for _, profile := range m.savedProviders {
		if profile.Name == "chatgpt" {
			t.Fatalf("disconnected provider still saved: %#v", profile)
		}
	}
	for _, source := range m.modelPickerProviders() {
		if source.profile.Name == "chatgpt" {
			t.Fatalf("model picker still lists the disconnected provider: %#v", source)
		}
	}
}

func TestProvidersPanelEnterSwitchesToConnectedProvider(t *testing.T) {
	connector := providerPanelTestConnector()
	m, recorder := newConnectTestModel(t, connector)
	m = openProvidersPanel(t, m)
	m, _ = connectUpdate(t, m, testKey(tea.KeyEnter))
	if m.providerPanel != nil {
		t.Fatal("Enter on a connected provider should switch and close the panel")
	}
	if m.providerName != "chatgpt" || m.modelName != "gpt-5.5" {
		t.Fatalf("active provider = %s/%s, want chatgpt/gpt-5.5", m.providerName, m.modelName)
	}
	if built := recorder.lastBuilt(t); built.Name != "chatgpt" {
		t.Fatalf("provider built from %q, want chatgpt", built.Name)
	}

	m = openProvidersPanel(t, m)
	m, _ = connectUpdate(t, m, testKey(tea.KeyDown))
	m, _ = connectUpdate(t, m, testKey(tea.KeyEnter))
	if m.providerName != "chatgpt" || m.providerPanel == nil {
		t.Fatal("an expired provider must not become active")
	}
	assertContains(t, connectView(t, m), "OpenRouter está expirado")
}

func multiProfilePickerModel(t *testing.T) (model, *connectRecorder) {
	t.Helper()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(key, t.TempDir())
	}
	recorder := &connectRecorder{}
	m := newModel(context.Background(), Options{
		ProviderName:    "openrouter",
		ModelName:       "openai/gpt-4.1",
		ProviderProfile: config.ProviderProfile{Name: "openrouter", CatalogID: "openrouter", Model: "openai/gpt-4.1", APIKey: "fixture"},
		SavedProviders: []config.ProviderProfile{
			{Name: "openrouter", CatalogID: "openrouter", Model: "openai/gpt-4.1", APIKeyStored: true},
			{Name: "chatgpt", CatalogID: "chatgpt", AuthMethod: config.AuthMethodOAuth, Model: "gpt-5.5"},
			{Name: "work", CatalogID: "custom", BaseURL: "https://llm.work.test/v1", Model: "coder", APIKey: "fixture"},
			{Name: "home", CatalogID: "custom", BaseURL: "https://llm.home.test/v1", Model: "coder", APIKey: "fixture"},
		},
		NewProvider: func(profile config.ProviderProfile) (qgruntime.Provider, error) {
			recorder.mu.Lock()
			defer recorder.mu.Unlock()
			recorder.built = append(recorder.built, profile)
			return &fakeProvider{}, nil
		},
	})
	m.modelPickerLiveByProvider = map[string][]providermodeldiscovery.Model{
		"openrouter": {{ID: "openai/gpt-4.1"}, {ID: "anthropic/claude-sonnet-4.5"}},
		"chatgpt":    {{ID: "gpt-5.5"}, {ID: "gpt-6-sol"}, {ID: "codex-mini-test"}},
		"work":       {{ID: "coder"}, {ID: "work-fast"}},
		"home":       {{ID: "coder"}},
	}
	return m, recorder
}

func pickerItemIndex(items []pickerItem, owner string, value string) int {
	for index, item := range items {
		if item.OwnerProvider == owner && item.Value == value {
			return index
		}
	}
	return -1
}

func TestModelPickerUnifiesConnectedProfilesAndSwitchesProvider(t *testing.T) {
	m, recorder := multiProfilePickerModel(t)
	m.picker = m.newModelPicker()
	if m.picker == nil {
		t.Fatal("expected a model picker")
	}
	groups := map[string]string{}
	for _, want := range []struct{ owner, value string }{
		{"openrouter", "anthropic/claude-sonnet-4.5"},
		{"chatgpt", "gpt-6-sol"},
		{"work", "coder"},
		{"work", "work-fast"},
		{"home", "coder"},
	} {
		index := pickerItemIndex(m.picker.items, want.owner, want.value)
		if index < 0 {
			t.Fatalf("picker misses %s/%s: %#v", want.owner, want.value, m.picker.items)
		}
		groups[want.owner] = m.picker.items[index].Group
	}
	if groups["work"] == groups["home"] {
		t.Fatalf("two custom endpoints collapsed into group %q", groups["work"])
	}
	if pickerItemIndex(m.picker.items, "home", "work-fast") >= 0 {
		t.Fatal("a profile listed another endpoint's models")
	}

	m.picker.selected = pickerItemIndex(m.picker.items, "chatgpt", "gpt-6-sol")
	updated, _ := m.choosePicker()
	m = updated.(model)
	if m.providerName != "chatgpt" || m.modelName != "gpt-6-sol" {
		t.Fatalf("active provider = %s/%s, want chatgpt/gpt-6-sol", m.providerName, m.modelName)
	}
	built := recorder.lastBuilt(t)
	if built.Name != "chatgpt" || built.Model != "gpt-6-sol" || !built.UsesOAuth() || built.APIKey != "" {
		t.Fatalf("provider built from %#v, want the keyless chatgpt OAuth profile on gpt-6-sol", built)
	}
}

func TestModelSwitchKeepsCustomEndpointCredentialsOnTheEndpoint(t *testing.T) {
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(key, t.TempDir())
	}
	const envSecret = "groq-env-secret"
	t.Setenv("GROQ_API_KEY", envSecret)
	recorder := &connectRecorder{}
	m := newModel(context.Background(), Options{
		ProviderName:    "groq",
		ModelName:       "proxy-model",
		ProviderProfile: config.ProviderProfile{Name: "groq", CatalogID: "custom", ProviderKind: config.ProviderKindOpenAICompatible, BaseURL: "https://proxy.example/v1", Model: "proxy-model", APIKeyStored: true},
		NewProvider: func(profile config.ProviderProfile) (qgruntime.Provider, error) {
			recorder.mu.Lock()
			defer recorder.mu.Unlock()
			recorder.built = append(recorder.built, profile)
			return &fakeProvider{}, nil
		},
	})
	m.modelPickerLiveByProvider = map[string][]providermodeldiscovery.Model{"groq": {{ID: "proxy-model"}, {ID: "proxy-other"}}}
	assertEndpointIdentity := func(path string) {
		t.Helper()
		built := recorder.lastBuilt(t)
		if built.BaseURL != "https://proxy.example/v1" || built.CatalogID != "custom" || built.APIKeyEnv != "" || built.APIKey == envSecret {
			t.Fatalf("%s rebuilt the custom endpoint as catalog %q env %q base %q (env key leaked: %v)", path, built.CatalogID, built.APIKeyEnv, built.BaseURL, built.APIKey == envSecret)
		}
	}

	m, _ = connectSubmit(t, m, "/model proxy-other")
	if m.modelName != "proxy-other" {
		t.Fatalf("/model on the custom endpoint = %q, want proxy-other", m.modelName)
	}
	assertEndpointIdentity("/model")

	m.picker = m.newModelPicker()
	m.picker.selected = pickerItemIndex(m.picker.items, "groq", "proxy-model")
	if m.picker.selected < 0 {
		t.Fatalf("picker misses the custom endpoint model: %#v", m.picker.items)
	}
	updated, _ := m.choosePicker()
	m = updated.(model)
	if m.modelName != "proxy-model" {
		t.Fatalf("picker switch on the custom endpoint = %q, want proxy-model", m.modelName)
	}
	assertEndpointIdentity("picker")
}

func TestNormalizeProfileForProviderKeepsForeignEndpointCredentials(t *testing.T) {
	t.Setenv("GROQ_API_KEY", "groq-env-secret")
	groq := providercatalog.Descriptor{ID: "groq", Name: "Groq", Transport: providercatalog.TransportOpenAICompatible, DefaultBaseURL: "https://api.groq.com/openai/v1", AuthEnvVars: []string{"GROQ_API_KEY"}}
	for _, catalogID := range []string{"custom", "groq"} {
		m := model{providerProfile: config.ProviderProfile{Name: "groq", CatalogID: catalogID, BaseURL: "https://proxy.example/v1"}}
		got := m.normalizeProfileForProvider(groq)
		if got.CatalogID != catalogID || got.APIKeyEnv != "" || got.APIKey != "" || got.BaseURL != "https://proxy.example/v1" {
			t.Fatalf("catalog %q on a foreign endpoint normalized to catalog %q env %q base %q (key set: %v)", catalogID, got.CatalogID, got.APIKeyEnv, got.BaseURL, got.APIKey != "")
		}
	}
}

func TestModelCommandSwitchesByProfilePrefix(t *testing.T) {
	m, recorder := multiProfilePickerModel(t)
	m, _ = connectSubmit(t, m, "/model chatgpt/gpt-6-sol")
	if m.providerName != "chatgpt" || m.modelName != "gpt-6-sol" {
		t.Fatalf("active provider = %s/%s, want chatgpt/gpt-6-sol", m.providerName, m.modelName)
	}
	if built := recorder.lastBuilt(t); built.Name != "chatgpt" {
		t.Fatalf("provider built from %q, want chatgpt", built.Name)
	}

	m, _ = connectSubmit(t, m, "/model work/missing-model")
	if m.providerName != "chatgpt" {
		t.Fatalf("unknown model switched the provider to %q", m.providerName)
	}
	assertContains(t, transcriptText(m.transcript), "modelo desconhecido para work")

	m, _ = connectSubmit(t, m, "/model chatgpt/codex-mini-test")
	if m.providerName != "chatgpt" || m.modelName != "codex-mini-test" {
		t.Fatalf("same-profile prefix switch = %s/%s, want chatgpt/codex-mini-test", m.providerName, m.modelName)
	}
}
