package tools

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
	"github.com/quebragalho-dev/quebragalho-cli/internal/streamjson"
)

type Registry struct {
	mu         sync.RWMutex
	tools      map[string]Tool
	generation uint64
}

type RegistrySnapshot struct {
	Tools      []Tool
	Generation uint64
}

type RunOptions struct {
	PermissionGranted          bool
	PermissionMode             string
	Autonomy                   string
	Sandbox                    *sandbox.Engine
	ToolCallID                 string
	SessionID                  string
	Model                      string
	ReasoningEffort            string
	Depth                      int
	Cwd                        string
	FileTracker                *FileTracker
	DeferFileObservationCommit bool
	deferFileObservation       bool
	EnabledTools               []string
	DisabledTools              []string
	Progress                   func(streamjson.Event)
	Diagnostics                func(ctx context.Context, absPath string) string
}

type sandboxAwareTool interface {
	RunWithSandbox(ctx context.Context, args map[string]any, engine *sandbox.Engine) Result
}

type optionsAwareTool interface {
	RunWithOptions(ctx context.Context, args map[string]any, options RunOptions) Result
}

type deferredTool interface {
	Deferred() bool
}

func NewRegistry() *Registry {
	return &Registry{tools: make(map[string]Tool)}
}

func IsDeferred(t Tool) bool {
	d, ok := t.(deferredTool)
	return ok && d.Deferred()
}

type deferralEligibleTool interface {
	DeferralEligible() bool
}

func IsDeferralEligible(t Tool) bool {
	if IsDeferred(t) {
		return true
	}
	d, ok := t.(deferralEligibleTool)
	return ok && d.DeferralEligible()
}

func (registry *Registry) Register(tool Tool) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registry.tools[tool.Name()] = tool
	registry.generation++
}

func (registry *Registry) RegisterBatch(batch []Tool) {
	if len(batch) == 0 {
		return
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	for _, tool := range batch {
		registry.tools[tool.Name()] = tool
	}
	registry.generation++
}

func (registry *Registry) Unregister(name string) bool {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if _, ok := registry.tools[name]; !ok {
		return false
	}
	delete(registry.tools, name)
	registry.generation++
	return true
}

func (registry *Registry) Get(name string) (Tool, bool) {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	tool, ok := registry.tools[name]
	return tool, ok
}

func (registry *Registry) All() []Tool {
	return registry.Snapshot().Tools
}

func (registry *Registry) Snapshot() RegistrySnapshot {
	registry.mu.RLock()
	tools := make([]Tool, 0, len(registry.tools))
	for _, tool := range registry.tools {
		tools = append(tools, tool)
	}
	generation := registry.generation
	registry.mu.RUnlock()
	sort.Slice(tools, func(left, right int) bool {
		return tools[left].Name() < tools[right].Name()
	})
	return RegistrySnapshot{Tools: tools, Generation: generation}
}

func (registry *Registry) Clone() *Registry {
	clone := NewRegistry()
	if registry == nil {
		return clone
	}
	snapshot := registry.Snapshot()
	clonedTools := make([]Tool, 0, len(snapshot.Tools))
	for _, tool := range snapshot.Tools {
		if cloner, ok := tool.(interface{ cloneForRegistry(*Registry) Tool }); ok {
			tool = cloner.cloneForRegistry(clone)
		}
		clonedTools = append(clonedTools, tool)
	}
	clone.RegisterBatch(clonedTools)
	clone.generation = snapshot.Generation
	return clone
}

func (registry *Registry) Run(ctx context.Context, name string, args map[string]any) Result {
	return registry.RunWithOptions(ctx, name, args, RunOptions{})
}

func (registry *Registry) RunWithOptions(ctx context.Context, name string, args map[string]any, options RunOptions) (result Result) {
	commitFileObservation := !options.DeferFileObservationCommit
	options.deferFileObservation = true
	selfManagedOutput := false
	var tool Tool
	var ok bool
	defer func() {
		result = scrubResultSecrets(result)
		boundaryOutput := result.Output
		result = reduceCommandOutput(name, args, result)
		if selfManagedOutput {
			result = applySelfManagedOutputBudget(tool, name, args, result)
		} else {
			result = applyRegistryOutputBudget(tool, name, args, result)
			result = enforceOutputCeiling(name, result)
		}
		result = finalizeToolOutcome(result, boundaryOutput)
		if commitFileObservation {
			result = registry.CommitFileObservation(result, options.FileTracker)
		}
	}()

	tool, ok = registry.Get(name)
	if !ok {
		return errorResult(`Error: Unknown tool "` + name + `".`)
	}
	if _, ok := tool.(selfBudgeting); ok {
		selfManagedOutput = true
	}
	if rejecter, ok := tool.(PrePermissionRejecter); ok {
		if res, rejected := rejecter.RejectBeforePermission(args); rejected {
			return res
		}
	}

	permission := effectiveToolPermission(tool, args)
	sandboxGrantAuthorized := false
	var sandboxDecision *sandbox.Decision
	if options.Sandbox != nil {
		d := options.Sandbox.Evaluate(ctx, sandbox.Request{
			ToolName:          name,
			SideEffect:        sandbox.SideEffect(tool.Safety().SideEffect),
			Permission:        sandbox.Permission(permission),
			PermissionGranted: options.PermissionGranted,
			PermissionMode:    sandbox.PermissionMode(options.PermissionMode),
			Args:              args,
			Reason:            tool.Safety().Reason,
		})
		sandboxDecision = &d
		if d.Action == sandbox.ActionDeny {
			res := errorResult(d.ErrorString())
			res.SandboxDecision = sandboxDecision
			return res
		}
		if d.Action == sandbox.ActionPrompt && !options.PermissionGranted {
			res := errorResult("Error: Sandbox approval required for " + name + ": " + d.Reason)
			res.SandboxDecision = sandboxDecision
			return res
		}
		sandboxGrantAuthorized = d.Action == sandbox.ActionAllow && (d.GrantMatched || d.AutoAllowed)
	}

	switch permission {
	case PermissionAllow:
	case PermissionPrompt:
		if !options.PermissionGranted && !sandboxGrantAuthorized {
			res := errorResult("Error: Permission required for " + name + ": " + tool.Safety().Reason + ` The tool is marked "prompt" and was not executed.`)
			res.SandboxDecision = sandboxDecision
			return res
		}
	default:
		res := errorResult("Error: Permission denied for " + name + ": " + tool.Safety().Reason)
		res.SandboxDecision = sandboxDecision
		return res
	}

	if optioned, ok := tool.(optionsAwareTool); ok {
		res := optioned.RunWithOptions(ctx, args, options)
		if res.SandboxDecision == nil {
			res.SandboxDecision = sandboxDecision
		}
		return res
	}

	if options.Sandbox != nil {
		if sandboxed, ok := tool.(sandboxAwareTool); ok {
			res := sandboxed.RunWithSandbox(ctx, args, options.Sandbox)
			res.SandboxDecision = sandboxDecision
			return res
		}
	}
	res := tool.Run(ctx, args)
	res.SandboxDecision = sandboxDecision
	return res
}

func (registry *Registry) CommitFileObservation(result Result, tracker *FileTracker) Result {
	observation := result.pendingFileObservation
	result.pendingFileObservation = nil
	if observation == nil || tracker == nil || result.Status != StatusOK || result.Truncated ||
		!strings.HasPrefix(result.Output, observation.output) {
		return result
	}
	if observation.byteMode {
		tracker.RecordSeenBytes(observation.path, observation.start, observation.end, observation.total)
	} else {
		tracker.RecordSeenRange(observation.path, observation.start, observation.end, observation.total)
	}
	if result.Meta == nil {
		result.Meta = map[string]string{}
	}
	result.Meta["file_version"] = observation.hash
	if observation.byteMode {
		result.Meta["seen_bytes"] = fmt.Sprintf("%d-%d", observation.start, observation.end)
	} else {
		result.Meta["seen_lines"] = fmt.Sprintf("%d-%d", observation.start, observation.end)
	}
	return result
}

func effectiveToolPermission(tool Tool, args map[string]any) Permission {
	if permissioner, ok := tool.(ArgsPermissioner); ok {
		return permissioner.PermissionForArgs(args)
	}
	return tool.Safety().Permission
}

func scrubResultSecrets(res Result) Result {
	if scrubbed := redaction.RedactString(res.Output, redaction.Options{}); scrubbed != res.Output {
		res.Output = scrubbed
		res.Redacted = true
	}
	if scrubbed := redaction.RedactString(res.Display.Summary, redaction.Options{}); scrubbed != res.Display.Summary {
		res.Display.Summary = scrubbed
		res.Redacted = true
	}
	if scrubbed := redaction.RedactString(res.Display.Preview, redaction.Options{}); scrubbed != res.Display.Preview {
		res.Display.Preview = scrubbed
		res.Redacted = true
	}
	fileDiffs := make([]FileDiff, 0, len(res.FileDiffs))
	for _, diff := range res.FileDiffs {
		if unsafeDiffText(diff.OldText) || unsafeDiffText(diff.NewText) {
			res.Redacted = true
			continue
		}
		if scrubbed := redaction.RedactString(diff.OldText, redaction.Options{}); scrubbed != diff.OldText {
			diff.OldText = scrubbed
			res.Redacted = true
		}
		if scrubbed := redaction.RedactString(diff.NewText, redaction.Options{}); scrubbed != diff.NewText {
			diff.NewText = scrubbed
			res.Redacted = true
		}
		if diff.OldExists == diff.NewExists && diff.OldText == diff.NewText {
			continue
		}
		fileDiffs = append(fileDiffs, diff)
	}
	res.FileDiffs = fileDiffs
	for key, value := range res.Meta {
		if scrubbed := redaction.RedactString(value, redaction.Options{}); scrubbed != value {
			res.Meta[key] = scrubbed
			res.Redacted = true
		}
	}
	return res
}

func ScrubResultSecrets(res Result) Result {
	return scrubResultSecrets(res)
}

func CoreReadOnlyToolsScoped(workspaceRoot string, scope PathScope) []Tool {
	return []Tool{
		NewScopedReadMinifiedFileTool(workspaceRoot, scope),
		NewScopedReadFileTool(workspaceRoot, scope),
		NewScopedViewImageTool(workspaceRoot, scope),
		NewScopedListDirectoryTool(workspaceRoot, scope),
		NewScopedGlobTool(workspaceRoot, scope),
		NewScopedGrepTool(workspaceRoot, scope),
		NewScopedLSPNavigateTool(workspaceRoot, scope),
		NewSkillTool(""),
		NewAskUserTool(),
		NewRequestPermissionsTool(),
	}
}

func CoreWriteToolsScoped(workspaceRoot string, scope PathScope) []Tool {
	return []Tool{
		NewScopedWriteFileTool(workspaceRoot, scope),
		NewScopedEditFileTool(workspaceRoot, scope),
		NewScopedApplyPatchTool(workspaceRoot, scope),
		NewUpdatePlanTool(),
	}
}

func CoreShellToolsScoped(workspaceRoot string, scope PathScope) []Tool {
	execManager := newExecSessionManager()
	return []Tool{
		NewScopedExecCommandTool(workspaceRoot, scope, execManager),
		NewWriteStdinTool(execManager),
		NewScopedBashTool(workspaceRoot, scope),
	}
}

func CoreNetworkTools() []Tool {
	tools := []Tool{NewWebFetchTool()}
	if defaultSearchBackend() != nil {
		tools = append(tools, NewWebSearchTool())
	}
	return tools
}

func CoreToolsScoped(workspaceRoot string, scope PathScope) []Tool {
	tools := append([]Tool{}, CoreReadOnlyToolsScoped(workspaceRoot, scope)...)
	tools = append(tools, CoreWriteToolsScoped(workspaceRoot, scope)...)
	tools = append(tools, CoreShellToolsScoped(workspaceRoot, scope)...)
	tools = append(tools, CoreNetworkTools()...)
	return tools
}
