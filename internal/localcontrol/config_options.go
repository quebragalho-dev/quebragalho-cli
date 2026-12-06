package localcontrol

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
)

func BrowserOptionsFromConfig(cfg config.LocalControlConfig) BrowserOptions {
	options := BrowserOptions{
		Enabled:    cfg.BrowserEnabled(),
		Driver:     cfg.Browser.Driver,
		HelperPath: cfg.Browser.HelperPath,
	}
	if driver := strings.TrimSpace(cfg.Browser.Driver); driver == "" || driver == DefaultBrowserDriver {
		options.Ensure = func(ctx context.Context) (string, error) {
			return EnsureAgentBrowser(ctx, AgentBrowserInstallOptions{})
		}
	}
	return options
}

func DesktopOptionsFromConfig(cfg config.LocalControlConfig, enabled bool) DesktopOptions {
	options := DesktopOptions{
		Enabled:    enabled && !cfg.Disabled(),
		Driver:     cfg.Desktop.Driver,
		HelperPath: cfg.Desktop.HelperPath,
	}
	if driver := strings.TrimSpace(cfg.Desktop.Driver); driver == "" || driver == DefaultDesktopDriver {
		options.Ensure = func(ctx context.Context) (string, error) {
			return EnsureAgentDesktop(ctx, AgentDesktopInstallOptions{})
		}
	}
	return options
}

func TerminalOptionsFromConfig(cfg config.LocalControlConfig) TerminalOptions {
	return TerminalOptions{
		Enabled:    cfg.TerminalEnabled(),
		Driver:     cfg.Terminal.Driver,
		HelperPath: cfg.Terminal.HelperPath,
	}
}

func ArtifactsDirFromConfig(workspaceRoot string, cfg config.LocalControlConfig) string {
	dir := strings.TrimSpace(cfg.ArtifactsDir)
	if dir == "" {
		dir = filepath.Join(".qg", "artifacts")
	}
	if filepath.IsAbs(dir) {
		return dir
	}
	return filepath.Join(workspaceRoot, dir)
}
