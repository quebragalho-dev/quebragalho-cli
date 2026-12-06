package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
)

const defaultHookTimeout = 30 * time.Second

type DispatchInput struct {
	Event      Event
	ToolName   string
	ToolCallID string
	Payload    any
}

type DispatchOutcome struct {
	Ran       int
	Blocked   bool
	BlockedBy string
	Reason    string
	Messages  []string
}

type commandResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
	Err      error
	TimedOut bool
}

type commandRunner func(ctx context.Context, command string, args []string, stdin []byte, cwd string, env []string) commandResult

type DispatcherOptions struct {
	Config    Config
	Audit     *AuditStore
	Cwd       string
	Env       []string
	Timeout   time.Duration
	Execution *execution.Runner
	now       func() time.Time
	run       commandRunner
}

type Dispatcher struct {
	config  Config
	audit   *AuditStore
	cwd     string
	env     []string
	timeout time.Duration
	now     func() time.Time
	run     commandRunner
}

func NewDispatcher(options DispatcherOptions) *Dispatcher {
	timeout := options.Timeout
	if timeout <= 0 {
		timeout = defaultHookTimeout
	}
	now := options.now
	if now == nil {
		now = time.Now
	}
	run := options.run
	if run == nil {
		if options.Execution != nil {
			run = executionCommandRunner(options.Execution)
		} else {
			run = execCommandRunner
		}
	}
	return &Dispatcher{
		config:  options.Config,
		audit:   options.Audit,
		cwd:     options.Cwd,
		env:     options.Env,
		timeout: timeout,
		now:     now,
		run:     run,
	}
}

func executionCommandRunner(runner *execution.Runner) commandRunner {
	return func(ctx context.Context, command string, args []string, stdin []byte, cwd string, env []string) commandResult {
		result := runner.ExecuteCaptured(ctx, execution.CapturedRequest{
			Request: execution.Request{
				Origin:           execution.OriginHook,
				Mode:             execution.ModeCaptured,
				Command:          execution.Command{Name: command, Args: append([]string(nil), args...), Env: append([]string(nil), env...)},
				WorkingDirectory: cwd,
				WorkspaceRoots:   []string{cwd},
				Approval:         execution.ApprovalContext{PolicyVersion: execution.PolicyVersion},
			},
			Stdin: stdin,
		})
		exitCode := -1
		if result.Outcome.Exit != nil {
			exitCode = result.Outcome.Exit.Code
		}
		stderr := result.Stderr
		if stderr == "" && result.Outcome.Denial != nil {
			stderr = result.Outcome.Denial.Reason
		}
		commandErr := error(nil)
		switch result.Outcome.Kind {
		case execution.OutcomeSandboxSetupFailure, execution.OutcomeExecutableNotFound:
			commandErr = result.Err
		}
		return commandResult{
			ExitCode: exitCode,
			Stdout:   result.Stdout,
			Stderr:   stderr,
			Err:      commandErr,
			TimedOut: result.Outcome.Kind == execution.OutcomeTimedOut,
		}
	}
}

func blocksOn(event Event) bool {
	return event == EventBeforeTool
}

func (dispatcher *Dispatcher) Dispatch(ctx context.Context, input DispatchInput) DispatchOutcome {
	outcome := DispatchOutcome{}
	if dispatcher == nil {
		return outcome
	}
	selected := Select(dispatcher.config, SelectInput{Event: input.Event, ToolName: input.ToolName})
	if len(selected) == 0 {
		return outcome
	}

	payload, err := json.Marshal(input.Payload)
	if err != nil {
		payload = nil
	}

	for _, hook := range selected {
		command := Command{Command: hook.Command, Args: hook.Args}
		dispatcher.recordStarted(hook, input, command)

		started := dispatcher.now()
		result := dispatcher.runWithTimeout(ctx, hook, payload)
		durationMs := int(dispatcher.now().Sub(started) / time.Millisecond)
		outcome.Ran++

		status, blocked := classifyResult(input.Event, result)
		dispatcher.recordCompleted(hook, input, status, result, durationMs)

		if message := hookMessage(result); message != "" {
			outcome.Messages = append(outcome.Messages, message)
		}

		if blocked {
			outcome.Blocked = true
			outcome.BlockedBy = hook.ID
			outcome.Reason = blockReason(result)
			return outcome
		}
	}
	return outcome
}

func (dispatcher *Dispatcher) runWithTimeout(ctx context.Context, hook Definition, stdin []byte) commandResult {
	runCtx, cancel := context.WithTimeout(ctx, dispatcher.timeout)
	defer cancel()
	env := providercatalog.WithoutQGCredentials(os.Environ())
	if len(dispatcher.env) > 0 {
		env = append(env, dispatcher.env...)
	}
	result := dispatcher.run(runCtx, hook.Command, hook.Args, stdin, dispatcher.cwd, env)
	if runCtx.Err() != nil {
		result.TimedOut = true
	}
	return result
}

func classifyResult(event Event, result commandResult) (AuditStatus, bool) {
	if result.TimedOut {
		if blocksOn(event) {
			return AuditBlocked, true
		}
		return AuditError, false
	}
	if result.Err != nil {
		if blocksOn(event) {
			return AuditBlocked, true
		}
		return AuditError, false
	}
	if result.ExitCode != 0 {
		if blocksOn(event) {
			return AuditBlocked, true
		}
		return AuditError, false
	}
	return AuditCompleted, false
}

func hookMessage(result commandResult) string {
	if trimmed := strings.TrimSpace(result.Stdout); trimmed != "" {
		return trimmed
	}
	return strings.TrimSpace(result.Stderr)
}

func blockReason(result commandResult) string {
	if result.TimedOut {
		if trimmed := strings.TrimSpace(result.Stderr); trimmed != "" {
			return "hook timed out: " + trimmed
		}
		return "hook timed out before returning a verdict"
	}
	for _, candidate := range []string{result.Stderr, result.Stdout} {
		if trimmed := strings.TrimSpace(candidate); trimmed != "" {
			return trimmed
		}
	}
	return "hook exited non-zero"
}

func (dispatcher *Dispatcher) recordStarted(hook Definition, input DispatchInput, command Command) {
	if dispatcher.audit == nil {
		return
	}
	_, _ = dispatcher.audit.AppendStarted(AppendStartedInput{
		HookID:     hook.ID,
		Event:      input.Event,
		Matcher:    hook.Matcher,
		ToolCallID: input.ToolCallID,
		Commands:   []AuditCommand{command},
	})
}

func (dispatcher *Dispatcher) recordCompleted(hook Definition, input DispatchInput, status AuditStatus, result commandResult, durationMs int) {
	if dispatcher.audit == nil {
		return
	}
	_, _ = dispatcher.audit.AppendCompleted(AppendCompletedInput{
		HookID:     hook.ID,
		Event:      input.Event,
		Matcher:    hook.Matcher,
		ToolCallID: input.ToolCallID,
		Status:     status,
		Results:    []AuditResult{{ExitCode: result.ExitCode, Stdout: result.Stdout, Stderr: result.Stderr}},
		DurationMs: durationMs,
	})
}

func execCommandRunner(ctx context.Context, command string, args []string, stdin []byte, cwd string, env []string) commandResult {
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir = cwd
	cmd.Env = env
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	result := commandResult{Stdout: stdout.String(), Stderr: stderr.String()}
	if err == nil {
		return result
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.ExitCode = exitErr.ExitCode()
		return result
	}
	result.ExitCode = -1
	result.Err = err
	return result
}
