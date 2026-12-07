package agenteval

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/streamjson"
)

func TestAgentCommandRunnerExpandsPlaceholdersAndUsesWorkspaceDir(t *testing.T) {
	workspace := t.TempDir()
	runner := CommandAgentRunner{Command: helperCommand(
		"record",
		filepath.Join(workspace, "args.txt"),
		"{task_id}",
		"{workspace}",
		"{prompt}",
		"{model}",
	)}

	result := runner.Run(context.Background(), AgentRunInput{
		TaskID:        "task-a",
		WorkspacePath: workspace,
		Prompt:        "fix bug",
		Model:         "gpt-5",
	})

	if result.ExitCode != 0 || result.Error != "" {
		t.Fatalf("Run = %#v", result)
	}
	data, err := os.ReadFile(filepath.Join(workspace, "args.txt"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := []string{"cwd=" + workspace, "task-a", workspace, "fix bug", "gpt-5"}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("recorded args = %#v, want %#v", lines, want)
	}
}

func TestCommandAgentRunnerCapturesStdoutStderrAndExitCode(t *testing.T) {
	workspace := t.TempDir()
	runner := CommandAgentRunner{Command: helperCommand("exit", "7")}

	result := runner.Run(context.Background(), AgentRunInput{WorkspacePath: workspace})

	if result.ExitCode != 7 {
		t.Fatalf("ExitCode = %d, want 7; result=%#v", result.ExitCode, result)
	}
	if result.Error != "" {
		t.Fatalf("Error = %q, want empty for non-zero exit", result.Error)
	}
	if result.Stdout != "agent stdout\n" {
		t.Fatalf("Stdout = %q", result.Stdout)
	}
	if result.Stderr != "agent stderr\n" {
		t.Fatalf("Stderr = %q", result.Stderr)
	}
}

func buildIncompleteQGExecutable(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	sourcePath := filepath.Join(root, "main.go")
	source := "package main\n\nimport \"os\"\n\nfunc main() { os.Exit(" + strconv.Itoa(streamjson.IncompleteExitCode) + ") }\n"
	if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
		t.Fatalf("write helper source: %v", err)
	}
	name := "qg"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	outputPath := filepath.Join(root, name)
	cmd := exec.Command("go", "build", "-o", outputPath, sourcePath)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build helper qg: %v\n%s", err, output)
	}
	return outputPath
}

func TestCommandAgentRunnerTreatsQGExecIncompleteExitAsIncomplete(t *testing.T) {
	qgPath := buildIncompleteQGExecutable(t)
	runner := CommandAgentRunner{Command: []string{qgPath, "exec"}}

	result := runner.Run(context.Background(), AgentRunInput{WorkspacePath: t.TempDir()})

	if result.ExitCode != streamjson.IncompleteExitCode {
		t.Fatalf("ExitCode = %d, want %d; result=%#v", result.ExitCode, streamjson.IncompleteExitCode, result)
	}
	if result.Stdout != "" {
		t.Fatalf("Stdout = %q, want no stream-json completion evidence", result.Stdout)
	}
	if !result.Incomplete {
		t.Fatalf("qg exec exiting %d must be marked incomplete even without stream-json output; result=%#v", streamjson.IncompleteExitCode, result)
	}
}

func TestCommandAgentRunnerTruncatesOversizedOutput(t *testing.T) {
	runner := CommandAgentRunner{
		Command:     helperCommand("spew", "5000"),
		OutputLimit: 1000,
	}

	result := runner.Run(context.Background(), AgentRunInput{WorkspacePath: t.TempDir()})

	if result.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, want 0; result=%#v", result.ExitCode, result)
	}
	if !result.Truncated {
		t.Fatalf("expected Truncated=true; stdout len=%d", len(result.Stdout))
	}
	if len(result.Stdout) != 1000 {
		t.Fatalf("captured stdout len = %d, want 1000", len(result.Stdout))
	}
}

func TestCommandAgentRunnerTimesOutHangingAgent(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	runner := CommandAgentRunner{Command: helperCommand("sleep")}

	start := time.Now()
	result := runner.Run(ctx, AgentRunInput{WorkspacePath: t.TempDir()})

	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("runner did not honor timeout; elapsed=%s", elapsed)
	}
	if result.ExitCode != -1 {
		t.Fatalf("ExitCode = %d, want -1; result=%#v", result.ExitCode, result)
	}
	if result.Error == "" {
		t.Fatalf("expected a timeout error; result=%#v", result)
	}
}

func TestExpandAgentCommandDoesNotReexpandInjectedPlaceholders(t *testing.T) {
	got := expandAgentCommand(
		[]string{"agent", "{prompt}", "{task_id}"},
		AgentRunInput{Prompt: "edit {workspace} now", WorkspacePath: "/ws", TaskID: "t1"},
	)

	want := []string{"agent", "edit {workspace} now", "t1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expandAgentCommand = %#v, want %#v", got, want)
	}
}

func TestCommandAgentRunnerEmptyCommandReturnsError(t *testing.T) {
	tests := []struct {
		name    string
		command []string
	}{
		{name: "nil", command: nil},
		{name: "empty executable", command: []string{""}},
		{name: "blank executable", command: []string{"  "}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := (CommandAgentRunner{Command: tt.command}).Run(context.Background(), AgentRunInput{})

			if result.ExitCode != -1 {
				t.Fatalf("ExitCode = %d, want -1", result.ExitCode)
			}
			if result.Error != "agent command is required" {
				t.Fatalf("Error = %q", result.Error)
			}
		})
	}
}

func TestCommandAgentRunnerRequiresWorkspacePath(t *testing.T) {
	result := (CommandAgentRunner{Command: helperCommand("record", filepath.Join(t.TempDir(), "out.txt"))}).
		Run(context.Background(), AgentRunInput{})

	if result.ExitCode != -1 {
		t.Fatalf("ExitCode = %d, want -1", result.ExitCode)
	}
	if result.Error != "workspace path is required" {
		t.Fatalf("Error = %q", result.Error)
	}
}

func TestCommandAgentRunnerReportsContextErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result := (CommandAgentRunner{Command: helperCommand("record", filepath.Join(t.TempDir(), "out.txt"))}).
		Run(ctx, AgentRunInput{WorkspacePath: t.TempDir()})

	if result.ExitCode != -1 {
		t.Fatalf("ExitCode = %d, want -1", result.ExitCode)
	}
	if result.Error == "" {
		t.Fatalf("Error is empty; result=%#v", result)
	}
}

func TestCommandAgentRunnerReportsSpawnErrors(t *testing.T) {
	result := (CommandAgentRunner{Command: []string{filepath.Join(t.TempDir(), "missing-agent")}}).
		Run(context.Background(), AgentRunInput{WorkspacePath: t.TempDir()})

	if result.ExitCode != -1 {
		t.Fatalf("ExitCode = %d, want -1", result.ExitCode)
	}
	if result.Error == "" {
		t.Fatalf("Error is empty; result=%#v", result)
	}
}

func TestAgentRunnerFuncRunCallsFunction(t *testing.T) {
	called := false
	runner := AgentRunnerFunc(func(_ context.Context, input AgentRunInput) AgentRunResult {
		called = true
		if input.TaskID != "task-a" {
			t.Fatalf("TaskID = %q", input.TaskID)
		}
		return AgentRunResult{ExitCode: 3, Stdout: "ok"}
	})

	result := runner.Run(context.Background(), AgentRunInput{TaskID: "task-a"})

	if !called {
		t.Fatal("function was not called")
	}
	if result.ExitCode != 3 || result.Stdout != "ok" {
		t.Fatalf("Run = %#v", result)
	}
}

func TestCommandAgentRunnerKillsProcessTreeOnCancel(t *testing.T) {
	workspace := t.TempDir()
	readyFile := filepath.Join(t.TempDir(), "ready")
	markerFile := filepath.Join(t.TempDir(), "marker")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runner := CommandAgentRunner{Command: helperCommand("spawn-grandchild", readyFile, markerFile)}
	resultCh := make(chan AgentRunResult, 1)
	go func() {
		resultCh <- runner.Run(ctx, AgentRunInput{WorkspacePath: workspace})
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(readyFile); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("grandchild did not become ready")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	cancelAt := time.Now()
	var result AgentRunResult
	select {
	case result = <-resultCh:
	case <-time.After(5 * time.Second):
		t.Fatal("runner did not return after cancellation")
	}

	if elapsed := time.Since(cancelAt); elapsed >= 1500*time.Millisecond {
		t.Fatalf("cancellation took %v", elapsed)
	}
	if result.ExitCode != -1 {
		t.Fatalf("ExitCode = %d, want -1; result=%#v", result.ExitCode, result)
	}
	if result.Error == "" {
		t.Fatalf("expected cancellation error; result=%#v", result)
	}
	for time.Since(cancelAt) < 500*time.Millisecond {
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(markerFile); !os.IsNotExist(err) {
		t.Fatalf("grandchild survived process-tree kill, stat err=%v", err)
	}
}

func TestUsageStreamWriterCallsOnUsageOnlyForUsageOrLoss(t *testing.T) {
	callbacks := 0
	writer := newUsageStreamWriter(&capWriter{limit: defaultAgentOutputLimit}, func(RoundMetrics) {
		callbacks++
	})

	_, _ = writer.Write([]byte("plain text\n"))
	_, _ = writer.Write([]byte("{\"type\":\"tool_call\",\"args\":{\"type\":\"usage\"}}\n"))
	_, _ = writer.Write([]byte("{\"schemaVersion\":2,\"type\":\"usage\",\"promptTokens\":10,\"costBrl\":2}\n"))
	_, _ = writer.Write([]byte(strings.Repeat("x", defaultAgentOutputLimit+10)))

	if callbacks != 2 {
		t.Fatalf("callbacks = %d, want 2", callbacks)
	}
	if !writer.metrics.MetricsLost {
		t.Fatal("oversized line did not mark metrics as lost")
	}
}

func TestCommandAgentRunnerHelperProcess(t *testing.T) {
	args := os.Args
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	if len(args) == 0 {
		return
	}
	if len(args) < 2 {
		os.Exit(2)
	}
	switch args[1] {
	case "record":
		if len(args) < 3 {
			os.Exit(2)
		}
		cwd, err := os.Getwd()
		if err != nil {
			os.Exit(2)
		}
		lines := append([]string{"cwd=" + cwd}, args[3:]...)
		if err := os.WriteFile(args[2], []byte(strings.Join(lines, "\n")), 0o600); err != nil {
			os.Exit(2)
		}
	case "exit":
		if _, err := os.Stdout.WriteString("agent stdout\n"); err != nil {
			os.Exit(2)
		}
		if _, err := os.Stderr.WriteString("agent stderr\n"); err != nil {
			os.Exit(2)
		}
		os.Exit(7)
	case "spew":
		if len(args) < 3 {
			os.Exit(2)
		}
		count, err := strconv.Atoi(args[2])
		if err != nil {
			os.Exit(2)
		}
		if _, err := os.Stdout.Write([]byte(strings.Repeat("a", count))); err != nil {
			os.Exit(2)
		}
	case "incomplete":
		if err := os.WriteFile(filepath.Join("docs", "STREAM_JSON_PROTOCOL.md"), []byte("updated"), 0o600); err != nil {
			os.Exit(2)
		}
		_, _ = os.Stdout.WriteString("{\"schemaVersion\":2,\"type\":\"run_end\",\"runId\":\"test\",\"status\":\"incomplete\",\"exitCode\":4}\n")
		os.Exit(streamjson.IncompleteExitCode)
	case "noop":
	case "hidden-agent":
		data, err := os.ReadFile("target.txt")
		if err != nil || string(data) != "public" {
			os.Exit(2)
		}
		if _, err := os.Stat("hidden-only.txt"); !os.IsNotExist(err) {
			os.Exit(2)
		}
		if err := os.WriteFile("target.txt", []byte("agent"), 0o600); err != nil {
			os.Exit(2)
		}
		if err := os.WriteFile("agent-visible.txt", []byte("seen"), 0o600); err != nil {
			os.Exit(2)
		}
	case "repeat-agent":
		data, err := os.ReadFile("target.txt")
		if err != nil || string(data) != "base" {
			os.Exit(2)
		}
		if err := os.WriteFile("target.txt", []byte("changed"), 0o600); err != nil {
			os.Exit(2)
		}
	case "usage-agent":
		_, _ = os.Stdout.WriteString("{\"schemaVersion\":2,\"type\":\"usage\",\"promptTokens\":100,\"completionTokens\":20,\"cachedInputTokens\":30,\"cacheWriteTokens\":10,\"costBrl\":1.5}\n")
		_, _ = os.Stdout.WriteString("{\"schemaVersion\":2,\"type\":\"usage\",\"promptTokens\":50,\"completionTokens\":5,\"cachedInputTokens\":5,\"cacheWriteTokens\":2,\"costBrl\":0.5,\"costUsd\":0.25}\n")
	case "cost-agent":
		_, _ = os.Stdout.WriteString("{\"schemaVersion\":2,\"type\":\"usage\",\"promptTokens\":10,\"completionTokens\":2,\"costBrl\":30}\n")
	case "usage-nocost-agent":
		_, _ = os.Stdout.WriteString("{\"schemaVersion\":2,\"type\":\"usage\",\"promptTokens\":10}\n")
	case "usage-usd-agent":
		_, _ = os.Stdout.WriteString("{\"schemaVersion\":2,\"type\":\"usage\",\"promptTokens\":10,\"costUsd\":1}\n")
	case "big-usage-agent":
		_, _ = os.Stdout.WriteString(strings.Repeat("x", 1<<20+10))
		_, _ = os.Stdout.WriteString("\n{\"schemaVersion\":2,\"type\":\"usage\",\"promptTokens\":10,\"costBrl\":2}\n")
	case "live-cost-agent":
		_, _ = os.Stdout.WriteString("{\"schemaVersion\":2,\"type\":\"usage\",\"promptTokens\":10,\"costBrl\":65}\n")
		time.Sleep(3 * time.Second)
	case "spawn-grandchild":
		if len(args) < 4 {
			os.Exit(2)
		}
		cmd := exec.Command(os.Args[0], "-test.run=TestCommandAgentRunnerHelperProcess", "--", "grandchild-worker", args[2], args[3])
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			os.Exit(2)
		}
		time.Sleep(30 * time.Second)
	case "grandchild-worker":
		if len(args) < 4 {
			os.Exit(2)
		}
		if err := os.WriteFile(args[2]+".tmp", []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
			os.Exit(2)
		}
		if err := os.Rename(args[2]+".tmp", args[2]); err != nil {
			os.Exit(2)
		}
		time.Sleep(350 * time.Millisecond)
		if err := os.WriteFile(args[3], []byte("alive"), 0o600); err != nil {
			os.Exit(2)
		}
		time.Sleep(5 * time.Second)
	case "many-lines-usage-agent":
		var output strings.Builder
		for range 15000 {
			output.WriteString(strings.Repeat("x", 80) + "\n")
		}
		output.WriteString("{\"schemaVersion\":2,\"type\":\"usage\",\"promptTokens\":10,\"costBrl\":2}\n")
		_, _ = os.Stdout.WriteString(output.String())
	case "live-cost-round2-agent":
		if len(args) < 3 {
			os.Exit(2)
		}
		if _, err := os.Stat(args[2]); os.IsNotExist(err) {
			if err := os.WriteFile(args[2], []byte("seen"), 0o600); err != nil {
				os.Exit(2)
			}
			_, _ = os.Stdout.WriteString("{\"schemaVersion\":2,\"type\":\"usage\",\"promptTokens\":10,\"costBrl\":40}\n")
		} else {
			_, _ = os.Stdout.WriteString("{\"schemaVersion\":2,\"type\":\"usage\",\"promptTokens\":10,\"costBrl\":25}\n")
			time.Sleep(5 * time.Second)
		}
	case "live-nocost-agent":
		_, _ = os.Stdout.WriteString("{\"schemaVersion\":2,\"type\":\"usage\",\"promptTokens\":10}\n")
		time.Sleep(5 * time.Second)
	case "live-oversized-line-agent":
		_, _ = os.Stdout.WriteString(strings.Repeat("x", 1<<20+10))
		time.Sleep(5 * time.Second)
	case "live-cost-sliced-tail-agent":
		_, _ = os.Stdout.WriteString("{\"schemaVersion\":2,\"type\":\"usage\",\"promptTokens\":10,\"costBrl\":65}\n{\"type\":\"usage\",\"costBrl\":1")
		time.Sleep(5 * time.Second)
	case "p4-orphan-agent":
		if len(args) < 4 {
			os.Exit(2)
		}
		cmd := exec.Command(os.Args[0], "-test.run=TestCommandAgentRunnerHelperProcess", "--", "p4-grandchild", args[2], args[3])
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			os.Exit(2)
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			if _, err := os.Stat(args[2]); err == nil {
				break
			}
			if time.Now().After(deadline) {
				os.Exit(2)
			}
			time.Sleep(5 * time.Millisecond)
		}
		_, _ = os.Stdout.WriteString("{\"schemaVersion\":2,\"type\":\"usage\",\"promptTokens\":10,\"costBrl\":1}\n")
	case "p4-grandchild":
		if len(args) < 4 {
			os.Exit(2)
		}
		if err := os.WriteFile(args[2]+".tmp", []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
			os.Exit(2)
		}
		if err := os.Rename(args[2]+".tmp", args[2]); err != nil {
			os.Exit(2)
		}
		time.Sleep(3600 * time.Millisecond)
		if err := os.WriteFile(args[3], []byte("alive"), 0o600); err != nil {
			os.Exit(2)
		}
		time.Sleep(5 * time.Second)
	case "sleep":
		time.Sleep(30 * time.Second)
	default:
		os.Exit(2)
	}
	os.Exit(0)
}

func helperCommand(args ...string) []string {
	command := []string{
		os.Args[0],
		"-test.run=TestCommandAgentRunnerHelperProcess",
		"--",
	}
	command = append(command, args...)
	return command
}
