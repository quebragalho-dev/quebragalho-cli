package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/envbool"
	"github.com/quebragalho-dev/quebragalho-cli/internal/hooks"
	"github.com/quebragalho-dev/quebragalho-cli/internal/localcontrol"
	"github.com/quebragalho-dev/quebragalho-cli/internal/mcp"
	"github.com/quebragalho-dev/quebragalho-cli/internal/observability"
	"github.com/quebragalho-dev/quebragalho-cli/internal/plugins"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providerconnect"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providerhealth"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodeldiscovery"
	"github.com/quebragalho-dev/quebragalho-cli/internal/provideronboarding"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qggit"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
	"github.com/quebragalho-dev/quebragalho-cli/internal/selfverify"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/skills"
	"github.com/quebragalho-dev/quebragalho-cli/internal/specialist"
	"github.com/quebragalho-dev/quebragalho-cli/internal/swarm"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tui"
	"github.com/quebragalho-dev/quebragalho-cli/internal/update"
	"github.com/quebragalho-dev/quebragalho-cli/internal/verify"
	"github.com/quebragalho-dev/quebragalho-cli/internal/worktrees"
)

var version = "dev"

type appDeps struct {
	getwd                        func() (string, error)
	stdin                        io.Reader
	userConfigPath               func() (string, error)
	resolveConfig                func(workspaceRoot string, overrides config.Overrides) (config.ResolvedConfig, error)
	resolveMCPConfig             func(workspaceRoot string, excludeProject bool) (config.MCPConfig, error)
	newProvider                  func(config.ProviderProfile) (qgruntime.Provider, error)
	newProviderWithOptions       func(config.ProviderProfile, providers.Options) (qgruntime.Provider, error)
	exportActiveProvider         func(providerName string)
	getenv                       func(string) string
	probeProviderHealth          func(context.Context, providerhealth.Options) providerhealth.Result
	validateLoginKey             func(context.Context, string) error
	validateEndpointKey          func(ctx context.Context, baseURL, key string) error
	validateProviderKey          providerconnect.KeyValidator
	discoverProviderModels       func(context.Context, config.ProviderProfile) ([]providermodeldiscovery.Model, error)
	newQGAccountClient           func() (qgAccountAPI, error)
	newQGDeviceClient            func() (qgDeviceAPI, error)
	openBrowser                  func(ctx context.Context, url string) error
	detectLocalRuntimes          func(context.Context, provideronboarding.LocalDetectOptions) []provideronboarding.DetectedLocalRuntime
	newSessionStore              func() *sessions.Store
	loadPlugins                  func(plugins.LoadOptions) (plugins.LoadResult, error)
	loadHooks                    func(hooks.LoadOptions) (hooks.LoadResult, error)
	skillsDir                    func() string
	pluginsDir                   func() string
	toolsDir                     func() string
	newMCPStore                  func() (*mcp.PermissionStore, error)
	newMCPTokenStore             func() (*mcp.TokenStore, error)
	newSandboxStore              func() (*sandbox.GrantStore, error)
	selectSandboxBackend         func(sandbox.BackendOptions) sandbox.Backend
	runSandboxSetupHelper        func(path string, args []string, stdout io.Writer, stderr io.Writer) error
	registerMCPTools             func(context.Context, *tools.Registry, config.MCPConfig, mcp.RegisterOptions) (mcpToolRuntime, error)
	probeMCPServers              func(context.Context, []mcp.Server) map[string]mcp.ProbeResult
	prepareWorktree              func(context.Context, worktrees.Options) (worktrees.Result, error)
	releaseWorktree              func(context.Context, worktrees.Options, string) error
	detectVerifyPlan             func(string) (verify.Plan, error)
	runVerify                    func(context.Context, verify.Plan, verify.RunOptions) verify.Report
	runSelfVerify                func(context.Context, verify.Plan, selfverify.Options) selfverify.Report
	runAgentEval                 func(context.Context, agentEvalOptions) (agentEvalReport, error)
	inspectChanges               func(context.Context, qggit.InspectOptions) (qggit.ChangeSummary, error)
	commitChanges                func(context.Context, qggit.CommitOptions) (qggit.CommitResult, error)
	pushChanges                  func(context.Context, qggit.PushOptions) (qggit.PushResult, error)
	createPR                     func(context.Context, qggit.PROptions) (qggit.PRResult, error)
	createBranch                 func(context.Context, qggit.BranchOptions) (qggit.BranchResult, error)
	isDefaultBranch              func(context.Context, qggit.DefaultBranchOptions) (bool, string, string, error)
	currentGitUser               func(context.Context, string) string
	headCommitSubject            func(context.Context, string) string
	commitsAhead                 func(context.Context, string, string, string) (int, error)
	isUnbornRemote               func(context.Context, string, string) (bool, error)
	refreshTrackingRef           func(context.Context, string, string, string) error
	branchUpstreamRemote         func(context.Context, string, string) string
	branchUpstreamRemoteAndMerge func(context.Context, string, string) (string, string)
	resolveRemoteBranchTip       func(context.Context, string, string, string) (string, error)
	remoteHasBranch              func(context.Context, string, string, string) (bool, error)
	currentGitBranch             func(context.Context, string) string
	currentBranchTip             func(context.Context, string) string
	deleteBranch                 func(context.Context, string, string, string) error
	resetBranchRef               func(context.Context, string, string, string, string) error
	runTUI                       func(context.Context, tui.Options) int
	runEditor                    func(string) error
	checkUpdate                  func(context.Context, update.Options) (update.Result, error)
	applyUpdate                  func(context.Context, update.Options) (update.ApplyResult, error)
	now                          func() time.Time
}

type mcpToolRuntime interface {
	Close() error
	Skipped() []mcp.SkippedServer
}

type noopMCPRuntime struct{}

func (noopMCPRuntime) Close() error {
	return nil
}

func (noopMCPRuntime) Skipped() []mcp.SkippedServer {
	return nil
}

func Run(args []string, stdout io.Writer, stderr io.Writer) int {
	return runWithDeps(args, stdout, stderr, defaultAppDeps())
}

func defaultAppDeps() appDeps {
	return appDeps{
		getwd:                os.Getwd,
		stdin:                os.Stdin,
		userConfigPath:       config.DefaultUserConfigPath,
		exportActiveProvider: config.SetActiveProviderEnv,
		getenv:               os.Getenv,
		resolveConfig: func(workspaceRoot string, overrides config.Overrides) (config.ResolvedConfig, error) {
			options, err := config.DefaultResolveOptions(workspaceRoot)
			if err != nil {
				return config.ResolvedConfig{}, err
			}
			options.Overrides = overrides
			return config.Resolve(options)
		},
		resolveMCPConfig: func(workspaceRoot string, excludeProject bool) (config.MCPConfig, error) {
			options, err := config.DefaultResolveOptions(workspaceRoot)
			if err != nil {
				return config.MCPConfig{}, err
			}
			options.ExcludeProject = excludeProject
			return config.ResolveMCP(options)
		},
		newProviderWithOptions: func(profile config.ProviderProfile, options providers.Options) (qgruntime.Provider, error) {
			options.UserAgent = userAgent()
			return providers.New(profile, options)
		},
		probeProviderHealth: providerhealth.Probe,
		validateLoginKey:    defaultValidateLoginKey,
		validateEndpointKey: defaultValidateEndpointKey,
		validateProviderKey: providerconnect.DiscoveryValidator(userAgent()),
		detectLocalRuntimes: provideronboarding.DetectLocalRuntimes,
		newSessionStore: func() *sessions.Store {
			return sessions.NewStore(sessions.StoreOptions{})
		},
		loadPlugins: plugins.Load,
		loadHooks:   hooks.LoadConfig,
		skillsDir: func() string {
			return skills.DefaultDir(nil)
		},
		pluginsDir: defaultUserPluginsDir,
		toolsDir:   defaultUserPluginsDir,
		newMCPStore: func() (*mcp.PermissionStore, error) {
			return mcp.NewPermissionStore(mcp.StoreOptions{})
		},
		newMCPTokenStore: func() (*mcp.TokenStore, error) {
			return mcp.NewTokenStore(mcp.TokenStoreOptions{})
		},
		newSandboxStore: func() (*sandbox.GrantStore, error) {
			return sandbox.NewGrantStore(sandbox.StoreOptions{})
		},
		selectSandboxBackend: sandbox.SelectBackend,
		runSandboxSetupHelper: func(path string, args []string, stdout io.Writer, stderr io.Writer) error {
			cmd := exec.Command(path, args...)
			cmd.Stdout = stdout
			cmd.Stderr = stderr
			return cmd.Run()
		},
		registerMCPTools: func(ctx context.Context, registry *tools.Registry, cfg config.MCPConfig, options mcp.RegisterOptions) (mcpToolRuntime, error) {
			return mcp.RegisterTools(ctx, registry, cfg, options)
		},
		prepareWorktree:  worktrees.Prepare,
		releaseWorktree:  worktrees.Release,
		detectVerifyPlan: verify.DetectPlan,
		runVerify:        verify.Run,
		runSelfVerify:    selfverify.Run,
		runAgentEval:     defaultRunAgentEval,
		inspectChanges:   qggit.Inspect,
		commitChanges:    qggit.Commit,
		pushChanges:      qggit.Push,
		createPR:         qggit.CreatePR,
		createBranch:     qggit.CreateBranch,
		isDefaultBranch:  qggit.IsDefaultBranch,
		currentGitUser: func(ctx context.Context, cwd string) string {
			return qggit.CurrentGitUser(ctx, cwd, nil)
		},
		headCommitSubject: func(ctx context.Context, cwd string) string {
			return qggit.HeadCommitSubject(ctx, cwd, nil)
		},
		commitsAhead: func(ctx context.Context, cwd, remote, branch string) (int, error) {
			return qggit.CommitsAhead(ctx, cwd, remote, branch, nil)
		},
		isUnbornRemote: func(ctx context.Context, cwd, remote string) (bool, error) {
			return qggit.IsUnbornRemote(ctx, cwd, remote, nil)
		},
		refreshTrackingRef: func(ctx context.Context, cwd, remote, branch string) error {
			return qggit.RefreshTrackingRef(ctx, cwd, remote, branch, nil)
		},
		branchUpstreamRemote: func(ctx context.Context, cwd, branch string) string {
			return qggit.UpstreamRemote(ctx, cwd, branch, nil)
		},
		branchUpstreamRemoteAndMerge: func(ctx context.Context, cwd, branch string) (string, string) {
			return qggit.UpstreamRemoteAndMergeBranch(ctx, cwd, branch, nil)
		},
		resolveRemoteBranchTip: func(ctx context.Context, cwd, remote, branch string) (string, error) {
			return qggit.ResolveRemoteBranchTip(ctx, cwd, remote, branch, nil)
		},
		remoteHasBranch: func(ctx context.Context, cwd, remote, branch string) (bool, error) {
			return qggit.RemoteHasBranch(ctx, cwd, remote, branch, nil)
		},
		currentGitBranch: func(ctx context.Context, cwd string) string {
			return qggit.CurrentBranch(ctx, cwd, nil)
		},
		currentBranchTip: func(ctx context.Context, cwd string) string {
			return qggit.CurrentBranchTip(ctx, cwd, nil)
		},
		deleteBranch: func(ctx context.Context, cwd, fallbackBranch, branchToDelete string) error {
			return qggit.DeleteBranch(ctx, cwd, fallbackBranch, branchToDelete, nil)
		},
		resetBranchRef: func(ctx context.Context, cwd, branch, newTip, expectedOld string) error {
			return qggit.ResetBranchRef(ctx, cwd, branch, newTip, nil, expectedOld)
		},
		runTUI:      tui.Run,
		runEditor:   openEditor,
		checkUpdate: update.Check,
		applyUpdate: update.Apply,
		now:         time.Now,
	}
}

func userAgent() string {
	return "qg/" + version
}

func defaultUserPluginsDir() string {
	roots, err := plugins.ResolveRoots(plugins.ResolveRootOptions{})
	if err != nil {
		return ""
	}
	for _, root := range roots {
		if root.Source == plugins.SourceUser {
			return root.Path
		}
	}
	return ""
}

func runWithDeps(args []string, stdout io.Writer, stderr io.Writer, deps appDeps) (exitCode int) {
	if len(args) > 0 {
		switch args[0] {
		case sandbox.WindowsCommandRunnerSubcommand:
			return sandbox.RunWindowsSandboxCommandRunner(args[1:], stderr)
		case sandbox.WindowsSandboxSetupSubcommand:
			return sandbox.RunWindowsSandboxSetup(args[1:], stderr)
		}
	}

	defer observability.Recover(observability.DefaultCrashDir(), "cli", stderr, &exitCode)
	deps = fillAppDeps(deps)

	root, args, err := splitLeadingRootFlags(args)
	if err != nil {
		return writeAppError(stderr, err.Error(), 1)
	}
	addDirs, theme, allowEscalation, modelFlag := root.addDirs, root.theme, root.allowEscalation, root.model

	noBrowser := root.noBrowser || envbool.Parse(os.Getenv("QG_NO_BROWSER"), false)
	if len(args) == 0 {
		if noBrowser {
			deps.openBrowser = nil
		}
		if root.continueSet || root.resumeSet {
			sessionID, picker, err := resolveRootResume(root, deps)
			if err != nil {
				return writeAppError(stderr, err.Error(), 1)
			}
			return runInteractiveTUI(stderr, deps, agent.PermissionModeAsk, addDirs, theme, modelFlag, allowEscalation, sessionID, picker)
		}
		return runInteractiveTUI(stderr, deps, agent.PermissionModeAsk, addDirs, theme, modelFlag, allowEscalation, "", false)
	}

	forwardsRootFlags := false
	switch args[0] {
	case "--dangerously-skip-permissions", "--skip-permissions-unsafe", "-p", "--prompt", "exec":
		forwardsRootFlags = true
	}
	if len(addDirs) > 0 && !forwardsRootFlags {
		return writeAppError(stderr, "--add-dir is only supported for the interactive TUI and exec", 1)
	}
	if allowEscalation && !forwardsRootFlags {
		return writeAppError(stderr, "--allow-escalation is only supported for the interactive TUI and exec", 1)
	}
	if root.noBrowser && args[0] != "--dangerously-skip-permissions" && args[0] != "--skip-permissions-unsafe" {
		return writeAppError(stderr, "--no-browser serve só para o TUI interativo (veja `qg login --help` para a flag de login)", 1)
	}
	if root.model != "" && !acceptsRootModelFlag(args[0]) {
		return writeAppError(stderr, "--model na raiz serve só para o TUI interativo; para execuções únicas use `qg exec -m <modelo>`", 1)
	}
	if (root.continueSet || root.resumeSet) && args[0] != "--dangerously-skip-permissions" && args[0] != "--skip-permissions-unsafe" {
		return writeAppError(stderr, "--continue e --resume servem só para o TUI interativo (sem subcomando); para execuções únicas use `qg exec --resume`", 1)
	}

	switch args[0] {
	case "--dangerously-skip-permissions", "--skip-permissions-unsafe":
		more, rest, err := splitLeadingRootFlags(args[1:])
		if err != nil {
			return writeAppError(stderr, err.Error(), 1)
		}
		moreDirs := more.addDirs
		skipTheme := theme
		if more.theme != "" {
			skipTheme = more.theme
		}
		skipAllowEscalation := more.allowEscalation
		skipModel := modelFlag
		if more.model != "" {
			skipModel = more.model
		}
		if noBrowser || more.noBrowser {
			deps.openBrowser = nil
		}
		mergedResume := root
		if more.continueSet || more.resumeSet {
			if (mergedResume.continueSet || mergedResume.resumeSet) && (more.continueSet || more.resumeSet) {
				return writeAppError(stderr, "use --continue ou --resume, não ambos", 1)
			}
			mergedResume.continueSet = mergedResume.continueSet || more.continueSet
			if more.continueID != "" {
				mergedResume.continueID = more.continueID
			}
			mergedResume.resumeSet = mergedResume.resumeSet || more.resumeSet
			if more.resumeID != "" {
				mergedResume.resumeID = more.resumeID
			}
		}
		for _, arg := range rest {
			if arg == "--add-dir" || strings.HasPrefix(arg, "--add-dir=") {
				return writeAppError(stderr, "--add-dir must come before any other arguments (it may precede or follow --dangerously-skip-permissions)", 1)
			}
		}
		if (mergedResume.continueSet && mergedResume.continueID == "") || (mergedResume.resumeSet && mergedResume.resumeID == "") {
			if len(rest) == 1 && strings.TrimSpace(rest[0]) != "" && !strings.HasPrefix(strings.TrimSpace(rest[0]), "-") && sessions.ValidSessionID(strings.TrimSpace(rest[0])) {
				if mergedResume.continueSet {
					mergedResume.continueID = strings.TrimSpace(rest[0])
				} else {
					mergedResume.resumeID = strings.TrimSpace(rest[0])
				}
				rest = nil
			}
		}
		for _, arg := range rest {
			if strings.TrimSpace(arg) != "" {
				return writeAppError(stderr, "--dangerously-skip-permissions launches the interactive TUI and takes no prompt or subcommand; for a one-shot unsafe run use `qg exec --dangerously-skip-permissions -p \"...\"`", 1)
			}
		}
		if mergedResume.continueSet || mergedResume.resumeSet {
			sessionID, picker, err := resolveRootResume(mergedResume, deps)
			if err != nil {
				return writeAppError(stderr, err.Error(), 1)
			}
			return runInteractiveTUI(stderr, deps, agent.PermissionModeUnsafe, append(append([]string{}, addDirs...), moreDirs...), skipTheme, skipModel, allowEscalation || skipAllowEscalation, sessionID, picker)
		}
		return runInteractiveTUI(stderr, deps, agent.PermissionModeUnsafe, append(append([]string{}, addDirs...), moreDirs...), skipTheme, skipModel, allowEscalation || skipAllowEscalation, "", false)
	case "-h", "--help", "help":
		if err := writeHelp(stdout); err != nil {
			return 1
		}
		return 0
	case "-v", "--version", "version":
		for _, a := range args[1:] {
			if a == "-h" || a == "--help" {
				if _, err := fmt.Fprintln(stdout, "Uso: qg version\n\nMostra a versão da CLI do QG. Não aceita flags."); err != nil {
					return 1
				}
				return 0
			}
		}
		if !stdoutIsTerminal(stdout) {
			if _, err := fmt.Fprintf(stdout, "qg %s\n", version); err != nil {
				return 1
			}
			return 0
		}
		if _, err := fmt.Fprintf(stdout, "%s\n\nqg %s\n", tui.WordmarkForWidth(stdoutTerminalWidth(stdout)), version); err != nil {
			return 1
		}
		return 0
	case "-p", "--prompt":
		if len(args) < 2 {
			return writePromptRequired(stderr)
		}
		execArgs := append(rootFlagArgs(addDirs, allowEscalation), "--prompt="+args[1])
		execArgs = append(execArgs, args[2:]...)
		return runExec(execArgs, stdout, stderr, deps)
	case "exec":
		return runExec(append(rootFlagArgs(addDirs, allowEscalation), args[1:]...), stdout, stderr, deps)
	case "completions":
		return runCompletions(args[1:], stdout, stderr)
	case "daemon":
		return runDaemon(args[1:], stdout, stderr, deps)
	case "config":
		return runConfig(args[1:], stdout, stderr, deps)
	case "models":
		return runModels(args[1:], stdout, stderr, deps)
	case "balance":
		return runBalance(args[1:], stdout, stderr, deps)
	case "key", "whoami":
		return runKey(args[1:], stdout, stderr, deps)
	case "providers":
		return runProviders(args[1:], stdout, stderr, deps)
	case "doctor":
		return runDoctor(args[1:], stdout, stderr, deps)
	case "setup":
		return runSetup(args[1:], stdout, stderr, deps)
	case "login":
		return runLogin(args[1:], stdout, stderr, deps)
	case "context":
		return runContext(args[1:], stdout, stderr, deps)
	case "repo-map", "repomap":
		return runRepoMap(args[1:], stdout, stderr, deps)
	case "search", "find":
		return runSearch(args[1:], stdout, stderr, deps)
	case "sessions", "session":
		return runSessions(args[1:], stdout, stderr, deps)
	case "spec":
		return runSpec(args[1:], stdout, stderr, deps)
	case "init":
		return runInit(args[1:], stdout, stderr, deps)
	case "specialists", "specialist":
		return runSpecialists(args[1:], stdout, stderr, deps)
	case "plugins", "plugin":
		return runPlugins(args[1:], stdout, stderr, deps)
	case "backends", "backend":
		return runBackends(args[1:], stdout, stderr, deps)
	case "skills", "skill":
		return runSkills(args[1:], stdout, stderr, deps)
	case "tools", "tool":
		return runTools(args[1:], stdout, stderr, deps)
	case "hooks":
		return runHooks(args[1:], stdout, stderr, deps)
	case "mcp":
		return runMCP(args[1:], stdout, stderr, deps)
	case "auth":
		return runAuth(args[1:], stdout, stderr, deps)
	case "sandbox":
		return runSandbox(args[1:], stdout, stderr, deps)
	case "update":
		return runUpdate(args[1:], stdout, stderr, deps)
	case "ffmpeg":
		return runFFmpegCommand(args[1:], stdout, stderr)
	case "upgrade":
		return runUpgrade(args[1:], stdout, stderr, deps)
	case "worktrees", "worktree":
		return runWorktrees(args[1:], stdout, stderr, deps)
	case "verify":
		return runVerifyCommand(args[1:], stdout, stderr, deps)
	case "trust":
		return runTrust(args[1:], stdout, stderr, deps)
	case "eval":
		return runAgentEvalCommand(args[1:], stdout, stderr, deps)
	case "changes", "change":
		return runChanges(args[1:], stdout, stderr, deps)
	case "usage":
		return runUsage(args[1:], stdout, stderr, deps)
	case "cron":
		return runCron(args[1:], stdout, stderr, deps)
	case "repo-info", "repoinfo":
		return runRepoInfo(args[1:], stdout, stderr, deps)
	case "logout":
		return runLogout(args[1:], stdout, stderr, deps)
	case "serve":
		return runServe(args[1:], stdout, stderr, deps)
	case "acp":
		return runACP(args[1:], stdout, stderr, deps)
	default:
		if _, err := fmt.Fprintf(stderr, "comando desconhecido %q\n", args[0]); err != nil {
			return 1
		}
		if _, err := fmt.Fprintln(stderr, "Rode qg --help para ver o uso."); err != nil {
			return 1
		}
		return 2
	}
}

func fillAppDeps(deps appDeps) appDeps {
	defaults := defaultAppDeps()
	fillWorkspaceDeps(&deps, defaults)
	fillConfigDeps(&deps, defaults)
	fillProviderDeps(&deps, defaults)
	fillSessionExtensionDeps(&deps, defaults)
	fillMCPSandboxDeps(&deps, defaults)
	fillWorktreeVerifyDeps(&deps, defaults)
	fillGitDeps(&deps, defaults)
	fillInteractionDeps(&deps, defaults)
	wrapProviderCredentialDeps(&deps)
	fillBrowserAuthDeps(&deps, defaults)
	return deps
}

func runInteractiveTUI(stderr io.Writer, deps appDeps, permissionMode agent.PermissionMode, addDirs []string, theme string, model string, allowEscalation bool, resumeSessionID string, resumePicker bool) int {
	return runInteractiveTUIWithSetup(stderr, deps, permissionMode, addDirs, theme, model, allowEscalation, resumeSessionID, resumePicker)
}

func resolveRootResume(root rootFlags, deps appDeps) (string, bool, error) {
	store := deps.newSessionStore()
	if root.continueSet && root.continueID != "" {
		return validateResumableID(store, root.continueID)
	}
	if root.resumeSet && root.resumeID != "" {
		return validateResumableID(store, root.resumeID)
	}
	if root.continueSet {
		return "latest", false, nil
	}
	metas, err := store.ListResumable()
	if err != nil {
		return "", false, err
	}
	if len(metas) == 0 {
		return "", false, errors.New("nenhuma sessão do qg disponível para retomar")
	}
	return "", true, nil
}

func validateResumableID(store *sessions.Store, id string) (string, bool, error) {
	trimmed := strings.TrimSpace(id)
	if !sessions.ValidSessionID(trimmed) {
		return "", false, fmt.Errorf("sessão do qg inválida: %s", trimmed)
	}
	meta, err := store.Get(trimmed)
	if err != nil {
		return "", false, err
	}
	if meta == nil {
		return "", false, fmt.Errorf("sessão do qg não encontrada: %s", trimmed)
	}
	if !sessions.IsResumableKind(meta.SessionKind) {
		return "", false, fmt.Errorf("sessão do qg não pode ser retomada: %s", trimmed)
	}
	return trimmed, false, nil
}

func runInteractiveTUIWithSetup(stderr io.Writer, deps appDeps, permissionMode agent.PermissionMode, addDirs []string, theme string, model string, allowEscalation bool, resumeSessionID string, resumePicker bool) int {
	bundle := newTUIRuntimeBundle(deps, stderr, addDirs, theme, model, allowEscalation, permissionMode, resumeSessionID, resumePicker)
	defer bundle.shutdown()
	if err := bundle.resolveWorkspace(); err != nil {
		return writeAppError(stderr, "failed to resolve workspace: "+err.Error(), 1)
	}
	if err := bundle.loadConfig(); err != nil {
		return writeAppError(stderr, err.Error(), 1)
	}
	if code, proceed := bundle.prepareUpdateAndPaths(); !proceed {
		return code
	}
	bundle.resolveSetup()
	if err := bundle.buildScope(); err != nil {
		return writeAppError(stderr, err.Error(), 1)
	}
	if err := bundle.buildProvider(); err != nil {
		return writeAppError(stderr, err.Error(), 1)
	}
	bundle.buildRegistry()
	bundle.setupMedia(context.Background())
	if err := bundle.buildRunnerAndSandbox(); err != nil {
		return writeAppError(stderr, err.Error(), 1)
	}
	if err := bundle.registerSpecialists(); err != nil {
		return writeAppError(stderr, err.Error(), 1)
	}
	if err := bundle.registerConfiguredMCP(); err != nil {
		return writeAppError(stderr, err.Error(), 1)
	}
	bundle.activateExtensions()
	bundle.startOptionalMCP()
	bundle.buildHooks()
	return bundle.run()
}

func tuiSandboxSetupCommand(backend sandbox.Backend, deps appDeps) func(context.Context) tui.SandboxSetupCommandResult {
	if backend.Platform != "windows" || backend.Name != sandbox.BackendWindowsRestrictedToken || !backend.Available || backend.Executable == "" {
		return nil
	}
	return func(context.Context) tui.SandboxSetupCommandResult {
		var stdout, stderr bytes.Buffer
		exitCode := runSandboxSetup(nil, &stdout, &stderr, deps)
		return tui.SandboxSetupCommandResult{
			Output:   strings.TrimSpace(stdout.String()),
			Error:    strings.TrimSpace(stderr.String()),
			ExitCode: exitCode,
		}
	}
}

func resolveInteractiveSetup(resolved config.ResolvedConfig) (config.ResolvedConfig, bool) {
	if resolved.ActiveProvider == "" && resolved.Provider.Name != "" {
		resolved.ActiveProvider = resolved.Provider.Name
	}
	if setupRequired(resolved) {
		if qg, ok := qgCredentialProfile(resolved); ok {
			resolved.Provider = qg
			resolved.ActiveProvider = qg.Name
		} else if connected, ok := connectedProfile(resolved); ok {
			resolved.Provider = connected
			resolved.ActiveProvider = connected.Name
		}
	}
	if qgCredentialPresent(resolved) {
		return resolved, false
	}
	_, connected := connectedProfile(resolved)
	return resolved, !connected
}

func connectedProfile(resolved config.ResolvedConfig) (config.ProviderProfile, bool) {
	for _, profile := range append([]config.ProviderProfile{resolved.Provider}, resolved.Providers...) {
		if strings.TrimSpace(profile.AuthMethod) != "" && !setupRequired(config.ResolvedConfig{Provider: profile}) {
			return profile, true
		}
	}
	return config.ProviderProfile{}, false
}

func buildProvider(resolved config.ResolvedConfig, deps appDeps) (qgruntime.Provider, error) {
	return buildProviderWithView(resolved, deps.providerView())
}

func applyStoredProviderKeyAt(profile config.ProviderProfile, userConfigPath func() (string, error)) config.ProviderProfile {
	if userConfigPath == nil {
		return profile
	}
	if path, perr := userConfigPath(); perr == nil {
		if store, err := config.ProviderKeyStoreAt(filepath.Dir(path)); err == nil {
			profile = config.ApplyStoredAPIKey(profile, store)
		}
	}
	return profile
}

func newCoreRegistry(workspaceRoot string) *tools.Registry {
	return newCoreRegistryScoped(workspaceRoot, nil)
}

func newCoreRegistryScoped(workspaceRoot string, scope tools.PathScope) *tools.Registry {
	registry := tools.NewRegistry()
	for _, tool := range tools.CoreToolsScoped(workspaceRoot, scope) {
		registry.Register(tool)
	}
	registerLocalControlTools(registry, workspaceRoot, config.LocalControlConfig{})
	return registry
}

func registerLocalControlTools(registry *tools.Registry, workspaceRoot string, cfg config.LocalControlConfig) {
	if registry == nil {
		return
	}
	browserOptions := localBrowserOptionsFromConfig(cfg)
	desktopOptions := localDesktopOptionsFromConfig(cfg)
	terminalOptions := localTerminalOptionsFromConfig(cfg)
	for _, tool := range tools.NewLocalBrowserTools(browserOptions) {
		registry.Register(tool)
	}
	for _, tool := range tools.NewLocalDesktopTools(desktopOptions) {
		registry.Register(tool)
	}
	for _, tool := range tools.NewLocalTerminalTools(terminalOptions) {
		registry.Register(tool)
	}
	for _, tool := range tools.NewLocalControlArtifactTools(tools.LocalControlArtifactOptions{
		Browser:      browserOptions,
		Desktop:      desktopOptions,
		Terminal:     terminalOptions,
		ArtifactsDir: localArtifactsDirFromConfig(workspaceRoot, cfg),
	}) {
		registry.Register(tool)
	}
}

func localBrowserOptionsFromConfig(cfg config.LocalControlConfig) localcontrol.BrowserOptions {
	return localcontrol.BrowserOptionsFromConfig(cfg)
}

func localDesktopOptionsFromConfig(cfg config.LocalControlConfig) localcontrol.DesktopOptions {
	return localcontrol.DesktopOptionsFromConfig(cfg, cfg.DesktopEnabled())
}

func localTerminalOptionsFromConfig(cfg config.LocalControlConfig) localcontrol.TerminalOptions {
	return localcontrol.TerminalOptionsFromConfig(cfg)
}

func localArtifactsDirFromConfig(workspaceRoot string, cfg config.LocalControlConfig) string {
	return localcontrol.ArtifactsDirFromConfig(workspaceRoot, cfg)
}

type agentToolRuntime struct {
	specialist  *specialist.Runtime
	swarm       *swarm.Swarm
	specialists []agent.SpecialistInfo
}

func (r *agentToolRuntime) specialistInfos() []agent.SpecialistInfo {
	if r == nil {
		return nil
	}
	return r.specialists
}

func registerSpecialistTools(registry *tools.Registry, workspaceRoot string, maxTeamSize int) (*agentToolRuntime, error) {
	paths, err := specialist.DefaultPaths(workspaceRoot)
	if err != nil {
		return nil, err
	}
	executor := specialist.Executor{Paths: paths}
	runtime, err := specialist.RegisterTools(registry, executor)
	if err != nil {
		return nil, err
	}
	sw, err := swarm.New(swarm.Options{
		BaseDir:     filepath.Join(workspaceRoot, ".qg", "swarm"),
		Launcher:    swarm.NewSpecialistLauncher(executor),
		MaxTeamSize: maxTeamSize,
	})
	if err != nil {
		runtime.Close()
		return nil, err
	}
	swarm.RegisterTools(registry, sw)
	return &agentToolRuntime{specialist: runtime, swarm: sw, specialists: specialistSummaries(paths)}, nil
}

func specialistSummaries(paths specialist.Paths) []agent.SpecialistInfo {
	result, err := specialist.Load(specialist.LoadOptions{Paths: paths})
	if err != nil {
		return nil
	}
	summaries := make([]agent.SpecialistInfo, 0, len(result.Specialists))
	for _, manifest := range result.Specialists {
		name := strings.TrimSpace(manifest.Metadata.Name)
		if name == "" {
			continue
		}
		summaries = append(summaries, agent.SpecialistInfo{
			Name:      name,
			WhenToUse: strings.TrimSpace(manifest.Metadata.Description),
		})
	}
	return summaries
}

func shouldRegisterExecSpecialistTools(options execOptions) bool {
	if options.useSpec {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(options.tag), specialist.SessionTagSpecialist) {
		return false
	}
	autonomy := strings.ToLower(strings.TrimSpace(options.autonomy))
	return options.skipPermissionsUnsafe || autonomy == "high" || autonomy == "medium"
}

func closeMCPRuntime(stderr io.Writer, runtime mcpToolRuntime) {
	if runtime == nil {
		return
	}
	if err := runtime.Close(); err != nil {
		_, _ = fmt.Fprintf(stderr, "[qg] mcp_close_error: %s\n", err)
	}
}

func closeSpecialistRuntime(stderr io.Writer, runtime *agentToolRuntime) {
	if runtime == nil {
		return
	}
	if runtime.swarm != nil {
		runtime.swarm.Close()
	}
	if runtime.specialist != nil {
		if err := runtime.specialist.Close(); err != nil {
			_, _ = fmt.Fprintf(stderr, "[qg] specialist_cleanup_error: %s\n", err)
		}
	}
}

func stdoutIsTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	return term.IsTerminal(f.Fd())
}

func stdoutTerminalWidth(w io.Writer) int {
	f, ok := w.(*os.File)
	if !ok {
		return 0
	}
	width, _, err := term.GetSize(f.Fd())
	if err != nil || width <= 0 {
		return 0
	}
	return width
}

func writeAppError(stderr io.Writer, message string, exitCode int) int {
	if _, err := fmt.Fprintf(stderr, "[qg] %s\n", message); err != nil {
		return 1
	}
	return exitCode
}

func writeUsageError(stderr io.Writer, message string) int {
	return writeExecUsageError(stderr, message)
}

func writeHelp(w io.Writer) error {
	_, err := fmt.Fprint(w, `Agente de codificação QG no terminal

Uso:
  qg [command]

Comandos:
  exec        Executa uma mensagem única no runtime do agente em Go
  completions Gera scripts de completion para o shell
  daemon      Gerencia o worker em segundo plano (start/stop/status/run/attach)
  setup       Guia a configuração inicial do provedor
  login       Salva e valida sua chave de API do Quebra Galho
  logout      Remove as credenciais salvas do Quebra Galho
  config      Inspeciona a configuração Go resolvida sem expor segredos
  models      Lista as entradas do registro de modelos do QG
  balance     Mostra o saldo atual da carteira do Quebra Galho
  key         Mostra o perfil ativo da chave de API (alias: whoami)
  whoami      Alias de key
  providers   Conecta provedores (conta ou chave de API) e inspeciona os perfis
  doctor      Verifica a saúde do backend de configuração e do provedor
  context     Relata o uso do orçamento de contexto da pasta de trabalho
  repo-map    Monta um mapa determinístico do repositório para o agente
  search      Pesquisa eventos de sessão locais do QG
  find        Alias de search
  sessions    Inspeciona a linhagem das sessões locais do QG
  spec        Revisa e aprova rascunhos salvos do modo spec
  init        Investiga o repositório e gera um AGENTS.md
  specialist  Gerencia perfis de especialista locais do QG
  plugins     Inspeciona, instala e remove plugins locais do QG
  backends    Inspeciona o ciclo de vida dos backends de MCP, hook e plugin
  skills      Inspeciona, instala e remove skills locais do QG
  tools       Gera a estrutura inicial e lista plugin-tools locais do QG
  hooks       Inspeciona a configuração de hooks do QG
  mcp         Gerencia as configurações do backend MCP
  auth        Gerencia logins OAuth antigos (status, logout, refresh, reset)
  sandbox     Inspeciona a política do ambiente isolado e permissões salvas
  update      Verifica ou aplica atualizações do QG (exige --check ou --apply)
  upgrade     Baixa, verifica e instala atualizações disponíveis da CLI QG
  worktrees   Prepara worktrees git isoladas
  verify      Detecta e executa verificações locais
  trust       Confia na pasta de trabalho para hooks e MCP do projeto
  eval        Valida suítes offline de eval de agentes
  changes     Inspeciona mudanças git locais e faz commit
  usage       Consulta tokens do gateway (relatório de uso = resumo local)
  cron        Agenda tarefas do agente (primeiro plano, em arquivo)
  repo-info   Caracteriza o repositório atual (só git local)
  serve       Executa servidores de protocolo do QG
  acp         Serve o Agent Client Protocol via stdio (backend de editor)
  help        Mostra esta ajuda
  version     Mostra a versão

Opções:
  -h, --help                     Mostra esta ajuda
  -v, --version                  Mostra a versão
  -p, --prompt                   Executa uma mensagem única
  -c, --continue [id]            Abre o qg na conversa (sem id: mais
                                 recente desta pasta; com id: aquela sessão)
      --resume [id]              Retoma sessão (sem id: lista para escolher;
                                 com id: aquela sessão)
  -m, --model <model>            Abre o TUI neste modelo, só nesta sessão
                                 (não muda o padrão do config)
      --add-dir <path>           Permite escrita em pasta extra (repetível)
      --allow-escalation         Permite escalar para um modelo
                                 mais forte (escalate_model)
      --no-browser               Mostra o link de login inicial sem abrir
                                 o navegador (ou defina QG_NO_BROWSER=1)
      --dangerously-skip-permissions
                                 Abre o shell interativo sem confirmação;
                                 os comandos rodam sem isolamento e com
                                 acesso total ao computador (ativa !)
      --skip-permissions-unsafe  Alias de --dangerously-skip-permissions
`)
	return err
}

func addDirFlagArgs(addDirs []string) []string {
	flags := make([]string, 0, 2*len(addDirs))
	for _, dir := range addDirs {
		flags = append(flags, "--add-dir", dir)
	}
	return flags
}

func rootFlagArgs(addDirs []string, allowEscalation bool) []string {
	flags := addDirFlagArgs(addDirs)
	if allowEscalation {
		flags = append(flags, "--allow-escalation")
	}
	return flags
}

func splitLeadingAddDirFlags(args []string) ([]string, []string, error) {
	addDirs := []string{}
	for len(args) > 0 {
		switch {
		case args[0] == "--add-dir":
			if len(args) < 2 {
				return nil, nil, errors.New("--add-dir requires a directory path")
			}
			value := strings.TrimSpace(args[1])
			if value == "" {
				return nil, nil, errors.New("--add-dir requires a directory path")
			}
			if strings.HasPrefix(value, "-") {
				return nil, nil, errors.New("--add-dir requires a directory path")
			}
			addDirs = append(addDirs, value)
			args = args[2:]
		case strings.HasPrefix(args[0], "--add-dir="):
			value := strings.TrimSpace(strings.TrimPrefix(args[0], "--add-dir="))
			if value == "" {
				return nil, nil, errors.New("--add-dir requires a directory path")
			}
			if strings.HasPrefix(value, "-") {
				return nil, nil, errors.New("--add-dir requires a directory path")
			}
			addDirs = append(addDirs, value)
			args = args[1:]
		default:
			return addDirs, args, nil
		}
	}
	return addDirs, args, nil
}

type rootFlags struct {
	addDirs         []string
	theme           string
	model           string
	allowEscalation bool
	noBrowser       bool
	continueSet     bool
	continueID      string
	resumeSet       bool
	resumeID        string
}

func splitLeadingRootFlags(args []string) (rootFlags, []string, error) {
	var flags rootFlags
	for {
		before := len(args)
		addDirs, rest, err := splitLeadingAddDirFlags(args)
		if err != nil {
			return rootFlags{}, nil, err
		}
		flags.addDirs = append(flags.addDirs, addDirs...)
		theme, rest, err := splitLeadingThemeFlag(rest)
		if err != nil {
			return rootFlags{}, nil, err
		}
		if theme != "" {
			flags.theme = theme
		}
		allowEscalation, rest, err := splitLeadingAllowEscalationFlag(rest)
		if err != nil {
			return rootFlags{}, nil, err
		}
		flags.allowEscalation = flags.allowEscalation || allowEscalation
		model, rest, err := splitLeadingModelFlag(rest)
		if err != nil {
			return rootFlags{}, nil, err
		}
		if model != "" {
			flags.model = model
		}
		resume, rest, err := splitLeadingResumeFlags(rest)
		if err != nil {
			return rootFlags{}, nil, err
		}
		if resume.continueSet {
			if flags.resumeSet {
				return rootFlags{}, nil, errors.New("use --continue ou --resume, não ambos")
			}
			flags.continueSet = true
			if resume.continueID != "" {
				if flags.continueID != "" {
					return rootFlags{}, nil, errors.New("--continue aceita um único id de sessão")
				}
				flags.continueID = resume.continueID
			}
		}
		if resume.resumeSet {
			if flags.continueSet {
				return rootFlags{}, nil, errors.New("use --continue ou --resume, não ambos")
			}
			flags.resumeSet = true
			if resume.resumeID != "" {
				if flags.resumeID != "" {
					return rootFlags{}, nil, errors.New("--resume aceita um único id de sessão")
				}
				flags.resumeID = resume.resumeID
			}
		}
		if (flags.continueSet && flags.continueID == "") || (flags.resumeSet && flags.resumeID == "") {
			if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") && !isRootSubcommand(rest[0]) {
				id := strings.TrimSpace(rest[0])
				if !sessions.ValidSessionID(id) {
					return rootFlags{}, nil, fmt.Errorf("id de sessão inválido %q: use qg --continue <id> com o id mostrado em \"Para continuar\"", id)
				}
				if flags.continueSet {
					flags.continueID = id
				} else {
					flags.resumeID = id
				}
				rest = rest[1:]
			}
		}
		for len(rest) > 0 && rest[0] == "--no-browser" {
			flags.noBrowser = true
			rest = rest[1:]
		}
		args = rest
		if len(args) == before {
			return flags, args, nil
		}
	}
}

func splitLeadingResumeFlags(args []string) (rootFlags, []string, error) {
	var flags rootFlags
	consumeID := func() (string, []string, error) {
		if len(args) == 0 || strings.HasPrefix(args[0], "-") || isRootSubcommand(args[0]) {
			return "", args, nil
		}
		trimmed := strings.TrimSpace(args[0])
		if !sessions.ValidSessionID(trimmed) {
			return "", args, fmt.Errorf("id de sessão inválido %q: use qg --continue <id> com o id mostrado em \"Para continuar\"", trimmed)
		}
		return trimmed, args[1:], nil
	}
	for len(args) > 0 {
		var wantContinue bool
		isResume := false
		var inlineID string
		hasInline := false
		switch {
		case args[0] == "-c" || args[0] == "--continue":
			wantContinue = true
			args = args[1:]
		case strings.HasPrefix(args[0], "--continue="):
			wantContinue = true
			inlineID = strings.TrimSpace(strings.TrimPrefix(args[0], "--continue="))
			hasInline = true
			args = args[1:]
		case args[0] == "--resume":
			isResume = true
			args = args[1:]
		case strings.HasPrefix(args[0], "--resume="):
			isResume = true
			inlineID = strings.TrimSpace(strings.TrimPrefix(args[0], "--resume="))
			hasInline = true
			args = args[1:]
		default:
			return flags, args, nil
		}
		if hasInline {
			if inlineID == "" {
				if wantContinue {
					return rootFlags{}, nil, errors.New("--continue com = exige um id (sem = usa a mais recente)")
				}
				return rootFlags{}, nil, errors.New("--resume com = exige um id (sem = abre a lista)")
			}
			if !sessions.ValidSessionID(inlineID) {
				return rootFlags{}, nil, fmt.Errorf("id de sessão inválido %q: use qg --continue <id> com o id mostrado em \"Para continuar\"", inlineID)
			}
			if wantContinue {
				if flags.resumeSet {
					return rootFlags{}, nil, errors.New("use --continue ou --resume, não ambos")
				}
				flags.continueSet = true
				flags.continueID = inlineID
			} else {
				if flags.continueSet {
					return rootFlags{}, nil, errors.New("use --continue ou --resume, não ambos")
				}
				flags.resumeSet = true
				flags.resumeID = inlineID
			}
			continue
		}
		id, rest, err := consumeID()
		if err != nil {
			return rootFlags{}, nil, err
		}
		if wantContinue {
			if flags.resumeSet {
				return rootFlags{}, nil, errors.New("use --continue ou --resume, não ambos")
			}
			flags.continueSet = true
			if id != "" {
				flags.continueID = id
				args = rest
			}
		} else if isResume {
			if flags.continueSet {
				return rootFlags{}, nil, errors.New("use --continue ou --resume, não ambos")
			}
			flags.resumeSet = true
			if id != "" {
				flags.resumeID = id
				args = rest
			}
		} else {
			return rootFlags{}, nil, errors.New("internal error: resume flag not recognized")
		}
	}
	return flags, args, nil
}

func isRootSubcommand(token string) bool {
	switch token {
	case "-h", "--help", "-v", "--version", "-p", "--prompt",
		"--dangerously-skip-permissions", "--skip-permissions-unsafe":
		return true
	}
	for _, child := range completionRoot.children {
		for _, name := range child.names {
			if token == name {
				return true
			}
		}
	}
	return false
}

func acceptsRootModelFlag(next string) bool {
	switch next {
	case "--dangerously-skip-permissions", "--skip-permissions-unsafe", "-h", "--help", "help":
		return true
	}
	return false
}

func splitLeadingAllowEscalationFlag(args []string) (bool, []string, error) {
	allow := false
	for len(args) > 0 {
		switch {
		case args[0] == "--allow-escalation":
			allow = true
			args = args[1:]
		case strings.HasPrefix(args[0], "--allow-escalation="):
			return false, nil, errors.New("--allow-escalation takes no value; pass it bare to enable mid-run model escalation, or omit it")
		default:
			return allow, args, nil
		}
	}
	return allow, args, nil
}

func splitLeadingModelFlag(args []string) (string, []string, error) {
	model := ""
	for len(args) > 0 {
		value := ""
		switch {
		case args[0] == "-m" || args[0] == "--model":
			if len(args) < 2 {
				return "", nil, errors.New("--model exige o id de um modelo (veja qg models)")
			}
			value = args[1]
			args = args[2:]
		case strings.HasPrefix(args[0], "--model="):
			value = strings.TrimPrefix(args[0], "--model=")
			args = args[1:]
		default:
			return model, args, nil
		}
		model = strings.TrimSpace(value)
		if model == "" || flagValueLooksLikeOption(model) {
			return "", nil, errors.New("--model exige o id de um modelo (veja qg models)")
		}
	}
	return model, args, nil
}

func splitLeadingThemeFlag(args []string) (string, []string, error) {
	theme := ""
	for len(args) > 0 {
		var value string
		switch {
		case args[0] == "--theme":
			if len(args) < 2 {
				return "", nil, errors.New("--theme exige um valor (auto ou um nome de tema; tente --theme auto)")
			}
			value = strings.TrimSpace(args[1])
			args = args[2:]
		case strings.HasPrefix(args[0], "--theme="):
			value = strings.TrimSpace(strings.TrimPrefix(args[0], "--theme="))
			args = args[1:]
		default:
			return theme, args, nil
		}
		if !tui.ValidThemeArg(value) {
			return "", nil, fmt.Errorf("--theme must be auto or a registered theme name (got %q)", value)
		}
		theme = strings.ToLower(value)
	}
	return theme, args, nil
}

func profileHasCredential(profile config.ProviderProfile) bool {
	if strings.TrimSpace(profile.APIKey) != "" || profile.APIKeyStored || strings.TrimSpace(profile.AuthHeaderValue) != "" {
		return true
	}
	if env := strings.TrimSpace(profile.APIKeyEnv); env != "" {
		return strings.TrimSpace(os.Getenv(env)) != ""
	}
	return false
}

func writePromptRequired(stderr io.Writer) int {
	if _, err := fmt.Fprintln(stderr, "[qg] Prompt required. Use `qg exec \"prompt\"` or `qg exec --file prompt.txt`."); err != nil {
		return 1
	}
	return 2
}

func writeExecHelp(w io.Writer) error {
	_, err := fmt.Fprint(w, `Uso:
  qg exec [flags] [prompt]

Executa uma mensagem única no runtime do agente em Go.

Opções:
  -f, --file <path>                  Lê o texto da mensagem de um arquivo
      --image <path>                 Anexa imagem local (repetível; só modelos
                                     de visão)
      --add-dir <path>               Permite escrita em pasta extra (repetível)
      --mode <name>                  Aplica um preset (smart ou mega-brain
                                     experimental). Flags explícitas vencem
  -m, --model <model>                Seleciona o modelo do provedor
      --api-key-stdin                Lê a chave desta execução da primeira
                                     linha da entrada padrão, sem eco (vale
                                     mais que QG_API_KEY,
                                     QUEBRAGALHO_API_KEY e a credencial salva)
      --api-key <key>                Obsoleto: expõe a chave no histórico do
                                     shell e na lista de processos; prefira
                                     QG_API_KEY ou --api-key-stdin
      --use-spec                     Rascunha uma spec e pausa para revisão
      --spec-model <model>           Modelo do rascunho com --use-spec
      --spec-reasoning-effort <effort>
                                     Nível de raciocínio do rascunho
                                     com --use-spec
      --plan                         Modo só leitura: escrita e shell ocultas
      --permission-mode <mode>       Permissão direta (plan, spec-draft, auto,
                                     member, ask, unsafe). Vale mais que --auto;
                                     prefira --plan / --auto no uso interativo.
                                     Para filhos de especialista/swarm.
      --max-turns <number>           Troca o máximo de turnos do loop do agente
      --auto <low|medium|high>       Autonomia (high roda sem isolamento, sem
                                     confirmar e com acesso total ao computador)
      --enabled-tools <tools>        Expõe só estas ferramentas, por vírgula
                                     ou espaço
      --disabled-tools <tools>       Oculta estas ferramentas, por vírgula
                                     ou espaço
      --list-tools                   Lista ferramentas visíveis ao modelo e sai
      --mcp-config <json|arquivo>    Soma servidores MCP só nesta execução
                                     ({"mcpServers": {...}}; repetível). Nada
                                     é gravado. Cabeçalhos aceitam ${VAR};
                                     sem auth/oauth. Em auto e member não
                                     conecta. Também lê QG_MCP_SERVERS
      --profile <profile>            Aceita seleção legada de perfil de modelo
  -r, --reasoning-effort <effort>    Aceita nível legado de raciocínio
  -C, --cwd <path>                   Define a pasta de trabalho
  -w, --worktree [name]              Roda em worktree git isolada
      --worktree-dir <path>          Pasta base das worktrees criadas
  -i, --input-format text|stream-json
                                     Seleciona o formato de entrada da mensagem
  -o, --output-format text|json|stream-json
                                     Saída em texto, JSON ou JSONL com versão
                                     de schema; "debug" é alias de stream-json
      --prompt <prompt>              Passa o texto da mensagem como flag
      --resume [id]                  Retoma sessão; sem id usa a mais recente
      --fork <id>                    Faz fork de sessão para sessão nova
      --calling-session-id <id>      Id da sessão pai do especialista
      --calling-tool-use-id <id>     Id da chamada pai do especialista
      --tag <tag>                    Anexa a tag do runtime à execução
      --depth <number>               Profundidade do aninhamento do especialista
      --session-title <text>         Define o título da sessão criada
      --init-session-id <id>         Cria sessão de execução com este id
      --dangerously-skip-permissions
                                     Libera ferramentas sem confirmação;
                                     comandos rodam sem isolamento e com
                                     acesso total ao computador
      --skip-permissions-unsafe      Alias de --dangerously-skip-permissions
      --allow-escalation             Permite escalar para um modelo
                                     mais forte (escalate_model)
      --self-correct                 Executa o loop de verificar e corrigir
                                     após editar (autocorreção exige
                                     --auto medium ou high)
      --notify <off|bell|notify|both>
                                     Troca o modo de notificação desta execução
      --no-notify                    Desativa notificações desta execução
      --no-completion-gate           Aceita resposta sem ferramenta como final
                                     sem rebaixamento INCOMPLETE (chamadores
                                     conversacionais com operador presente)
      --permission-judge             Liga o juiz de permissões nesta execução
                                     headless (exige sandbox.decisionModel na
                                     configuração; sem a flag o juiz não roda
                                     no exec)
`)
	return err
}

func cachedSkillsLoader(load func() []skills.Skill) func() []skills.Skill {
	var (
		mu     sync.Mutex
		at     time.Time
		cached []skills.Skill
	)
	const ttl = 2 * time.Second
	return func() []skills.Skill {
		mu.Lock()
		defer mu.Unlock()
		if cached != nil && time.Since(at) < ttl {
			return cached
		}
		cached = load()
		at = time.Now()
		return cached
	}
}
