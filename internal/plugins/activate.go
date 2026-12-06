package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
	"github.com/quebragalho-dev/quebragalho-cli/internal/hooks"
	"github.com/quebragalho-dev/quebragalho-cli/internal/mcp"
	"github.com/quebragalho-dev/quebragalho-cli/internal/secrets"
	"github.com/quebragalho-dev/quebragalho-cli/internal/skills"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

const pluginRootPlaceholder = "${AGENT_PLUGIN_ROOT}"

const pluginRootEnvVar = "AGENT_PLUGIN_ROOT"

const defaultPluginToolTimeout = 120 * time.Second

type pluginCommand struct {
	Command string
	Args    []string
	Cwd     string
	Stdin   []byte
	Env     []string
}

type commandOutput struct {
	Stdout   string
	Stderr   string
	ExitCode int
	Err      error
}

type toolRunner func(ctx context.Context, command pluginCommand) commandOutput

type ToolProvenance struct {
	ToolName string `json:"toolName"`
	PluginID string `json:"pluginId"`
}

type HookProvenance struct {
	HookID   string `json:"hookId"`
	PluginID string `json:"pluginId"`
}

type SkillProvenance struct {
	SkillName string `json:"skillName"`
	Root      string `json:"root"`
	PluginID  string `json:"pluginId"`
}

type ActivationResult struct {
	Hooks      []hooks.Definition
	SkillRoots []string
	Tools      []ToolProvenance
	HookProv   []HookProvenance
	Skills     []SkillProvenance
	Warnings   []string
}

type ActivateOptions struct {
	Cwd       string
	Timeout   time.Duration
	Env       []string
	Execution *execution.Runner

	runTool toolRunner
}

func Activate(registry *tools.Registry, loaded []LoadedPlugin, options ActivateOptions) ActivationResult {
	result := ActivationResult{
		Hooks:      []hooks.Definition{},
		SkillRoots: []string{},
		Tools:      []ToolProvenance{},
		HookProv:   []HookProvenance{},
		Skills:     []SkillProvenance{},
		Warnings:   []string{},
	}

	runTool := options.runTool
	if runTool == nil {
		timeout := options.Timeout
		if timeout <= 0 {
			timeout = defaultPluginToolTimeout
		}
		if options.Execution != nil {
			runTool = func(ctx context.Context, command pluginCommand) commandOutput {
				return execPluginCommandWithExecution(ctx, options.Execution, command, timeout)
			}
		} else {
			runTool = func(ctx context.Context, command pluginCommand) commandOutput {
				return execPluginCommand(ctx, command, timeout)
			}
		}
	}

	ordered := orderedEnabledPlugins(loaded)

	seenSkillRoot := map[string]bool{}
	for _, plugin := range ordered {
		if registry != nil {
			activateTools(registry, plugin, options, runTool, &result)
		}
		activateHooks(plugin, &result)
		activateSkills(plugin, seenSkillRoot, &result)
	}

	return result
}

func activateTools(registry *tools.Registry, plugin LoadedPlugin, options ActivateOptions, runTool toolRunner, result *ActivationResult) {
	for _, ext := range plugin.Tools {
		if strings.TrimSpace(ext.Name) == "" {
			result.Warnings = append(result.Warnings, fmt.Sprintf("plugin %q: skipped a tool with no name", plugin.ID))
			continue
		}
		if strings.TrimSpace(ext.Command) == "" {
			result.Warnings = append(result.Warnings, fmt.Sprintf("plugin %q: skipped tool %q with no command", plugin.ID, ext.Name))
			continue
		}
		tool := newPluginTool(plugin, ext, options, runTool)
		if _, exists := registry.Get(tool.Name()); exists {
			result.Warnings = append(result.Warnings, fmt.Sprintf("plugin %q: skipped tool %q because that name is already registered", plugin.ID, ext.Name))
			continue
		}
		registry.Register(tool)
		result.Tools = append(result.Tools, ToolProvenance{ToolName: ext.Name, PluginID: plugin.ID})
	}
}

func activateHooks(plugin LoadedPlugin, result *ActivationResult) {
	for _, ext := range plugin.Hooks {
		if strings.TrimSpace(ext.Command) == "" {
			result.Warnings = append(result.Warnings, fmt.Sprintf("plugin %q: skipped hook %q with no command", plugin.ID, ext.Name))
			continue
		}
		event, ok := mapHookEvent(ext.Event)
		if !ok {
			result.Warnings = append(result.Warnings, fmt.Sprintf("plugin %q: skipped hook %q with unsupported event %q", plugin.ID, ext.Name, ext.Event))
			continue
		}
		id := hookID(plugin.ID, ext.Name)
		result.Hooks = append(result.Hooks, hooks.Definition{
			ID:          id,
			Name:        ext.Name,
			Description: ext.Description,
			Event:       event,
			Command:     expandPluginRootPath(ext.Command, plugin.PluginDir),
			Args:        expandPluginRootAll(ext.Args, plugin.PluginDir),
			Enabled:     true,
		})
		result.HookProv = append(result.HookProv, HookProvenance{HookID: id, PluginID: plugin.ID})
	}
}

func activateSkills(plugin LoadedPlugin, seenRoot map[string]bool, result *ActivationResult) {
	for _, ext := range plugin.Skills {
		path := expandPluginRoot(ext.Path, plugin.PluginDir)
		if trimmed := strings.TrimSpace(path); trimmed != "" && !filepath.IsAbs(trimmed) {
			path = filepath.Join(plugin.PluginDir, trimmed)
		}
		root := skillSearchRoot(path)
		if root == "" {
			result.Warnings = append(result.Warnings, fmt.Sprintf("plugin %q: skipped skill %q with no path", plugin.ID, ext.Name))
			continue
		}
		if !seenRoot[root] {
			seenRoot[root] = true
			result.SkillRoots = append(result.SkillRoots, root)
		}
		result.Skills = append(result.Skills, SkillProvenance{SkillName: ext.Name, Root: root, PluginID: plugin.ID})
	}
}

func orderedEnabledPlugins(loaded []LoadedPlugin) []LoadedPlugin {
	ordered := append([]LoadedPlugin{}, loaded...)
	sort.Slice(ordered, func(left int, right int) bool {
		return ordered[left].ID < ordered[right].ID
	})
	enabled := ordered[:0]
	for _, plugin := range ordered {
		if plugin.Enabled {
			enabled = append(enabled, plugin)
		}
	}
	return enabled
}

func SkillRoots(loaded []LoadedPlugin) []string {
	result := &ActivationResult{}
	seen := map[string]bool{}
	for _, plugin := range orderedEnabledPlugins(loaded) {
		activateSkills(plugin, seen, result)
	}
	return result.SkillRoots
}

func skillSearchRoot(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	skillDir := path
	if strings.EqualFold(filepath.Base(path), skillFileName) {
		skillDir = filepath.Dir(path)
	}
	return filepath.Dir(skillDir)
}

const skillFileName = "SKILL.md"

func MergedSkills(defaultDir string, pluginRoots []string) ([]skills.Skill, []skills.DuplicateName) {
	return mergeSkills(defaultDir, pluginRoots, false)
}

func mergeSkills(defaultDir string, pluginRoots []string, keepContent bool) ([]skills.Skill, []skills.DuplicateName) {
	roots := skills.GlobalRoots(defaultDir)
	for _, root := range pluginRoots {
		if root = strings.TrimSpace(root); root != "" {
			roots = append(roots, root)
		}
	}
	if keepContent {
		merged, dups, _ := skills.LoadFromRoots(roots)
		return merged, dups
	}
	merged, dups, _ := skills.ListFromRoots(roots)
	return merged, dups
}

type skillTool struct {
	defaultDir  string
	pluginRoots []string
}

func NewSkillTool(defaultDir string, pluginRoots []string) tools.Tool {
	return skillTool{defaultDir: defaultDir, pluginRoots: append([]string{}, pluginRoots...)}
}

func (tool skillTool) Name() string { return "skill" }

func (tool skillTool) Description() string {
	return "Load a named QG skill and return its instructions as the tool output. " +
		"Skills are reusable, on-demand instruction sets (including shared ~/.agents/skills and any contributed by plugins). " +
		"Call this when a relevant skill exists; an unknown name returns the list of available skills."
}

func (tool skillTool) Parameters() tools.Schema {
	return tools.Schema{
		Type: "object",
		Properties: map[string]tools.PropertySchema{
			"name":  {Type: "string", Description: "The name of the skill to load."},
			"skill": {Type: "string", Description: "Alias for name; supply either name or skill."},
		},
		AdditionalProperties: false,
	}
}

func (tool skillTool) Safety() tools.Safety {
	return tools.Safety{
		SideEffect: tools.SideEffectRead,
		Permission: tools.PermissionAllow,
		Reason:     "Reads a local skill file; gathers reusable instructions only.",
	}
}

func (tool skillTool) Run(_ context.Context, args map[string]any) tools.Result {
	name := skillName(args)
	if name == "" {
		return tools.Result{Status: tools.StatusError, Output: "Error: Invalid arguments for skill: name is required"}
	}
	merged, _ := MergedSkillsLoaded(tool.defaultDir, tool.pluginRoots)
	merged = skills.MergeBuiltins(merged)
	if len(merged) == 0 {
		return tools.Result{Status: tools.StatusError, Output: "Error: no skills are available."}
	}
	available := make([]string, 0, len(merged))
	for _, skill := range merged {
		if skill.Name == name {
			return tools.Result{Status: tools.StatusOK, Output: skill.Content}
		}
		available = append(available, skill.Name)
	}
	return tools.Result{Status: tools.StatusError, Output: fmt.Sprintf("Error: unknown skill %q. Available skills: %s.", name, strings.Join(available, ", "))}
}

func skillName(args map[string]any) string {
	for _, key := range []string{"name", "skill"} {
		if value, ok := args[key].(string); ok {
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func MergedSkillsLoaded(defaultDir string, pluginRoots []string) ([]skills.Skill, []skills.DuplicateName) {
	return mergeSkills(defaultDir, pluginRoots, true)
}

func mapHookEvent(event HookEvent) (hooks.Event, bool) {
	switch event {
	case HookBeforeTool:
		return hooks.EventBeforeTool, true
	case HookAfterTool:
		return hooks.EventAfterTool, true
	case HookSessionStart:
		return hooks.EventSessionStart, true
	case HookSessionEnd:
		return hooks.EventSessionEnd, true
	case HookPermissionRequest:
		return hooks.EventPermissionRequest, true
	case HookAskUser:
		return hooks.EventAskUser, true
	default:
		return "", false
	}
}

func hookID(pluginID string, name string) string {
	pluginID = strings.TrimSpace(pluginID)
	name = strings.TrimSpace(name)
	switch {
	case pluginID == "" && name == "":
		return "plugin.hook"
	case pluginID == "":
		return name
	case name == "":
		return pluginID
	default:
		return pluginID + "." + name
	}
}

func expandPluginRoot(value string, pluginDir string) string {
	if !strings.Contains(value, pluginRootPlaceholder) {
		return value
	}
	return strings.ReplaceAll(value, pluginRootPlaceholder, pluginDir)
}

func expandPluginRootPath(value string, pluginDir string) string {
	if !strings.Contains(value, pluginRootPlaceholder) {
		if !filepath.IsAbs(value) && !isWindowsAbs(value) && !isRootedPath(value) && (strings.Contains(value, "/") || strings.Contains(value, "\\")) {
			return filepath.Join(pluginDir, value)
		}
		return value
	}
	return filepath.FromSlash(strings.ReplaceAll(value, pluginRootPlaceholder, pluginDir))
}

func expandPluginRootAll(values []string, pluginDir string) []string {
	if len(values) == 0 {
		return nil
	}
	expanded := make([]string, len(values))
	for index, value := range values {
		expanded[index] = expandPluginRoot(value, pluginDir)
	}
	return expanded
}

type pluginTool struct {
	name        string
	description string
	pluginID    string
	pluginDir   string
	command     string
	args        []string
	parameters  tools.Schema
	safety      tools.Safety
	options     ActivateOptions
	run         toolRunner
}

func newPluginTool(plugin LoadedPlugin, ext ToolExtension, options ActivateOptions, run toolRunner) pluginTool {
	description := strings.TrimSpace(ext.Description)
	if description == "" {
		description = fmt.Sprintf("Run plugin tool %s/%s.", plugin.ID, ext.Name)
	}
	return pluginTool{
		name:        ext.Name,
		description: description,
		pluginID:    plugin.ID,
		pluginDir:   plugin.PluginDir,
		command:     expandPluginRootPath(ext.Command, plugin.PluginDir),
		args:        expandPluginRootAll(ext.Args, plugin.PluginDir),
		parameters:  mcp.SchemaFromMCP(ext.InputSchema),
		safety:      toolSafety(plugin, ext),
		options:     options,
		run:         run,
	}
}

func (tool pluginTool) Name() string             { return tool.name }
func (tool pluginTool) Description() string      { return tool.description }
func (tool pluginTool) Parameters() tools.Schema { return tool.parameters }
func (tool pluginTool) Safety() tools.Safety     { return tool.safety }

func (tool pluginTool) Run(ctx context.Context, args map[string]any) tools.Result {
	return tool.invoke(ctx, args, "")
}

func (tool pluginTool) RunWithOptions(ctx context.Context, args map[string]any, options tools.RunOptions) tools.Result {
	return tool.invoke(ctx, args, options.Cwd)
}

func (tool pluginTool) invoke(ctx context.Context, args map[string]any, cwd string) tools.Result {
	stdin, err := encodeToolArgs(args)
	if err != nil {
		return tools.Result{
			Status: tools.StatusError,
			Output: "Error: invalid arguments for plugin tool " + tool.name + ": " + err.Error(),
			Meta:   tool.meta(),
		}
	}

	command := pluginCommand{
		Command: tool.command,
		Args:    append([]string{}, tool.args...),
		Cwd:     tool.commandCwd(cwd),
		Stdin:   stdin,
		Env:     tool.commandEnv(),
	}
	output := tool.run(ctx, command)

	meta := tool.meta()
	meta["exit_code"] = strconv.Itoa(output.ExitCode)

	if output.Err != nil {
		return tools.Result{
			Status: tools.StatusError,
			Output: "Error executing plugin tool " + tool.name + ": " + output.Err.Error(),
			Meta:   meta,
		}
	}
	formatted := formatPluginToolOutput(output)
	if output.ExitCode != 0 {
		return tools.Result{
			Status:  tools.StatusError,
			Output:  formatted,
			Meta:    meta,
			Display: tools.Display{Summary: tool.name + " failed", Kind: "plugin"},
		}
	}
	return tools.Result{
		Status:  tools.StatusOK,
		Output:  formatted,
		Meta:    meta,
		Display: tools.Display{Summary: tool.name, Kind: "plugin"},
	}
}

func (tool pluginTool) commandCwd(cwd string) string {
	if trimmed := strings.TrimSpace(cwd); trimmed != "" {
		return trimmed
	}
	if trimmed := strings.TrimSpace(tool.options.Cwd); trimmed != "" {
		return trimmed
	}
	return tool.pluginDir
}

func (tool pluginTool) commandEnv() []string {
	base := tool.options.Env
	if base == nil {
		base = os.Environ()
	}
	env := append([]string{}, base...)
	if strings.TrimSpace(tool.pluginDir) != "" {
		env = append(env, pluginRootEnvVar+"="+tool.pluginDir)
	}
	return env
}

func (tool pluginTool) meta() map[string]string {
	return map[string]string{
		"plugin.id":   tool.pluginID,
		"plugin.tool": tool.name,
	}
}

func toolSafety(plugin LoadedPlugin, ext ToolExtension) tools.Safety {
	var permission tools.Permission
	switch ext.Permission {
	case PermissionAllow:
		permission = tools.PermissionAllow
	case PermissionDeny:
		permission = tools.PermissionDeny
	default:
		permission = tools.PermissionPrompt
	}
	return tools.Safety{
		SideEffect: tools.SideEffectShell,
		Permission: permission,
		Reason:     fmt.Sprintf("Plugin tool %s/%s runs the plugin's declared command.", plugin.ID, ext.Name),
	}
}

func encodeToolArgs(args map[string]any) ([]byte, error) {
	if args == nil {
		args = map[string]any{}
	}
	return json.Marshal(args)
}

func formatPluginToolOutput(output commandOutput) string {
	stdout := strings.TrimRight(output.Stdout, "\r\n")
	stderr := strings.TrimRight(output.Stderr, "\r\n")
	stdout, outFindings := secrets.Redact(stdout)
	stderr, errFindings := secrets.Redact(stderr)

	parts := []string{}
	if stdout != "" {
		parts = append(parts, "stdout:\n"+stdout)
	}
	if stderr != "" {
		parts = append(parts, "stderr:\n"+stderr)
	}
	if output.ExitCode != 0 {
		parts = append(parts, fmt.Sprintf("exit_code: %d", output.ExitCode))
	}
	if n := len(outFindings) + len(errFindings); n > 0 {
		parts = append(parts, fmt.Sprintf("[qg] redacted %d likely secret(s) from this plugin tool output before showing it.", n))
	}
	if len(parts) == 0 {
		return "Plugin tool completed with no output."
	}
	return strings.Join(parts, "\n")
}

func execPluginCommand(ctx context.Context, command pluginCommand, timeout time.Duration) commandOutput {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, command.Command, command.Args...)
	cmd.Dir = command.Cwd
	cmd.Env = command.Env
	if len(command.Stdin) > 0 {
		cmd.Stdin = bytes.NewReader(command.Stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	output := commandOutput{Stdout: stdout.String(), Stderr: stderr.String()}
	if err == nil {
		return output
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		output.ExitCode = exitErr.ExitCode()
		return output
	}
	output.ExitCode = -1
	output.Err = err
	return output
}

func execPluginCommandWithExecution(ctx context.Context, runner *execution.Runner, command pluginCommand, timeout time.Duration) commandOutput {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result := runner.ExecuteCaptured(runCtx, execution.CapturedRequest{
		Request: execution.Request{
			Origin:           execution.OriginPlugin,
			Mode:             execution.ModeCaptured,
			Command:          execution.Command{Name: command.Command, Args: append([]string(nil), command.Args...), Env: append([]string(nil), command.Env...)},
			WorkingDirectory: command.Cwd,
			WorkspaceRoots:   []string{command.Cwd},
			Approval:         execution.ApprovalContext{PolicyVersion: execution.PolicyVersion},
		},
		Stdin: command.Stdin,
	})
	exitCode := -1
	if result.Outcome.Exit != nil {
		exitCode = result.Outcome.Exit.Code
	}
	output := commandOutput{Stdout: result.Stdout, Stderr: result.Stderr, ExitCode: exitCode}
	switch result.Outcome.Kind {
	case execution.OutcomeSandboxSetupFailure, execution.OutcomeExecutableNotFound, execution.OutcomeTimedOut, execution.OutcomeCancelled:
		output.Err = result.Err
	}
	if output.Stderr == "" && result.Outcome.Denial != nil {
		output.Stderr = result.Outcome.Denial.Reason
	}
	return output
}
