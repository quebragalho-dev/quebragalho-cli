package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/errhint"
	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
	"github.com/quebragalho-dev/quebragalho-cli/internal/imageinput"
	"github.com/quebragalho-dev/quebragalho-cli/internal/lsp"
	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
	"github.com/quebragalho-dev/quebragalho-cli/internal/notify"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodeldiscovery"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/specmode"
	"github.com/quebragalho-dev/quebragalho-cli/internal/streamjson"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
	"github.com/quebragalho-dev/quebragalho-cli/internal/trace"
	"github.com/quebragalho-dev/quebragalho-cli/internal/usage"
	"github.com/quebragalho-dev/quebragalho-cli/internal/worktrees"
)

const (
	exitSuccess     = 0
	exitCrash       = 1
	exitUsage       = 2
	exitProvider    = 3
	exitIncomplete  = 4
	exitInterrupted = 130
)

const defaultExecMaxTurns = config.MaxTurnsCeiling

type execOutputFormat string
type execInputFormat string

const (
	execOutputText       execOutputFormat = "text"
	execOutputJSON       execOutputFormat = "json"
	execOutputStreamJSON execOutputFormat = "stream-json"
	execInputText        execInputFormat  = "text"
	execInputStreamJSON  execInputFormat  = "stream-json"
)

type execOptions struct {
	promptParts           []string
	file                  string
	imagePaths            []string
	mode                  string
	model                 string
	apiKey                string
	modelProfile          string
	reasoningEffort       string
	useSpec               bool
	specModel             string
	specReasoningEffort   string
	plan                  bool
	maxTurns              int
	cwd                   string
	inputFormat           execInputFormat
	outputFormat          execOutputFormat
	autonomy              string
	enabledTools          []string
	disabledTools         []string
	listTools             bool
	resume                string
	resumeLatest          bool
	fork                  string
	callingSessionID      string
	callingToolUseID      string
	tag                   string
	depth                 int
	sessionTitle          string
	initSessionID         string
	worktree              bool
	worktreeName          string
	worktreeDir           string
	skipPermissionsUnsafe bool
	permissionMode        string
	allowEscalation       bool
	selfCorrect           bool
	notifyMode            string
	noNotify              bool
	noCompletionGate      bool
	addDirs               []string
	tracePath             string
}

type execUsageError struct {
	message string
}

func (err execUsageError) Error() string {
	return err.message
}

func acquireExecPresenceLock(options execOptions, store *sessions.Store) (*sessions.SessionLock, string, error) {
	if store == nil {
		store = sessions.NewStore(sessions.StoreOptions{})
	}
	var sessionID string
	switch {
	case options.resume != "":
		sessionID = strings.TrimSpace(options.resume)
	case options.resumeLatest:
		latest, err := store.LatestResumable()
		if err != nil {
			return nil, "", err
		}
		if latest == nil {
			return nil, "", nil
		}
		sessionID = latest.SessionID
	default:
		return nil, "", nil
	}
	if sessionID == "" {
		return nil, "", nil
	}
	lock, err := store.TryAcquireSessionLock(sessionID)
	return lock, sessionID, err
}

func readCachePrefixSnapshot(store *sessions.Store, sessionID string) (agent.CachePrefixSnapshot, bool) {
	if store == nil || sessionID == "" {
		return agent.CachePrefixSnapshot{}, false
	}
	data, err := store.ReadCachePrefixSnapshot(sessionID)
	if err != nil {
		return agent.CachePrefixSnapshot{}, false
	}
	return agent.CachePrefixSnapshotFromJSON(data)
}

func writeCachePrefixSnapshot(store *sessions.Store, sessionID string, snapshot agent.CachePrefixSnapshot) {
	if store == nil || sessionID == "" || snapshot.Version == 0 {
		return
	}
	data, err := json.Marshal(snapshot)
	if err == nil {
		_ = store.WriteCachePrefixSnapshot(sessionID, data)
	}
}

func runExec(args []string, stdout io.Writer, stderr io.Writer, deps appDeps) int {
	options, help, err := parseExecArgs(args)
	if err != nil {
		return writeExecFormatUsageError(stdout, stderr, options.outputFormat, err.Error())
	}
	if help {
		if err := writeExecHelp(stdout); err != nil {
			return exitCrash
		}
		return exitSuccess
	}

	if err := applyExecMode(&options); err != nil {
		return writeExecFormatUsageError(stdout, stderr, options.outputFormat, err.Error())
	}
	workspaceRoot, err := resolveWorkspaceRoot(options.cwd, deps)
	if err != nil {
		return writeExecFormatUsageError(stdout, stderr, options.outputFormat, err.Error())
	}
	trustRoot := workspaceRoot
	if options.worktree {
		preparedWorktree, err := deps.prepareWorktree(context.Background(), worktrees.Options{
			Cwd:      workspaceRoot,
			Name:     options.worktreeName,
			BaseDir:  options.worktreeDir,
			Now:      deps.now,
			LeasePID: os.Getpid(),
		})
		if err != nil {
			return writeExecFormatUsageError(stdout, stderr, options.outputFormat, err.Error())
		}
		workspaceRoot = preparedWorktree.Path
		if preparedWorktree.LockAcquired {
			defer func() {
				if releaseErr := deps.releaseWorktree(context.Background(), worktrees.Options{Cwd: trustRoot}, preparedWorktree.Path); releaseErr != nil {
					fmt.Fprintf(stderr, "qg: failed to release worktree lock on %s: %s\n", redactCLIString(preparedWorktree.Path), redactCLIString(releaseErr.Error()))
				}
			}()
		}
	}

	registry := newCoreRegistry(workspaceRoot)
	executionRunner := execution.NewRunner(nil)
	if options.allowEscalation {
		registry.Register(tools.NewEscalateModelTool())
	}
	var specialistRuntime *agentToolRuntime
	if shouldRegisterExecSpecialistTools(options) {
		maxTeamSize := 0
		if swarmCfg, cfgErr := deps.resolveConfig(workspaceRoot, config.Overrides{}); cfgErr == nil {
			maxTeamSize = swarmCfg.Swarm.MaxTeamSize
		}
		var err error
		specialistRuntime, err = registerSpecialistTools(registry, workspaceRoot, maxTeamSize)
		if err != nil {
			return writeExecProviderError(stdout, stderr, options.outputFormat, "specialist_error", err.Error())
		}
		defer closeSpecialistRuntime(stderr, specialistRuntime)
	}
	permissionMode, err := resolveExecPermissionMode(options)
	if err != nil {
		return writeExecFormatUsageError(stdout, stderr, options.outputFormat, err.Error())
	}
	if options.useSpec {
		permissionMode = agent.PermissionModeSpecDraft
	}
	if options.plan {
		permissionMode = agent.PermissionModePlan
	}
	var mcpRuntime mcpToolRuntime
	var mcpSkip trustSkip
	var pluginActivation pluginActivation
	if options.useSpec {
		specmode.RegisterDraftTools(registry, workspaceRoot, deps.now)
	}
	modelRegistry, _ := modelregistry.DefaultRegistry()

	overrides := config.Overrides{}
	modelOverride := options.model
	if options.useSpec && options.specModel != "" {
		modelOverride = options.specModel
	}
	if modelOverride != "" {
		resolvedModel, notice := resolveSelectedModel(modelRegistry, modelOverride)
		overrides.Provider.Model = resolvedModel
		if notice != "" {
			if _, err := fmt.Fprintln(stderr, notice); err != nil {
				return exitCrash
			}
		}
	}
	if options.maxTurns > 0 {
		overrides.MaxTurns = options.maxTurns
	}
	sessionStore := execSessionStore(deps)
	resolved, err := deps.resolveConfig(workspaceRoot, overrides)
	if err != nil {
		if !options.listTools {
			if preflightErr := preflightExecSessionWithStore(options, sessionStore); preflightErr != nil {
				return writeExecFormatUsageError(stdout, stderr, options.outputFormat, preflightErr.Error())
			}
			if _, _, promptErr := resolveExecPrompt(options, workspaceRoot, deps.stdin); promptErr != nil {
				return writeExecFormatUsageError(stdout, stderr, options.outputFormat, promptErr.Error())
			}
		}
		return writeExecProviderError(stdout, stderr, options.outputFormat, "provider_error", err.Error())
	}
	if key := strings.TrimSpace(options.apiKey); key != "" && config.HasProviderProfile(resolved.Provider) {
		resolved.Provider.APIKey = key
	}
	resolved.MaxTurns = execTurnBudget(resolved)
	execScope, err := sandbox.NewScope(workspaceRoot, append(append([]string{}, resolved.Sandbox.AdditionalWriteRoots...), options.addDirs...))
	if err != nil {
		return writeExecProviderError(stdout, stderr, options.outputFormat, "sandbox_error", err.Error())
	}
	for _, tool := range tools.CoreToolsScoped(workspaceRoot, execScope) {
		registry.Register(tool)
	}
	sandboxEngine, err := buildExecSandboxEngine(workspaceRoot, resolved, deps, execScope)
	if err != nil {
		return writeExecProviderError(stdout, stderr, options.outputFormat, "sandbox_error", err.Error())
	}
	emitSandboxUnavailableWarning(stderr, resolved.Sandbox.Enabled == nil || *resolved.Sandbox.Enabled, sandboxEngine.Backend())
	emitSandboxSetupPendingWarning(stderr, resolved.Sandbox.Enabled == nil || *resolved.Sandbox.Enabled, sandboxEngine.Backend(), runtime.GOOS)
	if notice, err := sandboxEngine.ConsumeGrantMigrationNotice(); err != nil {
		return writeExecProviderError(stdout, stderr, options.outputFormat, "sandbox_error", "migrate sandbox grants: "+err.Error())
	} else if notice != "" {
		_, _ = fmt.Fprintln(stderr, "[qg] "+notice)
	}
	executionRunner.SetPreparer(sandboxEngine)
	if permissionMode != agent.PermissionModePlan {
		mcpRuntime, mcpSkip, err = registerMCPToolsForWorkspace(context.Background(), workspaceRoot, registry, deps, execMCPAutonomy(options), trustRoot, executionRunner)
		if err != nil {
			return writeExecProviderError(stdout, stderr, options.outputFormat, "mcp_error", err.Error())
		}
		defer closeMCPRuntime(stderr, mcpRuntime)
	}
	pluginActivation = activatePlugins(workspaceRoot, registry, deps, stderr, options.outputFormat, trustRoot, executionRunner)
	registerLocalControlTools(registry, workspaceRoot, resolved.LocalControl)
	if err := validateExecToolFilters(options, registry); err != nil {
		return writeExecFormatUsageError(stdout, stderr, options.outputFormat, err.Error())
	}
	if options.listTools {
		if options.outputFormat == execOutputStreamJSON {
			return writeExecStreamJSONFinal(stdout, workspaceRoot, execRunMetadata{}, permissionMode, formatExecToolList(registry, options, permissionMode), exitSuccess)
		}
		if options.outputFormat == execOutputJSON {
			if err := writeExecToolListJSON(stdout, registry, options, permissionMode); err != nil {
				return exitCrash
			}
			return exitSuccess
		}
		if err := writeExecToolList(stdout, registry, options, permissionMode); err != nil {
			return exitCrash
		}
		return exitSuccess
	}
	if err := preflightExecSessionWithStore(options, sessionStore); err != nil {
		return writeExecFormatUsageError(stdout, stderr, options.outputFormat, err.Error())
	}
	presenceLock, lockedSessionID, presenceErr := acquireExecPresenceLock(options, sessionStore)
	if presenceErr != nil {
		return writeExecFormatUsageError(stdout, stderr, options.outputFormat, presenceErr.Error())
	}
	if presenceLock != nil {
		defer presenceLock.Release()
		if options.resumeLatest && lockedSessionID != "" {
			options.resume = lockedSessionID
			options.resumeLatest = false
		}
	}

	prompt, streamImages, err := resolveExecPrompt(options, workspaceRoot, deps.stdin)
	if err != nil {
		return writeExecFormatUsageError(stdout, stderr, options.outputFormat, err.Error())
	}
	sessionTitle := execSessionTitle(options, prompt)

	if !config.HasProviderProfile(resolved.Provider) {
		return writeExecProviderError(stdout, stderr, options.outputFormat, "provider_error", "No provider configured. Set "+providercatalog.KeyEnvHint+" in your environment or run `qg login`, then run `qg setup qg` (see `qg setup --help`), or add .qg/config.json.")
	}
	effectiveDeferThreshold := resolved.Tools.DeferThreshold
	if toolListContains(options.disabledTools, tools.ToolSearchToolName) {
		effectiveDeferThreshold = 0
	}
	registerToolSearchIfEligible(registry, effectiveDeferThreshold, permissionMode, options.enabledTools, options.disabledTools)
	modelDiscovery := &execModelDiscovery{profile: resolved.Provider}
	images, err := resolveExecImages(options.imagePaths, workspaceRoot)
	if err != nil {
		return writeExecFormatUsageError(stdout, stderr, options.outputFormat, err.Error())
	}
	images = append(images, streamImages...)
	if len(images) > 0 {
		vision := false
		if entry, known := modelRegistry.Resolve(resolved.Provider.Model); known {
			vision = entry.Supports(modelregistry.ModelCapabilityVision)
		} else {
			vision = providermodeldiscovery.SupportsVision(modelRegistry, resolved.Provider.Model, modelDiscovery.get(context.Background()))
		}
		if !vision {
			if _, err := fmt.Fprintf(stderr, "Model %s does not support image input; ignoring %d image(s).\n", resolved.Provider.Model, len(images)); err != nil {
				return exitCrash
			}
			images = nil
		}
	}
	runReasoningEffort := options.reasoningEffort
	if options.useSpec && options.specReasoningEffort != "" {
		runReasoningEffort = options.specReasoningEffort
	}
	if runReasoningEffort != "" {
		if notice := reasoningEffortNotice(modelRegistry, resolved.Provider.Model, runReasoningEffort); notice != "" {
			if _, err := fmt.Fprintln(stderr, notice); err != nil {
				return exitCrash
			}
		}
	}
	forwardEffort := forwardedReasoningEffort(modelRegistry, resolved.Provider.Model, runReasoningEffort)

	provider, err := buildProvider(resolved, deps)
	if err != nil {
		return writeExecProviderError(stdout, stderr, options.outputFormat, "provider_error", err.Error())
	}

	currentModel := resolved.Provider.Model
	turnSessions, _ := providers.OptimizedTurnSessions(resolved.Provider, provider, providers.Options{})
	var modelSwitcher func(context.Context, string) (agent.Provider, error)
	var modelSessionSwitcher func(context.Context, string) (qgruntime.TurnSessionProvider, error)
	if options.allowEscalation {
		modelSwitcher, modelSessionSwitcher = providers.EscalationSwitchers(
			resolved.Provider, provider, deps.newProvider,
			func(modelID string) { currentModel = modelID },
		)
	}

	runMetadata, err := resolveExecRunMetadata(resolved.Provider)
	if err != nil {
		return writeExecProviderError(stdout, stderr, options.outputFormat, "provider_error", err.Error())
	}
	notifier := notify.New(stderr, notify.Config{
		Mode:      notify.Mode(strings.TrimSpace(execNotifyMode(options, resolved))),
		FocusMode: notify.FocusAlways,
	})
	notify.MaybeAddWebhookSink(notifier, os.Getenv, func(format string, args ...any) {
		fmt.Fprintf(stderr, "[notify] "+format+"\n", args...)
	})
	if options.useSpec && resolveTracePath(options) != "" {
		return writeExecFormatUsageError(stdout, stderr, options.outputFormat, "--trace / QG_TRACE are not supported for spec-draft runs")
	}
	if options.useSpec {
		return runExecSpecDraft(execSpecDraftRun{
			options:            options,
			stdout:             stdout,
			stderr:             stderr,
			deps:               deps,
			workspaceRoot:      workspaceRoot,
			trustRoot:          trustRoot,
			mcpSkip:            mcpSkip,
			mcpRuntime:         mcpRuntime,
			registry:           registry,
			modelRegistry:      modelRegistry,
			modelDiscovery:     modelDiscovery,
			resolved:           resolved,
			runMetadata:        runMetadata,
			provider:           provider,
			sandboxEngine:      sandboxEngine,
			prompt:             prompt,
			sessionTitle:       sessionTitle,
			images:             images,
			reasoningEffort:    forwardEffort,
			specPermissionMode: permissionMode,
			notifier:           notifier,
		})
	}

	preparedSession := sessions.PreparedExec{}
	var resumeMessages []qgruntime.Message
	var resumeLoadedTools []string
	if shouldUseExecSession(options) {
		preparedSession, err = sessions.PrepareExec(sessions.PrepareExecOptions{
			Store:            sessionStore,
			SessionID:        options.initSessionID,
			Title:            sessionTitle,
			Cwd:              workspaceRoot,
			ModelID:          resolved.Provider.Model,
			Provider:         runMetadata.Provider,
			Tag:              options.tag,
			Depth:            options.depth,
			CallingSessionID: options.callingSessionID,
			CallingToolUseID: options.callingToolUseID,
			AgentName:        specialistAgentName(options.sessionTitle),
			TaskID:           options.initSessionID,
			Resume:           options.resume,
			ResumeLatest:     options.resumeLatest,
			Fork:             options.fork,
		})
		if err != nil {
			return writeExecFormatUsageError(stdout, stderr, options.outputFormat, err.Error())
		}
		if preparedSession.Mode == sessions.ModeResume {
			var exactResume bool
			resumeMessages, resumeLoadedTools, exactResume = sessions.LoadResumeContinuation(
				preparedSession,
				resolved.Provider.Model,
				resolved.Provider.Name,
				"",
			)
			if exactResume && len(resumeMessages) > 0 && preparedSession.Store != nil {
				if added, backfillErr := preparedSession.Store.BackfillOrphanResults(preparedSession.Session.SessionID, &sessions.ContinuationSnapshot{
					SessionID: preparedSession.Session.SessionID,
					ModelID:   resolved.Provider.Model,
					Messages:  resumeMessages,
				}); backfillErr == nil && added > 0 {
					if refreshed, getErr := preparedSession.Store.Get(preparedSession.Session.SessionID); getErr == nil && refreshed != nil {
						preparedSession.Session = *refreshed
					}
					if rehydrated, readErr := preparedSession.Store.ReadRehydratedEvents(preparedSession.Session.SessionID); readErr == nil {
						preparedSession.ContextEvents = rehydrated
					}
				}
			}
		}
	}
	runID, err := streamjson.CreateRunID(time.Now())
	if err != nil {
		return writeAppError(stderr, "failed to create run id: "+err.Error(), exitCrash)
	}
	tracePath := resolveTracePath(options)
	var traceRecorder *trace.Recorder
	var traceSnapshot *trace.TurnTrace
	if tracePath != "" {
		traceRecorder = trace.NewRecorder(preparedSession.Session.SessionID, runID, "")
		defer func() {
			if err := writeTraceSnapshot(traceSnapshot, tracePath, stderr); err != nil {
				fmt.Fprintf(stderr, "[qg] failed to write trace: %s\n", err)
			}
		}()
	}
	writer := execEventWriter{
		stdout:       stdout,
		stderr:       stderr,
		format:       options.outputFormat,
		runID:        runID,
		sessionID:    preparedSession.Session.SessionID,
		streamedText: &strings.Builder{},
		model:        currentModel,
	}
	if options.outputFormat == execOutputStreamJSON {
		writer.pricing = startExecPricing(context.Background(), resolved.Provider)
	}
	writer.runStart(workspaceRoot, runMetadata, permissionMode)
	if writer.err != nil {
		return exitCrash
	}
	if permissionMode == agent.PermissionModeUnsafe {
		reason := "--auto high"
		switch {
		case options.skipPermissionsUnsafe:
			reason = "--dangerously-skip-permissions"
		case strings.EqualFold(strings.TrimSpace(options.permissionMode), "unsafe"),
			strings.EqualFold(strings.TrimSpace(options.permissionMode), "high"):
			reason = "--permission-mode unsafe"
		}
		writer.warning(fmt.Sprintf("Unsafe permissions are active for this run because %s was passed.", reason))
		if writer.err != nil {
			return exitCrash
		}
	}

	sessionRecorder := newExecSessionRecorder(preparedSession)
	defer sessionRecorder.warnIfRecordingFailed(stderr, options.outputFormat)
	sessionRecorder.append(sessions.EventMessage, map[string]any{
		"role":    "user",
		"content": prompt,
	})

	runCtx, stopSignals := signalContext()
	defer stopSignals()
	selfCorrector, fileDiagnostics, lspShutdown := newExecSelfCorrector(options.selfCorrect, workspaceRoot, options.autonomy)
	defer lspShutdown()
	fileTracker := tools.NewFileTracker()
	scratchBaseline := scratchFileSnapshot(workspaceRoot)
	emitScratchWarning := func() {
		if notice := scratchFileWarning(workspaceRoot, scratchBaseline); notice != "" {
			writer.warning(notice)
		}
	}
	hookDispatcher, hookSkip := newHookDispatcherWithExtra(workspaceRoot, pluginActivation.hooks, trustRoot, executionRunner)
	emitTrustNotice(stderr, hookSkip, pluginActivation.trustSkip, mcpSkip)
	latestCachePrefix := agent.CachePrefixSnapshot{}
	hasCachePrefix := false
	latestCacheDiff := agent.CachePrefixDiff{}
	hasCacheDiff := false
	initialCachePrefix, hasInitialCachePrefix := readCachePrefixSnapshot(preparedSession.Store, preparedSession.Session.SessionID)
	agentOptions := agent.Options{
		MaxTurns:             resolved.MaxTurns,
		BetweenTurns:         mcpBetweenTurns(mcpRuntime),
		ContextWindow:        resolveAgentContextWindow(runCtx, modelRegistry, resolved.Provider, modelDiscovery),
		AutoCompactLimit:     resolved.Preferences.AutoCompactLimit,
		DeferThreshold:       effectiveDeferThreshold,
		Specialists:          specialistRuntime.specialistInfos(),
		Skills:               pluginActivation.skillInfos(deps.skillsDir()),
		SessionID:            preparedSession.Session.SessionID,
		CallingSessionID:     options.callingSessionID,
		CallingToolUseID:     options.callingToolUseID,
		Tag:                  options.tag,
		Depth:                options.depth,
		SessionTitle:         sessionTitle,
		ProviderName:         resolved.Provider.Name,
		Model:                resolved.Provider.Model,
		ModelSwitcher:        modelSwitcher,
		TurnSessionProvider:  turnSessions,
		ModelSessionSwitcher: modelSessionSwitcher,
		Summarizer:           summarizerFactory(resolved, deps.newProvider),
		ContextWindowFor: func(modelID string) int {
			return modelregistry.AgentContextWindow(modelContextWindow(modelRegistry, modelID))
		},
		ReasoningEffort:         forwardEffort,
		Trace:                   traceRecorder,
		Cwd:                     workspaceRoot,
		Images:                  images,
		Registry:                registry,
		PermissionMode:          permissionMode,
		Autonomy:                options.autonomy,
		SelfCorrect:             selfCorrector,
		FileDiagnostics:         fileDiagnostics,
		RequireCompletionSignal: !options.noCompletionGate,
		Sandbox:                 sandboxEngine,
		FileTracker:             fileTracker,
		Hooks:                   hookDispatcher,
		EnabledTools:            options.enabledTools,
		DisabledTools:           options.disabledTools,
		OnText:                  writer.text,
		OnReasoning:             writer.reasoning,
		OnContext: func(breakdown agent.ContextBreakdown) {
			latestCachePrefix = breakdown.CachePrefix
			hasCachePrefix = breakdown.CachePrefix.Version != 0
			latestCacheDiff = breakdown.CachePrefixDiff
			hasCacheDiff = true
		},
		OnToolCall: func(call agent.ToolCall) {
			writer.toolCall(call, registry)
			sessionRecorder.append(sessions.EventToolCall, map[string]any{
				"id":        call.ID,
				"name":      call.Name,
				"arguments": call.Arguments,
			})
			if checkpoint, ok := sessionRecorder.captureCheckpoint(workspaceRoot, call); ok {
				writer.checkpoint(checkpoint)
			}
		},
		OnPermission: func(event agent.PermissionEvent) {
			writer.permission(event)
			sessionRecorder.append(sessionPermissionEventType(event), event)
		},
		OnToolResult: func(result agent.ToolResult) {
			writer.toolResult(result)
			payload := map[string]any{
				"toolCallId": result.ToolCallID,
				"name":       result.Name,
				"status":     string(result.Status),
				"output":     result.Output,
			}
			if len(result.Meta) > 0 {
				payload["meta"] = result.Meta
			}
			if result.Truncated {
				payload["truncated"] = true
			}
			if result.Redacted {
				payload["redacted"] = true
			}
			if len(result.ChangedFiles) > 0 {
				payload["changedFiles"] = result.ChangedFiles
			}
			sessionRecorder.append(sessions.EventToolResult, payload)
		},
		OnUsage: func(u agent.Usage) {
			writer.model = currentModel
			writer.usage(u)
			payload := usage.EventUsagePayload(u)
			if options.allowEscalation {
				payload["model"] = currentModel
			}
			if hasCachePrefix && !u.Summarizer {
				payload["cache_prefix"] = agent.SummarizeCachePrefixSnapshot(latestCachePrefix)
				if hasCacheDiff {
					payload["cache_prefix_diff"] = latestCacheDiff
				}
				writeCachePrefixSnapshot(preparedSession.Store, preparedSession.Session.SessionID, latestCachePrefix)
			}
			sessionRecorder.append(sessions.EventUsage, payload)
		},
	}
	if hasInitialCachePrefix {
		agentOptions.InitialCachePrefix = initialCachePrefix
	}
	agentPrompt := prompt
	persistContinuation := preparedSession.Store != nil &&
		preparedSession.Session.SessionID != "" &&
		sessions.IsResumableKind(preparedSession.Session.SessionKind)
	switch preparedSession.Mode {
	case sessions.ModeFork:
		agentPrompt = sessions.FormatExecPrompt(prompt, preparedSession)
		persistContinuation = false
	case sessions.ModeResume:
		if len(resumeMessages) > 0 {
			candidate := agentOptions
			candidate.Continuation = resumeMessages
			candidate.LoadedDeferredTools = resumeLoadedTools
			if agent.ContinuationFitsContext(prompt, candidate) {
				agentOptions.Continuation = resumeMessages
				agentOptions.LoadedDeferredTools = resumeLoadedTools
			} else {
				agentPrompt = sessions.FormatExecPrompt(prompt, preparedSession)
				persistContinuation = false
			}
		} else {
			agentPrompt = sessions.FormatExecPrompt(prompt, preparedSession)
			persistContinuation = agentPrompt == prompt && persistContinuation
		}
	}
	if persistContinuation {
		agentOptions.OnStepMessages = func(messages []qgruntime.Message, loaded []string) {
			sessionRecorder.saveContinuation(currentModel, resolved.Provider.Name, forwardEffort, messages, loaded)
		}
	}
	result, err := agent.Run(runCtx, agentPrompt, provider, agentOptions)
	finalizeContinuation := func() {
		if persistContinuation {
			sessionRecorder.saveContinuation(currentModel, resolved.Provider.Name, forwardEffort, result.Messages, result.LoadedDeferredTools)
		} else {
			sessionRecorder.invalidateContinuation()
		}
	}
	if traceRecorder != nil {
		traceSnapshot = traceRecorder.Finish()
	}
	notifier.Notify(notify.Completion, notify.DefaultMessage(notify.Completion))
	if writer.err != nil {
		return exitCrash
	}
	if err != nil {
		emitScratchWarning()
		if errors.Is(err, context.Canceled) || runCtx.Err() != nil {
			sessionRecorder.append(sessions.EventError, map[string]any{"message": "interrupted"})
			finalizeContinuation()
			switch options.outputFormat {
			case execOutputStreamJSON:
				writer.errorEvent("interrupted", "run cancelled by signal", false)
				writer.runEnd("interrupted", exitInterrupted)
				if writer.err != nil {
					return exitCrash
				}
			case execOutputJSON:
				if writeErr := writeJSONLine(stdout, map[string]any{
					"type":    "error",
					"code":    "interrupted",
					"message": "run cancelled by signal",
				}); writeErr != nil {
					return exitCrash
				}
				if writeErr := writeJSONLine(stdout, map[string]any{
					"type":      "done",
					"exit_code": exitInterrupted,
				}); writeErr != nil {
					return exitCrash
				}
			default:
				fmt.Fprintln(stderr, "Interrompido.")
			}
			return exitInterrupted
		}
		sessionRecorder.append(sessions.EventError, map[string]any{"message": err.Error()})
		finalizeContinuation()
		if options.outputFormat == execOutputStreamJSON {
			writer.errorEvent("provider_error", err.Error(), false)
			writer.runEnd("error", exitProvider)
			if writer.err != nil {
				return exitCrash
			}
			return exitProvider
		}
		return writeExecProviderError(stdout, stderr, options.outputFormat, "provider_error", err.Error())
	}
	sessionRecorder.append(sessions.EventMessage, map[string]any{
		"role":    "assistant",
		"content": result.FinalAnswer,
	})

	if notice := result.TruncationNotice(); notice != "" {
		writer.warning(notice)
	}
	emitScratchWarning()
	if result.Incomplete {
		reason := result.IncompleteReason
		if reason == "" {
			reason = "run stopped with work unfinished"
		}
		sessionRecorder.append(sessions.EventError, map[string]any{"message": "incomplete: " + reason})
		finalizeContinuation()
		switch options.outputFormat {
		case execOutputStreamJSON:
			writer.final(result.FinalAnswer)
			writer.errorEvent("incomplete", reason, false)
			writer.runEnd("incomplete", exitIncomplete)
			if writer.err != nil {
				return exitCrash
			}
		case execOutputJSON:
			if writeErr := writeJSONLine(stdout, map[string]any{"type": "final", "text": result.FinalAnswer}); writeErr != nil {
				return exitCrash
			}
			if writeErr := writeJSONLine(stdout, map[string]any{"type": "error", "code": "incomplete", "message": reason}); writeErr != nil {
				return exitCrash
			}
			if writeErr := writeJSONLine(stdout, map[string]any{"type": "done", "exit_code": exitIncomplete}); writeErr != nil {
				return exitCrash
			}
		default:
			writer.final(result.FinalAnswer)
			fmt.Fprintln(stderr, "Run incomplete (not reported as success): "+reason)
		}
		return exitIncomplete
	}
	finalizeContinuation()
	writer.final(result.FinalAnswer)
	writer.runEnd("success", exitSuccess)
	if writer.err != nil {
		return exitCrash
	}
	return exitSuccess
}

func newExecSelfCorrector(enabled bool, workspaceRoot string, autonomy string) (*agent.SelfCorrector, func(context.Context, string) string, func()) {
	manager := lsp.NewManager(workspaceRoot)
	cleanup := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = manager.Shutdown(ctx)
	}
	fileDiagnostics := agent.NewFileDiagnostics(manager, workspaceRoot)
	if !enabled {
		return nil, fileDiagnostics, cleanup
	}
	corrector := agent.NewSelfCorrector(workspaceRoot, agent.NewLSPDiagnosticsChecker(manager), agent.NewProjectVerifier(workspaceRoot), agent.SelfCorrectConfig{
		Enabled:      true,
		IncludeTests: true,
		IncludeLSP:   true,
		Autonomy:     autonomy,
	})
	return corrector, fileDiagnostics, cleanup
}

func deferredEligibleCount(registry *tools.Registry, permissionMode agent.PermissionMode, enabledTools []string, disabledTools []string) int {
	count := 0
	for _, tool := range registry.All() {
		if !tools.IsDeferralEligible(tool) {
			continue
		}
		if !agent.ToolVisible(tool, permissionMode, enabledTools, disabledTools) {
			continue
		}
		count++
	}
	return count
}

func registerToolSearchIfEligible(registry *tools.Registry, deferThreshold int, permissionMode agent.PermissionMode, enabledTools []string, disabledTools []string) {
	if deferThreshold <= 0 {
		return
	}
	if _, registered := registry.Get(tools.ToolSearchToolName); registered {
		return
	}
	if deferredEligibleCount(registry, permissionMode, enabledTools, disabledTools) < deferThreshold {
		return
	}
	registry.Register(tools.NewToolSearchTool(registry))
}

func buildExecSandboxEngine(workspaceRoot string, resolved config.ResolvedConfig, deps appDeps, scope *sandbox.Scope) (*sandbox.Engine, error) {
	store, err := deps.newSandboxStore()
	if err != nil {
		return nil, err
	}
	policy := applyConfiguredSandboxPolicy(sandbox.DefaultPolicy(), resolved.Sandbox)
	backend := deps.selectSandboxBackend(sandbox.BackendOptions{})
	return sandbox.NewEngine(sandbox.EngineOptions{
		WorkspaceRoot:    workspaceRoot,
		Policy:           policy,
		Store:            store,
		Backend:          backend,
		Scope:            scope,
		SensitiveEnvKeys: providerSensitiveEnvKeys(resolved),
	}), nil
}

func providerSensitiveEnvKeys(resolved config.ResolvedConfig) []string {
	keys := make([]string, 0, len(resolved.Providers)+1)
	for _, profile := range resolved.Providers {
		if key := strings.TrimSpace(profile.APIKeyEnv); key != "" {
			keys = append(keys, key)
		}
	}
	if key := strings.TrimSpace(resolved.Provider.APIKeyEnv); key != "" {
		keys = append(keys, key)
	}
	return keys
}

func applyConfiguredSandboxPolicy(policy sandbox.Policy, cfg config.SandboxConfig) sandbox.Policy {
	if cfg.Enabled != nil && !*cfg.Enabled {
		policy.Mode = sandbox.ModeDisabled
	}
	if network := strings.TrimSpace(cfg.Network); network != "" {
		switch sandbox.NetworkMode(network) {
		case sandbox.NetworkAllow, sandbox.NetworkDeny:
			policy.Network = sandbox.NetworkMode(network)
		}
	}
	if cfg.BlockUnixSockets {
		policy.BlockUnixSockets = true
	}
	if cfg.MonitorDenials {
		policy.MonitorDenials = true
	}
	return policy
}

func resolveWorkspaceRoot(cwd string, deps appDeps) (string, error) {
	current, err := deps.getwd()
	if err != nil {
		return "", fmt.Errorf("failed to resolve workspace: %w", err)
	}

	workspaceRoot := strings.TrimSpace(cwd)
	if workspaceRoot == "" {
		workspaceRoot = current
	} else if !filepath.IsAbs(workspaceRoot) {
		workspaceRoot = filepath.Join(current, workspaceRoot)
	}
	workspaceRoot = filepath.Clean(workspaceRoot)

	info, err := os.Stat(workspaceRoot)
	if err != nil || !info.IsDir() {
		return "", execUsageError{fmt.Sprintf("cwd must be an existing directory: %s", workspaceRoot)}
	}
	return workspaceRoot, nil
}

func resolveExecPrompt(options execOptions, workspaceRoot string, stdin io.Reader) (string, []qgruntime.ImageBlock, error) {
	if options.inputFormat == execInputStreamJSON {
		input := ""
		if options.file != "" {
			promptPath := options.file
			if !filepath.IsAbs(promptPath) {
				promptPath = filepath.Join(workspaceRoot, promptPath)
			}
			data, err := os.ReadFile(promptPath)
			if err != nil {
				return "", nil, execUsageError{fmt.Sprintf("prompt file not found: %s", promptPath)}
			}
			input = string(data)
		} else {
			data, err := io.ReadAll(stdin)
			if err != nil {
				return "", nil, execUsageError{fmt.Sprintf("failed to read stream-json input: %v", err)}
			}
			input = string(data)
		}
		events, err := streamjson.ParseInput(input)
		if err != nil {
			return "", nil, execUsageError{err.Error()}
		}
		streamImages, err := streamjson.ResolveImages(events)
		if err != nil {
			return "", nil, execUsageError{err.Error()}
		}
		prompt, perr := streamjson.ResolvePrompt(events)
		if perr != nil {
			if len(streamImages) == 0 {
				return "", nil, execUsageError{perr.Error()}
			}
			prompt = ""
		}
		return prompt, streamImages, nil
	}

	parts := []string{}
	inlinePrompt := strings.TrimSpace(strings.Join(options.promptParts, " "))
	if inlinePrompt != "" {
		parts = append(parts, inlinePrompt)
	}

	if options.file != "" {
		promptPath := options.file
		if !filepath.IsAbs(promptPath) {
			promptPath = filepath.Join(workspaceRoot, promptPath)
		}
		data, err := os.ReadFile(promptPath)
		if err != nil {
			return "", nil, execUsageError{fmt.Sprintf("prompt file not found: %s", promptPath)}
		}
		filePrompt := strings.TrimSpace(string(data))
		if filePrompt == "" {
			return "", nil, execUsageError{fmt.Sprintf("prompt file is empty: %s", promptPath)}
		}
		parts = append(parts, filePrompt)
	}

	prompt := strings.TrimSpace(strings.Join(parts, "\n\n"))
	if prompt == "" {
		return "", nil, execUsageError{"Prompt required. Use `qg exec \"prompt\"` or `qg exec --file prompt.txt`."}
	}
	return prompt, nil, nil
}

func resolveExecImages(paths []string, workspaceRoot string) ([]qgruntime.ImageBlock, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	images := make([]qgruntime.ImageBlock, 0, len(paths))
	for _, path := range paths {
		image, err := imageinput.LoadFile(path, workspaceRoot)
		if err != nil {
			return nil, execUsageError{err.Error()}
		}
		images = append(images, image)
	}
	return images, nil
}

func writeExecUsageError(stderr io.Writer, message string) int {
	if _, err := fmt.Fprintf(stderr, "[qg] %s\n", message); err != nil {
		return exitCrash
	}
	return exitUsage
}

func writeExecFormatUsageError(stdout io.Writer, stderr io.Writer, format execOutputFormat, message string) int {
	if format == execOutputStreamJSON {
		return writeStreamJSONError(stdout, "usage_error", message, false, exitUsage)
	}
	return writeExecUsageError(stderr, message)
}

func writeExecProviderError(stdout io.Writer, stderr io.Writer, format execOutputFormat, code string, message string) int {
	if format == execOutputStreamJSON {
		return writeStreamJSONError(stdout, code, message, false, exitProvider)
	}
	if format == execOutputJSON {
		if err := writeJSONLine(stdout, map[string]any{
			"type":    "error",
			"code":    code,
			"message": message,
		}); err != nil {
			return exitCrash
		}
		if err := writeJSONLine(stdout, map[string]any{
			"type":      "done",
			"exit_code": exitProvider,
		}); err != nil {
			return exitCrash
		}
		return exitProvider
	}
	if _, err := fmt.Fprintf(stderr, "[qg] %s\n", humanExecMessage(message)); err != nil {
		return exitCrash
	}
	if hint := errhint.CLIHint(errors.New(message)); hint != "" {
		if _, err := fmt.Fprintf(stderr, "[qg] %s\n", hint); err != nil {
			return exitCrash
		}
	}
	return exitProvider
}

func applyExecMode(options *execOptions) error {
	name := strings.TrimSpace(options.mode)
	if name == "" {
		return nil
	}
	mode, ok := modelregistry.LookupMode(name)
	if !ok {
		return execUsageError{fmt.Sprintf("unknown mode %q. Valid modes: %s.", options.mode, strings.Join(modelregistry.ModeNames(), ", "))}
	}
	if options.model == "" && mode.Model != "" {
		options.model = mode.Model
	}
	if options.reasoningEffort == "" && mode.Effort != "" {
		options.reasoningEffort = string(mode.Effort)
	}
	if options.maxTurns == 0 && mode.MaxTurns > 0 {
		options.maxTurns = mode.MaxTurns
	}
	if len(options.enabledTools) == 0 && len(mode.EnabledTools) > 0 {
		options.enabledTools = append([]string{}, mode.EnabledTools...)
	}
	if len(options.disabledTools) == 0 && len(mode.DisabledTools) > 0 {
		options.disabledTools = append([]string{}, mode.DisabledTools...)
	}
	return nil
}

func execTurnBudget(resolved config.ResolvedConfig) int {
	if resolved.MaxTurnsSet {
		return resolved.MaxTurns
	}
	return defaultExecMaxTurns
}

func resolveSelectedModel(registry modelregistry.Registry, input string) (string, string) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return input, ""
	}
	entry, notice, ok := registry.ResolveWithFallback(trimmed)
	if !ok {
		return input, ""
	}
	return entry.ID, notice
}

func modelContextWindow(registry modelregistry.Registry, modelID string) int {
	trimmed := strings.TrimSpace(modelID)
	if trimmed == "" {
		return 0
	}
	if entry, ok := registry.Resolve(trimmed); ok {
		return entry.ContextLimits.ContextWindow
	}
	return 0
}

type execModelDiscovery struct {
	profile config.ProviderProfile
	models  []providermodeldiscovery.Model
	loaded  bool
}

func (discovery *execModelDiscovery) get(ctx context.Context) []providermodeldiscovery.Model {
	if !discovery.loaded {
		discovery.models = discoveredCatalogModels(ctx, discovery.profile)
		discovery.loaded = true
	}
	return discovery.models
}

func resolveAgentContextWindow(ctx context.Context, registry modelregistry.Registry, profile config.ProviderProfile, discovery *execModelDiscovery) int {
	if window := modelContextWindow(registry, profile.Model); window > 0 {
		return window
	}
	if window := discoveredModelContextWindow(discovery.get(ctx), profile.Model); window > 0 {
		return window
	}
	return modelregistry.AgentContextWindow(0)
}

func discoveredModelContextWindow(models []providermodeldiscovery.Model, modelID string) int {
	target := strings.TrimSpace(modelID)
	for _, model := range models {
		if strings.EqualFold(strings.TrimSpace(model.ID), target) && model.ContextWindow > 0 {
			return model.ContextWindow
		}
	}
	return 0
}

func discoveredCatalogModels(ctx context.Context, profile config.ProviderProfile) []providermodeldiscovery.Model {
	descriptor, ok := providercatalog.Get(strings.TrimSpace(profile.CatalogID))
	if !ok {
		return nil
	}
	authed := discoveryCredentialProfile(profile)
	dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	models, err := providermodeldiscovery.DiscoverCatalog(dctx, descriptor, authed, providermodeldiscovery.Options{})
	if err != nil {
		return nil
	}
	return models
}

func forwardedReasoningEffort(registry modelregistry.Registry, modelID string, requested string) string {
	requested = strings.TrimSpace(requested)
	if requested == "" {
		return ""
	}
	entry, ok := registry.Get(strings.TrimSpace(modelID))
	if !ok {
		return requested
	}
	effective := modelregistry.EffectiveReasoningEffort(entry, modelregistry.ReasoningEffort(strings.ToLower(requested)))
	if effective == modelregistry.ReasoningEffortNone {
		return ""
	}
	return string(effective)
}

func reasoningEffortNotice(registry modelregistry.Registry, modelID string, requested string) string {
	trimmed := strings.TrimSpace(modelID)
	if trimmed == "" {
		return ""
	}
	entry, ok := registry.Get(trimmed)
	if !ok {
		return ""
	}
	want := modelregistry.ReasoningEffort(strings.TrimSpace(strings.ToLower(requested)))
	effective := modelregistry.EffectiveReasoningEffort(entry, want)
	if effective == modelregistry.ReasoningEffortNone {
		return fmt.Sprintf("%s does not support reasoning effort; ignoring --reasoning-effort %s", entry.ID, requested)
	}
	if want != "" && effective != want {
		return fmt.Sprintf("reasoning effort %q is not supported by %s; using %s instead", requested, entry.ID, effective)
	}
	return ""
}

func resolveExecRunMetadata(profile config.ProviderProfile) (execRunMetadata, error) {
	metadata, err := providers.ResolveRuntimeMetadata(profile, providers.Options{})
	if err != nil {
		return execRunMetadata{}, err
	}
	provider := strings.TrimSpace(string(metadata.ProviderKind))
	if provider == "" {
		provider = strings.TrimSpace(profile.Name)
	}
	apiModel := strings.TrimSpace(metadata.APIModel)
	if apiModel == "" {
		apiModel = strings.TrimSpace(profile.Model)
	}
	return execRunMetadata{
		Provider: provider,
		Model:    strings.TrimSpace(profile.Model),
		APIModel: apiModel,
	}, nil
}

func writeExecStreamJSONFinal(stdout io.Writer, cwd string, metadata execRunMetadata, permissionMode agent.PermissionMode, text string, exitCode int) int {
	runID, err := streamjson.CreateRunID(time.Now())
	if err != nil {
		return exitCrash
	}
	writer := execEventWriter{
		stdout:       stdout,
		format:       execOutputStreamJSON,
		runID:        runID,
		streamedText: &strings.Builder{},
	}
	writer.runStart(cwd, metadata, permissionMode)
	writer.final(text)
	writer.runEnd("success", exitCode)
	if writer.err != nil {
		return exitCrash
	}
	return exitCode
}

func sessionPermissionEventType(event agent.PermissionEvent) sessions.EventType {
	if event.Action == agent.PermissionActionPrompt {
		return sessions.EventPermissionRequest
	}
	if event.Action == agent.PermissionActionAllow || event.Action == agent.PermissionActionDeny || event.Action == agent.PermissionActionCancel {
		return sessions.EventPermissionDecision
	}
	return sessions.EventPermission
}

func execNotifyMode(options execOptions, resolved config.ResolvedConfig) string {
	if options.noNotify {
		return string(notify.ModeOff)
	}
	if options.notifyMode != "" {
		return options.notifyMode
	}
	return resolved.Notify.Mode
}

func resolveTracePath(options execOptions) string {
	if v := strings.TrimSpace(options.tracePath); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("QG_TRACE")); v != "" {
		return v
	}
	return ""
}

func writeTraceSnapshot(snapshot *trace.TurnTrace, dest string, stderr io.Writer) error {
	if snapshot == nil || dest == "" {
		return nil
	}
	if strings.TrimSpace(dest) == "-" {
		return trace.WriteNDJSON(stderr, snapshot)
	}
	file, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer file.Close()
	return trace.WriteNDJSON(file, snapshot)
}
