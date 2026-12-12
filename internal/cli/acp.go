package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/quebragalho-dev/quebragalho-cli/internal/acp"
	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
	"github.com/quebragalho-dev/quebragalho-cli/internal/mcp"
	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
)

const acpUsage = `qg acp — serve o Agent Client Protocol (ACP) via stdio

Editores que falam ACP (Zed, JetBrains, Neovim, ...) criam este comando e usam
o QG como backend via JSON-RPC 2.0 em stdin/stdout. O QG guarda seu provedor,
modelo e chaves de API (BYOK); o editor só hospeda o fio da conversa.

Uso:
  qg acp

Não é para rodar interativamente — aponte o ajuste de ACP / agente externo do
seu editor para "qg acp".`

var acpSignalContext = signalContext

func runACP(args []string, stdout io.Writer, stderr io.Writer, deps appDeps) int {
	for _, arg := range args {
		switch arg {
		case "-h", "--help", "help":
			fmt.Fprintln(stdout, acpUsage)
			return exitSuccess
		default:
			return writeExecUsageError(stderr, fmt.Sprintf("unknown acp flag %q", arg))
		}
	}

	conn := acp.NewOwnedConn(deps.stdin, stdout)
	acp.NewAgent(conn, acp.Deps{
		ResolveConfig:  deps.resolveConfig,
		DiscoverModels: deps.discoverProviderModels,
		NewProvider:    deps.newProvider,
		RunAgent:       agent.Run,
		BuildWorkspace: func(ctx context.Context, workspaceRoot string, resolved config.ResolvedConfig, mode agent.PermissionMode) (*acp.Workspace, error) {
			return buildACPWorkspace(ctx, workspaceRoot, resolved, mode, deps)
		},
		ResolveWorkspaceRoot: acpWorkspaceRootResolver(deps),
		Store:                deps.newSessionStore(),
		AgentInfo:            acp.Implementation{Name: "qg", Version: version},
	})

	ctx, stop := acpSignalContext()
	defer stop()
	if err := conn.Serve(ctx); err != nil {
		return writeAppError(stderr, "acp: "+err.Error(), exitCrash)
	}
	return exitSuccess
}

func buildACPWorkspace(ctx context.Context, workspaceRoot string, resolved config.ResolvedConfig, mode agent.PermissionMode, deps appDeps) (*acp.Workspace, error) {
	scope, err := newRuntimeScope(workspaceRoot, resolved.Sandbox.AdditionalWriteRoots, nil)
	if err != nil {
		return nil, err
	}
	engine, err := buildExecSandboxEngineWithView(workspaceRoot, resolved, deps.sandboxView(), scope)
	if err != nil {
		return nil, err
	}
	registry := newCoreRegistryScoped(workspaceRoot, scope)

	mediaCatalog, _ := setupRuntimeMedia(ctx, resolved.Provider, workspaceRoot, registry, false)

	workspace := &acp.Workspace{
		Registry: registry, Sandbox: engine,
		DeferThreshold: resolved.Tools.DeferThreshold,
		MediaCatalog:   mediaCatalog,
	}
	if mode != agent.PermissionModePlan {
		runtime, trustSkip, err := registerMCPToolsForWorkspaceWithOptionsView(
			ctx, workspaceRoot, registry, deps.mcpView(), mcp.AutonomyLow, workspaceRoot,
			mcp.RegisterOptions{Execution: execution.NewRunner(engine), AdvertiseInAuto: true},
		)
		if err != nil {
			if runtime != nil {
				_ = runtime.Close()
			}
			return nil, err
		}
		workspace.Cleanup = runtime.Close
		workspace.Notices = acpMCPSetupNotices(trustSkip, runtime)
		workspace.RefreshMCP = mcpBetweenTurns(runtime)
	}
	registerLocalControlTools(registry, workspaceRoot, resolved.LocalControl)
	registerToolSearchIfEligible(registry, resolved.Tools.DeferThreshold, mode, nil, nil)
	return workspace, nil
}

func acpMCPSetupNotices(skip trustSkip, runtime mcpToolRuntime) []string {
	var notices []string
	if skip.excludedProjectConfig {
		if skip.trustCheckErrored {
			notices = append(notices, "The workspace-trust store could not be read; project MCP servers were ignored (fail-closed). Run 'qg trust' to enable them.")
		} else {
			notices = append(notices, "Project MCP servers were ignored in this untrusted workspace. Run 'qg trust' to enable them.")
		}
	}
	if runtime == nil {
		return notices
	}
	for _, skipped := range runtime.Skipped() {
		if skipped.UnconfiguredDefault {
			continue
		}
		message := fmt.Sprintf("MCP server %s unavailable, skipped", skipped.Name)
		if skipped.Err != nil {
			message += ": " + redaction.ErrorMessage(skipped.Err, redaction.Options{})
		}
		notices = append(notices, redaction.RedactString(message, redaction.Options{}))
	}
	return notices
}

func acpWorkspaceRootResolver(deps appDeps) func(string) (string, error) {
	return func(cwd string) (string, error) {
		root, err := resolveWorkspaceRootWithView(cwd, deps.workspaceView())
		if err != nil {
			return "", err
		}
		if root == filepath.Dir(root) {
			return "", fmt.Errorf("cwd must not be the filesystem root: %s", root)
		}
		if home, herr := os.UserHomeDir(); herr == nil && home != "" && filepath.Clean(home) == root {
			return "", fmt.Errorf("cwd must not be the home directory: %s", root)
		}
		return root, nil
	}
}
