package tools

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
	qgSandbox "github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
	"github.com/quebragalho-dev/quebragalho-cli/internal/secrets"
)

const defaultBashTimeoutMS = 120000
const maxBashTimeoutMS = 600000

type bashTool struct {
	baseTool
	workspaceRoot string
	scope         PathScope
}

func (bashTool) outputCategory(args map[string]any) outputCategory {
	command, _ := bashCommandArg(args)
	return shellOutputCategory(command)
}

func bashCommandArg(args map[string]any) (string, error) {
	return aliasedStringArg(args, []string{"command", "cmd", "script", "shell"}, "", true, false)
}

func NewBashTool(workspaceRoot string) Tool {
	return NewScopedBashTool(workspaceRoot, nil)
}

func NewScopedBashTool(workspaceRoot string, scope PathScope) Tool {
	shellGuidance := shellGuidanceForGOOS(runtime.GOOS)
	return bashTool{
		baseTool: baseTool{
			name:        "bash",
			description: "Execute a shell command inside the workspace (or an explicitly granted extra directory) after permission is granted. " + shellGuidance,
			deferred:    true,
			parameters: Schema{
				Type: "object",
				Properties: map[string]PropertySchema{
					"command":             {Type: "string", Description: "Shell command to execute using the host shell. " + shellGuidance},
					"cwd":                 {Type: "string", Description: "Directory to run the command in. Relative paths stay in the workspace; use an absolute path to run in a granted extra directory. Defaults to workspace root. Prefer cwd over cd when changing directories.", Default: "."},
					"timeout_ms":          {Type: "integer", Description: "Command timeout in milliseconds.", Default: defaultBashTimeoutMS, Minimum: intPtr(1), Maximum: intPtr(maxBashTimeoutMS)},
					"sandbox_permissions": {Type: "string", Enum: []string{string(SandboxPermissionsUseDefault), string(SandboxPermissionsWithAdditionalPermissions), string(SandboxPermissionsRequireEscalated)}, Description: sandboxPermissionsDescription, Default: string(SandboxPermissionsUseDefault)},
					"additional_permissions": {
						Type:        "object",
						Description: additionalPermissionsDescription,
						Properties:  additionalPermissionsProperties(),
					},
					"justification": {Type: "string", Description: "User-facing approval question for `require_escalated`; omit otherwise."},
					"prefix_rule":   {Type: "array", Items: &PropertySchema{Type: "string"}, Description: "Reusable approval prefix for this command, only with `sandbox_permissions: \"require_escalated\"`; keep it narrow, for example [\"git\", \"pull\"]."},
				},
				Required:             []string{"command"},
				AdditionalProperties: false,
			},
			safety:       promptSafety(SideEffectShell, "Shell commands can read, write, or execute programs."),
			capabilities: ToolCapabilities{Effect: EffectWorkspaceWrite, ThreadSafe: false, ResourceKeys: directoryResourceKeys},
		},
		workspaceRoot: normalizeWorkspaceRoot(workspaceRoot),
		scope:         scope,
	}
}

func (tool bashTool) Run(ctx context.Context, args map[string]any) Result {
	return tool.run(ctx, args, nil, true)
}

func (tool bashTool) RunWithSandbox(ctx context.Context, args map[string]any, engine *qgSandbox.Engine) Result {
	return tool.run(ctx, args, engine, true)
}

func (tool bashTool) RunWithOptions(ctx context.Context, args map[string]any, options RunOptions) Result {
	return tool.run(ctx, args, options.Sandbox, false)
}

func (tool bashTool) run(ctx context.Context, args map[string]any, engine *qgSandbox.Engine, directBudget bool) Result {
	commandText, err := bashCommandArg(args)
	if err != nil {
		return errorResult("Error: Invalid arguments for bash: " + err.Error())
	}
	cwd, err := stringArg(args, "cwd", ".", false)
	if err != nil {
		return errorResult("Error: Invalid arguments for bash: " + err.Error())
	}
	timeoutMS, err := intArg(args, "timeout_ms", defaultBashTimeoutMS, 1, maxBashTimeoutMS)
	if err != nil {
		return errorResult("Error: Invalid arguments for bash: " + err.Error())
	}
	sandboxPermissions, err := sandboxPermissionsArg(args)
	if err != nil {
		return errorResult("Error: Invalid arguments for bash: " + err.Error())
	}
	commandEngine := commandEngineForSandboxPermissions(engine, sandboxPermissions)
	if issue := detectShellCommandIssueForRuntime(commandText, detectShellRuntime(runtime.GOOS)); issue != nil && !msysGuardBypassed(issue, commandEngine) {
		return shellIssueBlockResult(*issue)
	}

	if interactive := qgSandbox.DetectInteractiveCommand(commandText, runtime.GOOS); interactive.Interactive {
		return interactiveBlockResult(interactive)
	}

	absoluteCwd, relativeCwd, err := resolveScopedPath(tool.workspaceRoot, tool.scope, cwd, false)
	if err != nil {
		return errorResult("Error running bash: " + err.Error())
	}

	commandCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMS)*time.Millisecond)
	defer cancel()

	meta := map[string]string{
		"cwd":        relativeCwd,
		"timeout_ms": strconv.Itoa(timeoutMS),
	}
	if commandEngine == nil && sandboxPermissions == SandboxPermissionsRequireEscalated {
		meta["sandbox_permissions"] = string(SandboxPermissionsRequireEscalated)
	}
	command, plan, err := buildBashCommand(commandCtx, commandText, absoluteCwd, commandEngine)
	if err != nil {
		meta["exit_code"] = "-1"
		return Result{
			Status: StatusError,
			Output: "Error preparing sandboxed bash command: " + err.Error(),
			Meta:   meta,
		}
	}
	defer plan.Cleanup()
	addSandboxMeta(meta, plan)
	executionRequest := execExecutionRequest(command, plan, absoluteCwd, false)
	changeObserver := execution.NewChangeObserver(plan.WorkspaceRoot)

	stdout := newBoundedBuffer(bashCaptureBudgetBytes, bashCaptureBudgetBytes)
	stderr := newBoundedBuffer(bashCaptureBudgetBytes, bashCaptureBudgetBytes)
	command.Stdout = stdout
	command.Stderr = stderr

	hardenProcessLifetime(command)

	monitor := plan.StartMonitor(context.Background())
	err = command.Run()
	exitCode := commandExitCode(err)
	tagSeen := false
	if err != nil {
		tagSeen = monitor.AwaitTag()
	}
	blocks := monitor.Stop()
	adapterReport, reportErr := plan.ExecutionReport()
	if adapterReport.Denial == nil {
		adapterReport.Denial = qgSandbox.NetworkDenialFromBlocks(blocks)
	}
	meta["exit_code"] = strconv.Itoa(exitCode)
	stdoutText := stdout.retained()
	stderrRetained := stderr.retained()
	if adapterReport.Denial == nil && err != nil && exitCode >= 0 {
		if fallback := qgSandbox.NetworkOutputFallbackDenial(exitCode, tagSeen, plan.Wrapped, plan.TargetBackend, plan.PermissionProfile.Network.Mode, plan.MonitorTag, runtime.GOOS, stdoutText+"\n"+stderrRetained); fallback != nil {
			adapterReport.Denial = fallback
		}
	}
	stderrText := appendSandboxBlocks(stderrRetained, blocks)
	stderrTotal := stderr.total + (len(stderrText) - len(stderrRetained))

	if errors.Is(commandCtx.Err(), context.DeadlineExceeded) {
		result := Result{
			Status: StatusError,
			Output: fmt.Sprintf("Error: Command timed out after %dms.", timeoutMS),
			Meta:   meta,
		}
		return withBashExecution(result, executionRequest, plan, exitCode, adapterReport, reportErr, changeObserver.Changes(), true)
	}
	if err != nil {
		if exitCode < 0 {
			result := Result{
				Status: StatusError,
				Output: "Error executing command: " + err.Error(),
				Meta:   meta,
			}
			return withBashExecution(result, executionRequest, plan, exitCode, adapterReport, reportErr, changeObserver.Changes(), false)
		}
		if adapterReport.Denial != nil {
			markStructuredSandboxDenial(meta, *adapterReport.Denial)
		}
		outText, errText, truncated := prepareBashOutput(stdoutText, stdout.total, stderrText, stderrTotal, meta, directBudget)
		result := Result{
			Status:    StatusError,
			Output:    formatBashOutputWithShellHint(outText, errText, exitCode, plan.Wrapped, meta),
			Truncated: truncated,
			Meta:      meta,
		}
		return withBashExecution(result, executionRequest, plan, exitCode, adapterReport, reportErr, changeObserver.Changes(), false)
	}

	if adapterReport.Denial != nil {
		markStructuredSandboxDenial(meta, *adapterReport.Denial)
	}
	outText, errText, truncated := prepareBashOutput(stdoutText, stdout.total, stderrText, stderrTotal, meta, directBudget)
	result := Result{
		Status:    StatusOK,
		Output:    formatBashOutput(outText, errText, exitCode),
		Truncated: truncated,
		Meta:      meta,
	}
	return withBashExecution(result, executionRequest, plan, exitCode, adapterReport, reportErr, changeObserver.Changes(), false)
}

func withBashExecution(result Result, request execution.Request, plan qgSandbox.CommandPlan, exitCode int, report execution.AdapterReport, reportErr error, changes []execution.Change, timedOut bool) Result {
	input := execToolResultInput{
		exited:      true,
		exitCode:    exitCode,
		enforcement: executionEnforcement(plan),
		request:     request,
		report:      report,
		reportErr:   reportErr,
		changes:     changes,
	}
	outcome := execExecutionOutcome(input)
	if timedOut && report.Denial == nil && reportErr == nil {
		outcome.State = execution.StateFailed
		outcome.Kind = execution.OutcomeTimedOut
	}
	result.ExecutionRequest = &request
	result.ExecutionOutcome = &outcome
	result.ChangedFiles = executionChangedFiles(changes)
	result.ChangeSummaries = executionChangeSummaries(changes)
	return result
}

func commandEngineForSandboxPermissions(engine *qgSandbox.Engine, sandboxPermissions SandboxPermissionOverride) *qgSandbox.Engine {
	if sandboxPermissions == SandboxPermissionsRequireEscalated && (engine == nil || engine.UnsandboxedExecutionAllowed()) {
		return nil
	}
	return engine
}

func msysGuardBypassed(issue *shellIssue, commandEngine *qgSandbox.Engine) bool {
	return issue.Kind == windowsMsysSandboxKind && commandEngine == nil
}

func appendSandboxBlocks(stderr string, blocks []string) string {
	if len(blocks) == 0 {
		return stderr
	}
	var builder strings.Builder
	builder.WriteString("<sandbox_blocks>\n")
	for _, block := range blocks {
		builder.WriteString(block)
		builder.WriteString("\n")
	}
	builder.WriteString("</sandbox_blocks>")
	if strings.TrimSpace(stderr) == "" {
		return builder.String()
	}
	return stderr + "\n" + builder.String()
}

func shellIssueBlockResult(issue shellIssue) Result {
	return Result{
		Status: StatusError,
		Output: appendShellIssueHint("", issue),
		Meta: map[string]string{
			"exit_code":   "-1",
			"shell_issue": issue.Kind,
		},
		Display: Display{
			Summary: issue.Message,
			Kind:    "shell",
		},
	}
}

func buildBashCommand(ctx context.Context, commandText string, absoluteCwd string, engine *qgSandbox.Engine) (*exec.Cmd, qgSandbox.CommandPlan, error) {
	hostShell := detectShellRuntime(runtime.GOOS)
	spec := qgSandbox.CommandSpec{
		Name: hostShell.Executable,
		Args: hostShell.arguments(commandText),
		Dir:  absoluteCwd,
	}
	if engine != nil {
		command, plan, err := engine.CommandContext(ctx, spec)
		if err == nil {
			applyWindowsShellCommandLine(command, commandText, plan.Wrapped, hostShell.Kind == shellKindCmd)
		}
		return command, plan, err
	}
	directPolicy := qgSandbox.DefaultPolicy()
	directPolicy.Mode = qgSandbox.ModeDisabled
	directPolicy.Network = qgSandbox.NetworkAllow
	plan := qgSandbox.CommandPlan{
		Backend: qgSandbox.Backend{
			Name:    qgSandbox.BackendUnavailable,
			Message: "sandbox engine not provided",
		},
		TargetBackend:     qgSandbox.BackendNone,
		WorkspaceRoot:     absoluteCwd,
		Policy:            directPolicy,
		PermissionProfile: qgSandbox.PermissionProfileFromPolicy(absoluteCwd, directPolicy, nil),
		Wrapped:           false,
		EnforcementLevel:  qgSandbox.EnforcementDisabled,
		Name:              spec.Name,
		Args:              spec.Args,
		Dir:               spec.Dir,
	}
	command := exec.CommandContext(ctx, spec.Name, spec.Args...)
	command.Dir = spec.Dir
	applyWindowsShellCommandLine(command, commandText, plan.Wrapped, hostShell.Kind == shellKindCmd)
	return command, plan, nil
}

func addSandboxMeta(meta map[string]string, plan qgSandbox.CommandPlan) {
	if plan.Backend.Name == "" {
		return
	}
	meta["sandbox_backend"] = string(plan.Backend.Name)
	if plan.TargetBackend != "" {
		meta["sandbox_target_backend"] = string(plan.TargetBackend)
	}
	meta["sandbox_wrapped"] = strconv.FormatBool(plan.Wrapped)
	if plan.EnforcementLevel != "" {
		meta["sandbox_enforcement_level"] = string(plan.EnforcementLevel)
	}
	if plan.DowngradeReason != "" {
		meta["sandbox_downgrade_reason"] = plan.DowngradeReason
	}
	meta["sandbox_requires_platform"] = strconv.FormatBool(plan.RequiresPlatformSandbox)
	if plan.Backend.Message != "" {
		meta["sandbox_message"] = plan.Backend.Message
	}
	if plan.SandboxDir != "" {
		meta["sandbox_cwd"] = plan.SandboxDir
	}
}

func interactiveBlockResult(detection qgSandbox.InteractiveCommandResult) Result {
	message := fmt.Sprintf(
		"Error: Blocked interactive command %q before execution: %s. This would hang the non-interactive agent.\nSuggestion: %s",
		detection.Command, detection.Reason, detection.Suggestion,
	)
	return Result{
		Status: StatusError,
		Output: message,
		Meta: map[string]string{
			"exit_code":    "-1",
			"safety_block": "interactive_command",
			"safety_cmd":   detection.Command,
		},
		Display: Display{
			Summary: "Blocked interactive command: " + detection.Command,
			Kind:    "shell",
		},
	}
}

func commandExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		return exitError.ExitCode()
	}
	return -1
}

func formatBashOutput(stdout string, stderr string, exitCode int) string {
	return formatBashOutputForGOOS(stdout, stderr, exitCode, runtime.GOOS)
}

func formatBashOutputForGOOS(stdout string, stderr string, exitCode int, goos string) string {
	stdout = normalizeWindowsProcessOutputForGOOS(stdout, goos)
	stderr = normalizeWindowsProcessOutputForGOOS(stderr, goos)
	parts := []string{}
	stdout = strings.TrimRight(stdout, "\r\n")
	stderr = strings.TrimRight(stderr, "\r\n")
	stdout, outFindings := secrets.Redact(stdout)
	stderr, errFindings := secrets.Redact(stderr)
	if stdout != "" {
		parts = append(parts, "stdout:\n"+stdout)
	}
	if stderr != "" {
		parts = append(parts, "stderr:\n"+stderr)
	}
	if exitCode != 0 {
		parts = append(parts, fmt.Sprintf("exit_code: %d", exitCode))
	}
	if n := len(outFindings) + len(errFindings); n > 0 {
		parts = append(parts, fmt.Sprintf("[qg] redacted %d likely secret(s) from this output before showing it.", n))
	}
	if len(parts) == 0 {
		return "Command completed with no output."
	}
	return strings.Join(parts, "\n")
}

const bashOutputBudgetBytes = 32 * 1024

const bashCaptureBudgetBytes = 96 * 1024

func prepareBashOutput(out string, outTotal int, errStr string, errTotal int, meta map[string]string, directBudget bool) (string, string, bool) {
	return prepareBashOutputForGOOS(out, outTotal, errStr, errTotal, meta, directBudget, runtime.GOOS)
}

func prepareBashOutputForGOOS(out string, outTotal int, errStr string, errTotal int, meta map[string]string, directBudget bool, goos string) (string, string, bool) {
	out, outTotal = normalizeBashStreamForGOOS(out, outTotal, goos)
	errStr, errTotal = normalizeBashStreamForGOOS(errStr, errTotal, goos)
	if directBudget {
		return budgetBashCapture(out, outTotal, errStr, errTotal, meta)
	}
	outText := sectionWithCaptureGap(out, outTotal)
	errText := sectionWithCaptureGap(errStr, errTotal)
	truncated := outTotal > len(out) || errTotal > len(errStr)
	if meta != nil {
		meta["raw_bytes"] = strconv.Itoa(outTotal + errTotal)
		meta["emitted_bytes"] = strconv.Itoa(len(outText) + len(errText))
		meta["estimated_tokens"] = strconv.Itoa(estimatedTokensFromBytes(len(outText) + len(errText)))
		if truncated {
			meta["truncated"] = "true"
			meta["truncation_reason"] = "capture_budget"
		}
	}
	return outText, errText, truncated
}

func budgetBashCapture(out string, outTotal int, errStr string, errTotal int, meta map[string]string) (string, string, bool) {
	outText, outRaw, outTrunc := truncateHeadTailWithTotal(out, outTotal, bashOutputBudgetBytes)
	errText, errRaw, errTrunc := truncateHeadTailWithTotal(errStr, errTotal, bashOutputBudgetBytes)
	truncated := outTrunc || errTrunc
	if truncated {
		if spillPath := spillBashStreams(out, outTotal, errStr, errTotal); spillPath != "" {
			hint := "\n[qg] captured output saved to " + spillPath + " (grep or read_file it instead of re-running)"
			if errTrunc {
				errText += hint
			} else {
				outText += hint
			}
			if meta != nil {
				meta["spill_path"] = spillPath
			}
		}
	}
	if meta != nil {
		emitted := len(outText) + len(errText)
		meta["raw_bytes"] = strconv.Itoa(outRaw + errRaw)
		meta["emitted_bytes"] = strconv.Itoa(emitted)
		meta["estimated_tokens"] = strconv.Itoa(estimatedTokensFromBytes(emitted))
		if truncated {
			meta["truncated"] = "true"
		}
	}
	return outText, errText, truncated
}

func spillBashStreams(stdout string, stdoutTotal int, stderr string, stderrTotal int) string {
	stdout = sectionWithCaptureGap(stdout, stdoutTotal)
	stderr = sectionWithCaptureGap(stderr, stderrTotal)
	var combined strings.Builder
	combined.Grow(len(stdout) + len(stderr) + 64)
	combined.WriteString("### stdout\n")
	combined.WriteString(stdout)
	if !strings.HasSuffix(stdout, "\n") {
		combined.WriteString("\n")
	}
	combined.WriteString("### stderr\n")
	combined.WriteString(stderr)
	return spillTruncatedOutput("bash", combined.String())
}

func sectionWithCaptureGap(text string, total int) string {
	if total <= len(text) || len(text) <= bashCaptureBudgetBytes {
		return text
	}
	head := utf8Prefix(text, bashCaptureBudgetBytes)
	marker := fmt.Sprintf("\n[qg] capture gap: %d bytes omitted from the middle of this stream\n", total-len(text))
	return head + marker + text[len(head):]
}

type boundedBuffer struct {
	head    []byte
	headCap int
	tail    []byte
	tailCap int
	total   int
}

func newBoundedBuffer(headCap, tailCap int) *boundedBuffer {
	return &boundedBuffer{headCap: headCap, tailCap: tailCap}
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	b.total += n
	if len(b.head) < b.headCap {
		take := b.headCap - len(b.head)
		if take > len(p) {
			take = len(p)
		}
		b.head = append(b.head, p[:take]...)
		p = p[take:]
	}
	if len(p) > 0 && b.tailCap > 0 {
		b.tail = append(b.tail, p...)
		if len(b.tail) > 2*b.tailCap {
			b.tail = append(b.tail[:0], b.tail[len(b.tail)-b.tailCap:]...)
		}
	}
	return n, nil
}

func (b *boundedBuffer) retained() string {
	if len(b.tail) > b.tailCap {
		return string(b.head) + string(b.tail[len(b.tail)-b.tailCap:])
	}
	return string(b.head) + string(b.tail)
}

func truncateHeadTailWithTotal(value string, total, maxBytes int) (string, int, bool) {
	if maxBytes <= 0 || total <= maxBytes {
		return value, total, false
	}
	marker := fmt.Sprintf("\n[qg] output truncated: %d bytes omitted from the middle — redirect to a file and read_file a range for the full text\n", total-maxBytes)
	budget := maxBytes - len(marker)
	if budget < 0 {
		budget = 0
	}
	head := budget / 2
	tail := budget - head
	return utf8Prefix(value, head) + marker + utf8Suffix(value, tail), total, true
}

func formatBashOutputWithShellHint(stdout string, stderr string, exitCode int, wrapped bool, meta map[string]string) string {
	shell := detectShellRuntime(runtime.GOOS)
	return formatBashOutputWithShellHintForRuntime(stdout, stderr, exitCode, wrapped, shell, meta)
}

func formatBashOutputWithShellHintForRuntime(stdout string, stderr string, exitCode int, wrapped bool, shell shellRuntime, meta map[string]string) string {
	stdout = normalizeWindowsProcessOutputForGOOS(stdout, shell.GOOS)
	stderr = normalizeWindowsProcessOutputForGOOS(stderr, shell.GOOS)
	output := formatBashOutputForGOOS(stdout, stderr, exitCode, shell.GOOS)
	if issue := detectShellOutputIssueForRuntime(stdout+"\n"+stderr, shell, exitCode, wrapped); issue != nil {
		meta["shell_issue"] = issue.Kind
		output = appendShellIssueHint(output, *issue)
	}
	return output
}
