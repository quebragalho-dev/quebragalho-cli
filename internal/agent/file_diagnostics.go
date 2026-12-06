package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/lsp"
)

const fileDiagnosticsTimeout = 10 * time.Second

func NewFileDiagnostics(manager *lsp.Manager, workspaceRoot string) func(context.Context, string) string {
	if manager == nil {
		return nil
	}
	return func(ctx context.Context, absPath string) string {
		text, err := os.ReadFile(absPath)
		if err != nil {
			return ""
		}
		checkCtx, cancel := context.WithTimeout(ctx, fileDiagnosticsTimeout)
		defer cancel()
		diagnostics, err := manager.Check(checkCtx, absPath, string(text))
		if err != nil {
			return ""
		}
		errors := lsp.FilterBySeverity(diagnostics, lsp.SeverityError)
		if len(errors) == 0 {
			return ""
		}
		return lsp.FormatDiagnostics(diagnosticsDisplayPath(workspaceRoot, absPath), errors)
	}
}

func diagnosticsDisplayPath(workspaceRoot, absPath string) string {
	if workspaceRoot != "" {
		if rel, err := filepath.Rel(workspaceRoot, absPath); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
	}
	return filepath.Base(absPath)
}
