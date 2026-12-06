package tui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/usage"
)

const (
	cacheWarmupDelay        = 4*time.Minute + 30*time.Second
	cacheWarmupMaxIdle      = 30 * time.Minute
	cacheWarmupMinCacheHit  = 0.8
	cacheWarmupCircuitInput = 1
)

type serializedStreamProvider struct {
	provider qgruntime.Provider
	mu       sync.Mutex
}

func cacheWarmupSerializeProvider(enabled bool, provider qgruntime.Provider) qgruntime.Provider {
	if !enabled {
		return provider
	}
	return serializeStreamProvider(provider)
}

func unserializeStreamProvider(provider qgruntime.Provider) qgruntime.Provider {
	if wrapped, ok := provider.(*serializedStreamProvider); ok {
		return wrapped.provider
	}
	return provider
}

func serializeStreamProvider(provider qgruntime.Provider) qgruntime.Provider {
	if provider == nil {
		return nil
	}
	if _, ok := provider.(*serializedStreamProvider); ok {
		return provider
	}
	return &serializedStreamProvider{provider: provider}
}

func (provider *serializedStreamProvider) StreamCompletion(ctx context.Context, request qgruntime.CompletionRequest) (<-chan qgruntime.StreamEvent, error) {
	provider.mu.Lock()
	stream, err := provider.provider.StreamCompletion(ctx, request)
	if err != nil {
		provider.mu.Unlock()
		return nil, err
	}
	out := make(chan qgruntime.StreamEvent)
	go func() {
		queue := []qgruntime.StreamEvent{}
		input := stream
		for {
			var send chan<- qgruntime.StreamEvent
			var next qgruntime.StreamEvent
			if len(queue) > 0 {
				send = out
				next = queue[0]
			}
			if input == nil && len(queue) == 0 {
				break
			}
			var receive <-chan qgruntime.StreamEvent
			if input != nil {
				receive = input
			}
			select {
			case event, ok := <-receive:
				if !ok {
					input = nil
					provider.mu.Unlock()
					continue
				}
				queue = append(queue, event)
			case send <- next:
				queue = queue[1:]
			}
		}
		close(out)
	}()
	return out, nil
}

type cacheWarmupState struct {
	seq               int
	sessionID         string
	modelID           string
	continuationModel string
	messages          []qgruntime.Message
	loadedTools       []string
	idleSince         time.Time
	scheduled         bool
	inFlight          bool
	warm              bool
	timerCancel       context.CancelFunc
	cancel            context.CancelFunc
}

type cacheWarmupTickMsg struct{ seq int }

type cacheWarmupDoneMsg struct {
	seq   int
	usage qgruntime.Usage
	err   error
}

func (m model) cancelCacheWarmup() model {
	state := m.cacheWarmup
	state.seq++
	if state.timerCancel != nil {
		state.timerCancel()
	}
	if state.cancel != nil {
		state.cancel()
	}
	m.cacheWarmup = cacheWarmupState{seq: state.seq}
	return m
}

func (m model) cacheWarmupBaseEligible() bool {
	return m.cacheWarmupEnabled &&
		!m.exiting &&
		m.provider != nil &&
		!m.pending &&
		m.activeRunID == 0 &&
		!m.compactInFlight &&
		m.noBlockingModal() &&
		strings.TrimSpace(m.composerValue()) == "" &&
		m.activeSession.SessionID != "" &&
		sessions.IsResumableKind(m.activeSession.SessionKind)
}

func (m model) lastMainCacheHitGood() bool {
	if len(m.cacheCalls) == 0 {
		return false
	}
	last := m.cacheCalls[len(m.cacheCalls)-1]
	if last.input <= 0 {
		return false
	}
	if strings.TrimSpace(last.modelID) != "" && strings.TrimSpace(m.modelName) != "" && !strings.EqualFold(last.modelID, m.modelName) {
		return false
	}
	return float64(last.cached)/float64(last.input) >= cacheWarmupMinCacheHit
}

func (m model) armCacheWarmup() (model, tea.Cmd) {
	m = m.cancelCacheWarmup()
	if !m.cacheWarmupBaseEligible() || !m.lastMainCacheHitGood() {
		return m, nil
	}
	continuation, ok := m.validContinuation()
	if !ok || len(continuation.messages) == 0 {
		return m, nil
	}
	now := m.now()
	seq := m.cacheWarmup.seq + 1
	m.cacheWarmup = cacheWarmupState{
		seq:               seq,
		sessionID:         m.activeSession.SessionID,
		modelID:           m.modelName,
		continuationModel: continuation.modelID,
		messages:          continuation.messages,
		loadedTools:       append([]string(nil), continuation.loadedTools...),
		idleSince:         now,
	}
	return m.scheduleCacheWarmup(cacheWarmupDelay)
}

func (m model) scheduleCacheWarmup(delay time.Duration) (model, tea.Cmd) {
	state := m.cacheWarmup
	if state.sessionID == "" || state.inFlight || delay <= 0 {
		return m, nil
	}
	if m.now().Sub(state.idleSince) >= cacheWarmupMaxIdle {
		return m.cancelCacheWarmup(), nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	state.timerCancel = cancel
	state.scheduled = true
	m.cacheWarmup = state
	seq := state.seq
	return m, func() tea.Msg {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
			return cacheWarmupTickMsg{seq: seq}
		case <-ctx.Done():
			return nil
		}
	}
}

func (m model) handleCacheWarmupTick(msg cacheWarmupTickMsg) (model, tea.Cmd) {
	state := m.cacheWarmup
	if msg.seq != state.seq || !state.scheduled || state.inFlight {
		return m, nil
	}
	state.scheduled = false
	if state.timerCancel != nil {
		state.timerCancel()
		state.timerCancel = nil
	}
	m.cacheWarmup = state
	if !m.cacheWarmupBaseEligible() || state.sessionID != m.activeSession.SessionID || state.modelID != m.modelName {
		return m.cancelCacheWarmup(), nil
	}
	now := m.now()
	if now.Sub(state.idleSince) >= cacheWarmupMaxIdle {
		return m.cancelCacheWarmup(), nil
	}
	if due := state.idleSince.Add(cacheWarmupDelay); now.Before(due) {
		return m.scheduleCacheWarmup(due.Sub(now))
	}
	request, err := m.buildCacheWarmupRequest(state)
	if err != nil {
		return m.cancelCacheWarmup(), nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	state.cancel = cancel
	state.inFlight = true
	m.cacheWarmup = state
	provider := m.provider
	turnSessions := qgruntime.TurnSessionProvider(nil)
	if m.newTurnSessionProvider != nil {
		turnSessions = m.newTurnSessionProvider(m.providerProfile, provider)
	}
	if turnSessions == nil {
		turnSessions = qgruntime.NewProviderTurnSessionProvider(provider, qgruntime.ProviderCapabilities{})
	}
	seq := state.seq
	return m, func() tea.Msg {
		usage, err := runCacheWarmup(ctx, turnSessions, request)
		return cacheWarmupDoneMsg{seq: seq, usage: usage, err: err}
	}
}

func runCacheWarmup(ctx context.Context, turnSessions qgruntime.TurnSessionProvider, request qgruntime.CompletionRequest) (qgruntime.Usage, error) {
	session, err := turnSessions.OpenTurnSession(ctx)
	if err != nil {
		return qgruntime.Usage{}, err
	}
	defer func() { _ = session.Close() }()
	_ = session.Prewarm(ctx)
	stream, err := session.Stream(ctx, request)
	if err != nil {
		return qgruntime.Usage{}, err
	}
	collected := qgruntime.CollectStream(ctx, stream)
	if collected.Err != nil {
		return collected.Usage, collected.Err
	}
	if collected.Error != "" {
		return collected.Usage, errors.New(collected.Error)
	}
	return collected.Usage, nil
}

func (m model) buildCacheWarmupRequest(state cacheWarmupState) (qgruntime.CompletionRequest, error) {
	options := m.agentOptions
	options.Registry = nil
	if m.activeLoopID == "" && sessions.IsResumableKind(m.activeSession.SessionKind) {
		options.Registry = m.goalRegistry()
	} else {
		options.Registry = cloneToolRegistry(m.registry)
	}
	if m.mediaCatalog != nil {
		if models := m.mediaCatalog.Models(); models != nil {
			options.MediaModels = models
		}
	}
	if m.activeLoopID == "" && sessions.IsResumableKind(m.activeSession.SessionKind) {
		options.SystemPrompt = m.goalSystemPrompt(options.SystemPrompt)
	}
	options.PermissionMode = m.permissionMode
	options.SessionID = m.activeSession.SessionID
	options.ProviderName = m.providerName
	options.Model = m.modelName
	options.ResponseStyle = m.responseStyle
	options.Cwd = m.cwd
	options.ContextWindow = modelregistry.AgentContextWindow(m.modelContextWindow(m.modelName))
	options.AutoCompactLimit = m.autoCompactLimit
	options.Continuation = nil
	options.ExtraUserMessages = nil
	options.Images = nil
	messages := sessions.FilterContinuationForModel(state.messages, state.continuationModel, m.modelName)
	return agent.CacheWarmupRequest(options, messages, state.loadedTools, m.cacheWarmupReasoningEffort())
}

func (m model) cacheWarmupReasoningEffort() string {
	efforts := m.availableReasoningEfforts()
	if len(efforts) == 0 {
		return ""
	}
	rank := func(effort modelregistry.ReasoningEffort) int {
		switch effort {
		case modelregistry.ReasoningEffortMinimal:
			return 0
		case modelregistry.ReasoningEffortLow:
			return 1
		case modelregistry.ReasoningEffortMedium:
			return 2
		case modelregistry.ReasoningEffortHigh:
			return 3
		case modelregistry.ReasoningEffortXHigh:
			return 4
		case modelregistry.ReasoningEffortMax:
			return 5
		case modelregistry.ReasoningEffortUltra:
			return 6
		default:
			return 99
		}
	}
	best := modelregistry.ReasoningEffort("")
	bestRank := 100
	for _, effort := range efforts {
		if effort == modelregistry.ReasoningEffortNone {
			continue
		}
		if r := rank(effort); r < bestRank {
			best = effort
			bestRank = r
		}
	}
	return string(best)
}

func (m model) handleCacheWarmupDone(msg cacheWarmupDoneMsg) (model, tea.Cmd) {
	state := m.cacheWarmup
	if msg.seq != state.seq || !state.inFlight {
		return m, nil
	}
	state.inFlight = false
	state.cancel = nil
	m.cacheWarmup = state
	if msg.usage.EffectiveInputTokens() > 0 || msg.usage.EffectiveOutputTokens() > 0 {
		m = m.recordCacheWarmupUsage(msg.usage)
	}
	if msg.err != nil {
		return m.cancelCacheWarmup(), nil
	}
	input := msg.usage.EffectiveInputTokens()
	if input < cacheWarmupCircuitInput || float64(msg.usage.CachedInputTokens)/float64(input) < cacheWarmupMinCacheHit {
		return m.cancelCacheWarmup(), nil
	}
	state = m.cacheWarmup
	state.warm = true
	m.cacheWarmup = state
	if !m.cacheWarmupBaseEligible() || state.sessionID != m.activeSession.SessionID || state.modelID != m.modelName {
		return m.cancelCacheWarmup(), nil
	}
	if m.now().Sub(state.idleSince) >= cacheWarmupMaxIdle {
		return m.cancelCacheWarmup(), nil
	}
	return m.scheduleCacheWarmup(cacheWarmupDelay)
}

func (m model) recordCacheWarmupUsage(event qgruntime.Usage) model {
	modelID := strings.TrimSpace(event.ModelID)
	if modelID == "" {
		modelID = strings.TrimSpace(m.modelName)
	}
	if m.usageTracker == nil || modelID == "" {
		return m
	}
	normalized, runtimeUsage, err := usage.Normalize(event)
	if err != nil {
		return m
	}
	record, recordErr := m.usageTracker.Record(usage.RecordInput{
		ModelID: modelID,
		Usage:   runtimeUsage,
		Source:  "tui-cache-warmup",
	})
	if recordErr != nil {
		if isUnpricedUsageError(recordErr) {
			m.unpricedRequests++
			m.unpricedTokens += normalized.TotalTokens
		}
		return m
	}
	if record.Cost.Currency == "" {
		m.unpricedRequests++
		m.unpricedTokens += normalized.TotalTokens
	}
	var info qgaccount.ModelInfo
	if found := m.apiModel(modelID); found != nil {
		info = *found
	}
	receipt := callUsageRow(0, m.cacheWarmup.seq, modelID, event, info)
	payload := usage.EventUsagePayload(event)
	payload["model"] = modelID
	payload["cacheWarmup"] = true
	payload["call_id"] = receipt.id
	payload["call_label"] = "aquecimento de cache"
	payload["call_tokens"] = receipt.meta["tokens"]
	payload["cost_exact"] = receipt.meta["amount"]
	payload["cost_currency"] = receipt.meta["currency"]
	payload["call_elapsed_ns"] = event.Elapsed.Nanoseconds()
	next, appendErr := m.appendSessionEvent(sessions.EventUsage, payload)
	if appendErr == nil {
		return next
	}
	return m
}
