package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/localcontrol"
)

func NewGlobTool(workspaceRoot string) Tool {
	return NewScopedGlobTool(workspaceRoot, nil)
}

func NewGrepTool(workspaceRoot string) Tool {
	return NewScopedGrepTool(workspaceRoot, nil)
}

func NewListDirectoryTool(workspaceRoot string) Tool {
	return NewScopedListDirectoryTool(workspaceRoot, nil)
}

func NewReadMinifiedFileTool(workspaceRoot string) Tool {
	return NewScopedReadMinifiedFileTool(workspaceRoot, nil)
}

func NewViewImageTool(workspaceRoot string) Tool {
	return NewScopedViewImageTool(workspaceRoot, nil)
}

func BuiltinCatalog(workspaceRoot string) []Tool {
	if workspaceRoot == "" {
		workspaceRoot = "."
	}
	var all []Tool
	all = append(all, CoreReadOnlyToolsScoped(workspaceRoot, nil)...)
	all = append(all, CoreWriteToolsScoped(workspaceRoot, nil)...)
	all = append(all, CoreShellToolsScoped(workspaceRoot, nil)...)
	all = append(all, NewWebFetchTool(), NewWebSearchTool())
	all = append(all, NewEscalateModelTool())

	reg := NewRegistry()
	for _, tool := range all {
		reg.Register(tool)
	}
	search := NewToolSearchTool(reg)
	reg.Register(search)
	all = append(all, search)

	all = append(all, NewLocalBrowserTools(localcontrol.BrowserOptions{})...)
	all = append(all, NewLocalDesktopTools(localcontrol.DesktopOptions{})...)
	all = append(all, NewLocalTerminalTools(localcontrol.TerminalOptions{})...)
	all = append(all, NewLocalControlArtifactTools(LocalControlArtifactOptions{})...)
	return all
}

func ValidateBuiltinCatalog(workspaceRoot string) []string {
	var problems []string
	seen := map[string]struct{}{}
	for _, tool := range BuiltinCatalog(workspaceRoot) {
		name := tool.Name()
		if _, ok := seen[name]; ok {
			problems = append(problems, name+": duplicate builtin name in catalog")
			continue
		}
		seen[name] = struct{}{}

		runtimeCaps := CapabilitiesOf(tool)
		if runtimeCaps.Effect == EffectUnknown {
			problems = append(problems, name+": built-in tool remains EffectUnknown (metadata required)")
		}

		declared := declaredCapabilitiesOf(tool)
		problems = append(problems, ValidateCapabilities(name, declared)...)
	}
	return problems
}

func declaredCapabilitiesOf(tool Tool) ToolCapabilities {
	if tool == nil {
		return UnknownCapabilities()
	}
	if d, ok := tool.(declaredCapabilityProvider); ok {
		return d.declaredCapabilities()
	}
	return CapabilitiesOf(tool)
}

func (tool baseTool) declaredCapabilities() ToolCapabilities {
	return tool.capabilities
}

type declaredCapabilityProvider interface {
	declaredCapabilities() ToolCapabilities
}

func ValidateCapabilities(name string, caps ToolCapabilities) []string {
	var problems []string
	name = strings.TrimSpace(name)
	if name == "" {
		name = "<unnamed>"
	}
	if !caps.Effect.Valid() {
		problems = append(problems, name+": invalid effect value")
	}
	if caps.Effect == EffectUnknown && caps.ThreadSafe {
		problems = append(problems, name+": ThreadSafe=true is forbidden with EffectUnknown")
	}
	switch caps.Effect {
	case EffectWorkspaceWrite, EffectExternalWrite, EffectInteractive, EffectProcessRead:
		if caps.ThreadSafe {
			problems = append(problems, name+": ThreadSafe=true is not permitted for effect "+caps.Effect.String())
		}
	}
	return problems
}

func maybeFormatWrittenFile(ctx context.Context, absolutePath string, writtenContent string) formatOnWriteResult {
	restoreMode := os.FileMode(0o644)
	if info, err := os.Stat(absolutePath); err == nil {
		restoreMode = info.Mode().Perm()
	}
	return maybeFormatWrittenFileScoped(ctx, filepath.Dir(absolutePath), nil, absolutePath, writtenContent, restoreMode)
}

func detectShellCommandIssue(command string, goos string) *shellIssue {
	shell := shellRuntime{GOOS: goos, Executable: "/bin/sh", Syntax: "/bin/sh", Kind: shellKindPOSIX}
	if goos == "windows" {
		shell = shellRuntime{GOOS: goos, Executable: "cmd.exe", Syntax: "Windows cmd.exe", Kind: shellKindCmd}
	}
	return detectShellCommandIssueForRuntime(command, shell)
}

func detectShellOutputIssue(output string, goos string) *shellIssue {
	shell := shellRuntime{GOOS: goos, Executable: "/bin/sh", Syntax: "/bin/sh", Kind: shellKindPOSIX}
	if goos == "windows" {
		shell = shellRuntime{GOOS: goos, Executable: "cmd.exe", Syntax: "Windows cmd.exe", Kind: shellKindCmd}
	}
	return detectShellOutputIssueForRuntime(output, shell, 1, true)
}
