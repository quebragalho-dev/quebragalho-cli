package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/x/term"
	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/browser"
	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
	"github.com/quebragalho-dev/quebragalho-cli/internal/hooks"
	"github.com/quebragalho-dev/quebragalho-cli/internal/mcp"
	"github.com/quebragalho-dev/quebragalho-cli/internal/mediajobs"
	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
	"github.com/quebragalho-dev/quebragalho-cli/internal/peermsg"
	"github.com/quebragalho-dev/quebragalho-cli/internal/plugins"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodeldiscovery"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/skills"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tui"
	"github.com/quebragalho-dev/quebragalho-cli/internal/update"
)

type tuiRuntimeBundle struct {
	deps            appDeps
	stderr          io.Writer
	addDirs         []string
	theme           string
	modelFlag       string
	allowEscalation bool
	permissionMode  agent.PermissionMode
	resumeSessionID string
	resumePicker    bool
	workspaceRoot   string
	trustRoot       string
	resolved        config.ResolvedConfig
	onboarding      bool
	userConfigPath  string
	doctorUserPath  string
	projectCfgPath  string
	scope           *sandbox.Scope
	provider        qgruntime.Provider
	registry        *tools.Registry
	mediaCatalog    *agent.MediaCatalog
	videoJobs       *mediajobs.Tracker
	runner          *execution.Runner
	sandboxStore    *sandbox.GrantStore
	sandboxBackend  sandbox.Backend
	sandboxEngine   *sandbox.Engine
	specialist      *agentToolRuntime
	mcpExclude      bool
	mcpSkip         trustSkip
	mcpConfig       config.MCPConfig
	mcpPermStore    *mcp.PermissionStore
	mcpTokenStore   *mcp.TokenStore
	criticalMCP     config.MCPConfig
	optionalMCP     config.MCPConfig
	configuredMCP   mcpToolRuntime
	optionalMCPRun  *optionalMCPStartup
	awaitReadiness  func(context.Context)
	plugins         pluginActivation
	sessionStore    *sessions.Store
	peerService     *peermsg.Service
	fileTracker     *tools.FileTracker
	hookDispatcher  *hooks.Dispatcher
	hookSkip        trustSkip
	lastKnownMCP    config.MCPConfig
	sttRoot         string
	scratchBaseline scratchFileBaseline
}

func newTUIRuntimeBundle(deps appDeps, stderr io.Writer, addDirs []string, theme string, model string, allowEscalation bool, permissionMode agent.PermissionMode, resumeSessionID string, resumePicker bool) *tuiRuntimeBundle {
	return &tuiRuntimeBundle{
		deps:            deps,
		stderr:          stderr,
		addDirs:         addDirs,
		theme:           theme,
		modelFlag:       model,
		allowEscalation: allowEscalation,
		permissionMode:  permissionMode,
		resumeSessionID: resumeSessionID,
		resumePicker:    resumePicker,
	}
}

func setupRuntimeMedia(ctx context.Context, profile config.ProviderProfile, workspaceRoot string, registry *tools.Registry, withVideoJobs bool) (*agent.MediaCatalog, *mediajobs.Tracker) {
	mediaCatalog := agent.NewMediaCatalog()
	startMediaSetup(ctx, profile, workspaceRoot, registry, mediaCatalog)
	var videoJobs *mediajobs.Tracker
	if withVideoJobs {
		if videoAccount := mediaAccountFor(profile); videoAccount != nil {
			videoJobs = mediajobs.New(newMediagenVideoGateway(videoAccount), workspaceRoot)
		}
	}
	if videoTool := setupVideoTool(profile, workspaceRoot, videoJobs); videoTool != nil {
		registry.Register(videoTool)
	}
	return mediaCatalog, videoJobs
}

func (b *tuiRuntimeBundle) resolveWorkspace() error {
	workspaceRoot, err := b.deps.workspaceView().getwd()
	if err != nil {
		return err
	}
	b.workspaceRoot = workspaceRoot
	b.trustRoot = workspaceRoot
	return nil
}

func (b *tuiRuntimeBundle) loadConfig() error {
	overrides := config.Overrides{}
	if b.modelFlag != "" {
		modelRegistry, _ := modelregistry.DefaultRegistry()
		if entry, _, ok := modelRegistry.ResolveWithFallback(b.modelFlag); ok && !entry.ConversationUsable() {
			return errors.New(entry.ID + " não é um modelo de conversa (tipo " + entry.Type.DisplayName() + "); escolha um modelo da lista do /model")
		}
		resolvedModel, notice := resolveSelectedModel(modelRegistry, b.modelFlag)
		overrides.ActiveProviderModel = resolvedModel
		if notice != "" {
			_, _ = fmt.Fprintln(b.stderr, notice)
		}
	}
	resolved, err := b.deps.configView().resolveConfig(b.workspaceRoot, overrides)
	if b.modelFlag != "" && (errors.Is(err, config.ErrNoActiveProvider) || (err == nil && !config.HasProviderProfile(resolved.Provider))) {
		_, _ = fmt.Fprintln(b.stderr, "[qg] --model ignorado: nenhum provedor ativo ainda. Conclua a configuração inicial e rode de novo com -m")
		b.modelFlag = ""
	}
	if err != nil {
		if errors.Is(err, config.ErrProviderRequiresModel) || !errors.Is(err, config.ErrNoActiveProvider) {
			return err
		}
	}
	b.resolved = resolved
	return nil
}

func (b *tuiRuntimeBundle) prepareUpdateAndPaths() (int, bool) {
	browserView := b.deps.browserView()
	tui.ApplyUpdatePromptTheme(b.theme, b.resolved.Preferences.Theme, os.Getenv("QG_THEME"))
	if code, proceed := runUpdateStartup(context.Background(), b.stderr, updateStartupDeps{
		currentVersion: version,
		stdinIsTTY:     term.IsTerminal(os.Stdin.Fd()),
		env:            browserView.getenv,
		args:           os.Args,
		runPrompt:      tui.RunUpdatePrompt,
		openURL: func(url string) error {
			if browserView.openBrowser != nil {
				return browserView.openBrowser(context.Background(), url)
			}
			return browser.Open(context.Background(), url)
		},
		applyUpdate: func(ctx context.Context) (string, error) {
			result, err := update.Apply(ctx, update.Options{CurrentVersion: version})
			if err != nil {
				return "", err
			}
			if !result.Applied {
				return "", nil
			}
			return result.BinaryPath, nil
		},
		relaunch: relaunchBinary,
	}); !proceed {
		return code, false
	}
	userConfigPath, err := browserView.userConfigPath()
	if err != nil {
		return writeAppError(b.stderr, "failed to resolve user config path: "+err.Error(), 1), false
	}
	b.userConfigPath = userConfigPath
	if store, storeErr := config.ProviderKeyStoreAt(filepath.Dir(userConfigPath)); storeErr == nil {
		_, _ = config.MigratePlaintextProviderKeys(userConfigPath, store)
	}
	if resolveOptions, optErr := config.DefaultResolveOptions(b.workspaceRoot); optErr == nil {
		b.doctorUserPath = resolveOptions.UserConfigPath
		b.projectCfgPath = resolveOptions.ProjectConfigPath
	}
	return 0, true
}

func (b *tuiRuntimeBundle) resolveSetup() {
	flagProvider := b.resolved.Provider.Name
	b.resolved, b.onboarding = resolveInteractiveSetup(b.resolved)
	switch {
	case b.modelFlag == "":
	case b.onboarding:
		_, _ = fmt.Fprintln(b.stderr, "[qg] --model ignorado: o qg abre a configuração inicial primeiro. Conclua e rode de novo com -m")
		b.modelFlag = ""
	case b.resolved.Provider.Name != flagProvider:
		_, _ = fmt.Fprintf(b.stderr, "[qg] --model ignorado: o provedor %s está sem credencial e o qg abriu em %s\n", flagProvider, b.resolved.Provider.Name)
		b.modelFlag = ""
	}
}

func (b *tuiRuntimeBundle) buildScope() error {
	scope, err := newRuntimeScope(b.workspaceRoot, b.resolved.Sandbox.AdditionalWriteRoots, b.addDirs)
	if err != nil {
		return err
	}
	b.scope = scope
	return nil
}

func (b *tuiRuntimeBundle) buildProvider() error {
	provider, err := buildProviderWithView(b.resolved, b.deps.providerView())
	if err != nil {
		return err
	}
	b.provider = provider
	return nil
}

func (b *tuiRuntimeBundle) buildRegistry() {
	b.registry = newCoreRegistryScoped(b.workspaceRoot, b.scope)
	registerLocalControlTools(b.registry, b.workspaceRoot, b.resolved.LocalControl)
	if b.allowEscalation {
		b.registry.Register(tools.NewEscalateModelTool())
	}
}

func (b *tuiRuntimeBundle) setupMedia(ctx context.Context) {
	b.mediaCatalog, b.videoJobs = setupRuntimeMedia(ctx, b.resolved.Provider, b.workspaceRoot, b.registry, true)
}

func (b *tuiRuntimeBundle) buildRunnerAndSandbox() error {
	b.runner = execution.NewRunner(nil)
	sandboxDeps := b.deps.sandboxView()
	sandboxStore, err := sandboxDeps.newSandboxStore()
	if err != nil {
		return errors.New("failed to initialize sandbox grants: " + err.Error())
	}
	if notice, err := sandboxStore.ConsumeMigrationNotice(); err != nil {
		return errors.New("failed to migrate sandbox grants: " + err.Error())
	} else if notice != "" {
		_, _ = fmt.Fprintln(b.stderr, "[qg] "+notice)
	}
	b.sandboxStore = sandboxStore
	b.sandboxBackend = sandboxDeps.selectSandboxBackend(sandbox.BackendOptions{})
	b.sandboxEngine = sandbox.NewEngine(sandbox.EngineOptions{
		WorkspaceRoot:    b.workspaceRoot,
		Policy:           applyConfiguredSandboxPolicy(sandbox.DefaultPolicy(), b.resolved.Sandbox),
		Store:            sandboxStore,
		Backend:          b.sandboxBackend,
		Scope:            b.scope,
		SensitiveEnvKeys: providerSensitiveEnvKeys(b.resolved),
	})
	b.runner.SetPreparer(b.sandboxEngine)
	return nil
}

func (b *tuiRuntimeBundle) registerSpecialists() error {
	specialistRuntime, err := registerSpecialistTools(b.registry, b.workspaceRoot, b.resolved.Swarm.MaxTeamSize)
	if err != nil {
		return errors.New("failed to initialize specialist tools: " + err.Error())
	}
	b.specialist = specialistRuntime
	return nil
}

func (b *tuiRuntimeBundle) registerConfiguredMCP() error {
	mcpDeps := b.deps.mcpView()
	mcpExcludeProject, mcpTrustErrored := resolveTrust(b.workspaceRoot)
	b.mcpExclude = mcpExcludeProject
	b.mcpSkip = trustSkip{
		excludedProjectConfig: mcpExcludeProject && projectMCPConfigExists(b.workspaceRoot),
		trustCheckErrored:     mcpTrustErrored,
	}
	mcpConfig, err := mcpDeps.resolveMCPConfig(b.workspaceRoot, mcpExcludeProject)
	if err != nil {
		return err
	}
	b.mcpConfig = mcpConfig
	mcpPermissionStore, err := mcpDeps.newMCPStore()
	if err != nil {
		return errors.New("failed to initialize MCP permissions: " + err.Error())
	}
	b.mcpPermStore = mcpPermissionStore
	mcpTokenStore, err := mcpDeps.newMCPTokenStore()
	if err != nil {
		_, _ = fmt.Fprintf(b.stderr, "[qg] warning: failed to initialize MCP OAuth tokens: %s\n", err)
		mcpTokenStore = nil
		err = nil
	}
	b.mcpTokenStore = mcpTokenStore
	criticalMCPConfig, optionalMCPConfig := splitMCPStartupConfig(mcpConfig)
	b.criticalMCP = criticalMCPConfig
	b.optionalMCP = optionalMCPConfig
	b.configuredMCP = mcpToolRuntime(noopMCPRuntime{})
	if len(criticalMCPConfig.Servers) > 0 {
		runtime, registerErr := mcpDeps.registerMCPTools(context.Background(), b.registry, criticalMCPConfig, mcp.RegisterOptions{
			PermissionStore: mcpPermissionStore,
			Autonomy:        mcp.AutonomyLow,
			Execution:       b.runner,
			WorkspaceRoot:   b.workspaceRoot,
			ProjectRoot:     b.workspaceRoot,
		})
		if registerErr != nil {
			closeMCPRuntime(b.stderr, runtime)
			return errors.New(redaction.ErrorMessage(registerErr, redaction.Options{}))
		}
		b.configuredMCP = runtime
	}
	for _, skipped := range b.configuredMCP.Skipped() {
		if skipped.UnconfiguredDefault {
			continue
		}
		fmt.Fprintf(b.stderr, "warning: MCP server %s unavailable, skipped: %s\n", skipped.Name, redaction.ErrorMessage(skipped.Err, redaction.Options{}))
	}
	return nil
}

func (b *tuiRuntimeBundle) activateExtensions() {
	b.plugins = activatePluginsWithView(b.workspaceRoot, b.registry, b.deps.pluginView(), b.stderr, execOutputText, b.trustRoot, b.runner)
	if b.permissionMode == "" {
		b.permissionMode = agent.PermissionModeAsk
	}
	b.sessionStore = execSessionStoreWithView(b.deps.sessionView())
	peerClass := peermsg.PermissionPrompting
	if b.permissionMode == agent.PermissionModeUnsafe {
		peerClass = peermsg.PermissionBypass
	}
	peerService, peerErr := peermsg.New(peermsg.Options{
		Identity: peermsg.Identity{
			Cwd:             b.workspaceRoot,
			PermissionClass: peerClass,
		},
		InboundPolicy: peermsg.InboundPolicy(b.resolved.CrossSessionInbound),
	})
	if peerErr != nil {
		fmt.Fprintf(b.stderr, "warning: cross-session messaging unavailable: %s\n", peerErr)
		peerService = nil
	} else {
		for _, tool := range tools.NewPeerSessionTools(peerService) {
			b.registry.Register(tool)
		}
	}
	b.peerService = peerService
	registerToolSearchIfEligible(b.registry, b.resolved.Tools.DeferThreshold, b.permissionMode, nil, nil)
}

func (b *tuiRuntimeBundle) startOptionalMCP() {
	if len(b.optionalMCP.Servers) == 0 {
		return
	}
	b.optionalMCPRun = startOptionalMCP(
		context.Background(),
		b.registry,
		b.optionalMCP,
		mcp.RegisterOptions{
			PermissionStore: b.mcpPermStore,
			Autonomy:        mcp.AutonomyLow,
			Execution:       b.runner,
			WorkspaceRoot:   b.workspaceRoot,
		},
		b.deps.mcpView().registerMCPTools,
		func() {
			registerToolSearchIfEligible(b.registry, b.resolved.Tools.DeferThreshold, b.permissionMode, nil, nil)
		},
	)
	b.awaitReadiness = func(ctx context.Context) {
		b.optionalMCPRun.Await(ctx, optionalMCPPromptGrace)
	}
}

func (b *tuiRuntimeBundle) buildHooks() {
	b.lastKnownMCP = b.mcpConfig
	b.fileTracker = tools.NewFileTracker()
	if b.userConfigPath != "" {
		b.sttRoot = filepath.Join(filepath.Dir(b.userConfigPath), "stt")
	}
	b.hookDispatcher, b.hookSkip = newHookDispatcherWithExtra(b.workspaceRoot, b.plugins.hooks, b.trustRoot, b.runner)
	emitTrustNotice(b.stderr, b.hookSkip, b.plugins.trustSkip, b.mcpSkip)
}

func (b *tuiRuntimeBundle) shutdown() {
	if b == nil {
		return
	}
	if b.optionalMCPRun != nil {
		closeMCPRuntime(b.stderr, b.optionalMCPRun)
	}
	if b.configuredMCP != nil {
		closeMCPRuntime(b.stderr, b.configuredMCP)
	}
	if b.specialist != nil {
		closeSpecialistRuntime(b.stderr, b.specialist)
	}
}

func (b *tuiRuntimeBundle) run() int {
	updateNotice, updateNoticeState := buildUpdateNoticeOptions(b.deps.getenv)
	return b.deps.runTUI(context.Background(), tui.Options{
		Cwd:                   b.workspaceRoot,
		Version:               version,
		Theme:                 b.theme,
		SavedTheme:            b.resolved.Preferences.Theme,
		SavedResponseStyle:    b.resolved.Preferences.ResponseStyle,
		UpdateNotice:          updateNotice,
		UpdateNoticeStateFile: updateNoticeState,
		UserConfigPath:        b.userConfigPath,
		DoctorUserConfigPath:  b.doctorUserPath,
		ProjectConfigPath:     b.projectCfgPath,
		ProviderName:          b.resolved.Provider.Name,
		ModelName:             b.resolved.Provider.Model,
		ProviderProfile:       b.resolved.Provider,
		SavedProviders:        usableSavedProviders(b.resolved.Providers),
		FavoriteModels:        b.resolved.Preferences.FavoriteModels,
		RecentModels:          b.resolved.Preferences.RecentModels,
		RecapsEnabled:         b.resolved.Preferences.RecapsEnabled(),
		LocalControl:          b.resolved.LocalControl,
		CompactionModel:       b.resolved.Preferences.CompactionModel,
		AutoCompactLimit:      b.resolved.Preferences.AutoCompactLimit,
		StatusLine:            b.resolved.StatusLine,
		StatusLineWarning: func() string {
			var notes []string
			if b.resolved.ProjectStatusLineCommandIgnored {
				notes = append(notes, "Statusline: o comando de statusline do projeto (.qg/config.json) foi ignorado — comandos externos só valem na config do usuário.")
			}
			notes = append(notes, b.resolved.StatusLineWarnings...)
			return strings.Join(notes, "\n")
		}(),
		SandboxWarning: firstSandboxSessionWarning(
			b.resolved.Sandbox.Enabled == nil || *b.resolved.Sandbox.Enabled,
			b.sandboxBackend,
		),
		Provider:    b.provider,
		NewProvider: b.deps.newProvider,
		NewTurnSessionProvider: func(profile config.ProviderProfile, provider qgruntime.Provider) qgruntime.TurnSessionProvider {
			if provider == nil {
				return nil
			}
			if optimized, ok := providers.OptimizedTurnSessions(profile, provider, providers.Options{}); ok {
				return optimized
			}
			return providers.DefaultTurnSessions(profile, provider, providers.Options{})
		},
		ProbeProviderHealth: b.deps.probeProviderHealth,
		DiscoverProviderModels: func(ctx context.Context, profile config.ProviderProfile) ([]providermodeldiscovery.Model, error) {
			return discoverProviderModelsWithCredentials(ctx, profile, b.deps, true)
		},
		Connector:   newProviderConnector(b.deps),
		OpenBrowser: b.deps.openBrowser,
		UserAgent:   userAgent(),
		PrepareRunCompletionWarning: func() {
			b.scratchBaseline = scratchFileSnapshot(b.workspaceRoot)
		},
		RunCompletionWarning: func() string {
			return scratchFileWarning(b.workspaceRoot, b.scratchBaseline)
		},
		Registry:           b.registry,
		MediaCatalog:       b.mediaCatalog,
		VideoJobs:          b.videoJobs,
		AwaitToolReadiness: b.awaitReadiness,
		SessionStore:       b.sessionStore,
		PeerService:        b.peerService,
		SandboxStore:       b.sandboxStore,
		MCPConfig:          b.mcpConfig,
		MCPSkipped:         mcpSkippedIncludingOptional(b.configuredMCP, b.optionalMCPRun),
		MCPStatus:          mcpStatusFunc(b.configuredMCP, b.optionalMCPRun),
		MCPReconnect:       mcpReconnectFunc(b.configuredMCP, b.optionalMCPRun),
		MCPPermissionStore: b.mcpPermStore,
		MCPTokenStore:      b.mcpTokenStore,
		MCPCommand: func(ctx context.Context, args []string) tui.MCPCommandResult {
			if ctx == nil {
				ctx = context.Background()
			}
			var stdout, stderr bytes.Buffer
			exitCode := runMCPWithContext(ctx, args, &stdout, &stderr, b.deps)
			nextConfig := b.lastKnownMCP
			if refreshed, err := b.deps.resolveMCPConfig(b.workspaceRoot, b.mcpExclude); err == nil {
				b.lastKnownMCP = refreshed
				nextConfig = refreshed
			}
			return tui.MCPCommandResult{
				Config:   nextConfig,
				Output:   strings.TrimSpace(stdout.String()),
				Error:    strings.TrimSpace(stderr.String()),
				ExitCode: exitCode,
			}
		},
		SandboxSetupCommand:  tuiSandboxSetupCommand(b.sandboxBackend, b.deps),
		PermissionJudgeModel: strings.TrimSpace(b.resolved.Sandbox.DecisionModel),
		NewPermissionJudge: func(model string) agent.PermissionJudge {
			return newPermissionJudgeForModel(b.resolved, model)
		},
		AgentOptions: agent.Options{
			MaxTurns:        b.resolved.MaxTurns,
			Registry:        b.registry,
			PermissionMode:  b.permissionMode,
			Autonomy:        "low",
			BetweenTurns:    mcpBetweenTurns(b.configuredMCP),
			Sandbox:         b.sandboxEngine,
			PermissionJudge: newPermissionJudge(b.resolved),
			FileTracker:     b.fileTracker,
			Hooks:           b.hookDispatcher,
			DeferThreshold:  b.resolved.Tools.DeferThreshold,
			Specialists:     b.specialist.specialists,
			Skills:          b.plugins.skillInfos(b.deps.skillsDir()),
		},
		AllowEscalation: b.allowEscalation,
		LoadSkills: cachedSkillsLoader(func() []skills.Skill {
			merged, _ := plugins.MergedSkillsLoaded(b.deps.skillsDir(), b.plugins.skillRoots)
			return skills.MergeBuiltins(merged)
		}),
		PermissionMode:            b.permissionMode,
		Notify:                    b.resolved.Notify,
		KeyBindings:               b.resolved.KeyBindings,
		STT:                       b.resolved.STT,
		ResumeSessionID:           b.resumeSessionID,
		ShowResumePicker:          b.resumePicker,
		ResumeKeepsFlagModel:      b.modelFlag != "" && (b.resumeSessionID != "" || b.resumePicker),
		BuildDictationTranscriber: newDictationTranscriberFactory(b.resolved, b.userConfigPath),
		STTDownloadRoot:           b.sttRoot,
		STTKeyStatus:              newSTTKeyStatus(b.resolved, b.userConfigPath),
		SaveSTTKey:                newSaveSTTKey(b.userConfigPath),
		Logout: func() (tui.LogoutSummary, error) {
			result, err := logoutQG(b.deps, io.Discard)
			if err != nil {
				return tui.LogoutSummary{}, err
			}
			return tui.LogoutSummary{Message: logoutMessage(result)}, nil
		},
		Setup: tui.SetupOptions{
			Visible:        b.onboarding,
			Required:       b.onboarding,
			ConfigPath:     b.userConfigPath,
			Providers:      setupProviderOptions(),
			ValidateAPIKey: b.deps.validateLoginKey,
			Save: func(selection tui.SetupSelection) (tui.SetupResult, error) {
				return saveSetupProvider(b.deps, selection, setupSaveOptions{})
			},
			DeviceStart: func(ctx context.Context) (tui.DeviceAuth, any, error) {
				client, err := qgDeviceClient(b.deps)
				if err != nil {
					return tui.DeviceAuth{}, nil, err
				}
				auth, err := client.RequestDeviceCode(ctx)
				return tui.DeviceAuth{
					UserCode:                auth.UserCode,
					VerificationURI:         auth.VerificationURI,
					VerificationURIComplete: auth.VerificationURIComplete,
					ExpiresAt:               auth.ExpiresAt,
				}, auth, err
			},
			DeviceWait: func(ctx context.Context, opaque any) (string, error) {
				client, err := qgDeviceClient(b.deps)
				if err != nil {
					return "", err
				}
				auth, ok := opaque.(qgaccount.DeviceAuth)
				if !ok {
					return "", fmt.Errorf("device login: unexpected auth state %T", opaque)
				}
				return client.PollDeviceToken(ctx, auth, qgaccount.DevicePollOptions{})
			},
			OpenBrowser: b.deps.openBrowser,
		},
	})
}
