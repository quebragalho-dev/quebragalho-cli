package daemon

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/background"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
)

var reentrancyMarkers = []string{sandbox.EnvSandboxed, sandbox.EnvSandboxBackend}

func scrubWorkerEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		drop := false
		for _, marker := range reentrancyMarkers {
			if strings.HasPrefix(kv, marker+"=") {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, kv)
		}
	}
	return out
}

type execWorker struct {
	cmd    *exec.Cmd
	stdout io.ReadCloser
	lines  Lines
	pid    int
}

func (w *execWorker) Stdout() Lines { return w.lines }
func (w *execWorker) Pid() int      { return w.pid }

func (w *execWorker) Wait() (int, error) {
	err := w.cmd.Wait()
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return -1, err
}

func (w *execWorker) Kill() error {
	if w.cmd.Process == nil {
		return nil
	}
	return background.TerminateProcess(w.cmd.Process.Pid)
}

type readerLines struct {
	r *bufio.Reader
}

func (rl *readerLines) Next() (string, bool, error) {
	line, err := rl.r.ReadString('\n')
	line = strings.TrimRight(line, "\r\n")
	if err != nil {
		if errors.Is(err, io.EOF) {
			if line != "" {
				return line, true, nil
			}
			return "", false, nil
		}
		return "", false, err
	}
	return line, true, nil
}

type ExecLauncherConfig struct {
	Executable string
	BaseArgs   []string
	Env        []string
}

func NewExecLauncher(cfg ExecLauncherConfig) (Launcher, error) {
	exe := cfg.Executable
	if exe == "" {
		resolved, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("daemon: localizar o executável do qg: %w", err)
		}
		exe = resolved
	}
	baseArgs := cfg.BaseArgs
	if baseArgs == nil {
		baseArgs = []string{"exec", "--output-format", "stream-json"}
	}
	baseEnv := cfg.Env
	if baseEnv == nil {
		baseEnv = os.Environ()
	}
	env := scrubWorkerEnv(baseEnv)

	return func(ctx context.Context, spec WorkerSpec) (WorkerHandle, error) {
		args := make([]string, 0, len(baseArgs)+len(spec.Args))
		args = append(args, baseArgs...)
		args = append(args, spec.Args...)

		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Dir = spec.Cwd
		cmd.Env = env
		cmd.Stdin = nil
		background.ConfigureChildProcessGroup(cmd)
		cmd.Cancel = func() error {
			if cmd.Process == nil {
				return nil
			}
			return background.TerminateProcess(cmd.Process.Pid)
		}

		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return nil, fmt.Errorf("daemon: pipe de stdout do worker: %w", err)
		}
		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("daemon: iniciar worker: %w", err)
		}

		return &execWorker{
			cmd:    cmd,
			stdout: stdout,
			lines:  &readerLines{r: bufio.NewReaderSize(stdout, 64*1024)},
			pid:    cmd.Process.Pid,
		}, nil
	}, nil
}
