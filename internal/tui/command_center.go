package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/credstore"
	"github.com/quebragalho-dev/quebragalho-cli/internal/doctor"
	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodelcatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
	zsearch "github.com/quebragalho-dev/quebragalho-cli/internal/search"
)

const doctorStatusRowID = "doctor/status"

func (m model) startDoctorCommand(args string) (model, tea.Cmd) {
	connectivity, fix, help, err := parseDoctorCommandArgs(args)
	if err != nil {
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: doctorUsageText(commandStatusBlocked, err.Error())})
		return m, nil
	}
	if help {
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: doctorUsageText(commandStatusInfo, "Show local diagnostics for provider, model, sandbox, LSP, and backend setup.")})
		return m, nil
	}
	if fix {
		return m.startDoctorFixCommand()
	}
	if !connectivity {
		m = m.setDoctorStatusRow(m.doctorText(false))
		return m, nil
	}

	m.doctorCommandSeq++
	id := m.doctorCommandSeq
	snapshot := m
	m.doctorInFlight = true
	m.doctorFrame = 0
	m = m.setDoctorStatusRow(m.doctorConnectivityRunningText())
	return m, tea.Batch(func() tea.Msg {
		return doctorCommandResultMsg{id: id, text: snapshot.doctorText(true)}
	}, m.spinner.Tick)
}

func (m model) startDoctorFixCommand() (model, tea.Cmd) {
	report := doctor.Run(m.doctorOptions(false))
	if doctorReportNeedsProviderSetup(report) {
		m.clearSuggestions()
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: m.providerSetupGuidance()})
		return m, nil
	}
	if doctorReportCanProbeConnectivity(report) {
		return m.startDoctorCommand("--connectivity")
	}
	m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: doctorFixPlanText(report)})
	return m, nil
}

func (m model) doctorText(connectivity bool) string {
	report := doctor.Run(m.doctorOptions(connectivity))
	return renderCommandOutput(doctorCommandOutput(report, nil))
}

func parseDoctorCommandArgs(args string) (connectivity bool, fix bool, help bool, err error) {
	for _, field := range strings.Fields(args) {
		switch strings.ToLower(field) {
		case "--connectivity", "connectivity":
			connectivity = true
		case "--fix", "fix":
			fix = true
		case "-h", "--help", "help":
			help = true
		default:
			return false, false, false, fmt.Errorf("unknown doctor flag %q", field)
		}
	}
	if connectivity && fix {
		return false, false, false, fmt.Errorf("choose either %q or %q, not both", "fix", "--connectivity")
	}
	return connectivity, fix, help, nil
}

func doctorReportNeedsProviderSetup(report doctor.Report) bool {
	for _, id := range []string{"provider.config", "provider.model"} {
		if check := report.Check(id); check != nil && check.Status == doctor.StatusFail {
			return true
		}
	}
	return false
}

func doctorReportCanProbeConnectivity(report doctor.Report) bool {
	check := report.Check("provider.connectivity")
	return check != nil && check.Status != doctor.StatusPass
}

func doctorUsageText(status commandStatus, message string) string {
	return renderCommandOutput(commandOutput{
		Title:  "Diagnostics",
		Status: status,
		Sections: []commandSection{{
			Title: "Usage",
			Lines: []string{
				message,
				"/doctor",
				"/doctor fix",
				"/doctor --connectivity",
				"/health",
			},
		}},
	})
}

func (m model) providerSetupGuidance() string {
	if m.connector == nil {
		return "Para usar o Quebra Galho, execute qg login no terminal ou configure QG_API_KEY ou QUEBRAGALHO_API_KEY."
	}
	return "Conecte um provedor com /connect (conta ou chave de API) e gerencie os conectados em /providers. Para o Quebra Galho, você também pode executar qg login no terminal ou configurar QG_API_KEY ou QUEBRAGALHO_API_KEY."
}

func doctorFixPlanText(report doctor.Report) string {
	return renderCommandOutput(commandOutput{
		Title:  "Diagnostics fix",
		Status: doctorCommandStatus(report),
		Sections: []commandSection{{
			Title: "Next actions",
			Lines: doctorFixLines(report),
		}},
		Hints: []string{"run /doctor --connectivity to recheck provider health"},
	})
}

func doctorFixLines(report doctor.Report) []string {
	lines := []string{}
	hasIssue := false
	for _, check := range report.Checks {
		if check.Status == doctor.StatusPass {
			continue
		}
		hasIssue = true
		switch check.ID {
		case "sandbox.backend":
			if remedy := doctorCheckDetailString(check, "remedy"); remedy != "" {
				lines = append(lines, "native sandbox: "+remedy)
			} else {
				lines = append(lines, "native sandbox: run qg sandbox policy --effective to inspect backend status")
			}
		case "lsp.servers":
			lines = append(lines, "language servers: install missing LSP binaries on PATH")
		case "provider.connectivity":
			lines = append(lines, "provider connectivity: run /doctor --connectivity")
		case "config.files", "config.validation":
			lines = append(lines, "config: execute qg login no terminal para configurar o Quebra Galho")
		}
	}
	if len(lines) == 0 {
		if hasIssue {
			return []string{"No automatic fixes are available for the detected diagnostics."}
		}
		return []string{"No automatic fixes are available because diagnostics are already clean."}
	}
	return lines
}

func (m model) doctorConnectivityRunningText() string {
	return strings.Join([]string{
		"Checking provider",
		"QG is probing the active endpoint. Keep typing; messages will queue until the check finishes.",
		m.doctorAnimationLine(),
		"provider: " + displayValue(m.providerName, displayValue(m.providerProfile.Name, "unknown")),
		"model: " + displayValue(m.modelName, displayValue(m.providerProfile.Model, "unknown")),
	}, "\n")
}

func (m model) doctorAnimationLine() string {
	frame := compactFrames[m.doctorFrame%len(compactFrames)]
	return frame + " checking provider connectivity..."
}

func (m model) setDoctorStatusRow(text string) model {
	row := transcriptRow{kind: rowSystem, id: doctorStatusRowID, tool: "doctor", text: text}
	for i := len(m.transcript) - 1; i >= 0; i-- {
		if m.transcript[i].id == doctorStatusRowID {
			m.transcript[i] = row
			if i < m.flushed {
				m.altScreenSettledWidth = 0
			}
			return m
		}
	}
	m.transcript = appendTranscriptRow(m.transcript, row)
	return m
}

func (m model) searchText(query string) string {
	query = strings.TrimSpace(query)
	if query == "" {
		return "Busca\nuso: /search <termo>"
	}
	result, err := zsearch.Sessions(query, zsearch.Options{
		Store:        m.sessionStore,
		Limit:        5,
		ContextChars: 120,
		Now:          m.now,
	})
	if err != nil {
		return "Busca\nerro: " + err.Error()
	}
	return zsearch.FormatResult(zsearch.RedactResult(result))
}

func (m model) resumeText() string {
	if m.sessionStore == nil {
		return renderCommandOutput(commandOutput{
			Title:  "Sessões",
			Status: commandStatusBlocked,
			Sections: []commandSection{{
				Title: "Armazenamento",
				Lines: []string{"armazenamento de sessões indisponível"},
			}},
		})
	}
	sessions, err := m.sessionStore.ListResumable()
	if err != nil {
		return renderCommandOutput(commandOutput{
			Title:  "Sessões",
			Status: commandStatusBlocked,
			Sections: []commandSection{{
				Title: "Armazenamento",
				Lines: []string{"erro: " + err.Error()},
			}},
		})
	}
	if len(sessions) == 0 {
		return renderCommandOutput(commandOutput{
			Title:  "Sessões",
			Status: commandStatusInfo,
			Sections: []commandSection{{
				Title: "Recentes",
				Lines: []string{"nenhuma"},
			}},
		})
	}
	limit := len(sessions)
	if limit > 8 {
		limit = 8
	}
	records := make([]string, 0, limit+1)
	for index := 0; index < limit; index++ {
		session := sessions[index]
		meta := strings.Join([]string{
			sanitizeCardField(displayValue(session.ModelID, "sem modelo")),
			sanitizeCardField(displayValue(session.Provider, "sem provedor")),
			eventCountLabel(session.EventCount),
		}, " · ")
		records = append(records, strings.Join([]string{
			sanitizeCardField(session.SessionID),
			relativeAge(session.UpdatedAt, m.now()),
			sanitizeCardField(displayValue(session.Title, "sem título")),
			meta,
		}, sessionsCardFieldSep))
	}
	if len(sessions) > limit {
		records = append(records, fmt.Sprintf("… mais %d · /resume <id>", len(sessions)-limit))
	} else {
		records = append(records, "use /resume latest ou /resume <id> para carregar uma sessão")
	}
	return sessionsCardsPrefix + strings.Join(records, "\n")
}

func eventCountLabel(count int) string {
	if count == 1 {
		return "1 evento"
	}
	return fmt.Sprintf("%d eventos", count)
}

const (
	sessionsCardsPrefix  = "\x00sessions\x00"
	sessionsCardFieldSep = "\x1f"
)

type modelSwitchCompactionRequest struct {
	CurrentModel         string
	TargetModel          string
	CurrentProvider      string
	TargetProvider       string
	CurrentContextWindow int
	TargetContextWindow  int
	EstimatedTokens      int
	SessionEventCount    int
	CompactRequests      int
}

type modelSwitchCompactionDecision struct {
	RequestCompaction bool
	Reason            string
}

type modelSwitchCompactionPolicy interface {
	BeforeModelSwitch(modelSwitchCompactionRequest) modelSwitchCompactionDecision
}

type defaultModelSwitchCompactionPolicy struct{}

func (defaultModelSwitchCompactionPolicy) BeforeModelSwitch(request modelSwitchCompactionRequest) modelSwitchCompactionDecision {
	if request.CompactRequests > 0 || request.SessionEventCount <= tuiCompactionPreserveLast {
		return modelSwitchCompactionDecision{}
	}
	if request.TargetContextWindow <= 0 || request.EstimatedTokens <= 0 {
		return modelSwitchCompactionDecision{}
	}
	threshold := int(float64(request.TargetContextWindow) * 0.8)
	if request.EstimatedTokens < threshold {
		return modelSwitchCompactionDecision{}
	}
	return modelSwitchCompactionDecision{
		RequestCompaction: true,
		Reason:            fmt.Sprintf("estimated context %s tokens is near target context %s tokens", formatContextWindow(request.EstimatedTokens), formatContextWindow(request.TargetContextWindow)),
	}
}

var modelSwitchCompactionGuard modelSwitchCompactionPolicy = defaultModelSwitchCompactionPolicy{}

func sanitizeCardField(value string) string {
	var out strings.Builder
	for _, r := range value {
		switch {
		case r == '\x1f' || r == '\n' || r == '\r' || r == '\t':
			out.WriteRune(' ')
		case unicode.IsControl(r):
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

func formatDayMonthPT(t time.Time) string {
	months := []string{"jan", "fev", "mar", "abr", "mai", "jun", "jul", "ago", "set", "out", "nov", "dez"}
	m := int(t.Month())
	if m < 1 || m > 12 {
		return t.Format("2006-01-02")
	}
	return fmt.Sprintf("%d %s", t.Day(), months[m-1])
}

func relativeAge(timestamp string, now time.Time) string {
	parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(timestamp))
	if err != nil {
		return ""
	}
	age := now.Sub(parsed)
	switch {
	case age < time.Minute:
		return "agora"
	case age < time.Hour:
		return fmt.Sprintf("há %d min", int(age.Minutes()))
	case age < 24*time.Hour:
		return fmt.Sprintf("há %d h", int(age.Hours()))
	case age <= 30*24*time.Hour:
		return fmt.Sprintf("há %d d", int(age.Hours()/24))
	}
	parsed, now = parsed.Local(), now.Local()
	if parsed.Year() == now.Year() {
		return formatDayMonthPT(parsed)
	}
	return parsed.Format("2006-01-02")
}

func (m model) handleModelCommand(args string) (model, string, error) {
	next, text, _, err := m.handleModelCommandScope(args, true)
	return next, text, err
}

func (m model) handleModelCommandScope(args string, persist bool) (model, string, bool, error) {
	return m.modelSwitchScope(args, persist, true)
}

func (m model) switchActiveModelScope(modelID string, persist bool) (model, string, bool, error) {
	return m.modelSwitchScope(modelID, persist, false)
}

func (m model) modelSwitchScope(args string, persist bool, profilePrefix bool) (model, string, bool, error) {
	args = strings.TrimSpace(args)
	switch strings.ToLower(args) {
	case "":
		return m, m.modelText(args), false, nil
	case "list", "ls":
		return m, m.modelListText(), false, nil
	}
	if m.pending {
		return m, "Modelo\nNão é possível trocar de modelo com uma execução em andamento.", false, nil
	}

	registry, err := modelregistry.DefaultRegistry()
	if err != nil {
		return m, "Modelo\nFalha ao carregar o catálogo de modelos: " + err.Error(), false, nil
	}
	resolve := m.resolveActiveModelSwitchTarget
	if profilePrefix {
		resolve = m.resolveModelSwitchTarget
	}
	target, ok := resolve(registry, args)
	if !ok {
		return m, "Modelo\nmodelo QG desconhecido " + strconv.Quote(args), false, nil
	}
	if target.unknown {
		return m, "Modelo\nmodelo desconhecido para " + target.profile + ": " + strconv.Quote(target.modelID) + "; veja os modelos disponíveis em /model", false, nil
	}
	if target.entry != nil && !target.entry.ConversationUsable() {
		return m, "Modelo\n" + target.modelID + " não é um modelo de conversa (tipo " + target.entry.Type.DisplayName() + "); escolha um modelo da lista do /model", false, nil
	}
	if target.profile != "" && !m.isActiveProfileName(target.profile) {
		return m.switchSavedProviderScope(target.profile, target.modelID, persist)
	}
	if !config.HasProviderProfile(m.providerProfile) {
		return m, "Modelo\nNenhum perfil de provedor disponível para trocar de modelo.", false, nil
	}
	if m.newProvider == nil {
		return m, "Modelo\nProvedor não pode ser reconstruído nesta sessão.", false, nil
	}

	previousProviderName := m.providerName
	previousModel := m.modelName

	nextProfile := m.switchableActiveProfile()
	nextProfile.Model = target.modelID
	nextProfile = m.profileWithCredential(nextProfile)
	metadata, err := providers.ResolveRuntimeMetadata(nextProfile, providers.Options{})
	if err != nil {
		return m, "Modelo\n" + err.Error(), false, nil
	}

	if guarded, text, requested := m.requestCompactionBeforeModelSwitch(modelSwitchCompactionRequest{
		TargetModel:         target.modelID,
		TargetProvider:      string(metadata.ProviderKind),
		TargetContextWindow: modelregistry.AgentContextWindow(m.modelContextWindow(target.modelID)),
	}, "Modelo"); requested {
		return guarded, text, false, nil
	}

	nextProvider, err := m.newProvider(nextProfile)
	if err != nil {
		return m, "Modelo\n" + err.Error(), false, nil
	}
	m, switchErr := m.applySwitchedProvider(nextProfile, metadata, nextProvider, target.modelID)
	if switchErr != nil {
		return m, "Modelo\n" + switchErr.Error(), false, nil
	}
	var persisted bool
	var persistErr error
	if persist {
		persisted, persistErr = m.persistSelectedModel(nextProfile)
	}
	recent := []config.RecentModelEntry{
		{Provider: previousProviderName, Model: previousModel},
		{Provider: m.providerName, Model: target.modelID},
	}
	if !persist || errors.Is(persistErr, config.ErrLockUnavailable) {
		m, _ = m.updateRecentModels(recent...)
	} else {
		m = m.recordRecentModels(recent...)
	}
	var resetEffort bool
	m, resetEffort = m.reconcileEffortForModelSwitch(target.reasoningEfforts, target.entry != nil)
	effortLine := "nível: " + effortDisplayLabel(m.effortDisplay())
	if resetEffort {
		effortLine += " (preferência sem suporte redefinida)"
	} else if target.entry != nil {
		if effective := modelregistry.EffectiveReasoningEffort(*target.entry, m.reasoningEffort); effective != modelregistry.ReasoningEffortNone {
			effortLine = "nível: " + effortDisplayLabel(string(effective))
		}
	}
	summary := target.modelID + " · " + displayValue(nextProfile.Name, string(metadata.ProviderKind))
	effort := strings.TrimSpace(strings.TrimPrefix(effortLine, "nível: "))
	if resetEffort {
		summary += " · nível automático (redefinido)"
	} else if effort != "" && effort != "automático" {
		summary += " · nível " + effort
	}
	if persisted {
		summary += " · salvo"
	} else if persistErr != nil {
		summary += " · não salvo (" + persistErr.Error() + ")"
	}
	lines := []string{"Modelo"}
	if target.notice != "" {
		lines = append(lines, target.notice)
	}
	lines = append(lines, summary)
	if warn := m.visionDropWarning(); warn != "" {
		lines = append(lines, warn)
	}
	return m, strings.Join(lines, "\n"), true, persistErr
}

func (m model) switchableActiveProfile() config.ProviderProfile {
	if m.providerProfile.UsesOAuth() {
		return m.providerProfile
	}
	if provider, ok := m.activeProviderDescriptor(); ok {
		return m.normalizeProfileForProvider(provider)
	}
	return m.providerProfile
}

func (m model) switchSavedProviderScope(name string, modelID string, persist bool) (model, string, bool, error) {
	name = strings.TrimSpace(name)
	if m.pending {
		return m, "Modelo\nNão é possível trocar de provedor com uma execução em andamento.", false, nil
	}
	target, ok := m.savedProviderByName(name)
	if !ok || (m.activeProviderDisconnected && m.isActiveProfileName(name)) {
		return m, "Modelo\nO provedor " + strconv.Quote(name) + " não está conectado. Use /connect para conectá-lo.", false, nil
	}
	if m.newProvider == nil {
		return m, "Modelo\nProvedor não pode ser reconstruído nesta sessão.", false, nil
	}
	modelID = firstNonEmptyString(modelID, target.Model)
	if modelID == "" {
		return m, "Modelo\nEscolha um modelo para " + target.Name + " com /model " + target.Name + "/<modelo>.", false, nil
	}
	previousProviderName := m.providerName
	previousModel := m.modelName
	target.Model = modelID
	target = m.profileWithCredential(target)
	secrets := redaction.Options{ExtraSecretValues: []string{target.APIKey, target.AuthHeaderValue}}
	metadata, err := providers.ResolveRuntimeMetadata(target, providers.Options{})
	if err != nil {
		return m, "Modelo\n" + redaction.RedactString(err.Error(), secrets), false, nil
	}
	window := discoveredContextWindow(m.liveModelsForProfile(target), modelID)
	if window == 0 {
		window = m.modelContextWindow(modelID)
	}
	if guarded, text, requested := m.requestCompactionBeforeModelSwitch(modelSwitchCompactionRequest{
		TargetModel:         modelID,
		TargetProvider:      string(metadata.ProviderKind),
		TargetContextWindow: modelregistry.AgentContextWindow(window),
	}, "Modelo"); requested {
		return guarded, text, false, nil
	}
	nextProvider, err := m.newProvider(target)
	if err != nil {
		return m, "Modelo\n" + redaction.RedactString(err.Error(), secrets), false, nil
	}
	m, err = m.applySwitchedProvider(target, metadata, nextProvider, modelID)
	if err != nil {
		return m, "Modelo\n" + err.Error(), false, nil
	}
	var persisted bool
	var persistErr error
	if persist {
		persisted, persistErr = m.persistActiveProvider(target)
	}
	recent := []config.RecentModelEntry{
		{Provider: previousProviderName, Model: previousModel},
		{Provider: m.providerName, Model: modelID},
	}
	if !persist || errors.Is(persistErr, config.ErrLockUnavailable) {
		m, _ = m.updateRecentModels(recent...)
	} else {
		m = m.recordRecentModels(recent...)
	}
	efforts, known := m.discoveredReasoningEfforts()
	if !known {
		if registry, registryErr := modelregistry.DefaultRegistry(); registryErr == nil {
			if entry, ok := registry.Resolve(modelID); ok {
				efforts, known = entry.ReasoningEfforts, true
			}
		}
	}
	var resetEffort bool
	m, resetEffort = m.reconcileEffortForModelSwitch(efforts, known)
	summary := modelID + " · " + m.providerName
	if resetEffort {
		summary += " · nível automático (redefinido)"
	}
	if persisted {
		summary += " · salvo"
	} else if persistErr != nil {
		summary += " · não salvo (" + persistErr.Error() + ")"
	}
	lines := []string{"Modelo", summary}
	if warn := m.visionDropWarning(); warn != "" {
		lines = append(lines, warn)
	}
	return m, strings.Join(lines, "\n"), true, persistErr
}

func (m model) persistActiveProvider(profile config.ProviderProfile) (bool, error) {
	path := strings.TrimSpace(m.userConfigPath)
	name := strings.TrimSpace(profile.Name)
	if path == "" || name == "" {
		return false, nil
	}
	persisted, err := config.ProviderPersisted(path, name)
	if err != nil || !persisted {
		return false, err
	}
	if _, err := config.SetActiveProvider(path, name); err != nil {
		return false, err
	}
	return m.persistSelectedModel(profile)
}

func (m model) applySwitchedProvider(nextProfile config.ProviderProfile, metadata providers.RuntimeMetadata, nextProvider qgruntime.Provider, modelID string) (model, error) {
	if nextProvider == nil {
		return m, errors.New("provedor não pode ser reconstruído nesta sessão")
	}
	m.activeProviderDisconnected = false
	m.providerProfile = nextProfile
	m.provider = nextProvider
	m.providerName = displayValue(nextProfile.Name, string(metadata.ProviderKind))
	config.SetActiveProviderEnv(nextProfile.Name)
	m.modelName = modelID
	m.streamUsage = qgruntime.Usage{}
	m.lastCompletedRate = ""
	return m, nil
}

func (m model) profileWithCredential(profile config.ProviderProfile) config.ProviderProfile {
	if profile.UsesOAuth() {
		return profile
	}
	if strings.TrimSpace(profile.APIKey) == "" {
		if store, err := m.providerKeyStore(); err == nil {
			profile = config.ApplyStoredAPIKey(profile, store)
		}
	}
	if strings.TrimSpace(profile.APIKey) == "" && strings.TrimSpace(profile.APIKeyEnv) != "" {
		profile.APIKey = strings.TrimSpace(os.Getenv(profile.APIKeyEnv))
	}
	return profile
}

func (m model) providerKeyStore() (*credstore.Store, error) {
	return providerKeyStoreForPath(m.userConfigPath)
}

func providerKeyStoreForPath(configPath string) (*credstore.Store, error) {
	if strings.TrimSpace(configPath) != "" {
		return config.ProviderKeyStoreAt(filepath.Dir(configPath))
	}
	return config.ProviderKeyStore()
}

func (m model) savedProviderByName(name string) (config.ProviderProfile, bool) {
	name = strings.TrimSpace(name)
	for _, profile := range m.savedProviders {
		if strings.EqualFold(strings.TrimSpace(profile.Name), name) {
			return profile, true
		}
	}
	if strings.EqualFold(strings.TrimSpace(m.providerProfile.Name), name) {
		return m.providerProfile, true
	}
	return config.ProviderProfile{}, false
}

func (m model) persistSelectedModel(profile config.ProviderProfile) (bool, error) {
	path := strings.TrimSpace(m.userConfigPath)
	if path == "" {
		return false, nil
	}
	name := strings.TrimSpace(profile.Name)
	if name == "" {
		return false, nil
	}
	model := strings.TrimSpace(profile.Model)
	if model == "" {
		return false, nil
	}
	persisted, err := config.ProviderPersisted(path, name)
	if err != nil {
		return false, err
	}
	if !persisted {
		return false, nil
	}
	if _, err := config.SetProviderModel(path, name, model); err != nil {
		return false, err
	}
	return true, nil
}

type modelSwitchTarget struct {
	modelID          string
	entry            *modelregistry.ModelEntry
	notice           string
	reasoningEfforts []modelregistry.ReasoningEffort
	profile          string
	unknown          bool
}

func (m model) resolveModelSwitchTarget(registry modelregistry.Registry, args string) (modelSwitchTarget, bool) {
	if target, ok := m.resolveProfileModelSwitchTarget(registry, args); ok {
		return target, true
	}
	return m.resolveActiveModelSwitchTarget(registry, args)
}

func (m model) resolveProfileModelSwitchTarget(registry modelregistry.Registry, args string) (modelSwitchTarget, bool) {
	prefix, rest, found := strings.Cut(strings.TrimSpace(args), "/")
	prefix = strings.TrimSpace(prefix)
	rest = strings.TrimSpace(rest)
	if !found || prefix == "" || rest == "" {
		return modelSwitchTarget{}, false
	}
	profile, ok := m.savedProviderByName(prefix)
	if !ok {
		return modelSwitchTarget{}, false
	}
	if m.isActiveProfileName(profile.Name) {
		target, ok := m.resolveActiveModelSwitchTarget(registry, rest)
		if !ok {
			return modelSwitchTarget{}, false
		}
		target.profile = profile.Name
		return target, true
	}
	if providercatalog.NormalizeID(profile.CatalogID) == providercatalog.QGID {
		if entry, notice, ok := registry.ResolveWithFallback(rest); ok {
			return modelSwitchTarget{modelID: entry.ID, entry: &entry, notice: notice, reasoningEfforts: entry.ReasoningEfforts, profile: profile.Name}, true
		}
	}
	modelID, known := m.profileModelID(profile, rest)
	return modelSwitchTarget{modelID: modelID, profile: profile.Name, unknown: !known}, true
}

func (m model) profileModelID(profile config.ProviderProfile, requested string) (string, bool) {
	live := m.liveModelsForProfile(profile)
	for _, model := range live {
		if strings.EqualFold(strings.TrimSpace(model.ID), requested) {
			return strings.TrimSpace(model.ID), true
		}
	}
	candidates := []string{profile.Model}
	if descriptor, ok := m.descriptorForProfile(profile); ok {
		if descriptor.OAuth != nil && profile.UsesOAuth() {
			candidates = append(candidates, descriptor.OAuth.Models...)
		} else {
			for _, model := range providermodelcatalog.Models(descriptor) {
				candidates = append(candidates, model.ID)
			}
		}
	}
	for _, candidate := range candidates {
		if candidate = strings.TrimSpace(candidate); candidate != "" && strings.EqualFold(candidate, requested) {
			return candidate, true
		}
	}
	return requested, len(live) == 0
}

func (m model) resolveActiveModelSwitchTarget(registry modelregistry.Registry, args string) (modelSwitchTarget, bool) {
	entry, notice, ok := registry.ResolveWithFallback(args)
	if ok {
		return modelSwitchTarget{
			modelID:          entry.ID,
			entry:            &entry,
			notice:           notice,
			reasoningEfforts: entry.ReasoningEfforts,
		}, true
	}
	provider, hasDescriptor := m.activeProviderDescriptor()
	providerID := m.providerProfile.CatalogID
	if hasDescriptor {
		providerID = provider.ID
	}
	for _, candidate := range providerModelSwitchCandidates(providerID, args) {
		for _, model := range m.discoveredModelsForActiveProvider() {
			if strings.EqualFold(model.ID, candidate) {
				return modelSwitchTarget{modelID: model.ID}, true
			}
		}
		if !hasDescriptor {
			continue
		}
		for _, model := range providermodelcatalog.Models(provider) {
			if strings.EqualFold(model.ID, candidate) {
				return modelSwitchTarget{modelID: model.ID}, true
			}
		}
	}
	if genericProviderCatalogID(providerID) && strings.TrimSpace(args) != "" {
		return modelSwitchTarget{modelID: strings.TrimSpace(args)}, true
	}
	return modelSwitchTarget{}, false
}

func providerModelSwitchCandidates(providerID string, input string) []string {
	requested := strings.TrimSpace(input)
	candidates := []string{requested}
	const openAIPrefix = "openai/"
	if providercatalog.NormalizeID(providerID) != "chatgpt" || len(requested) <= len(openAIPrefix) || !strings.EqualFold(requested[:len(openAIPrefix)], openAIPrefix) {
		return candidates
	}
	if bare := strings.TrimSpace(requested[len(openAIPrefix):]); bare != "" {
		candidates = append(candidates, bare)
	}
	return candidates
}

func (m model) requestCompactionBeforeModelSwitch(request modelSwitchCompactionRequest, title string) (model, string, bool) {
	if modelSwitchCompactionGuard == nil {
		return m, "", false
	}
	request.CurrentModel = m.modelName
	request.CurrentProvider = m.providerName
	request.CurrentContextWindow = m.modelContextWindow(m.modelName)
	request.EstimatedTokens = estimateTranscriptTokens(m.transcript)
	request.SessionEventCount = len(m.sessionEvents)
	request.CompactRequests = m.compactRequests

	decision := modelSwitchCompactionGuard.BeforeModelSwitch(request)
	if !decision.RequestCompaction {
		return m, "", false
	}

	m.compactRequests++
	lines := []string{
		title,
		"Context compaction requested before switching models.",
		"The active model/provider is unchanged until compaction can run.",
		"from model: " + displayValue(request.CurrentModel, "none"),
		"to model: " + displayValue(request.TargetModel, "none"),
	}
	if request.TargetProvider != "" {
		lines = append(lines, "target provider: "+request.TargetProvider)
	}
	if reason := strings.TrimSpace(decision.Reason); reason != "" {
		lines = append(lines, "reason: "+reason)
	}
	lines = append(lines, "compaction: "+m.compactionStatus())
	return m, strings.Join(lines, "\n"), true
}

func apiKeyState(set bool) string {
	if set {
		return "definida"
	}
	return "não definida"
}
