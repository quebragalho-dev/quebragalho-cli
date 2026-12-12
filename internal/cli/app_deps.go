package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/browser"
	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
	"github.com/quebragalho-dev/quebragalho-cli/internal/mcp"
	"github.com/quebragalho-dev/quebragalho-cli/internal/plugins"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providerhealth"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodeldiscovery"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
	"github.com/quebragalho-dev/quebragalho-cli/internal/worktrees"
)

type workspaceDeps struct {
	getwd func() (string, error)
}

type configDeps struct {
	resolveConfig    func(workspaceRoot string, overrides config.Overrides) (config.ResolvedConfig, error)
	resolveMCPConfig func(workspaceRoot string, excludeProject bool) (config.MCPConfig, error)
}

type providerDeps struct {
	newProvider          func(config.ProviderProfile) (qgruntime.Provider, error)
	exportActiveProvider func(providerName string)
}

type sessionDeps struct {
	newSessionStore func() *sessions.Store
}

type pluginDeps struct {
	loadPlugins func(plugins.LoadOptions) (plugins.LoadResult, error)
	skillsDir   func() string
}

type mcpDeps struct {
	resolveMCPConfig func(workspaceRoot string, excludeProject bool) (config.MCPConfig, error)
	newMCPStore      func() (*mcp.PermissionStore, error)
	newMCPTokenStore func() (*mcp.TokenStore, error)
	registerMCPTools func(context.Context, *tools.Registry, config.MCPConfig, mcp.RegisterOptions) (mcpToolRuntime, error)
}

type sandboxDeps struct {
	newSandboxStore      func() (*sandbox.GrantStore, error)
	selectSandboxBackend func(sandbox.BackendOptions) sandbox.Backend
}

type worktreeDeps struct {
	prepareWorktree func(context.Context, worktrees.Options) (worktrees.Result, error)
	releaseWorktree func(context.Context, worktrees.Options, string) error
	now             func() time.Time
}

type browserDeps struct {
	getenv         func(string) string
	openBrowser    func(ctx context.Context, url string) error
	userConfigPath func() (string, error)
}

func (d appDeps) workspaceView() workspaceDeps {
	return workspaceDeps{getwd: d.getwd}
}

func (d appDeps) configView() configDeps {
	return configDeps{resolveConfig: d.resolveConfig, resolveMCPConfig: d.resolveMCPConfig}
}

func (d appDeps) providerView() providerDeps {
	return providerDeps{newProvider: d.newProvider, exportActiveProvider: d.exportActiveProvider}
}

func (d appDeps) sessionView() sessionDeps {
	return sessionDeps{newSessionStore: d.newSessionStore}
}

func (d appDeps) pluginView() pluginDeps {
	return pluginDeps{loadPlugins: d.loadPlugins, skillsDir: d.skillsDir}
}

func (d appDeps) mcpView() mcpDeps {
	return mcpDeps{resolveMCPConfig: d.resolveMCPConfig, newMCPStore: d.newMCPStore, newMCPTokenStore: d.newMCPTokenStore, registerMCPTools: d.registerMCPTools}
}

func (d appDeps) sandboxView() sandboxDeps {
	return sandboxDeps{newSandboxStore: d.newSandboxStore, selectSandboxBackend: d.selectSandboxBackend}
}

func (d appDeps) worktreeView() worktreeDeps {
	return worktreeDeps{prepareWorktree: d.prepareWorktree, releaseWorktree: d.releaseWorktree, now: d.now}
}

func (d appDeps) browserView() browserDeps {
	return browserDeps{getenv: d.getenv, openBrowser: d.openBrowser, userConfigPath: d.userConfigPath}
}

func fillWorkspaceDeps(deps *appDeps, defaults appDeps) {
	if deps.getwd == nil {
		deps.getwd = defaults.getwd
	}
	if deps.stdin == nil {
		deps.stdin = defaults.stdin
	}
	if deps.userConfigPath == nil {
		deps.userConfigPath = defaults.userConfigPath
	}
}

func fillConfigDeps(deps *appDeps, defaults appDeps) {
	if deps.resolveConfig == nil {
		deps.resolveConfig = defaults.resolveConfig
	}
	if deps.resolveMCPConfig == nil {
		deps.resolveMCPConfig = defaults.resolveMCPConfig
	}
}

func fillProviderDeps(deps *appDeps, defaults appDeps) {
	if deps.newProviderWithOptions == nil {
		deps.newProviderWithOptions = defaults.newProviderWithOptions
	}
	if deps.probeProviderHealth == nil {
		deps.probeProviderHealth = defaults.probeProviderHealth
	}
	if deps.detectLocalRuntimes == nil {
		deps.detectLocalRuntimes = defaults.detectLocalRuntimes
	}
}

func fillSessionExtensionDeps(deps *appDeps, defaults appDeps) {
	if deps.newSessionStore == nil {
		deps.newSessionStore = defaults.newSessionStore
	}
	if deps.loadPlugins == nil {
		deps.loadPlugins = defaults.loadPlugins
	}
	if deps.loadHooks == nil {
		deps.loadHooks = defaults.loadHooks
	}
	if deps.skillsDir == nil {
		deps.skillsDir = defaults.skillsDir
	}
	if deps.pluginsDir == nil {
		deps.pluginsDir = defaults.pluginsDir
	}
	if deps.toolsDir == nil {
		deps.toolsDir = defaults.toolsDir
	}
}

func fillMCPSandboxDeps(deps *appDeps, defaults appDeps) {
	if deps.newMCPStore == nil {
		deps.newMCPStore = defaults.newMCPStore
	}
	if deps.newMCPTokenStore == nil {
		deps.newMCPTokenStore = defaults.newMCPTokenStore
	}
	if deps.newSandboxStore == nil {
		deps.newSandboxStore = defaults.newSandboxStore
	}
	if deps.selectSandboxBackend == nil {
		deps.selectSandboxBackend = defaults.selectSandboxBackend
	}
	if deps.runSandboxSetupHelper == nil {
		deps.runSandboxSetupHelper = defaults.runSandboxSetupHelper
	}
	if deps.registerMCPTools == nil {
		deps.registerMCPTools = defaults.registerMCPTools
	}
	if deps.probeMCPServers == nil {
		deps.probeMCPServers = func(ctx context.Context, servers []mcp.Server) map[string]mcp.ProbeResult {
			return mcp.ProbeServers(ctx, servers, nil)
		}
	}
}

func fillWorktreeVerifyDeps(deps *appDeps, defaults appDeps) {
	if deps.prepareWorktree == nil {
		deps.prepareWorktree = defaults.prepareWorktree
	}
	if deps.releaseWorktree == nil {
		deps.releaseWorktree = defaults.releaseWorktree
	}
	if deps.detectVerifyPlan == nil {
		deps.detectVerifyPlan = defaults.detectVerifyPlan
	}
	if deps.runVerify == nil {
		deps.runVerify = defaults.runVerify
	}
	if deps.runSelfVerify == nil {
		deps.runSelfVerify = defaults.runSelfVerify
	}
	if deps.runAgentEval == nil {
		deps.runAgentEval = defaults.runAgentEval
	}
}

func fillGitDeps(deps *appDeps, defaults appDeps) {
	if deps.inspectChanges == nil {
		deps.inspectChanges = defaults.inspectChanges
	}
	if deps.commitChanges == nil {
		deps.commitChanges = defaults.commitChanges
	}
	if deps.pushChanges == nil {
		deps.pushChanges = defaults.pushChanges
	}
	if deps.createPR == nil {
		deps.createPR = defaults.createPR
	}
	if deps.createBranch == nil {
		deps.createBranch = defaults.createBranch
	}
	if deps.isDefaultBranch == nil {
		deps.isDefaultBranch = defaults.isDefaultBranch
	}
	if deps.currentGitUser == nil {
		deps.currentGitUser = defaults.currentGitUser
	}
	if deps.headCommitSubject == nil {
		deps.headCommitSubject = defaults.headCommitSubject
	}
	if deps.commitsAhead == nil {
		deps.commitsAhead = defaults.commitsAhead
	}
	if deps.isUnbornRemote == nil {
		deps.isUnbornRemote = defaults.isUnbornRemote
	}
	if deps.refreshTrackingRef == nil {
		deps.refreshTrackingRef = defaults.refreshTrackingRef
	}
	if deps.branchUpstreamRemote == nil {
		deps.branchUpstreamRemote = defaults.branchUpstreamRemote
	}
	if deps.branchUpstreamRemoteAndMerge == nil {
		deps.branchUpstreamRemoteAndMerge = defaults.branchUpstreamRemoteAndMerge
	}
	if deps.remoteHasBranch == nil {
		deps.remoteHasBranch = defaults.remoteHasBranch
	}
	if deps.currentGitBranch == nil {
		deps.currentGitBranch = defaults.currentGitBranch
	}
	if deps.currentBranchTip == nil {
		deps.currentBranchTip = defaults.currentBranchTip
	}
}

func fillInteractionDeps(deps *appDeps, defaults appDeps) {
	if deps.runTUI == nil {
		deps.runTUI = defaults.runTUI
	}
	if deps.runEditor == nil {
		deps.runEditor = defaults.runEditor
	}
	if deps.checkUpdate == nil {
		deps.checkUpdate = defaults.checkUpdate
	}
	if deps.applyUpdate == nil {
		deps.applyUpdate = defaults.applyUpdate
	}
	if deps.now == nil {
		deps.now = defaults.now
	}
}

func wrapProviderCredentialDeps(deps *appDeps) {
	overrideNewProvider := deps.newProvider
	newProviderWithOptions := deps.newProviderWithOptions
	deps.newProvider = func(profile config.ProviderProfile) (qgruntime.Provider, error) {
		profile = runtimeCredentialProfile(profile, *deps)
		login, err := resolveProviderOAuth(profile, *deps)
		if err != nil {
			return nil, err
		}
		if overrideNewProvider != nil {
			return overrideNewProvider(profile)
		}
		return newProviderWithOptions(profile, login.providerOptions())
	}
	baseProbeProviderHealth := deps.probeProviderHealth
	deps.probeProviderHealth = func(ctx context.Context, options providerhealth.Options) providerhealth.Result {
		options.Profile = runtimeCredentialProfile(options.Profile, *deps)
		login, err := resolveProviderOAuth(options.Profile, *deps)
		switch {
		case err != nil:
			options.OAuthResolver = failingTokenResolver(err)
		case login != nil:
			options.OAuthResolver = login.resolver
		}
		return baseProbeProviderHealth(ctx, options)
	}
	overrideDiscover := deps.discoverProviderModels
	deps.discoverProviderModels = func(ctx context.Context, profile config.ProviderProfile) ([]providermodeldiscovery.Model, error) {
		if overrideDiscover != nil {
			return overrideDiscover(ctx, runtimeCredentialProfile(profile, *deps))
		}
		return discoverProviderModelsWithCredentials(ctx, profile, *deps, false)
	}
}

func fillBrowserAuthDeps(deps *appDeps, defaults appDeps) {
	if deps.openBrowser == nil {
		deps.openBrowser = browser.Open
	}
	if deps.validateLoginKey == nil {
		deps.validateLoginKey = defaults.validateLoginKey
	}
	if deps.validateEndpointKey == nil {
		deps.validateEndpointKey = defaults.validateEndpointKey
	}
	if deps.validateProviderKey == nil {
		deps.validateProviderKey = defaults.validateProviderKey
	}
}

func resolveWorkspaceRootWithView(cwd string, deps workspaceDeps) (string, error) {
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

func execSessionStoreWithView(deps sessionDeps) *sessions.Store {
	if deps.newSessionStore != nil {
		if store := deps.newSessionStore(); store != nil {
			return store
		}
	}
	return sessions.NewStore(sessions.StoreOptions{})
}

func buildProviderWithView(resolved config.ResolvedConfig, deps providerDeps) (qgruntime.Provider, error) {
	if !config.HasProviderProfile(resolved.Provider) {
		return nil, nil
	}
	provider, err := deps.newProvider(resolved.Provider)
	if err != nil {
		return nil, err
	}
	if deps.exportActiveProvider != nil {
		deps.exportActiveProvider(resolved.Provider.Name)
	}
	return provider, nil
}

func buildExecSandboxEngineWithView(workspaceRoot string, resolved config.ResolvedConfig, deps sandboxDeps, scope *sandbox.Scope) (*sandbox.Engine, error) {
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

func registerMCPToolsForWorkspaceWithView(ctx context.Context, workspaceRoot string, registry *tools.Registry, deps mcpDeps, autonomy mcp.PermissionAutonomy, trustRoot string, runners ...*execution.Runner) (mcpToolRuntime, trustSkip, error) {
	options := mcp.RegisterOptions{}
	if len(runners) > 0 {
		options.Execution = runners[0]
	}
	return registerMCPToolsForWorkspaceWithOptionsView(ctx, workspaceRoot, registry, deps, autonomy, trustRoot, options)
}

func registerMCPToolsForWorkspaceWithOptionsView(ctx context.Context, workspaceRoot string, registry *tools.Registry, deps mcpDeps, autonomy mcp.PermissionAutonomy, trustRoot string, options mcp.RegisterOptions) (mcpToolRuntime, trustSkip, error) {
	excludeProject, trustCheckErrored := resolveTrust(trustRoot)
	skip := trustSkip{
		excludedProjectConfig: excludeProject && projectMCPConfigExists(workspaceRoot),
		trustCheckErrored:     trustCheckErrored,
	}
	cfg, err := deps.resolveMCPConfig(workspaceRoot, excludeProject)
	if err != nil {
		return nil, skip, err
	}
	if len(cfg.Servers) == 0 {
		return noopMCPRuntime{}, skip, nil
	}
	store, err := deps.newMCPStore()
	if err != nil {
		return nil, skip, err
	}
	options.PermissionStore = store
	options.Autonomy = autonomy
	options.WorkspaceRoot = workspaceRoot
	options.ProjectRoot = workspaceRoot
	runtime, err := deps.registerMCPTools(ctx, registry, cfg, options)
	return runtime, skip, err
}

func activatePluginsWithView(workspaceRoot string, registry *tools.Registry, deps pluginDeps, stderr io.Writer, format execOutputFormat, trustRoot string, runners ...*execution.Runner) pluginActivation {
	excludeProject, trustCheckErrored := resolveTrust(trustRoot)
	skip := trustSkip{
		excludedProjectConfig: excludeProject && projectPluginsDirExists(workspaceRoot),
		trustCheckErrored:     trustCheckErrored,
	}

	loaded, err := deps.loadPlugins(plugins.LoadOptions{Cwd: workspaceRoot, ExcludeProject: excludeProject})
	if err != nil {
		writePluginActivationWarning(stderr, format, "failed to load plugins: "+err.Error())
		registry.Register(plugins.NewSkillTool(deps.skillsDir(), nil))
		return pluginActivation{trustSkip: skip}
	}

	for _, diagnostic := range loaded.Diagnostics {
		writePluginActivationWarning(stderr, format, formatLoadDiagnostic(diagnostic))
	}

	var runner *execution.Runner
	if len(runners) > 0 {
		runner = runners[0]
	}
	result := plugins.Activate(registry, loaded.Plugins, plugins.ActivateOptions{Cwd: workspaceRoot, Execution: runner})
	for _, warning := range result.Warnings {
		writePluginActivationWarning(stderr, format, warning)
	}

	registry.Register(plugins.NewSkillTool(deps.skillsDir(), result.SkillRoots))

	return pluginActivation{hooks: result.Hooks, skillRoots: result.SkillRoots, trustSkip: skip}
}

func checkExecMCPServerNamesForWorkspaceWithView(workspaceRoot string, trustRoot string, deps mcpDeps, run map[string]config.MCPServerConfig) error {
	if len(run) == 0 {
		return nil
	}
	excludeProject, _ := resolveTrust(trustRoot)
	cfg, err := deps.resolveMCPConfig(workspaceRoot, excludeProject)
	if err != nil {
		return err
	}
	return checkExecMCPServerNames(cfg, run)
}

func registerExecMCPServersWithView(ctx context.Context, registry *tools.Registry, deps mcpDeps, stderr io.Writer, permissionMode agent.PermissionMode, autonomy mcp.PermissionAutonomy, workspaceRoot string, runner *execution.Runner, run map[string]config.MCPServerConfig, enabledTools []string) (mcpToolRuntime, map[string]config.MCPServerConfig, error) {
	if len(run) == 0 {
		return noopMCPRuntime{}, nil, nil
	}
	names := sortedMCPServerNames(run)
	if !execMCPToolsAdvertised(permissionMode) {
		_, _ = fmt.Fprintf(stderr, "[qg] servidores MCP desta execução não conectados (%s): no modo %s as ferramentas MCP sem aprovação ficam ocultas; use --permission-mode unsafe ou --auto high para usá-las\n", strings.Join(names, ", "), permissionMode)
		return noopMCPRuntime{}, run, nil
	}
	run, unused := splitExecMCPServersByEnabledTools(run, enabledTools)
	if len(unused) > 0 {
		_, _ = fmt.Fprintf(stderr, "[qg] servidores MCP desta execução não conectados (%s): --enabled-tools não inclui nenhuma ferramenta deles\n", strings.Join(sortedMCPServerNames(unused), ", "))
	}
	if len(run) == 0 {
		return noopMCPRuntime{}, unused, nil
	}
	store, err := deps.newMCPStore()
	if err != nil {
		return nil, unused, err
	}
	runtime, err := deps.registerMCPTools(ctx, registry, config.MCPConfig{Servers: run}, mcp.RegisterOptions{
		PermissionStore: store,
		Autonomy:        autonomy,
		Execution:       runner,
		WorkspaceRoot:   workspaceRoot,
	})
	if err != nil {
		return runtime, unused, err
	}
	for _, skipped := range runtime.Skipped() {
		if _, ok := run[skipped.Name]; !ok || skipped.Err == nil {
			continue
		}
		_, _ = fmt.Fprintf(stderr, "[qg] aviso: o servidor MCP %q desta execução não conectou: %s; a execução segue sem as ferramentas dele\n", skipped.Name, redaction.ErrorMessage(skipped.Err, redaction.Options{}))
	}
	return runtime, unused, nil
}
