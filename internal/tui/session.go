package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
	"github.com/quebragalho-dev/quebragalho-cli/internal/usage"
)

const tuiSessionTitleLimit = 80

type pendingSessionEvent struct {
	Type    sessions.EventType
	Payload any
}

func (m model) ensureActiveSession(prompt string) (model, error) {
	if m.activeSession.SessionID != "" {
		return m, nil
	}

	title := strings.TrimSpace(m.pendingSessionTitle)
	manuallyNamed := title != ""
	if !manuallyNamed {
		title = tuiSessionTitle(prompt)
	}
	session, err := m.sessionStore.Create(sessions.CreateInput{
		Title:    title,
		Cwd:      m.cwd,
		ModelID:  m.modelName,
		Provider: m.providerName,
	})
	if err != nil {
		return m, err
	}
	m.activeSession = session
	m.pendingSessionTitle = ""
	m.sessionEvents = []sessions.Event{}
	if m.sessionStore != nil {
		if lock, err := m.sessionStore.TryAcquireSessionLock(session.SessionID); err == nil {
			m.releaseSessionLock()
			m.sessionLock = lock
		}
	}
	if manuallyNamed {
		if m.titledSessions == nil {
			m.titledSessions = map[string]bool{}
		}
		m.titledSessions[session.SessionID] = true
	}
	m = m.syncPeerIdentity()
	return m, nil
}

func (m *model) releaseSessionLock() {
	if m.sessionLock == nil {
		return
	}
	m.sessionLock.Release()
}

func (m model) startNewSession() model {
	previousID := m.activeSession.SessionID
	m.releaseSessionLock()
	m.sessionLock = nil

	m.activeSession = sessions.Metadata{}
	m.continuation = turnContinuation{}
	m.pendingSessionTitle = ""
	m.sessionEvents = nil

	if m.usageTracker != nil {
		m.usageTracker.Reset()
	}
	m.cacheDrops = nil
	m.lastCacheTools = ""
	m.lastCacheSystem = ""
	m.lastCacheAt = time.Time{}
	m.lastCacheModel = ""
	m.lastCachePrefix = agent.CachePrefixSnapshot{}
	m.hasLastCachePrefix = false
	m.cacheClearBoundary = true
	m.lastUsage = usage.Normalized{}
	m.lastUsageSeen = false
	m.postCompactTokens = 0
	m.hasPostCompactTokens = false
	m.summarizerRecordedLast = false
	m.streamUsage = qgruntime.Usage{}
	m.streamEstimateChars = 0
	m.streamEstimateStart = time.Time{}
	m.lastCompletedRate = ""
	m.lastUsageReceipt = transcriptRow{}
	m.meterLive = false
	m.unpricedRequests = 0
	m.unpricedTokens = 0
	m.compactRequests = 0
	m.compactFrame = 0
	m.lastCompactResult = nil
	m.lastCompactError = ""
	m.turnLatencySum = 0
	m.turnLatencyCount = 0
	m.turnTTFTSum = 0
	m.turnTTFTCount = 0

	m = m.returnQueuedMessagesToComposer()
	m.pendingImages = nil
	m.pendingImageLabels = nil
	m.pendingImageOrigins = nil
	m.attachmentThumbs = nil
	m.discardPendingImageTemps()
	m.pendingDocuments = nil
	m.cancelPendingVideoExtractions()
	m.pendingVideoInfos = nil
	m.queuedMessages = nil
	m.interleave = &interleaveBuffer{}
	m.lastImages = nil
	m.lastImageLabels = nil
	m.lastImageOrigins = nil
	m.lastDocuments = nil

	note := "Nova sessão iniciada."
	if previousID != "" {
		note = "Nova sessão iniciada. Sessão anterior salva como " + previousID +
			" — retome quando quiser com /resume " + previousID + "."
	}
	m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionClear})
	m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: note})
	m.resetFlushFrontier("· nova sessão ·")
	if updated, cleared := m.clearLoopsForSessionSwitch(); cleared > 0 {
		m = updated
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: fmt.Sprintf("Stopped %d loop(s) tied to the previous session.", cleared)})
	}
	m = m.syncPeerIdentity()
	return m
}

func (m model) appendSessionEvent(eventType sessions.EventType, payload any) (model, error) {
	if m.activeSession.SessionID == "" {
		return m, nil
	}

	event, err := m.sessionStore.AppendEvent(m.activeSession.SessionID, sessions.AppendEventInput{
		Type:    eventType,
		Payload: payload,
	})
	if err != nil {
		return m, err
	}
	m.activeSession.UpdatedAt = event.CreatedAt
	m.activeSession.EventCount = event.Sequence
	m.activeSession.LastEventType = event.Type
	m.sessionEvents = append(m.sessionEvents, event)
	return m, nil
}

func (m model) appendSessionEvents(events []pendingSessionEvent) (model, []transcriptRow) {
	rows := []transcriptRow{}
	if m.activeSession.SessionID == "" || len(events) == 0 {
		return m, rows
	}
	inputs := make([]sessions.AppendEventInput, 0, len(events))
	for _, event := range events {
		inputs = append(inputs, sessions.AppendEventInput{Type: event.Type, Payload: event.Payload})
	}
	appended, err := m.sessionStore.AppendEvents(m.activeSession.SessionID, inputs)
	if err != nil {
		rows = append(rows, transcriptRow{kind: rowError, text: "erro ao gravar a sessão: " + err.Error()})
		return m, rows
	}
	if len(appended) > 0 {
		last := appended[len(appended)-1]
		m.activeSession.UpdatedAt = last.CreatedAt
		m.activeSession.EventCount = last.Sequence
		m.activeSession.LastEventType = last.Type
		m.sessionEvents = append(m.sessionEvents, appended...)
	}
	return m, rows
}

func (m model) appendSessionEventsTo(sessionID string, events []pendingSessionEvent) []transcriptRow {
	rows := []transcriptRow{}
	if m.sessionStore == nil || sessionID == "" {
		return rows
	}
	inputs := make([]sessions.AppendEventInput, 0, len(events))
	for _, event := range events {
		inputs = append(inputs, sessions.AppendEventInput{Type: event.Type, Payload: event.Payload})
	}
	if _, err := m.sessionStore.AppendEvents(sessionID, inputs); err != nil {
		rows = append(rows, transcriptRow{kind: rowError, text: "erro ao gravar a sessão: " + err.Error()})
	}
	return rows
}

func tailSessionEvents(msg agentResponseMsg) []pendingSessionEvent {
	events := msg.sessionEvents
	flushed := len(msg.flushedEvents)
	if flushed < 0 {
		return events
	}
	if flushed > len(events) {
		return nil
	}
	return events[flushed:]
}

func (m *model) foldFlushedSessionMetadata(flushed []sessions.Event) {
	if len(flushed) == 0 {
		return
	}
	last := flushed[len(flushed)-1]
	if last.Sequence < m.activeSession.EventCount {
		return
	}
	m.activeSession.UpdatedAt = last.CreatedAt
	m.activeSession.EventCount = last.Sequence
	m.activeSession.LastEventType = last.Type
}

func flushableSessionEvents(events []pendingSessionEvent) []pendingSessionEvent {
	flushable := make([]pendingSessionEvent, 0, len(events))
	for _, event := range events {
		if event.Type == sessions.EventError {
			continue
		}
		flushable = append(flushable, event)
	}
	return flushable
}

func tuiSessionTitle(prompt string) string {
	title := cutRunes(strings.Join(strings.Fields(prompt), " "), tuiSessionTitleLimit)
	if title == "" {
		return "Sessão TUI do QG"
	}
	return title
}

func (m model) handleResumeCommand(args string) (model, string) {
	args = strings.TrimSpace(args)
	if args == "" {
		return m, m.resumeText()
	}
	keepModel := m.resumeKeepsFlagModel
	m.resumeKeepsFlagModel = false
	if m.compactInFlight {
		return m, "Sessões\nCompactação em andamento. Retome a sessão quando ela terminar."
	}
	if m.sessionStore == nil {
		return m, "Sessões\narmazenamento indisponível"
	}

	session, err := m.resolveResumeSession(args)
	if err != nil {
		return m, "Sessões\n" + err.Error()
	}
	if m.sessionLock == nil || m.sessionLock.SessionID() != session.SessionID {
		lock, err := m.sessionStore.TryAcquireSessionLock(session.SessionID)
		if err != nil {
			var locked *sessions.SessionLockedError
			if errors.As(err, &locked) {
				return m, "Sessões\n" + locked.Error()
			}
			return m, "Sessões\nerro: " + err.Error()
		}
		m.releaseSessionLock()
		m.sessionLock = lock
	}
	events, err := m.resumeEvents(session.SessionID)
	if err != nil {
		return m, "Sessões\nerro: " + err.Error()
	}

	rawUsageEvents, err := m.sessionStore.ReadEvents(session.SessionID)
	if err != nil {
		return m, "Sessões\nerro: " + err.Error()
	}

	previousID := m.activeSession.SessionID
	m.activeSession = *session
	m.continuation = turnContinuation{}
	m.resumedExact = false
	m.reconstructedResume = false
	m.pendingSessionTitle = ""
	m.sessionEvents = append([]sessions.Event{}, events...)
	var compactedAfterMain bool
	m.lastUsage, m.lastUsageSeen, m.lastUsageReceipt, compactedAfterMain = sessionUsageFromEvents(rawUsageEvents)
	m = m.seedUsageFromSessionEvents(rawUsageEvents)
	m.hasPostCompactTokens = compactedAfterMain
	m.postCompactTokens = 0
	if compactedAfterMain {
		m.postCompactTokens = compactedContextTokens(nil, events, 0)
		m.meterLive = false
	} else {
		m.meterLive = m.lastUsageSeen
	}
	m.streamUsage = qgruntime.Usage{}
	m.lastCompletedRate = strings.TrimSpace(m.lastUsageReceipt.meta["rate"])
	if m.providerName == "" {
		m.providerName = session.Provider
	}
	if m.modelName == "" {
		m.modelName = session.ModelID
	}
	resumeWarnings := []string{}
	if m.snapshotWriter != nil {
		m.snapshotWriter.Flush(2 * time.Second)
	}
	snap, snapErr := m.sessionStore.ReadContinuation(session.SessionID)
	switch {
	case snapErr != nil:
		m = m.setReconstructedContinuation(events, "Histórico salvo inválido; retomada com o histórico salvo.")
	case snap == nil:
		fork := session.SessionKind == sessions.SessionKindFork
		if fork {
			m = m.setReconstructedContinuation(events, "Sessão bifurcada: retomada com o histórico salvo; imagens e raciocínio anteriores não voltam.")
		} else {
			m = m.setReconstructedContinuation(events, "Sessão antiga: retomada com o histórico salvo; imagens e raciocínio anteriores não voltam.")
		}
	default:
		fresh, _, _ := m.sessionStore.CheckContinuationFresh(session.SessionID, snap)
		goalMatch := snap.GoalKey == goalKeyForSession(*session)
		switch sessions.DecideResumeVerdict(snap, nil, fresh, goalMatch) {
		case sessions.ContExact:
			m = m.loadExactSnapshot(session, snap, keepModel, &resumeWarnings)
		default:
			m = m.setReconstructedContinuation(events, "A conversa mudou desde o último salvamento; retomada com o histórico salvo.")
		}
	}
	if m.resumedExact {
		if recovered, err := m.sessionStore.BackfillOrphanResults(session.SessionID, snapForBackfill(m.continuation)); err == nil && recovered > 0 {
			if refreshed, err := m.sessionStore.Get(session.SessionID); err == nil && refreshed != nil {
				m.activeSession = *refreshed
			}
			if reloaded, err := m.resumeEvents(session.SessionID); err == nil {
				events = reloaded
				m.sessionEvents = append([]sessions.Event{}, events...)
			}
			if file, err := m.sessionStore.ReadContinuation(session.SessionID); err == nil && file != nil {
				file.EventSeq = m.activeSession.EventCount
				m.persistSnapshot(*file)
			}
			resumeWarnings = append(resumeWarnings, formatRecoveredTurnNotice(recovered))
		}
	}
	loopsCleared := 0
	if session.SessionID != previousID {
		m, loopsCleared = m.clearLoopsForSessionSwitch()
	}

	rows := initialTranscript()
	rows = appendRow(rows, rowSystem, m.formatResumeSummary(m.activeSession, len(events)))
	if m.reconstructedResume {
		rows = appendRow(rows, rowSystem, m.reconstructNotice)
	}
	for _, warning := range resumeWarnings {
		rows = appendRow(rows, rowSystem, warning)
	}
	if loopsCleared > 0 {
		rows = appendRow(rows, rowSystem, fmt.Sprintf("Stopped %d loop(s) tied to the previous session.", loopsCleared))
	}
	rows = appendTranscriptRowsDedup(rows, transcriptRowsFromSessionEvents(events))
	rows = withMediaImageRows(rows, m.cwd)
	m.transcript = rows
	m.resetFlushFrontier("· retomada ·")
	m = m.syncPeerIdentity()
	return m, ""
}

func snapForBackfill(c turnContinuation) *sessions.ContinuationSnapshot {
	return &sessions.ContinuationSnapshot{
		SessionID: c.sessionID,
		ModelID:   c.modelID,
		Messages:  c.messages,
	}
}

func (m model) loadExactSnapshot(session *sessions.Metadata, snap *sessions.ContinuationSnapshot, keepModel bool, resumeWarnings *[]string) model {
	m.continuation = turnContinuation{}
	m.resumedExact = false
	effectiveModel := m.modelName
	if recorded := strings.TrimSpace(snap.ModelID); keepModel && recorded != "" && !strings.EqualFold(recorded, effectiveModel) {
		*resumeWarnings = append(*resumeWarnings, fmt.Sprintf("sessão retomada no modelo %s (de --model), em vez do modelo gravado %s", effectiveModel, recorded))
	}
	if recorded := strings.TrimSpace(snap.Provider); !keepModel && recorded != "" && !strings.EqualFold(recorded, strings.TrimSpace(m.providerName)) {
		restored, warn, ok := m.restoreSnapshotProvider(recorded)
		if !ok {
			*resumeWarnings = append(*resumeWarnings, warn)
		} else {
			m = restored
			effectiveModel = m.modelName
		}
	}
	if target := strings.TrimSpace(snap.ModelID); !keepModel && target != "" && !strings.EqualFold(target, effectiveModel) {
		restored, warn, ok := m.restoreSnapshotModel(target)
		if !ok {
			*resumeWarnings = append(*resumeWarnings, warn)
		} else {
			m = restored
			effectiveModel = m.modelName
		}
	}
	if strings.TrimSpace(snap.ReasoningEffort) != "" {
		m.reasoningEffort = modelregistry.ReasoningEffort(snap.ReasoningEffort)
		if registry, err := modelregistry.DefaultRegistry(); err == nil {
			if target, ok := m.resolveModelSwitchTarget(registry, effectiveModel); ok {
				var dropped bool
				m, dropped = m.reconcileEffortForModelSwitch(target.reasoningEfforts, target.entry != nil)
				if dropped {
					*resumeWarnings = append(*resumeWarnings, "nível de raciocínio "+strings.TrimSpace(snap.ReasoningEffort)+" indisponível no modelo "+effectiveModel+", redefinido para automático")
				}
			}
		}
	}
	filtered := sessions.FilterContinuationForModel(sessions.RepairOrphanToolCalls(snap.Messages), snap.ModelID, effectiveModel)
	if recorded := strings.TrimSpace(snap.Provider); recorded != "" && recorded != strings.TrimSpace(m.providerName) {
		filtered = sessions.FilterContinuationForProviderSwitch(filtered)
	}
	if m.hasPostCompactTokens {
		m.postCompactTokens = compactedContextTokens(filtered, m.sessionEvents, m.postCompactTokens)
	}
	if tokens := m.contextFootprintTokens(); tokens > 0 {
		if window := modelregistry.AgentContextWindow(m.modelContextWindow(effectiveModel)); window > 0 && tokens*10 >= window*7 {
			*resumeWarnings = append(*resumeWarnings, fmt.Sprintf("contexto atual (%d tokens) ocupa a maior parte da janela do modelo %s; rode /compact para liberar espaço", tokens, effectiveModel))
		}
	}
	m.continuation = turnContinuation{
		sessionID:   session.SessionID,
		modelID:     effectiveModel,
		goalKey:     goalKeyForSession(*session),
		messages:    filtered,
		loadedTools: append([]string(nil), snap.LoadedTools...),
		runID:       snap.RunID,
	}
	m.resumedExact = true
	return m
}

func (m model) restoreSnapshotModel(targetModelID string) (model, string, bool) {
	registry, err := modelregistry.DefaultRegistry()
	if err != nil {
		return m, "modelo " + targetModelID + " indisponível (" + err.Error() + "), mantido " + displayValue(m.modelName, "atual"), false
	}
	target, ok := m.resolveModelSwitchTarget(registry, targetModelID)
	if !ok {
		return m, "modelo QG desconhecido " + strconv.Quote(targetModelID) + ", mantido " + displayValue(m.modelName, "atual"), false
	}
	if target.entry != nil && !target.entry.ConversationUsable() {
		return m, target.modelID + " não é um modelo de conversa (tipo " + target.entry.Type.DisplayName() + "), mantido " + displayValue(m.modelName, "atual"), false
	}
	if !config.HasProviderProfile(m.providerProfile) {
		return m, "nenhum perfil de provedor disponível para trocar de modelo, mantido " + displayValue(m.modelName, "atual"), false
	}
	if m.newProvider == nil {
		return m, "provedor não pode ser reconstruído nesta sessão, mantido " + displayValue(m.modelName, "atual"), false
	}
	nextProfile := m.providerProfile
	if provider, ok := m.activeProviderDescriptor(); ok {
		nextProfile = m.normalizeProfileForProvider(provider)
	}
	nextProfile.Model = target.modelID
	nextProfile = m.profileWithCredential(nextProfile)
	metadata, err := providers.ResolveRuntimeMetadata(nextProfile, providers.Options{})
	if err != nil {
		return m, "modelo " + target.modelID + " indisponível (" + err.Error() + "), mantido " + displayValue(m.modelName, "atual"), false
	}
	nextProvider, err := m.newProvider(nextProfile)
	if err != nil {
		return m, "modelo " + target.modelID + " indisponível (" + err.Error() + "), mantido " + displayValue(m.modelName, "atual"), false
	}
	m, err = m.applySwitchedProvider(nextProfile, metadata, nextProvider, target.modelID)
	if err != nil {
		return m, "modelo " + target.modelID + " indisponível (" + err.Error() + "), mantido " + displayValue(m.modelName, "atual"), false
	}
	m.activeSession.ModelID = target.modelID
	m.activeSession.Provider = m.providerName
	var dropped bool
	m, dropped = m.reconcileEffortForModelSwitch(target.reasoningEfforts, target.entry != nil)
	_ = dropped
	return m, "", true
}

func (m model) restoreSnapshotProvider(recorded string) (model, string, bool) {
	recorded = strings.TrimSpace(recorded)
	current := strings.TrimSpace(m.providerName)
	if current == "" {
		current = strings.TrimSpace(m.providerProfile.Name)
	}
	fail := func(reason string) (model, string, bool) {
		return m, fmt.Sprintf("o snapshot foi gravado no provedor %s; a sessão atual usa %s — %s", recorded, current, reason), false
	}
	configPath := strings.TrimSpace(m.userConfigPath)
	if configPath == "" {
		if path, err := config.DefaultUserConfigPath(); err == nil {
			configPath = strings.TrimSpace(path)
		}
	}
	if configPath == "" {
		return fail("não encontrei o caminho do config.json do qg")
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		return fail("não consegui ler o config.json do qg: " + err.Error())
	}
	var cfg config.FileConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fail("o config.json do qg não pôde ser interpretado: " + err.Error())
	}
	var stored *config.ProviderProfile
	for index := range cfg.Providers {
		if strings.EqualFold(strings.TrimSpace(cfg.Providers[index].Name), recorded) {
			stored = &cfg.Providers[index]
			break
		}
	}
	if stored == nil {
		return fail("o perfil do provedor não está salvo no config.json")
	}
	profile := *stored
	if descriptor, ok := m.descriptorForProfile(profile); ok {
		if strings.TrimSpace(profile.BaseURL) == "" {
			profile.BaseURL = descriptor.DefaultBaseURL
		}
		if strings.TrimSpace(string(profile.ProviderKind)) == "" {
			profile.ProviderKind = providerWizardProviderKind(descriptor)
		}
		if strings.TrimSpace(profile.APIFormat) == "" {
			profile.APIFormat = providerWizardAPIFormat(descriptor)
		}
		if len(descriptor.AuthEnvVars) > 0 && strings.TrimSpace(profile.APIKeyEnv) == "" {
			profile.APIKeyEnv = descriptor.AuthEnvVars[0]
		}
	}
	profile = m.profileWithCredential(profile)
	if m.newProvider == nil {
		return fail("o provedor não pode ser reconstruído nesta sessão")
	}
	metadata, err := providers.ResolveRuntimeMetadata(profile, providers.Options{})
	if err != nil {
		return fail("o provedor não está disponível: " + err.Error())
	}
	nextProvider, err := m.newProvider(profile)
	if err != nil {
		return fail("não consegui reconstruir o provedor: " + err.Error())
	}
	m, err = m.applySwitchedProvider(profile, metadata, nextProvider, m.modelName)
	if err != nil {
		return fail("não consegui reconstruir o provedor: " + err.Error())
	}
	m.activeSession.Provider = m.providerName
	return m, "", true
}

func (m model) rewriteSnapshotFromEvents() model {
	if m.sessionStore == nil || m.activeSession.SessionID == "" {
		return m
	}
	msgs := sessions.RepairOrphanToolCalls(sessions.ReconstructContinuationMessages(m.sessionEvents))
	if len(msgs) == 0 {
		m.continuation = turnContinuation{}
		_ = m.sessionStore.InvalidateContinuation(m.activeSession.SessionID)
		return m
	}
	loaded := append([]string(nil), m.continuation.loadedTools...)
	if len(loaded) == 0 {
		if snap, err := m.sessionStore.ReadContinuation(m.activeSession.SessionID); err == nil && snap != nil && len(snap.LoadedTools) > 0 {
			loaded = append([]string(nil), snap.LoadedTools...)
		}
	}
	m.continuation = turnContinuation{
		sessionID:   m.activeSession.SessionID,
		modelID:     m.modelName,
		goalKey:     goalKeyForSession(m.activeSession),
		messages:    msgs,
		loadedTools: loaded,
	}
	snap := sessions.ContinuationSnapshot{
		SessionID: m.activeSession.SessionID, ModelID: m.modelName,
		Provider: m.providerName, ReasoningEffort: string(m.reasoningEffort),
		GoalKey: goalKeyForSession(m.activeSession), EventSeq: m.activeSession.EventCount,
		Messages: msgs, LoadedTools: loaded,
	}
	m.persistSnapshot(snap)
	return m
}

func (m model) persistSnapshot(snap sessions.ContinuationSnapshot) {
	if m.snapshotWriter != nil {
		m.snapshotWriter.QueueRewrite(snap)
		return
	}
	_ = m.sessionStore.WriteContinuation(snap)
}

func (m model) setReconstructedContinuation(events []sessions.Event, notice string) model {
	m.continuation = turnContinuation{}
	m.resumedExact = false
	msgs := sessions.RepairOrphanToolCalls(sessions.ReconstructContinuationMessages(events))
	if len(msgs) > 0 {
		m.continuation = turnContinuation{
			sessionID: m.activeSession.SessionID,
			modelID:   m.modelName,
			goalKey:   goalKeyForSession(m.activeSession),
			messages:  msgs,
		}
	}
	m.reconstructedResume = true
	m.reconstructNotice = notice
	return m
}

func formatRecoveredTurnNotice(recovered int) string {
	if recovered == 1 {
		return "Turno interrompido recuperado: 1 passo restaurado."
	}
	return fmt.Sprintf("Turno interrompido recuperado: %d passos restaurados.", recovered)
}

func (m model) sessionPrompt(prompt string) string {
	if m.activeSession.SessionID == "" || len(m.sessionEvents) == 0 {
		return prompt
	}
	formatted := sessions.FormatExecPrompt(prompt, sessions.PreparedExec{
		Mode:          sessions.ModeResume,
		Session:       m.activeSession,
		ContextEvents: append([]sessions.Event{}, m.sessionEvents...),
	})
	if m.activeSession.SessionKind == sessions.SessionKindSide {
		return btwContextBoundary + "\n\n" + formatted
	}
	return formatted
}

func (m model) resolveResumeSession(args string) (*sessions.Metadata, error) {
	if strings.EqualFold(args, "latest") {
		latest, err := m.latestResumableInWorkspace()
		if err != nil {
			return nil, err
		}
		if latest == nil {
			return nil, errors.New("nenhuma sessão do qg disponível para retomar")
		}
		return latest, nil
	}

	session, err := m.sessionStore.Get(args)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, fmt.Errorf("sessão do qg não encontrada: %s", args)
	}
	if !sessions.IsResumableKind(session.SessionKind) {
		return nil, fmt.Errorf("sessão do qg não pode ser retomada: %s", args)
	}
	return session, nil
}

func (m model) resumeEvents(sessionID string) ([]sessions.Event, error) {
	events, err := m.sessionStore.ReadRehydratedEvents(sessionID)
	if err == nil {
		return events, nil
	}
	raw, rawErr := m.sessionStore.ReadEvents(sessionID)
	if rawErr != nil {
		return nil, rawErr
	}
	return raw, nil
}

func (m model) formatResumeSummary(session sessions.Metadata, eventCount int) string {
	modelLine := "modelo: " + displayValue(m.modelName, "nenhum")
	if recorded := strings.TrimSpace(session.ModelID); recorded != "" && !strings.EqualFold(recorded, m.modelName) {
		modelLine += "  (registrado: " + recorded + ")"
	}
	providerLine := "provedor: " + displayValue(m.providerName, "nenhum")
	if recorded := strings.TrimSpace(session.Provider); recorded != "" && !strings.EqualFold(recorded, m.providerName) {
		providerLine += "  (registrado: " + recorded + ")"
	}
	lines := []string{
		"id: " + session.SessionID,
		"título: " + displayValue(session.Title, "sem título"),
		modelLine,
		providerLine,
		fmt.Sprintf("eventos: %d", eventCount),
	}
	if session.Goal != nil {
		goalLine := "goal: " + string(session.Goal.Status) + " — " + session.Goal.Objective
		if session.Goal.Status == sessions.GoalStatusActive {
			goalLine += " (run /goal resume to continue)"
		}
		lines = append(lines, goalLine)
	}
	return renderCommandOutput(commandOutput{
		Title:  "Sessão do QG retomada",
		Status: commandStatusOK,
		Sections: []commandSection{{
			Title: "Sessão",
			Lines: lines,
		}},
	})
}

func (m model) newSessionPicker() *commandPicker {
	if m.sessionStore == nil {
		return nil
	}
	metas, err := m.sessionStore.ListResumable()
	if err != nil || len(metas) == 0 {
		return nil
	}
	now := m.now()
	items := make([]pickerItem, 0, len(metas))
	for _, meta := range metas {
		if !sessionMatchesWorkspace(meta.Cwd, m.cwd) {
			continue
		}
		if meta.EventCount == 0 {
			continue
		}
		if !m.sessionHasResumableContent(meta.SessionID) {
			continue
		}
		label := displayValue(sanitizeCardField(meta.Title), "sem título")
		if when := relativeAge(meta.UpdatedAt, now); when != "" {
			label = sessionPickerLabel(when, label)
		}
		items = append(items, pickerItem{
			Label:  label,
			Value:  meta.SessionID,
			Detail: m.sessionPickerDetail(meta),
		})
	}
	if len(items) == 0 {
		return nil
	}
	return &commandPicker{
		kind:     pickerSession,
		title:    "Retomar uma sessão",
		items:    items,
		allItems: append([]pickerItem{}, items...),
		selected: 0,
	}
}

const sessionPickerTimeWidth = len("2006-01-02")

func sessionPickerLabel(when, title string) string {
	return fmt.Sprintf("%-*s  %s", sessionPickerTimeWidth, when, title)
}

func (m model) sessionPickerDetail(meta sessions.Metadata) string {
	parts := make([]string, 0, 3)
	if project := displayPath(m.cwd, meta.Cwd); project != "" {
		parts = append(parts, project)
	}
	if modelID := strings.TrimSpace(meta.ModelID); modelID != "" {
		parts = append(parts, modelID)
	}
	if status := sessionPickerStatus(meta); status != "" {
		parts = append(parts, status)
	}
	return sanitizeCardField(strings.Join(parts, " · "))
}

func sessionPickerStatus(meta sessions.Metadata) string {
	if tag := strings.TrimSpace(meta.Tag); tag != "" {
		return tag
	}
	if meta.SessionKind == sessions.SessionKindFork {
		return "fork"
	}
	return ""
}

func (m model) latestResumableInWorkspace() (*sessions.Metadata, error) {
	metas, err := m.sessionStore.ListResumable()
	if err != nil {
		return nil, err
	}
	for i := range metas {
		if !sessionMatchesWorkspace(metas[i].Cwd, m.cwd) {
			continue
		}
		if metas[i].EventCount == 0 {
			continue
		}
		if !m.sessionHasResumableContent(metas[i].SessionID) {
			continue
		}
		return &metas[i], nil
	}
	return nil, nil
}

func sessionMatchesWorkspace(sessionCwd, workspaceCwd string) bool {
	sessionCwd = strings.TrimSpace(sessionCwd)
	workspaceCwd = strings.TrimSpace(workspaceCwd)
	if sessionCwd == "" || workspaceCwd == "" {
		return true
	}
	a := filepath.Clean(sessionCwd)
	b := filepath.Clean(workspaceCwd)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func (m model) sessionHasResumableContent(sessionID string) bool {
	events, err := m.sessionStore.ReadEvents(sessionID)
	if err != nil {
		return true
	}
	return eventsHaveResumableContent(events)
}

func eventsHaveResumableContent(events []sessions.Event) bool {
	for _, event := range events {
		switch event.Type {
		case sessions.EventToolCall, sessions.EventToolResult:
			return true
		case sessions.EventMessage:
			payload := sessionPayload(event)
			if strings.EqualFold(payloadString(payload, "role"), "user") {
				continue
			}
			content := strings.TrimSpace(payloadString(payload, "content"))
			if content != "" && !agent.IsNoProgressStop(content) {
				return true
			}
		}
	}
	return false
}

func (m model) openSessionPicker() (model, bool) {
	keepsFlagModel := m.resumeKeepsFlagModel
	m.resumeKeepsFlagModel = false
	picker := m.newSessionPicker()
	if picker == nil {
		return m, false
	}
	picker.keepsFlagModel = keepsFlagModel
	m.picker = picker
	return m, true
}

func transcriptRowsFromSessionEvents(events []sessions.Event) []transcriptRow {
	rows := []transcriptRow{}
	callSeq := map[string]int{}
	specialistToolCalls := map[string]bool{}
	for _, event := range events {
		if event.Type == sessions.EventSpecialistStart {
			if id := payloadString(sessionPayload(event), "toolCallId"); id != "" {
				specialistToolCalls[id] = true
			}
		}
	}
	for _, event := range events {
		payload := sessionPayload(event)
		switch event.Type {
		case sessions.EventUsage:
			if label := payloadString(payload, "call_label"); label != "" {
				meta := map[string]string{"model": payloadString(payload, "model"), "amount": payloadString(payload, "cost_exact"), "currency": payloadString(payload, "cost_currency"), "tokens": payloadString(payload, "call_tokens")}
				if rate := resumeUsageRate(payload); rate != "" {
					meta["rate"] = rate
				}
				rows = append(rows, transcriptRow{kind: rowSystem, tool: "model-usage", id: event.ID, text: label, meta: meta})
			}

		case sessions.EventMessage:
			role := strings.ToLower(payloadString(payload, "role"))
			if role == "user" && payloadString(payload, "origin") == "cross_session" {
				from := payloadString(payload, "from")
				content := payloadString(payload, "displayContent")
				if content == "" {
					content = payloadString(payload, "content")
				}
				rows = append(rows, peerTranscriptRow(from, content))
				continue
			}
			switch role {
			case "ask_user":
				rows = append(rows, askUserTranscriptRow(askUserRequestFromPayload(payload)))
				continue
			case "ask_user_answers":
				if text := askUserAnswersText(payload); text != "" {
					rows = append(rows, transcriptRow{kind: rowSystem, text: text})
				}
				continue
			}
			content := payloadString(payload, "content")
			if content == "" {
				continue
			}
			switch role {
			case "user":
				rows = append(rows, transcriptRow{kind: rowUser, text: content, attachments: attachmentSummaryFromPayload(payload)})
			case "assistant":
				rows = append(rows, transcriptRow{kind: rowAssistant, text: content, final: true})
			default:
				rows = append(rows, transcriptRow{kind: rowSystem, text: content})
			}
		case sessions.EventToolCall:
			name := payloadString(payload, "name")
			if name == "" {
				name = "unknown"
			}
			id := firstNonEmptyString(payloadString(payload, "toolCallId"), payloadString(payload, "id"))
			if name == "Task" && specialistToolCalls[id] {
				continue
			}
			callSeq[id]++
			rows = append(rows, transcriptRow{
				kind:   rowToolCall,
				id:     effectiveToolRowID(id, callSeq[id]),
				text:   "tool call: " + name,
				tool:   name,
				detail: argHint(payloadString(payload, "arguments")),
				arg:    argHintSecondary(payloadString(payload, "arguments")),
			})
		case sessions.EventPermission, sessions.EventPermissionRequest, sessions.EventPermissionDecision:
			event := permissionEventFromPayload(payload)
			if permissionEventIsNoteworthy(event) {
				rows = append(rows, permissionTranscriptRow(event))
			}
		case sessions.EventToolResult:
			name := payloadString(payload, "name")
			if name == "" {
				name = "unknown"
			}
			id := firstNonEmptyString(payloadString(payload, "toolCallId"), payloadString(payload, "id"))
			if name == "Task" && specialistToolCalls[id] {
				continue
			}
			status := tools.Status(payloadString(payload, "status"))
			if status == "" {
				status = tools.StatusOK
			}
			output := payloadString(payload, "output")
			detail := payloadString(payload, "displayPreview")
			if detail == "" {
				detail = output
			}
			meta := payloadStringMap(payload, "meta")
			rows = append(rows, transcriptRow{
				kind:            rowToolResult,
				id:              effectiveToolRowID(id, callSeq[id]),
				text:            fmt.Sprintf("tool result: %s %s %s", name, status, truncateTUIOutput(output, tuiToolOutputLimit)),
				tool:            name,
				status:          status,
				detail:          withMediaCaption(name, detail, meta),
				meta:            meta,
				changedFiles:    payloadStringSlice(payload, "changedFiles"),
				changeSummaries: payloadExecutionChanges(payload, "changeSummaries"),
			})
		case sessions.EventError:
			if message := payloadString(payload, "message"); message != "" {
				rows = append(rows, transcriptRow{kind: rowError, text: message})
			}
		case sessions.EventCompaction:
			if summary := payloadString(payload, "summary"); summary != "" {
				rows = append(rows, transcriptRow{kind: rowSystem, text: summary})
			}
		case sessions.EventSessionFork:
			parentID := payloadString(payload, "parentSessionId")
			if parentID != "" {
				rows = append(rows, transcriptRow{kind: rowSystem, text: "sessão derivada de: " + parentID})
			}
		case sessions.EventSpecialistStart:
			info := specialistInfoFromPayload(payload)
			if info != nil {
				rows = append(rows, transcriptRow{kind: rowSpecialist, specialistInfo: info})
			}
		case sessions.EventSpecialistStop:
			info := specialistInfoFromPayload(payload)
			if info != nil {
				found := false
				for i := range rows {
					if rows[i].kind == rowSpecialist && rows[i].specialistInfo != nil &&
						rows[i].specialistInfo.childSessionID == info.childSessionID {
						rows[i].specialistInfo = info
						found = true
						break
					}
				}
				if !found {
					rows = append(rows, transcriptRow{kind: rowSpecialist, specialistInfo: info})
				}
			}
		}
	}
	return rows
}

func sessionPayload(event sessions.Event) map[string]any {
	payload := map[string]any{}
	if len(event.Payload) == 0 {
		return payload
	}
	_ = json.Unmarshal(event.Payload, &payload)
	return payload
}

func permissionEventFromPayload(payload map[string]any) agent.PermissionEvent {
	name := payloadString(payload, "name")
	if name == "" {
		name = payloadString(payload, "toolName")
	}
	event := agent.PermissionEvent{
		ToolCallID:        firstNonEmptyString(payloadString(payload, "toolCallId"), payloadString(payload, "id")),
		ToolName:          name,
		Action:            agent.PermissionAction(payloadString(payload, "action")),
		DecisionAction:    agent.PermissionDecisionAction(payloadString(payload, "decisionAction")),
		Permission:        payloadString(payload, "permission"),
		PermissionGranted: payloadBool(payload, "permissionGranted"),
		PermissionMode:    agent.PermissionMode(payloadString(payload, "permissionMode")),
		Autonomy:          payloadString(payload, "autonomy"),
		SideEffect:        payloadString(payload, "sideEffect"),
		Reason:            payloadString(payload, "reason"),
		Scope:             payloadString(payload, "scope"),
		DecisionReason:    payloadString(payload, "decisionReason"),
		GrantMatched:      payloadBool(payload, "grantMatched"),
	}
	if risk, ok := payloadMap(payload, "risk"); ok {
		event.Risk = sandbox.Risk{
			Level:  sandbox.RiskLevel(payloadString(risk, "level")),
			Reason: payloadString(risk, "reason"),
		}
	}
	if block, ok := payloadMap(payload, "block"); ok {
		event.Block = &sandbox.Block{
			Code:        sandbox.BlockCode(payloadString(block, "code")),
			ToolName:    payloadString(block, "toolName"),
			Action:      sandbox.Action(payloadString(block, "action")),
			Risk:        event.Risk,
			Path:        payloadString(block, "path"),
			Reason:      payloadString(block, "reason"),
			Recoverable: payloadBool(block, "recoverable"),
		}
		if nestedRisk, ok := payloadMap(block, "risk"); ok {
			event.Block.Risk = sandbox.Risk{
				Level:  sandbox.RiskLevel(payloadString(nestedRisk, "level")),
				Reason: payloadString(nestedRisk, "reason"),
			}
		}
	}
	return event
}

func askUserRequestFromPayload(payload map[string]any) agent.AskUserRequest {
	request := agent.AskUserRequest{
		ToolCallID: payloadString(payload, "toolCallId"),
		Header:     payloadString(payload, "header"),
	}
	raw, ok := payload["questions"].([]any)
	if !ok {
		return request
	}
	for _, entry := range raw {
		fields, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		question := agent.AskUserQuestion{
			Question:    payloadString(fields, "question"),
			MultiSelect: payloadBool(fields, "multiSelect"),
		}
		if options, ok := fields["options"].([]any); ok {
			for _, option := range options {
				if text, ok := option.(string); ok {
					question.Options = append(question.Options, text)
				}
			}
		}
		request.Questions = append(request.Questions, question)
	}
	return request
}

func askUserAnswersText(payload map[string]any) string {
	raw, ok := payload["answers"].([]any)
	if !ok {
		return ""
	}
	lines := make([]string, 0, len(raw))
	for index, entry := range raw {
		text, _ := entry.(string)
		if strings.TrimSpace(text) == "" {
			text = "(skipped)"
		}
		lines = append(lines, fmt.Sprintf("%d. %s", index+1, text))
	}
	if len(lines) == 0 {
		return ""
	}
	return "Answers\n" + strings.Join(lines, "\n")
}

func payloadString(payload map[string]any, key string) string {
	value := payload[key]
	switch typed := value.(type) {
	case string:
		return typed
	case float64, bool:
		return fmt.Sprint(typed)
	case nil:
		return ""
	default:
		data, err := json.Marshal(typed)
		if err != nil {
			return ""
		}
		return string(data)
	}
}

func payloadInt(payload map[string]any, key string) int {
	return int(payloadInt64(payload, key))
}

func payloadInt64(payload map[string]any, key string) int64 {
	switch typed := payload[key].(type) {
	case int:
		return int64(typed)
	case int64:
		return typed
	case float64:
		return int64(typed)
	default:
		return 0
	}
}

func resumeUsageRate(payload map[string]any) string {
	return usageRateText(payloadInt(payload, "completionTokens"), time.Duration(payloadInt64(payload, "call_elapsed_ns")))
}

func payloadStringSlice(payload map[string]any, key string) []string {
	switch typed := payload[key].(type) {
	case []string:
		return typed
	case []any:
		out := make([]string, 0, len(typed))
		for _, v := range typed {
			if s, ok := v.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	default:
		return nil
	}
}

func payloadStringMap(payload map[string]any, key string) map[string]string {
	value, ok := payloadMap(payload, key)
	if !ok {
		return nil
	}
	out := make(map[string]string, len(value))
	for name, raw := range value {
		if text, ok := raw.(string); ok {
			out[name] = text
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func payloadExecutionChanges(payload map[string]any, key string) []execution.Change {
	value, ok := payload[key]
	if !ok {
		return nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	var changes []execution.Change
	if err := json.Unmarshal(data, &changes); err != nil {
		return nil
	}
	return changes
}

func payloadBool(payload map[string]any, key string) bool {
	value := payload[key]
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		return strings.EqualFold(strings.TrimSpace(typed), "true")
	default:
		return false
	}
}

func attachmentSummaryFromPayload(payload map[string]any) transcriptAttachmentSummary {
	attachments, ok := payloadMap(payload, "attachments")
	if !ok {
		return transcriptAttachmentSummary{}
	}
	return transcriptAttachmentSummary{
		images:    payloadNonNegativeInt(attachments, "images"),
		documents: payloadNonNegativeInt(attachments, "documents"),
		videos:    payloadVideoSummaries(attachments),
	}
}

func payloadVideoSummaries(payload map[string]any) []videoAttachmentSummary {
	raw, ok := payload["videos"].([]any)
	if !ok {
		return nil
	}
	out := make([]videoAttachmentSummary, 0, len(raw))
	for _, item := range raw {
		if len(out) >= persistedAttachmentCountLimit {
			break
		}
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		frames, ok := entry["frames"].(float64)
		if !ok || frames <= 0 || frames != math.Trunc(frames) {
			continue
		}
		if frames > persistedAttachmentCountLimit {
			frames = persistedAttachmentCountLimit
		}
		gif, _ := entry["gif"].(bool)
		out = append(out, videoAttachmentSummary{frames: int(frames), gif: gif})
	}
	return out
}

func payloadNonNegativeInt(payload map[string]any, key string) int {
	value, ok := payload[key].(float64)
	if !ok || value <= 0 || value != math.Trunc(value) {
		return 0
	}
	if value > persistedAttachmentCountLimit {
		return persistedAttachmentCountLimit
	}
	return int(value)
}

func payloadMap(payload map[string]any, key string) (map[string]any, bool) {
	value, ok := payload[key].(map[string]any)
	return value, ok
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func specialistInfoFromPayload(payload map[string]any) *specialistInfo {
	childSessionID := payloadString(payload, "childSessionId")
	if childSessionID == "" {
		return nil
	}
	info := &specialistInfo{
		name:           payloadString(payload, "specialist"),
		description:    payloadString(payload, "description"),
		childSessionID: childSessionID,
	}
	statusStr := payloadString(payload, "status")
	switch statusStr {
	case "running":
		info.status = specialistRunning
	case "success":
		info.status = specialistCompleted
	case "completed":
		info.status = specialistCompleted
	default:
		info.status = parseSpecialistStatus(statusStr)
	}
	if errMsg := payloadString(payload, "error"); errMsg != "" {
		info.errorMsg = errMsg
	}
	return info
}
