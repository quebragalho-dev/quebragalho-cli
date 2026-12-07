package agenteval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/streamjson"
)

type AgentRunInput struct {
	TaskID        string
	UsageHandler  func(RoundMetrics)
	Prompt        string
	WorkspacePath string
	Model         string
}

type AgentRunResult struct {
	ExitCode        int           `json:"exitCode"`
	Usage           *RoundMetrics `json:"-"`
	StdoutTruncated bool          `json:"stdoutTruncated,omitempty"`
	StderrTruncated bool          `json:"stderrTruncated,omitempty"`
	Incomplete      bool          `json:"incomplete,omitempty"`
	Stdout          string        `json:"stdout,omitempty"`
	Stderr          string        `json:"stderr,omitempty"`
	Error           string        `json:"error,omitempty"`
	Truncated       bool          `json:"truncated,omitempty"`
}

type AgentRunner interface {
	Run(context.Context, AgentRunInput) AgentRunResult
}

type AgentRunnerFunc func(context.Context, AgentRunInput) AgentRunResult

const defaultAgentOutputLimit = 1 << 20

const defaultAgentWaitDelay = 2 * time.Second

type CommandAgentRunner struct {
	Command     []string
	OutputLimit int
}

func (runner CommandAgentRunner) Run(ctx context.Context, input AgentRunInput) AgentRunResult {
	result := AgentRunResult{ExitCode: -1}
	if len(runner.Command) == 0 || strings.TrimSpace(runner.Command[0]) == "" {
		result.Error = "agent command is required"
		return result
	}
	if strings.TrimSpace(input.WorkspacePath) == "" {
		result.Error = "workspace path is required"
		return result
	}
	if ctx == nil {
		ctx = context.Background()
	}
	limit := runner.OutputLimit
	if limit == 0 {
		limit = defaultAgentOutputLimit
	}
	command := expandAgentCommand(runner.Command, input)
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	proc := prepareAgentProcess(cmd)
	cmd.Dir = input.WorkspacePath
	stdoutCap := &capWriter{limit: limit}
	stderr := &capWriter{limit: limit}
	stdout := newUsageStreamWriter(stdoutCap, input.UsageHandler)
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	err := cmd.Start()
	if err == nil {
		proc.afterStart()
		err = cmd.Wait()
		proc.cleanup()
	}
	stdout.Flush()
	result.Stdout = stdoutCap.buf.String()
	result.Stderr = stderr.buf.String()
	result.StdoutTruncated = stdoutCap.truncated
	result.StderrTruncated = stderr.truncated
	result.Truncated = stdoutCap.truncated || stderr.truncated
	usage := stdout.metrics
	result.Usage = &usage
	if err == nil {
		result.ExitCode = 0
		return result
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		result.Error = ctxErr.Error()
		return result
	}
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
		result.ExitCode = 0
		return result
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.ExitCode = exitErr.ExitCode()
		if result.ExitCode == streamjson.IncompleteExitCode {
			result.Incomplete = isQGExec(command) || reportsIncompleteRun(result.Stdout)
		}
		return result
	}
	result.Error = err.Error()
	return result
}

func isQGExec(command []string) bool {
	if len(command) < 2 || command[1] != "exec" {
		return false
	}
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(command[0])), ".exe")
	return name == "qg" || name == "quebragalho"
}

func reportsIncompleteRun(stdout string) bool {
	incomplete := false
	for line := range strings.Lines(stdout) {
		var event struct {
			Type     streamjson.EventType `json:"type"`
			Status   string               `json:"status"`
			ExitCode int                  `json:"exitCode"`
		}
		if json.Unmarshal([]byte(line), &event) == nil && event.Type == streamjson.EventRunEnd {
			incomplete = event.Status == "incomplete" && event.ExitCode == streamjson.IncompleteExitCode
		}
	}
	return incomplete
}

func expandAgentCommand(command []string, input AgentRunInput) []string {
	replacer := strings.NewReplacer(
		"{prompt}", input.Prompt,
		"{workspace}", input.WorkspacePath,
		"{task_id}", input.TaskID,
		"{model}", input.Model,
	)
	expanded := make([]string, len(command))
	for i, arg := range command {
		expanded[i] = replacer.Replace(arg)
	}
	return expanded
}

type usageStreamWriter struct {
	dest       *capWriter
	pending    []byte
	discarding bool
	metrics    RoundMetrics
	onUsage    func(RoundMetrics)
}

func newUsageStreamWriter(dest *capWriter, onUsage func(RoundMetrics)) *usageStreamWriter {
	return &usageStreamWriter{dest: dest, onUsage: onUsage}
}

func (writer *usageStreamWriter) Write(data []byte) (int, error) {
	original := data
	for len(data) > 0 {
		if writer.discarding {
			index := bytes.IndexByte(data, '\n')
			if index < 0 {
				data = nil
				break
			}
			writer.discarding = false
			writer.pending = nil
			data = data[index+1:]
			continue
		}
		index := bytes.IndexByte(data, '\n')
		if index < 0 {
			if len(writer.pending)+len(data) > defaultAgentOutputLimit {
				writer.pending = nil
				writer.discarding = true
				writer.metrics.MetricsLost = true
				if writer.onUsage != nil {
					writer.onUsage(writer.metrics)
				}
			} else {
				writer.pending = append(writer.pending, data...)
			}
			break
		}
		if len(writer.pending)+index+1 <= defaultAgentOutputLimit {
			writer.pending = append(writer.pending, data[:index+1]...)
			if writer.metrics.addUsageLine(string(writer.pending)) && writer.onUsage != nil {
				writer.onUsage(writer.metrics)
			}
		} else {
			writer.metrics.MetricsLost = true
			if writer.onUsage != nil {
				writer.onUsage(writer.metrics)
			}
		}
		writer.pending = nil
		data = data[index+1:]
	}
	return writer.dest.Write(original)
}
func (writer *usageStreamWriter) Flush() {
	if len(writer.pending) == 0 {
		return
	}
	line := string(writer.pending)
	writer.pending = nil
	if writer.metrics.addUsageLine(line) && writer.onUsage != nil {
		writer.onUsage(writer.metrics)
	}
}

type capWriter struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (w *capWriter) Write(p []byte) (int, error) {
	if w.limit <= 0 {
		return w.buf.Write(p)
	}
	remaining := w.limit - w.buf.Len()
	if remaining <= 0 {
		w.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		if _, err := w.buf.Write(p[:remaining]); err != nil {
			return 0, err
		}
		w.truncated = true
		return len(p), nil
	}
	return w.buf.Write(p)
}
