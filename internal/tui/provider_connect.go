package tui

import (
	"context"
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providerconnect"
	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
)

type providerPanelStep int

const (
	providerStepManage providerPanelStep = iota
	providerStepChoose
	providerStepMethod
	providerStepRisk
	providerStepBaseURL
	providerStepKey
	providerStepModel
	providerStepOAuthWait
	providerStepKeyWait
)

type providerPanelState struct {
	step       providerPanelStep
	fromManage bool
	seq        int
	cancel     context.CancelFunc

	options     []providerconnect.Option
	query       string
	choice      int
	option      providerconnect.Option
	methodIndex int
	riskIndex   int
	fallback    string
	baseURL     string
	key         string
	modelID     string
	authURL     string
	browserErr  bool
	err         string

	rows       []providerconnect.ProviderStatus
	rowIndex   int
	loading    bool
	busy       bool
	confirming bool
	status     string
}

type providerSnapshot struct {
	profiles    []config.ProviderProfile
	statuses    []providerconnect.ProviderStatus
	profilesErr error
	statusErr   error
}

type providerSnapshotMsg struct {
	seq      int
	text     bool
	snapshot providerSnapshot
}

type providerOAuthEvent struct {
	url        string
	browserErr error
}

type providerOAuthURLMsg struct {
	seq    int
	event  providerOAuthEvent
	events <-chan providerOAuthEvent
	done   <-chan providerConnectDoneMsg
}

type providerConnectDoneMsg struct {
	seq      int
	method   providerconnect.Method
	result   providerconnect.Result
	err      error
	snapshot providerSnapshot
}

type providerDisconnectDoneMsg struct {
	seq      int
	status   providerconnect.ProviderStatus
	err      error
	snapshot providerSnapshot
}

func loadProviderSnapshot(connector providerconnect.Connector) providerSnapshot {
	profiles, profilesErr := connector.Profiles()
	statuses, statusErr := connector.Status()
	return providerSnapshot{profiles: profiles, statuses: statuses, profilesErr: profilesErr, statusErr: statusErr}
}

func providerKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func mergeSavedProviders(previous []config.ProviderProfile, snapshot providerSnapshot) []config.ProviderProfile {
	states := map[string]providerconnect.State{}
	if snapshot.statusErr == nil {
		for _, status := range snapshot.statuses {
			states[providerKey(status.Name)] = status.State
		}
	}
	connected := map[string]config.ProviderProfile{}
	order := []string{}
	for _, profile := range snapshot.profiles {
		key := providerKey(profile.Name)
		if state, ok := states[key]; key == "" || (ok && state != providerconnect.StateConnected) {
			continue
		}
		if _, seen := connected[key]; !seen {
			order = append(order, key)
		}
		connected[key] = profile
	}
	merged := make([]config.ProviderProfile, 0, len(previous)+len(order))
	placed := map[string]bool{}
	for _, profile := range previous {
		key := providerKey(profile.Name)
		if current, ok := connected[key]; ok {
			if !placed[key] {
				merged = append(merged, current)
				placed[key] = true
			}
			continue
		}
		if _, known := states[key]; known {
			continue
		}
		merged = append(merged, profile)
	}
	for _, key := range order {
		if !placed[key] {
			merged = append(merged, connected[key])
		}
	}
	return merged
}

func removeSavedProvider(saved []config.ProviderProfile, name string) []config.ProviderProfile {
	kept := make([]config.ProviderProfile, 0, len(saved))
	for _, profile := range saved {
		if strings.EqualFold(strings.TrimSpace(profile.Name), strings.TrimSpace(name)) {
			continue
		}
		kept = append(kept, profile)
	}
	return kept
}

func (m model) applyProviderSnapshot(snapshot providerSnapshot) model {
	if snapshot.profilesErr == nil {
		m.savedProviders = mergeSavedProviders(m.savedProviders, snapshot)
	}
	return m
}

func (state *providerPanelState) setRows(snapshot providerSnapshot) {
	if snapshot.statusErr != nil {
		state.status = "Não foi possível carregar os provedores: " + redaction.RedactString(snapshot.statusErr.Error(), redaction.Options{})
		return
	}
	state.rows = snapshot.statuses
	state.rowIndex = clampInt(state.rowIndex, 0, maxInt(0, len(state.rows)-1))
}

func (state *providerPanelState) currentRow() (providerconnect.ProviderStatus, bool) {
	if len(state.rows) == 0 {
		return providerconnect.ProviderStatus{}, false
	}
	state.rowIndex = clampInt(state.rowIndex, 0, len(state.rows)-1)
	return state.rows[state.rowIndex], true
}

func providerOptionNames(option providerconnect.Option) []string {
	names := []string{option.Name, option.CatalogID}
	if descriptor, ok := providercatalog.Get(option.CatalogID); ok {
		names = append(names, descriptor.Aliases...)
	}
	return names
}

func (state *providerPanelState) filteredOptions() []providerconnect.Option {
	query := strings.ToLower(strings.TrimSpace(state.query))
	if query == "" {
		return state.options
	}
	filtered := make([]providerconnect.Option, 0, len(state.options))
	for _, option := range state.options {
		if strings.Contains(strings.ToLower(strings.Join(providerOptionNames(option), " ")), query) {
			filtered = append(filtered, option)
		}
	}
	return filtered
}

func (state *providerPanelState) inputField() *string {
	switch state.step {
	case providerStepBaseURL:
		return &state.baseURL
	case providerStepModel:
		return &state.modelID
	default:
		return &state.key
	}
}

func (state *providerPanelState) entryStep() providerPanelStep {
	if state.option.OAuth && state.option.APIKey {
		return providerStepMethod
	}
	return providerStepChoose
}

func (state *providerPanelState) keyFlowStep() providerPanelStep {
	switch {
	case state.option.APIKey:
		return providerStepKey
	case state.option.CustomBaseURL:
		return providerStepBaseURL
	default:
		return state.entryStep()
	}
}

func providerOptionByID(options []providerconnect.Option, query string) (providerconnect.Option, bool) {
	wanted := providercatalog.NormalizeID(query)
	if wanted == "" {
		return providerconnect.Option{}, false
	}
	for _, option := range options {
		for _, name := range providerOptionNames(option) {
			if providercatalog.NormalizeID(name) == wanted {
				return option, true
			}
		}
	}
	return providerconnect.Option{}, false
}

func providerOAuthFallbackText(name string, reason string) string {
	return "Login com a conta indisponível para " + name + ": " + strings.TrimRight(strings.TrimSpace(reason), ".") + ". Usando chave de API."
}

func providerMethodLabel(method providerconnect.Method) string {
	switch method {
	case providerconnect.MethodOAuth:
		return "conta (OAuth)"
	case providerconnect.MethodAPIKey:
		return "chave de API"
	default:
		return string(method)
	}
}

func providerStateLabel(state providerconnect.State) string {
	switch state {
	case providerconnect.StateConnected:
		return "conectado"
	case providerconnect.StateExpired:
		return "expirado"
	case providerconnect.StateMissing:
		return "desconectado"
	case providerconnect.StateBindingError:
		return "erro"
	default:
		return string(state)
	}
}

func providerStatusLabel(status providerconnect.ProviderStatus) string {
	if name := strings.TrimSpace(status.Name); name != "" && !strings.EqualFold(name, status.CatalogID) {
		return name
	}
	return firstNonEmptyString(status.Label, status.Name)
}

func providerConnectErrorText(err error, secrets ...string) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "O tempo para concluir a conexão acabou. Tente de novo."
	case errors.Is(err, context.Canceled):
		return "Conexão cancelada."
	}
	return redaction.RedactString(err.Error(), redaction.Options{ExtraSecretValues: secrets})
}

func (m model) providerContext() context.Context {
	if m.ctx != nil {
		return m.ctx
	}
	return context.Background()
}

func (m model) openProviderManager() (model, tea.Cmd) {
	m.providerPanelSeq++
	m.providerPanel = &providerPanelState{step: providerStepManage, seq: m.providerPanelSeq, loading: true}
	m.clearSuggestions()
	return m, m.providerSnapshotCmd(m.providerPanelSeq, false)
}

func (m model) providerSnapshotCmd(seq int, text bool) tea.Cmd {
	connector := m.connector
	return func() tea.Msg {
		return providerSnapshotMsg{seq: seq, text: text, snapshot: loadProviderSnapshot(connector)}
	}
}

func (m model) providerStatusTextCmd() tea.Cmd {
	return m.providerSnapshotCmd(0, true)
}

func (m model) applyProviderSnapshotMsg(msg providerSnapshotMsg) (tea.Model, tea.Cmd) {
	if msg.text {
		return m.appendSystemNotice(m.providerStatusText(msg.snapshot)), nil
	}
	state := m.providerPanel
	if state == nil || state.seq != msg.seq {
		return m, nil
	}
	m = m.applyProviderSnapshot(msg.snapshot)
	state.loading = false
	state.setRows(msg.snapshot)
	return m, nil
}

func (m model) providerStatusText(snapshot providerSnapshot) string {
	lines := []string{"Provedores"}
	switch {
	case snapshot.statusErr != nil:
		lines = append(lines, "Não foi possível carregar os provedores: "+redaction.RedactString(snapshot.statusErr.Error(), redaction.Options{}))
	case len(snapshot.statuses) == 0:
		lines = append(lines, "Nenhum provedor conectado. Use /connect para conectar.")
	default:
		for _, status := range snapshot.statuses {
			line := "• " + providerStatusLabel(status) + " — " + providerMethodLabel(status.Method) + " · " + providerStateLabel(status.State)
			if model := strings.TrimSpace(status.Model); model != "" {
				line += " · " + model
			}
			if m.isActiveProfileName(status.Name) && !m.activeProviderDisconnected {
				line += " · ativo"
			}
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func (m model) openProviderConnect(args string) (model, tea.Cmd) {
	m.providerPanelSeq++
	state := &providerPanelState{step: providerStepChoose, seq: m.providerPanelSeq, options: m.connector.Options()}
	m.providerPanel = state
	m.clearSuggestions()
	query := strings.TrimSpace(args)
	if query == "" {
		return m, nil
	}
	if option, ok := providerOptionByID(state.options, query); ok {
		return m.chooseProviderOption(option)
	}
	state.query = query
	return m, nil
}

func (m model) startProviderConnectFromManage() (model, tea.Cmd) {
	state := m.providerPanel
	state.fromManage = true
	state.step = providerStepChoose
	state.options = m.connector.Options()
	state.query = ""
	state.choice = 0
	state.err = ""
	state.status = ""
	state.confirming = false
	return m, nil
}

func (m model) leaveProviderConnect() (model, tea.Cmd) {
	state := m.providerPanel
	if !state.fromManage {
		return m.closeProviderPanel(), nil
	}
	state.step = providerStepManage
	state.err = ""
	state.key = ""
	if !state.loading {
		return m, nil
	}
	return m, m.providerSnapshotCmd(state.seq, false)
}

func (m model) closeProviderPanel() model {
	if state := m.providerPanel; state != nil {
		if state.cancel != nil {
			state.cancel()
			state.cancel = nil
		}
		state.key = ""
	}
	m.providerPanel = nil
	m.providerPanelSeq++
	return m
}

func (m model) chooseProviderOption(option providerconnect.Option) (model, tea.Cmd) {
	state := m.providerPanel
	state.option = option
	state.err = ""
	state.fallback = ""
	state.baseURL = ""
	state.key = ""
	state.modelID = ""
	state.authURL = ""
	state.browserErr = false
	state.methodIndex = 0
	state.riskIndex = 0
	switch {
	case option.OAuth && option.APIKey:
		state.step = providerStepMethod
		return m, nil
	case option.OAuth:
		state.step = providerStepRisk
		return m, nil
	}
	if reason := strings.TrimSpace(option.OAuthUnavailable); reason != "" {
		state.fallback = providerOAuthFallbackText(option.Name, reason)
	}
	return m.beginProviderKeyFlow()
}

func (m model) beginProviderKeyFlow() (model, tea.Cmd) {
	state := m.providerPanel
	switch {
	case state.option.CustomBaseURL:
		state.step = providerStepBaseURL
	case state.option.APIKey:
		state.step = providerStepKey
	default:
		return m.submitProviderAPIKey()
	}
	return m, nil
}

func (m model) startProviderOAuth() (model, tea.Cmd) {
	state := m.providerPanel
	m.providerPanelSeq++
	seq := m.providerPanelSeq
	ctx, cancel := context.WithCancel(m.providerContext())
	state.seq = seq
	state.cancel = cancel
	state.step = providerStepOAuthWait
	state.authURL = ""
	state.browserErr = false
	state.err = ""
	connector := m.connector
	openBrowser := m.openBrowser
	events := make(chan providerOAuthEvent, 2)
	done := make(chan providerConnectDoneMsg, 1)
	send := func(event providerOAuthEvent) {
		select {
		case events <- event:
		default:
		}
	}
	request := providerconnect.OAuthRequest{
		CatalogID:  state.option.CatalogID,
		AcceptRisk: true,
		Activate:   true,
		Open: func(authURL string) error {
			send(providerOAuthEvent{url: authURL})
			if openBrowser != nil {
				if err := openBrowser(ctx, authURL); err != nil {
					send(providerOAuthEvent{url: authURL, browserErr: err})
				}
			}
			return nil
		},
	}
	return m, func() tea.Msg {
		go func() {
			result, err := connector.ConnectOAuth(ctx, request)
			msg := providerConnectDoneMsg{seq: seq, method: providerconnect.MethodOAuth, result: result, err: err}
			if err == nil {
				msg.snapshot = loadProviderSnapshot(connector)
			}
			done <- msg
		}()
		return waitProviderOAuthEvent(seq, events, done)()
	}
}

func waitProviderOAuthEvent(seq int, events <-chan providerOAuthEvent, done <-chan providerConnectDoneMsg) tea.Cmd {
	return func() tea.Msg {
		select {
		case event := <-events:
			return providerOAuthURLMsg{seq: seq, event: event, events: events, done: done}
		default:
		}
		select {
		case event := <-events:
			return providerOAuthURLMsg{seq: seq, event: event, events: events, done: done}
		case msg := <-done:
			return msg
		}
	}
}

func (m model) applyProviderOAuthURL(msg providerOAuthURLMsg) (tea.Model, tea.Cmd) {
	state := m.providerPanel
	if state == nil || state.seq != msg.seq || state.step != providerStepOAuthWait {
		return m, nil
	}
	if url := strings.TrimSpace(msg.event.url); url != "" {
		state.authURL = url
	}
	if msg.event.browserErr != nil {
		state.browserErr = true
	}
	return m, waitProviderOAuthEvent(msg.seq, msg.events, msg.done)
}

func (m model) submitProviderAPIKey() (model, tea.Cmd) {
	state := m.providerPanel
	key := strings.TrimSpace(state.key)
	if state.option.APIKey && key == "" {
		state.step = providerStepKey
		state.err = "Cole a chave de API para continuar."
		return m, nil
	}
	m.providerPanelSeq++
	seq := m.providerPanelSeq
	ctx, cancel := context.WithCancel(m.providerContext())
	state.seq = seq
	state.cancel = cancel
	state.step = providerStepKeyWait
	state.err = ""
	request := providerconnect.APIKeyRequest{
		CatalogID: state.option.CatalogID,
		BaseURL:   strings.TrimSpace(state.baseURL),
		Key:       key,
		Model:     strings.TrimSpace(state.modelID),
		Activate:  true,
	}
	connector := m.connector
	return m, func() tea.Msg {
		result, err := connector.ConnectAPIKey(ctx, request)
		msg := providerConnectDoneMsg{seq: seq, method: providerconnect.MethodAPIKey, result: result, err: err}
		if err == nil {
			msg.snapshot = loadProviderSnapshot(connector)
		}
		return msg
	}
}

func (m model) cancelProviderConnect(text string) model {
	state := m.providerPanel
	if state.cancel != nil {
		state.cancel()
		state.cancel = nil
	}
	m.providerPanelSeq++
	state.seq = m.providerPanelSeq
	state.authURL = ""
	state.browserErr = false
	if state.step == providerStepOAuthWait {
		state.step = state.entryStep()
	} else {
		state.step = state.keyFlowStep()
	}
	state.err = text
	return m
}

func (m model) applyProviderConnectDone(msg providerConnectDoneMsg) (tea.Model, tea.Cmd) {
	if msg.err == nil {
		m = m.applyProviderSnapshot(msg.snapshot)
	}
	state := m.providerPanel
	if state == nil || state.seq != msg.seq {
		return m, nil
	}
	if state.cancel != nil {
		state.cancel()
		state.cancel = nil
	}
	if msg.err != nil {
		return m.failProviderConnect(msg.method, msg.err)
	}
	label := state.option.Name
	m = m.closeProviderPanel()
	return m.activateConnectedProvider(msg.result, label)
}

func (m model) failProviderConnect(method providerconnect.Method, err error) (tea.Model, tea.Cmd) {
	state := m.providerPanel
	text := providerConnectErrorText(err, state.key)
	var baseURLErr *providerconnect.BaseURLError
	switch {
	case errors.Is(err, providerconnect.ErrOAuthUnavailable):
		if !state.option.APIKey && !state.option.CustomBaseURL {
			state.step = providerStepChoose
			state.err = text
			return m, nil
		}
		state.fallback = providerOAuthFallbackText(state.option.Name, firstNonEmptyString(state.option.OAuthUnavailable, err.Error()))
		state.err = ""
		return m.beginProviderKeyFlow()
	case method == providerconnect.MethodOAuth:
		state.step = state.entryStep()
	case errors.Is(err, providerconnect.ErrBaseURLRequired) || errors.As(err, &baseURLErr):
		state.step = providerStepBaseURL
	case errors.Is(err, providerconnect.ErrModelRequired):
		state.step = providerStepModel
	default:
		state.step = state.keyFlowStep()
		state.key = ""
	}
	state.err = text
	return m, nil
}

func (m model) activateConnectedProvider(result providerconnect.Result, label string) (tea.Model, tea.Cmd) {
	label = firstNonEmptyString(label, result.Name)
	connected := "Provedor conectado: " + label + " · " + providerMethodLabel(result.Method)
	if m.pending {
		return m.appendSystemNotice(connected + ". Troque para ele em /model quando a execução terminar."), nil
	}
	next, text, switched, _ := m.switchSavedProviderScope(result.Name, result.Model, false)
	if !switched {
		return next.appendSystemNotice(connected + ", mas não foi possível ativá-lo: " + strings.TrimPrefix(text, "Modelo\n")), nil
	}
	next = next.appendSystemNotice(connected + " · modelo " + next.modelName + ". Troque de modelo ou provedor quando quiser em /model.")
	return next, next.activeProviderDiscoveryCmd()
}

func (m model) useProviderRow() (model, tea.Cmd) {
	state := m.providerPanel
	row, ok := state.currentRow()
	if !ok {
		return m, nil
	}
	label := providerStatusLabel(row)
	if row.State != providerconnect.StateConnected {
		state.status = label + " está " + providerStateLabel(row.State) + ". Pressione c para conectar de novo."
		return m, nil
	}
	if m.isActiveProfileName(row.Name) && !m.activeProviderDisconnected {
		m = m.closeProviderPanel()
		return m.showTransientNoticeInline(label+" já é o provedor ativo.", transientNoticeInfo), nil
	}
	previousProvider := m.providerName
	next, text, switched, persistErr := m.switchSavedProviderScope(row.Name, row.Model, true)
	if !switched {
		state.status = strings.TrimPrefix(text, "Modelo\n")
		return next, nil
	}
	next = next.closeProviderPanel()
	notice, tone := next.modelAppliedNoticeFor(persistErr)
	next = next.showTransientNoticeInline(notice, tone)
	if next.providerName == previousProvider {
		return next, nil
	}
	return next, next.activeProviderDiscoveryCmd()
}

func (m model) startProviderDisconnect() (model, tea.Cmd) {
	state := m.providerPanel
	row, ok := state.currentRow()
	state.confirming = false
	if !ok {
		return m, nil
	}
	m.providerPanelSeq++
	seq := m.providerPanelSeq
	state.seq = seq
	state.busy = true
	state.status = "Desconectando " + providerStatusLabel(row) + "…"
	connector := m.connector
	return m, func() tea.Msg {
		err := connector.Disconnect(row.Name)
		return providerDisconnectDoneMsg{seq: seq, status: row, err: err, snapshot: loadProviderSnapshot(connector)}
	}
}

func (m model) applyProviderDisconnectDone(msg providerDisconnectDoneMsg) (tea.Model, tea.Cmd) {
	label := providerStatusLabel(msg.status)
	if msg.err == nil {
		m = m.applyProviderSnapshot(msg.snapshot)
		m.savedProviders = removeSavedProvider(m.savedProviders, msg.status.Name)
		if m.isActiveProfileName(msg.status.Name) {
			m.activeProviderDisconnected = true
			m = m.appendSystemNotice("Você desconectou " + label + ", o provedor ativo. Esta sessão continua com ele por enquanto; escolha outro modelo em /model para seguir com outro provedor.")
		}
	}
	state := m.providerPanel
	if state == nil || state.seq != msg.seq {
		return m, nil
	}
	state.busy = false
	if msg.err != nil {
		state.status = "Não foi possível desconectar " + label + ": " + providerConnectErrorText(msg.err)
		return m, nil
	}
	state.setRows(msg.snapshot)
	state.status = label + " desconectado."
	return m, nil
}

func providerNavDelta(msg tea.KeyMsg) (int, bool) {
	switch {
	case keyIs(msg, tea.KeyUp), keyCtrl(msg, 'p'), keyIs(msg, tea.KeyTab) && keyShift(msg):
		return -1, true
	case keyIs(msg, tea.KeyDown), keyCtrl(msg, 'n'), keyIs(msg, tea.KeyTab):
		return 1, true
	}
	return 0, false
}

func wrapIndex(index int, delta int, count int) int {
	if count <= 0 {
		return 0
	}
	return ((index+delta)%count + count) % count
}

func dropLastRune(value string) string {
	runes := []rune(value)
	if len(runes) == 0 {
		return value
	}
	return string(runes[:len(runes)-1])
}

func (m model) handleProviderPanelKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if keyCtrl(msg, 'c') {
		return m.closeProviderPanel(), nil
	}
	switch m.providerPanel.step {
	case providerStepManage:
		return m.handleProviderManageKey(msg)
	case providerStepChoose:
		return m.handleProviderChooseKey(msg)
	case providerStepMethod:
		return m.handleProviderMethodKey(msg)
	case providerStepRisk:
		return m.handleProviderRiskKey(msg)
	case providerStepBaseURL, providerStepKey, providerStepModel:
		return m.handleProviderInputKey(msg)
	case providerStepOAuthWait:
		return m.handleProviderOAuthWaitKey(msg)
	case providerStepKeyWait:
		if keyIs(msg, tea.KeyEsc) {
			return m.cancelProviderConnect("Conexão cancelada."), nil
		}
	}
	return m, nil
}

func (m model) handleProviderManageKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	state := m.providerPanel
	if state.confirming {
		switch {
		case keyIs(msg, tea.KeyEnter), keyPrintable(msg) && (strings.EqualFold(keyText(msg), "s") || strings.EqualFold(keyText(msg), "y")):
			return m.startProviderDisconnect()
		case keyIs(msg, tea.KeyEsc), keyPrintable(msg) && strings.EqualFold(keyText(msg), "n"):
			state.confirming = false
		}
		return m, nil
	}
	if keyIs(msg, tea.KeyEsc) {
		return m.closeProviderPanel(), nil
	}
	if state.busy {
		return m, nil
	}
	if keyPrintable(msg) && strings.EqualFold(keyText(msg), "c") {
		return m.startProviderConnectFromManage()
	}
	if state.loading {
		return m, nil
	}
	if delta, ok := providerNavDelta(msg); ok {
		state.rowIndex = wrapIndex(state.rowIndex, delta, len(state.rows))
		state.status = ""
		return m, nil
	}
	switch {
	case keyIs(msg, tea.KeyEnter):
		return m.useProviderRow()
	case keyPrintable(msg) && strings.EqualFold(keyText(msg), "d"):
		if _, ok := state.currentRow(); ok {
			state.confirming = true
			state.status = ""
		}
	}
	return m, nil
}

func (m model) handleProviderChooseKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	state := m.providerPanel
	options := state.filteredOptions()
	if delta, ok := providerNavDelta(msg); ok {
		state.choice = wrapIndex(state.choice, delta, len(options))
		return m, nil
	}
	switch {
	case keyIs(msg, tea.KeyEsc):
		return m.leaveProviderConnect()
	case keyIs(msg, tea.KeyEnter):
		if len(options) == 0 {
			return m, nil
		}
		return m.chooseProviderOption(options[clampInt(state.choice, 0, len(options)-1)])
	case keyBackspace(msg):
		state.query = dropLastRune(state.query)
		state.choice = 0
	case keyCtrl(msg, 'u'):
		state.query = ""
		state.choice = 0
	case keyPrintable(msg):
		state.query += keyText(msg)
		state.choice = 0
	}
	return m, nil
}

func (m model) handleProviderMethodKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	state := m.providerPanel
	if delta, ok := providerNavDelta(msg); ok {
		state.methodIndex = wrapIndex(state.methodIndex, delta, 2)
		return m, nil
	}
	switch {
	case keyIs(msg, tea.KeyEsc), keyIs(msg, tea.KeyLeft):
		state.step = providerStepChoose
		state.err = ""
	case keyIs(msg, tea.KeyEnter):
		state.err = ""
		if state.methodIndex == 0 {
			state.step = providerStepRisk
			state.riskIndex = 0
			return m, nil
		}
		state.fallback = ""
		return m.beginProviderKeyFlow()
	}
	return m, nil
}

func (m model) handleProviderRiskKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	state := m.providerPanel
	if delta, ok := providerNavDelta(msg); ok {
		state.riskIndex = wrapIndex(state.riskIndex, delta, 2)
		return m, nil
	}
	switch {
	case keyIs(msg, tea.KeyEsc):
		state.step = state.entryStep()
	case keyIs(msg, tea.KeyEnter):
		if state.riskIndex == 1 {
			return m.startProviderOAuth()
		}
		state.step = state.entryStep()
	}
	return m, nil
}

func (m model) handleProviderInputKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	state := m.providerPanel
	field := state.inputField()
	switch {
	case keyIs(msg, tea.KeyEsc):
		state.err = ""
		switch state.step {
		case providerStepModel:
			state.step = state.keyFlowStep()
		case providerStepKey:
			if state.option.CustomBaseURL {
				state.step = providerStepBaseURL
			} else {
				state.step = state.entryStep()
			}
		default:
			state.step = state.entryStep()
		}
	case keyIs(msg, tea.KeyEnter):
		return m.submitProviderInput()
	case keyCtrl(msg, 'v'), keySuper(msg, 'v'):
		return m, pasteFromClipboardCmd()
	case keyBackspace(msg):
		*field = dropLastRune(*field)
		state.err = ""
	case keyCtrl(msg, 'u'):
		*field = ""
		state.err = ""
	case keyPrintable(msg):
		*field += keyText(msg)
		state.err = ""
	}
	return m, nil
}

func (m model) submitProviderInput() (model, tea.Cmd) {
	state := m.providerPanel
	switch state.step {
	case providerStepBaseURL:
		value := strings.TrimSpace(state.baseURL)
		if value == "" {
			state.err = "Informe a URL base da API do provedor."
			return m, nil
		}
		if err := providerconnect.ValidateBaseURL(value); err != nil {
			state.err = err.Error()
			return m, nil
		}
		state.baseURL = value
		if state.option.APIKey {
			state.step = providerStepKey
			return m, nil
		}
	case providerStepModel:
		if strings.TrimSpace(state.modelID) == "" {
			state.err = "Informe o modelo que o provedor deve usar."
			return m, nil
		}
	}
	return m.submitProviderAPIKey()
}

func (m model) handleProviderOAuthWaitKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	state := m.providerPanel
	switch {
	case keyIs(msg, tea.KeyEsc):
		return m.cancelProviderConnect("Login com a conta cancelado."), nil
	case keyPrintable(msg) && strings.EqualFold(keyText(msg), "c") && state.authURL != "":
		return m, copyTranscriptSelectionCmd(state.authURL)
	}
	return m, nil
}

func (m model) captureProviderPanelPaste(content string) (model, bool) {
	state := m.providerPanel
	if state == nil {
		return m, false
	}
	text := strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "").Replace(content))
	switch state.step {
	case providerStepBaseURL, providerStepKey, providerStepModel:
		field := state.inputField()
		*field += text
		state.err = ""
	case providerStepChoose:
		state.query += text
		state.choice = 0
	}
	return m, true
}

func (m model) moveProviderPanel(delta int) model {
	state := m.providerPanel
	switch state.step {
	case providerStepManage:
		if !state.confirming && !state.busy {
			state.rowIndex = wrapIndex(state.rowIndex, delta, len(state.rows))
		}
	case providerStepChoose:
		state.choice = wrapIndex(state.choice, delta, len(state.filteredOptions()))
	case providerStepMethod:
		state.methodIndex = wrapIndex(state.methodIndex, delta, 2)
	case providerStepRisk:
		state.riskIndex = wrapIndex(state.riskIndex, delta, 2)
	}
	return m
}
