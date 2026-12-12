package acp

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"

	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodeldiscovery"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

type Deps struct {
	ResolveConfig        func(workspaceRoot string, overrides config.Overrides) (config.ResolvedConfig, error)
	DiscoverModels       func(context.Context, config.ProviderProfile) ([]providermodeldiscovery.Model, error)
	NewProvider          func(profile config.ProviderProfile) (qgruntime.Provider, error)
	RunAgent             func(ctx context.Context, prompt string, provider qgruntime.Provider, opts agent.Options) (agent.Result, error)
	BuildWorkspace       func(ctx context.Context, workspaceRoot string, resolved config.ResolvedConfig, mode agent.PermissionMode) (*Workspace, error)
	ResolveWorkspaceRoot func(cwd string) (string, error)
	PersistEvents        func(sessionID string, inputs []sessions.AppendEventInput) error
	Store                *sessions.Store
	AgentInfo            Implementation
}

type Workspace struct {
	Registry       *tools.Registry
	Sandbox        *sandbox.Engine
	DeferThreshold int
	MediaCatalog   *agent.MediaCatalog
	Notices        []string
	Cleanup        func() error
	RefreshMCP     func(ctx context.Context)
}

func (w *Workspace) Close() error {
	if w == nil || w.Cleanup == nil {
		return nil
	}
	return w.Cleanup()
}

type Agent struct {
	conn *Conn
	deps Deps

	mu          sync.Mutex
	clientCaps  ClientCapabilities
	initialized bool
	sessions    map[string]*acpSession
}

type turnRecord struct {
	user      string
	assistant string
}

type acpSession struct {
	id  string
	cwd string

	turnMu  sync.Mutex
	modelMu sync.Mutex

	mu             sync.Mutex
	mode           agent.PermissionMode
	model          string
	models         []SessionConfigOptionValue
	restrictModels bool
	cancel         context.CancelFunc
	history        []turnRecord
}

func NewAgent(conn *Conn, deps Deps) *Agent {
	a := &Agent{conn: conn, deps: deps, sessions: make(map[string]*acpSession)}
	conn.Handle(MethodInitialize, a.handleInitialize)
	conn.Handle(MethodSessionNew, a.handleSessionNew)
	conn.Handle(MethodSessionLoad, a.handleSessionLoad)
	conn.Handle(MethodSessionList, a.handleSessionList)
	conn.Handle(MethodSessionResume, a.handleSessionResume)
	conn.Handle(MethodSessionPrompt, a.handleSessionPrompt)
	conn.Handle(MethodSessionSetMode, a.handleSetMode)
	conn.Handle(MethodSessionSetConfigOption, a.handleSetConfigOption)
	conn.Handle(MethodQGSetModel, a.handleQGSetModel)
	conn.HandleNotify(MethodSessionCancel, a.handleCancel)
	return a
}

func (a *Agent) handleInitialize(_ context.Context, params json.RawMessage) (any, error) {
	var p InitializeParams
	if len(params) > 0 {
		_ = json.Unmarshal(params, &p)
	}
	negotiated := ProtocolVersion
	if p.ProtocolVersion > 0 && p.ProtocolVersion < ProtocolVersion {
		negotiated = p.ProtocolVersion
	}
	a.mu.Lock()
	a.clientCaps = p.ClientCapabilities
	a.initialized = true
	a.mu.Unlock()

	info := a.deps.AgentInfo
	return InitializeResult{
		ProtocolVersion: negotiated,
		AgentCapabilities: AgentCapabilities{
			LoadSession:         true,
			PromptCapabilities:  PromptCapabilities{Image: true},
			SessionCapabilities: &SessionCapabilities{List: &struct{}{}, Resume: &struct{}{}},
		},
		AgentInfo:   &info,
		AuthMethods: []AuthMethod{},
	}, nil
}

func requestedWorkspace(cwd string) (string, error) {
	trimmed := strings.TrimSpace(cwd)
	if trimmed == "" {
		return "", RPCError(codeInvalidParams, "cwd is required and must be an absolute path")
	}
	if !filepath.IsAbs(trimmed) {
		return "", RPCError(codeInvalidParams, "cwd must be an absolute path: "+trimmed)
	}
	return trimmed, nil
}

func (a *Agent) handleSessionNew(ctx context.Context, params json.RawMessage) (any, error) {
	var p NewSessionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, RPCError(codeInvalidParams, "invalid session/new params")
	}
	cwd, err := requestedWorkspace(p.Cwd)
	if err != nil {
		return nil, err
	}
	root, err := a.deps.ResolveWorkspaceRoot(cwd)
	if err != nil {
		return nil, RPCError(codeInvalidParams, err.Error())
	}
	model, models, restrictModels, err := a.resolveModelChoices(ctx, root)
	if err != nil {
		return nil, RPCError(codeInternalError, "config: "+err.Error())
	}
	meta, err := a.deps.Store.Create(sessions.CreateInput{Title: "ACP session", Cwd: root, ModelID: model})
	if err != nil {
		return nil, RPCError(codeInternalError, "create session: "+err.Error())
	}
	sess, _ := a.registerSession(meta.SessionID, root, nil, model, models, restrictModels)
	return NewSessionResult{
		SessionID:     sess.id,
		ConfigOptions: a.configOptions(sess),
		Modes:         a.modeState(sess),
	}, nil
}

func (a *Agent) handleSessionLoad(ctx context.Context, params json.RawMessage) (any, error) {
	var p LoadSessionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, RPCError(codeInvalidParams, "invalid session/load params")
	}
	return a.activatePersistedSession(ctx, p, persistedSessionLoad)
}

func (a *Agent) handleSessionResume(ctx context.Context, params json.RawMessage) (any, error) {
	var p ResumeSessionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, RPCError(codeInvalidParams, "invalid session/resume params")
	}
	return a.activatePersistedSession(ctx, p, persistedSessionResume)
}

type persistedSessionOperation uint8

const (
	persistedSessionLoad persistedSessionOperation = iota
	persistedSessionResume
)

func (a *Agent) activatePersistedSession(ctx context.Context, p LoadSessionParams, operation persistedSessionOperation) (any, error) {
	cwd, err := requestedWorkspace(p.Cwd)
	if err != nil {
		return nil, err
	}
	meta, err := a.deps.Store.Get(p.SessionID)
	if err != nil || meta == nil {
		return nil, RPCError(codeInvalidParams, "session not found: "+p.SessionID)
	}
	if operation == persistedSessionResume && !sessions.IsResumableKind(meta.SessionKind) {
		return nil, RPCError(codeInvalidParams, "session is not resumable: "+p.SessionID)
	}
	if strings.TrimSpace(meta.Cwd) == "" {
		return nil, RPCError(codeInvalidParams, "session has no persisted workspace: "+p.SessionID)
	}
	if !filepath.IsAbs(meta.Cwd) {
		return nil, RPCError(codeInvalidParams, "session workspace is not an absolute path, so it cannot be identified: "+p.SessionID)
	}
	persistedRoot, err := a.deps.ResolveWorkspaceRoot(meta.Cwd)
	if err != nil {
		return nil, RPCError(codeInvalidParams, "persisted session workspace is unavailable: "+err.Error())
	}
	root, err := a.deps.ResolveWorkspaceRoot(cwd)
	if err != nil {
		return nil, RPCError(codeInvalidParams, err.Error())
	}
	if !sameWorkspace(root, persistedRoot) {
		return nil, RPCError(codeInvalidParams, "session cwd does not match its persisted workspace")
	}
	requireHistoryLog := operation == persistedSessionResume && meta.EventCount > 0
	history, messages, historyWarning, historyErr := a.loadHistory(meta.SessionID, requireHistoryLog)
	if operation == persistedSessionResume && historyErr != nil {
		return nil, RPCError(codeInternalError, "restore session history: "+historyErr.Error())
	}
	model, models, restrictModels, err := a.resolveModelChoices(ctx, root)
	if err != nil {
		return nil, RPCError(codeInternalError, "config: "+err.Error())
	}
	if persistedModel := strings.TrimSpace(meta.ModelID); persistedModel != "" && (!restrictModels || modelChoiceExists(models, persistedModel)) {
		model = persistedModel
		if !modelChoiceExists(models, persistedModel) {
			models = append(models, SessionConfigOptionValue{Value: persistedModel, Name: persistedModel})
		}
	}
	sess, existed := a.registerSession(meta.SessionID, root, history, model, models, restrictModels)
	if existed {
		_, messages, historyWarning, historyErr = a.refreshSessionHistory(sess, requireHistoryLog)
		if operation == persistedSessionResume && historyErr != nil {
			return nil, RPCError(codeInternalError, "restore session history: "+historyErr.Error())
		}
	}
	note := &notifier{conn: a.conn, sessionID: sess.id}
	if operation == persistedSessionLoad && historyErr == nil {
		for _, message := range messages {
			if message.tool != nil {
				note.send(*message.tool)
				continue
			}
			note.send(replayMessageChunk(message.role, replayMessageID(message.eventID), message.content))
		}
	}
	a.warnPersistence(
		note,
		"rehydrate session compaction",
		"Could not apply session compaction. Raw session history was restored instead.",
		historyWarning,
		operation == persistedSessionLoad,
	)
	a.warnPersistence(
		note,
		"load session history",
		"Could not load session history. The session is open, but earlier turns may be missing until storage recovers.",
		historyErr,
		operation == persistedSessionLoad,
	)
	return LoadSessionResult{
		ConfigOptions: a.configOptions(sess),
		Modes:         a.modeState(sess),
	}, nil
}

func (a *Agent) handleSessionList(_ context.Context, params json.RawMessage) (any, error) {
	var p ListSessionsParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, RPCError(codeInvalidParams, "invalid session/list params")
		}
	}
	if p.Cursor != "" {
		return nil, RPCError(codeInvalidParams, "invalid session/list cursor")
	}
	items, err := a.deps.Store.ListResumable()
	if err != nil {
		return nil, RPCError(codeInternalError, "list sessions: "+err.Error())
	}
	var cwd string
	if strings.TrimSpace(p.Cwd) != "" {
		filter, err := requestedWorkspace(p.Cwd)
		if err != nil {
			return nil, err
		}
		cwd, err = a.deps.ResolveWorkspaceRoot(filter)
		if err != nil {
			return nil, RPCError(codeInvalidParams, err.Error())
		}
	}
	result := ListSessionsResult{Sessions: make([]SessionInfo, 0, len(items))}
	for _, item := range items {
		if strings.TrimSpace(item.Cwd) == "" {
			continue
		}
		if !filepath.IsAbs(item.Cwd) {
			continue
		}
		itemRoot, err := a.deps.ResolveWorkspaceRoot(item.Cwd)
		if err != nil {
			continue
		}
		if cwd != "" && !sameWorkspace(itemRoot, cwd) {
			continue
		}
		result.Sessions = append(result.Sessions, SessionInfo{
			SessionID: item.SessionID,
			Title:     item.Title,
			Cwd:       itemRoot,
			UpdatedAt: item.UpdatedAt,
			Meta:      &SessionInfoMeta{ModelID: item.ModelID, CreatedAt: item.CreatedAt},
		})
	}
	return result, nil
}

func (a *Agent) handleSessionPrompt(ctx context.Context, params json.RawMessage) (any, error) {
	var p PromptParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, RPCError(codeInvalidParams, "invalid session/prompt params")
	}
	sess := a.session(p.SessionID)
	if sess == nil {
		return nil, RPCError(codeInvalidParams, "unknown session: "+p.SessionID)
	}

	sess.turnMu.Lock()
	defer sess.turnMu.Unlock()

	userText := promptText(p.Prompt)
	images := promptImages(p.Prompt)

	turnCtx, cancel := context.WithCancel(ctx)
	sess.setCancel(cancel)
	defer func() {
		cancel()
		sess.setCancel(nil)
	}()

	reason, err := a.runTurn(turnCtx, sess, userText, images)
	if err != nil {
		return nil, err
	}
	return PromptResult{StopReason: reason}, nil
}

func (a *Agent) runTurn(ctx context.Context, sess *acpSession, userText string, images []qgruntime.ImageBlock) (string, error) {
	overrides := config.Overrides{}
	if model := sess.currentModel(); model != "" {
		overrides.Provider.Model = model
	}
	resolved, err := a.deps.ResolveConfig(sess.cwd, overrides)
	if err != nil {
		return "", RPCError(codeInternalError, "config: "+err.Error())
	}
	provider, err := a.deps.NewProvider(resolved.Provider)
	if err != nil {
		return "", RPCError(codeInternalError, "provider: "+err.Error())
	}
	mode := sess.currentMode()
	workspace, err := a.deps.BuildWorkspace(ctx, sess.cwd, resolved, mode)
	if err != nil {
		return "", RPCError(codeInternalError, "workspace: "+err.Error())
	}
	if workspace == nil || workspace.Registry == nil {
		if workspace != nil {
			_ = workspace.Close()
		}
		return "", RPCError(codeInternalError, "workspace: missing tool registry")
	}
	defer func() {
		if err := workspace.Close(); err != nil {
			log.Printf("acp: close workspace: %v", err)
		}
	}()
	registry := workspace.Registry
	sandboxEngine := workspace.Sandbox
	note := &notifier{conn: a.conn, sessionID: sess.id}
	for _, notice := range workspace.Notices {
		if text := strings.TrimSpace(redaction.RedactString(notice, redaction.Options{})); text != "" {
			note.text("\n\n[qg warning] " + text + "\n")
		}
	}
	pendingEvents := make([]sessions.AppendEventInput, 0, 4)
	queue := func(input sessions.AppendEventInput) {
		pendingEvents = append(pendingEvents, input)
	}
	queue(messageEvent("user", userText))

	opts := agent.Options{
		Cwd:            sess.cwd,
		HumanPrompt:    userText,
		SessionID:      sess.id,
		BetweenTurns:   workspace.RefreshMCP,
		ProviderName:   resolved.Provider.Name,
		Model:          resolved.Provider.Model,
		Registry:       registry,
		Sandbox:        sandboxEngine,
		PermissionMode: mode,
		DeferThreshold: workspace.DeferThreshold,
		MediaModels:    workspace.MediaCatalog.Models(),
		MaxTurns:       resolved.MaxTurns,
		Images:         images,
		OnText:         note.text,
		OnReasoning:    note.thought,
		OnToolCall: func(call agent.ToolCall) {
			queue(toolCallEvent(call))
			note.toolCall(call)
		},
		OnToolResult: func(result agent.ToolResult) {
			queue(toolResultEvent(result))
			note.toolResult(result)
			if result.Name == "update_plan" {
				a.emitPlan(registry, note)
			}
		},
		OnPermissionRequest: func(ctx context.Context, req agent.PermissionRequest) (agent.PermissionDecision, error) {
			return a.requestPermission(ctx, sess.id, req)
		},
	}

	agentPrompt := buildPrompt(sess.snapshotHistory(), userText)
	result, runErr := a.deps.RunAgent(ctx, agentPrompt, provider, opts)
	if result.FinalAnswer != "" {
		queue(messageEvent("assistant", result.FinalAnswer))
	}
	reason, stopErr := stopReasonFor(result, runErr)
	if stopErr != nil {
		return "", RPCError(codeInternalError, stopErr.Error())
	}
	persistenceErr := a.persistTurn(sess.id, pendingEvents)
	sess.appendHistory(turnRecord{user: userText, assistant: result.FinalAnswer})
	a.warnPersistence(
		note,
		"save session history",
		"Could not save session history. This turn is available in memory, but future resume may miss it until storage recovers.",
		persistenceErr,
		true,
	)
	return reason, nil
}

func stopReasonFor(result agent.Result, err error) (string, error) {
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return StopCancelled, nil
		}
		if errors.Is(err, agent.ErrPermissionApprovalCanceled) {
			return StopCancelled, nil
		}
		return "", err
	}
	if result.FinishReason == "length" {
		return StopMaxTokens, nil
	}
	if result.FinishReason == "content_filter" {
		return StopRefusal, nil
	}
	return StopEndTurn, nil
}

func (a *Agent) requestPermission(ctx context.Context, sessionID string, req agent.PermissionRequest) (agent.PermissionDecision, error) {
	options := buildPermissionOptions(req)
	params := RequestPermissionParams{
		SessionID: sessionID,
		ToolCall:  permissionToolCall(req),
		Options:   options,
	}
	var result RequestPermissionResult
	if err := a.conn.Call(ctx, MethodSessionRequestPerm, params, &result); err != nil {
		if errors.Is(err, context.Canceled) {
			return agent.PermissionDecision{Action: agent.PermissionDecisionCancel, Reason: "cancelled"}, nil
		}
		return agent.PermissionDecision{Action: agent.PermissionDecisionDeny, Reason: "permission request failed: " + err.Error()}, nil
	}
	return decisionFromOutcome(result.Outcome, options), nil
}

func (a *Agent) emitPlan(registry *tools.Registry, note *notifier) {
	t, ok := registry.Get("update_plan")
	if !ok {
		return
	}
	planner, ok := t.(interface{ CurrentPlan() []tools.PlanItem })
	if !ok {
		return
	}
	note.plan(planner.CurrentPlan())
}

func (a *Agent) handleSetMode(_ context.Context, params json.RawMessage) (any, error) {
	var p SetSessionModeParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, RPCError(codeInvalidParams, "invalid set_mode params")
	}
	sess := a.session(p.SessionID)
	if sess == nil {
		return nil, RPCError(codeInvalidParams, "unknown session: "+p.SessionID)
	}
	sess.turnMu.Lock()
	defer sess.turnMu.Unlock()
	mode := agent.PermissionMode(p.ModeID)
	switch mode {
	case agent.PermissionModeAuto, agent.PermissionModeAsk, agent.PermissionModePlan:
		sess.setMode(mode)
		(&notifier{conn: a.conn, sessionID: sess.id}).currentMode(string(mode))
		return SetSessionModeResult{}, nil
	case agent.PermissionModeUnsafe:
		return nil, RPCError(codeInvalidParams, "mode not permitted over ACP: "+p.ModeID)
	default:
		return nil, RPCError(codeInvalidParams, "unknown mode: "+p.ModeID)
	}
}

func (a *Agent) handleSetConfigOption(_ context.Context, params json.RawMessage) (any, error) {
	var p SetSessionConfigOptionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, RPCError(codeInvalidParams, "invalid set_config_option params")
	}
	sess := a.session(p.SessionID)
	if sess == nil {
		return nil, RPCError(codeInvalidParams, "unknown session: "+p.SessionID)
	}
	switch p.ConfigID {
	case configIDModel:
		model := strings.TrimSpace(p.Value)
		if err := a.updateModel(sess, model, sess.restrictModels); err != nil {
			return nil, err
		}
	case configIDMode:
		sess.turnMu.Lock()
		defer sess.turnMu.Unlock()
		mode := agent.PermissionMode(p.Value)
		switch mode {
		case agent.PermissionModeAuto, agent.PermissionModeAsk, agent.PermissionModePlan:
			sess.setMode(mode)
			(&notifier{conn: a.conn, sessionID: sess.id}).currentMode(string(mode))
		case agent.PermissionModeUnsafe:
			return nil, RPCError(codeInvalidParams, "mode not permitted over ACP: "+p.Value)
		default:
			return nil, RPCError(codeInvalidParams, "unknown mode: "+p.Value)
		}
	default:
		return nil, RPCError(codeInvalidParams, "unknown config option: "+p.ConfigID)
	}
	return SetSessionConfigOptionResult{ConfigOptions: a.configOptions(sess)}, nil
}

func (a *Agent) handleQGSetModel(_ context.Context, params json.RawMessage) (any, error) {
	var p QGSetModelParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, RPCError(codeInvalidParams, "invalid _qg/set_model params")
	}
	sess := a.session(p.SessionID)
	if sess == nil {
		return nil, RPCError(codeInvalidParams, "unknown session: "+p.SessionID)
	}
	model := strings.TrimSpace(p.Model)
	if err := a.updateModel(sess, model, false); err != nil {
		return nil, err
	}
	return QGSetModelResult{Model: model}, nil
}

func (a *Agent) updateModel(sess *acpSession, model string, restrictModels bool) error {
	sess.modelMu.Lock()
	defer sess.modelMu.Unlock()
	if restrictModels && !sess.hasModel(model) {
		return RPCError(codeInvalidParams, "unknown model: "+model)
	}
	if _, err := a.deps.Store.UpdateModel(sess.id, model); err != nil {
		return RPCError(codeInternalError, "save model selection: "+err.Error())
	}
	sess.setModel(model)
	return nil
}

func (a *Agent) handleCancel(_ context.Context, params json.RawMessage) {
	var p CancelParams
	if err := json.Unmarshal(params, &p); err != nil {
		return
	}
	if sess := a.session(p.SessionID); sess != nil {
		sess.invokeCancel()
	}
}

func (a *Agent) modeState(s *acpSession) *SessionModeState {
	return &SessionModeState{
		CurrentModeID: string(s.currentMode()),
		AvailableModes: []SessionMode{
			{ID: string(agent.PermissionModeAuto), Name: "Auto", Description: "Run safe tools automatically; ask before risky ones."},
			{ID: string(agent.PermissionModeAsk), Name: "Ask", Description: "Ask before every tool that changes state."},
			{ID: string(agent.PermissionModePlan), Name: "Plan", Description: "Read-only planning; write and shell tools are hidden."},
		},
	}
}

func (a *Agent) resolveModelChoices(ctx context.Context, cwd string) (string, []SessionConfigOptionValue, bool, error) {
	resolved, err := a.deps.ResolveConfig(cwd, config.Overrides{})
	if err != nil {
		return "", nil, false, err
	}
	selected := strings.TrimSpace(resolved.Provider.Model)
	options := make([]SessionConfigOptionValue, 0, 8)
	seen := make(map[string]bool)
	add := func(id, description string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		options = append(options, SessionConfigOptionValue{Value: id, Name: id, Description: description})
	}
	add(selected, "")
	descriptor, knownProvider := providercatalog.Get(resolved.Provider.CatalogID)
	restrictModels := knownProvider && descriptor.ID == providercatalog.QGID
	if a.deps.DiscoverModels != nil {
		discovered, discoverErr := a.deps.DiscoverModels(ctx, resolved.Provider)
		if ctx.Err() != nil {
			return "", nil, false, ctx.Err()
		}
		if discoverErr == nil && len(discovered) > 0 {
			for _, model := range discovered {
				add(model.ID, model.Description)
			}
		}
	}
	return selected, options, restrictModels, nil
}

func modelChoiceExists(models []SessionConfigOptionValue, model string) bool {
	for _, option := range models {
		if option.Value == model {
			return true
		}
	}
	return false
}

func (a *Agent) configOptions(s *acpSession) []SessionConfigOption {
	model, models, mode := s.configState()
	return []SessionConfigOption{{
		ID:           configIDModel,
		Name:         "Model",
		Description:  "Model used for this session.",
		Category:     configCategoryModel,
		Type:         configOptionTypeSelect,
		CurrentValue: model,
		Options:      models,
	}, {
		ID:           configIDMode,
		Name:         "Mode",
		Description:  "Permission mode used for this session.",
		Category:     configCategoryMode,
		Type:         configOptionTypeSelect,
		CurrentValue: string(mode),
		Options: []SessionConfigOptionValue{
			{Value: string(agent.PermissionModeAuto), Name: "Auto", Description: "Run safe tools automatically; ask before risky ones."},
			{Value: string(agent.PermissionModeAsk), Name: "Ask", Description: "Ask before every tool that changes state."},
			{Value: string(agent.PermissionModePlan), Name: "Plan", Description: "Read-only planning; write and shell tools are hidden."},
		},
	}}
}

func (a *Agent) persistTurn(sessionID string, inputs []sessions.AppendEventInput) error {
	if len(inputs) == 0 {
		return nil
	}
	if a.deps.PersistEvents != nil {
		return a.deps.PersistEvents(sessionID, inputs)
	}
	if a.deps.Store == nil {
		return nil
	}
	_, err := a.deps.Store.AppendEvents(sessionID, inputs)
	return err
}

func messageEvent(role, content string) sessions.AppendEventInput {
	return sessions.AppendEventInput{
		Type:    sessions.EventMessage,
		Payload: map[string]any{"role": role, "content": content},
	}
}

func toolCallEvent(call agent.ToolCall) sessions.AppendEventInput {
	return sessions.AppendEventInput{
		Type:    sessions.EventToolCall,
		Payload: sessions.ToolCallPayload(call.ID, call.Name, call.Arguments),
	}
}

func toolResultEvent(result agent.ToolResult) sessions.AppendEventInput {
	return sessions.AppendEventInput{
		Type: sessions.EventToolResult,
		Payload: sessions.ToolResultPayload(sessions.ToolResultPayloadInput{
			ToolCallID:                result.ToolCallID,
			Name:                      result.Name,
			Status:                    string(result.Status),
			Output:                    result.Output,
			ChangedFiles:              result.ChangedFiles,
			AlwaysIncludeChangedFiles: true,
		}),
	}
}

type persistedMessage struct {
	eventID string
	role    string
	content string
	tool    *ToolCallUpdate
}

func (a *Agent) loadHistory(sessionID string, requireHistoryLog bool) ([]turnRecord, []persistedMessage, error, error) {
	if a.deps.Store == nil {
		return nil, nil, nil, nil
	}
	events, eventLogPresent, err := a.deps.Store.ReadRehydratedEventsWithPresence(sessionID)
	var rehydrateWarning error
	if err != nil {
		rehydrateWarning = err
		events, eventLogPresent, err = a.deps.Store.ReadEventsWithPresence(sessionID)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	if requireHistoryLog && !eventLogPresent {
		return nil, nil, nil, fmt.Errorf("qg session %s event log is missing", sessionID)
	}
	var records []turnRecord
	var messages []persistedMessage
	activeToolCalls := make(map[string]string)
	var pendingUser string
	havePending := false
	for _, e := range events {
		if e.Type == sessions.EventCompaction {
			raw, marshalErr := json.Marshal(e.Payload)
			if marshalErr != nil {
				continue
			}
			var payload struct {
				Summary string `json:"summary"`
			}
			if json.Unmarshal(raw, &payload) != nil || strings.TrimSpace(payload.Summary) == "" {
				continue
			}
			messages = append(messages, persistedMessage{
				eventID: persistedMessageIdentity(sessionID, e),
				role:    "assistant",
				content: payload.Summary,
			})
			records = append(records, turnRecord{user: pendingUser, assistant: payload.Summary})
			pendingUser = ""
			havePending = false
			continue
		}
		if e.Type == sessions.EventToolCall || e.Type == sessions.EventToolResult {
			if upd := replayToolUpdate(e); upd != nil {
				rawID := upd.ToolCallID
				if e.Type == sessions.EventToolResult {
					replayID, ok := activeToolCalls[rawID]
					if !ok {
						continue
					}
					upd.ToolCallID = replayID
					delete(activeToolCalls, rawID)
				} else {
					replayID := replayToolCallID(persistedMessageIdentity(sessionID, e))
					activeToolCalls[rawID] = replayID
					upd.ToolCallID = replayID
				}
				messages = append(messages, persistedMessage{
					eventID: persistedMessageIdentity(sessionID, e),
					tool:    upd,
				})
			}
			continue
		}
		if e.Type != sessions.EventMessage {
			continue
		}
		raw, err := json.Marshal(e.Payload)
		if err != nil {
			continue
		}
		var msg struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		}
		if json.Unmarshal(raw, &msg) != nil {
			continue
		}
		switch msg.Role {
		case "user":
			messages = append(messages, persistedMessage{eventID: persistedMessageIdentity(sessionID, e), role: msg.Role, content: msg.Content})
			if havePending {
				records = append(records, turnRecord{user: pendingUser})
			}
			pendingUser = msg.Content
			havePending = true
		case "assistant":
			messages = append(messages, persistedMessage{eventID: persistedMessageIdentity(sessionID, e), role: msg.Role, content: msg.Content})
			records = append(records, turnRecord{user: pendingUser, assistant: msg.Content})
			pendingUser = ""
			havePending = false
		}
	}
	if havePending {
		records = append(records, turnRecord{user: pendingUser})
	}
	return records, messages, rehydrateWarning, nil
}

func replayToolUpdate(event sessions.Event) *ToolCallUpdate {
	raw, err := json.Marshal(event.Payload)
	if err != nil {
		return nil
	}
	var payload struct {
		Name         string   `json:"name"`
		ToolCallID   string   `json:"toolCallId"`
		ID           string   `json:"id"`
		Arguments    string   `json:"arguments"`
		Status       string   `json:"status"`
		Output       string   `json:"output"`
		ChangedFiles []string `json:"changedFiles"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return nil
	}
	id := payload.ToolCallID
	if id == "" {
		id = payload.ID
	}
	if id == "" {
		return nil
	}
	if event.Type == sessions.EventToolCall {
		upd := toolCallStart(agent.ToolCall{ID: id, Name: payload.Name, Arguments: payload.Arguments})
		return &upd
	}
	status := tools.Status(payload.Status)
	if status == "" {
		status = tools.StatusOK
	}
	upd := toolCallResult(agent.ToolResult{
		ToolCallID:   id,
		Name:         payload.Name,
		Status:       status,
		Output:       payload.Output,
		ChangedFiles: append([]string(nil), payload.ChangedFiles...),
	})
	return &upd
}

func persistedMessageIdentity(sessionID string, event sessions.Event) string {
	if event.ID != "" {
		return event.ID
	}
	return fmt.Sprintf("%s:%d", sessionID, event.Sequence)
}

func replayMessageID(eventID string) string {
	return replayOpaqueID("message", eventID)
}

func replayToolCallID(eventID string) string {
	return replayOpaqueID("tool-call", eventID)
}

func replayOpaqueID(kind, eventID string) string {
	sum := sha256.Sum256([]byte("qg-acp-" + kind + ":" + eventID))
	b := sum[:16]
	b[6] = (b[6] & 0x0f) | 0x50
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func (a *Agent) warnPersistence(note *notifier, action string, message string, err error, notify bool) {
	if err == nil {
		return
	}
	sessionID := ""
	if note != nil {
		sessionID = note.sessionID
	}
	log.Printf("qg acp: failed to %s for session %s: %v", action, sessionID, err)
	if note != nil && notify {
		note.text("\n\n[qg warning] " + message + "\n")
	}
}

func buildPrompt(history []turnRecord, userText string) string {
	if len(history) == 0 {
		return userText
	}
	var b strings.Builder
	b.WriteString("Conversation so far:\n")
	for _, t := range history {
		b.WriteString("User: ")
		b.WriteString(t.user)
		b.WriteString("\n")
		if t.assistant != "" {
			b.WriteString("Assistant: ")
			b.WriteString(t.assistant)
			b.WriteString("\n")
		}
	}
	b.WriteString("\n---\nContinue with this request:\n")
	b.WriteString(userText)
	return b.String()
}

func promptImages(blocks []ContentBlock) []qgruntime.ImageBlock {
	var images []qgruntime.ImageBlock
	for _, blk := range blocks {
		if blk.Type != "image" || blk.Data == "" {
			continue
		}
		data, err := base64.StdEncoding.DecodeString(blk.Data)
		if err != nil {
			continue
		}
		images = append(images, qgruntime.ImageBlock{MediaType: blk.MimeType, Data: data})
	}
	return images
}

func (a *Agent) registerSession(id, cwd string, history []turnRecord, model string, models []SessionConfigOptionValue, restrictModels bool) (*acpSession, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if existing := a.sessions[id]; existing != nil {
		return existing, true
	}
	sess := &acpSession{id: id, cwd: cwd, mode: agent.PermissionModeAuto, model: model, models: models, restrictModels: restrictModels, history: history}
	a.sessions[id] = sess
	return sess, false
}

func (a *Agent) refreshSessionHistory(sess *acpSession, requireHistoryLog bool) ([]turnRecord, []persistedMessage, error, error) {
	sess.turnMu.Lock()
	defer sess.turnMu.Unlock()
	history, messages, warning, err := a.loadHistory(sess.id, requireHistoryLog)
	if err == nil {
		sess.setHistory(history)
	}
	return history, messages, warning, err
}

func (a *Agent) session(id string) *acpSession {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessions[id]
}

func (s *acpSession) setCancel(cancel context.CancelFunc) {
	s.mu.Lock()
	s.cancel = cancel
	s.mu.Unlock()
}

func (s *acpSession) invokeCancel() {
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *acpSession) setMode(mode agent.PermissionMode) {
	s.mu.Lock()
	s.mode = mode
	s.mu.Unlock()
}

func (s *acpSession) currentMode() agent.PermissionMode {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mode
}

func (s *acpSession) setModel(model string) {
	model = strings.TrimSpace(model)
	s.mu.Lock()
	found := false
	for _, option := range s.models {
		if option.Value == model {
			found = true
			break
		}
	}
	if !found && model != "" {
		s.models = append(s.models, SessionConfigOptionValue{Value: model, Name: model})
	}
	s.model = model
	s.mu.Unlock()
}

func (s *acpSession) currentModel() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.model
}

func (s *acpSession) hasModel(model string) bool {
	model = strings.TrimSpace(model)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, option := range s.models {
		if option.Value == model {
			return true
		}
	}
	return false
}

func (s *acpSession) configState() (string, []SessionConfigOptionValue, agent.PermissionMode) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.model, append([]SessionConfigOptionValue(nil), s.models...), s.mode
}

func (s *acpSession) appendHistory(rec turnRecord) {
	s.mu.Lock()
	s.history = append(s.history, rec)
	s.mu.Unlock()
}

func (s *acpSession) setHistory(history []turnRecord) {
	s.mu.Lock()
	s.history = append([]turnRecord(nil), history...)
	s.mu.Unlock()
}

func (s *acpSession) snapshotHistory() []turnRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]turnRecord(nil), s.history...)
}

func sameWorkspace(left, right string) bool {
	if left == right {
		return true
	}
	leftInfo, err := os.Stat(left)
	if err != nil {
		return false
	}
	rightInfo, err := os.Stat(right)
	if err != nil {
		return false
	}
	return os.SameFile(leftInfo, rightInfo)
}
