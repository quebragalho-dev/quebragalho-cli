package agenteval

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/streamjson"
)

func TestHarnessRunsSelectedTaskFromFixtureAndScoresResult(t *testing.T) {
	suitePath := filepath.Join("testdata", "sample_suite.json")
	suite, err := LoadSuite(suitePath)
	if err != nil {
		t.Fatal(err)
	}
	harness := Harness{
		Materializer: Materializer{},
		Agent: AgentRunnerFunc(func(_ context.Context, input AgentRunInput) AgentRunResult {
			if input.TaskID != "document-stream-json-verify-events" {
				t.Fatalf("agent TaskID = %q", input.TaskID)
			}
			if !strings.Contains(input.Prompt, "stream-json protocol docs") {
				t.Fatalf("agent Prompt = %q", input.Prompt)
			}
			target := filepath.Join(input.WorkspacePath, "docs", "STREAM_JSON_PROTOCOL.md")
			if err := os.WriteFile(target, []byte("updated"), 0o644); err != nil {
				return AgentRunResult{ExitCode: -1, Error: err.Error()}
			}
			return AgentRunResult{ExitCode: 0}
		}),
		Runner: Runner{
			RunCommand: func(_ context.Context, _ string, command Command) CommandResult {
				return CommandResult{ID: command.ID, ExitCode: 0}
			},
		},
	}

	report := harness.Run(context.Background(), suitePath, suite, BenchmarkInput{
		TaskID:   "document-stream-json-verify-events",
		WorkRoot: t.TempDir(),
	})

	if !report.OK {
		t.Fatalf("OK = false; report=%#v", report)
	}
	if report.Contract != ReportContractVersion {
		t.Fatalf("Contract = %q", report.Contract)
	}
	if report.SuiteID != suite.ID {
		t.Fatalf("SuiteID = %q", report.SuiteID)
	}
	if report.Summary != (BenchmarkSummary{TotalTasks: 1, PassedTasks: 1, HitRate: 1}) {
		t.Fatalf("Summary = %#v", report.Summary)
	}
	if len(report.Tasks) != 1 {
		t.Fatalf("Tasks len = %d", len(report.Tasks))
	}
	taskReport := report.Tasks[0]
	if taskReport.TaskID != "document-stream-json-verify-events" {
		t.Fatalf("TaskID = %q", taskReport.TaskID)
	}
	if taskReport.WorkspacePath == "" || taskReport.FixturePath == "" {
		t.Fatalf("workspace fields were not populated: %#v", taskReport)
	}
	if taskReport.Agent.ExitCode != 0 || taskReport.Agent.Error != "" {
		t.Fatalf("Agent = %#v", taskReport.Agent)
	}
	if taskReport.Report.Status != StatusPass || !taskReport.Report.OK {
		t.Fatalf("Report = %#v", taskReport.Report)
	}
}

func TestHarnessRunsAllTasksWhenTaskIDIsEmpty(t *testing.T) {
	suite := Suite{
		ID:   "suite-a",
		Name: "Suite A",
		Tasks: []Task{
			{
				ID:                   "task-a",
				Name:                 "Task A",
				Prompt:               "change a",
				WorkspaceFixture:     "fixtures/qg-mini",
				ExpectedChangedFiles: []string{"docs/STREAM_JSON_PROTOCOL.md"},
				VerificationCommands: []Command{{ID: "verify-a", Name: "Verify A", Command: []string{"go", "test", "./..."}}},
			},
			{
				ID:                   "task-b",
				Name:                 "Task B",
				Prompt:               "change b",
				WorkspaceFixture:     "fixtures/qg-mini",
				ExpectedChangedFiles: []string{"docs/NPM_WRAPPER_SMOKE.md"},
				VerificationCommands: []Command{{ID: "verify-b", Name: "Verify B", Command: []string{"go", "test", "./..."}}},
			},
		},
	}
	calls := []string{}
	harness := Harness{
		Materializer: Materializer{},
		Agent: AgentRunnerFunc(func(_ context.Context, input AgentRunInput) AgentRunResult {
			calls = append(calls, input.TaskID)
			var target string
			switch input.TaskID {
			case "task-a":
				target = filepath.Join(input.WorkspacePath, "docs", "STREAM_JSON_PROTOCOL.md")
			case "task-b":
				target = filepath.Join(input.WorkspacePath, "docs", "NPM_WRAPPER_SMOKE.md")
			default:
				t.Fatalf("unexpected task %q", input.TaskID)
			}
			if err := os.WriteFile(target, []byte(input.TaskID), 0o644); err != nil {
				return AgentRunResult{ExitCode: -1, Error: err.Error()}
			}
			return AgentRunResult{ExitCode: 0}
		}),
		Runner: Runner{
			RunCommand: func(_ context.Context, _ string, command Command) CommandResult {
				return CommandResult{ID: command.ID, ExitCode: 0}
			},
		},
	}

	report := harness.Run(context.Background(), filepath.Join("testdata", "sample_suite.json"), suite, BenchmarkInput{
		WorkRoot: t.TempDir(),
	})

	if !report.OK {
		t.Fatalf("OK = false; report=%#v", report)
	}
	if report.Summary != (BenchmarkSummary{TotalTasks: 2, PassedTasks: 2, HitRate: 1}) {
		t.Fatalf("Summary = %#v", report.Summary)
	}
	if strings.Join(calls, ",") != "task-a,task-b" {
		t.Fatalf("agent calls = %#v", calls)
	}
}

func TestHarnessRunsEachSelectedTaskForEachModel(t *testing.T) {
	suite := Suite{
		ID:   "suite-a",
		Name: "Suite A",
		Tasks: []Task{{
			ID:                   "task-a",
			Name:                 "Task A",
			Prompt:               "change a",
			WorkspaceFixture:     "fixtures/qg-mini",
			ExpectedChangedFiles: []string{"docs/STREAM_JSON_PROTOCOL.md"},
			VerificationCommands: []Command{{ID: "verify-a", Name: "Verify A", Command: []string{"go", "test", "./..."}}},
		}},
	}
	calls := []string{}
	harness := Harness{
		Materializer: Materializer{},
		Agent: AgentRunnerFunc(func(_ context.Context, input AgentRunInput) AgentRunResult {
			calls = append(calls, input.Model)
			if input.Model == "" {
				t.Fatal("agent model was empty")
			}
			target := filepath.Join(input.WorkspacePath, "docs", "STREAM_JSON_PROTOCOL.md")
			if err := os.WriteFile(target, []byte(input.Model), 0o644); err != nil {
				return AgentRunResult{ExitCode: -1, Error: err.Error()}
			}
			return AgentRunResult{ExitCode: 0}
		}),
		Runner: Runner{
			RunCommand: func(_ context.Context, _ string, command Command) CommandResult {
				return CommandResult{ID: command.ID, ExitCode: 0}
			},
		},
	}

	report := harness.Run(context.Background(), filepath.Join("testdata", "sample_suite.json"), suite, BenchmarkInput{
		WorkRoot: t.TempDir(),
		Models:   []string{"model-a", "model-b"},
	})

	if !report.OK {
		t.Fatalf("OK = false; report=%#v", report)
	}
	if report.Summary != (BenchmarkSummary{TotalTasks: 2, PassedTasks: 2, HitRate: 1}) {
		t.Fatalf("Summary = %#v", report.Summary)
	}
	if strings.Join(calls, ",") != "model-a,model-b" {
		t.Fatalf("agent model calls = %#v", calls)
	}
	if report.Tasks[0].Model != "model-a" || report.Tasks[1].Model != "model-b" {
		t.Fatalf("task report models = %#v, %#v", report.Tasks[0].Model, report.Tasks[1].Model)
	}
}

func TestHarnessScoresTraceAndContextChecks(t *testing.T) {
	suite := Suite{
		ID:   "suite-a",
		Name: "Suite A",
		Tasks: []Task{{
			ID:                   "task-a",
			Name:                 "Task A",
			Prompt:               "change a",
			WorkspaceFixture:     "fixtures/qg-mini",
			ExpectedChangedFiles: []string{"docs/STREAM_JSON_PROTOCOL.md"},
			RequiredTraceEvents:  []string{"tool:apply_patch", "tool:read_file"},
			ContextChecks: ContextChecks{
				RequiredFiles:  []string{"docs/STREAM_JSON_PROTOCOL.md"},
				ForbiddenFiles: []string{"tmp/leak.txt"},
			},
			VerificationCommands: []Command{{ID: "verify-a", Name: "Verify A", Command: []string{"go", "test", "./..."}}},
		}},
	}
	harness := Harness{
		Materializer: Materializer{},
		Agent: AgentRunnerFunc(func(_ context.Context, input AgentRunInput) AgentRunResult {
			target := filepath.Join(input.WorkspacePath, "docs", "STREAM_JSON_PROTOCOL.md")
			if err := os.WriteFile(target, []byte("updated"), 0o644); err != nil {
				return AgentRunResult{ExitCode: -1, Error: err.Error()}
			}
			return AgentRunResult{ExitCode: 0, Stdout: "{\"type\":\"tool\",\"name\":\"read_file\"}\n"}
		}),
		Runner: Runner{
			RunCommand: func(_ context.Context, _ string, command Command) CommandResult {
				return CommandResult{ID: command.ID, ExitCode: 0}
			},
		},
	}

	report := harness.Run(context.Background(), filepath.Join("testdata", "sample_suite.json"), suite, BenchmarkInput{
		WorkRoot: t.TempDir(),
	})

	if report.OK || report.Summary.FailedTasks != 1 {
		t.Fatalf("expected trace failure, got %#v", report)
	}
	trace := findResultByID(t, report.Tasks[0].Report.Results, "trace_events")
	if trace.Status != StatusFail || !reflect.DeepEqual(trace.MissingEvents, []string{"tool:apply_patch"}) {
		t.Fatalf("trace result = %#v", trace)
	}
	context := findResultByID(t, report.Tasks[0].Report.Results, "context_checks")
	if context.Status != StatusPass {
		t.Fatalf("context result = %#v", context)
	}
}

func TestHarnessBlocksSelectedTasksWhenAgentIsNil(t *testing.T) {
	suitePath := filepath.Join("testdata", "sample_suite.json")
	suite, err := LoadSuite(suitePath)
	if err != nil {
		t.Fatal(err)
	}
	harness := Harness{Materializer: Materializer{}, Runner: Runner{}}

	report := harness.Run(context.Background(), suitePath, suite, BenchmarkInput{
		TaskID:   "document-stream-json-verify-events",
		WorkRoot: t.TempDir(),
	})

	if report.OK {
		t.Fatalf("OK = true; report=%#v", report)
	}
	if report.Summary != (BenchmarkSummary{TotalTasks: 1, BlockedTasks: 1}) {
		t.Fatalf("Summary = %#v", report.Summary)
	}
	if report.Tasks[0].Agent.Error != "agent command is required" {
		t.Fatalf("Agent.Error = %q", report.Tasks[0].Agent.Error)
	}
	if report.Tasks[0].Agent.ExitCode != -1 {
		t.Fatalf("Agent.ExitCode = %d, want -1", report.Tasks[0].Agent.ExitCode)
	}
	if report.Tasks[0].Report.Status != StatusBlocked {
		t.Fatalf("Report.Status = %q", report.Tasks[0].Report.Status)
	}
}

func TestHarnessBlocksWhenAgentRunFails(t *testing.T) {
	suitePath := filepath.Join("testdata", "sample_suite.json")
	suite, err := LoadSuite(suitePath)
	if err != nil {
		t.Fatal(err)
	}
	harness := Harness{
		Materializer: Materializer{},
		Agent: AgentRunnerFunc(func(context.Context, AgentRunInput) AgentRunResult {
			return AgentRunResult{ExitCode: 2, Stderr: "nope"}
		}),
		Runner: Runner{
			RunCommand: func(context.Context, string, Command) CommandResult {
				t.Fatal("runner should not score after a failed agent run")
				return CommandResult{}
			},
		},
	}

	report := harness.Run(context.Background(), suitePath, suite, BenchmarkInput{
		TaskID:   "document-stream-json-verify-events",
		WorkRoot: t.TempDir(),
	})

	if report.OK {
		t.Fatalf("OK = true; report=%#v", report)
	}
	if report.Summary != (BenchmarkSummary{TotalTasks: 1, BlockedTasks: 1}) {
		t.Fatalf("Summary = %#v", report.Summary)
	}
	if report.Tasks[0].Report.Status != StatusBlocked {
		t.Fatalf("Report.Status = %q", report.Tasks[0].Report.Status)
	}
}

func TestHarnessScoresWorkspaceWhenAgentEndsIncomplete(t *testing.T) {
	suitePath := filepath.Join("testdata", "sample_suite.json")
	suite, err := LoadSuite(suitePath)
	if err != nil {
		t.Fatal(err)
	}
	harness := Harness{
		Agent: CommandAgentRunner{Command: helperCommand("incomplete")},
		Runner: Runner{RunCommand: func(_ context.Context, _ string, command Command) CommandResult {
			return CommandResult{ID: command.ID, ExitCode: 0}
		}},
	}
	report := harness.Run(t.Context(), suitePath, suite, BenchmarkInput{
		TaskID: "document-stream-json-verify-events", WorkRoot: t.TempDir(),
	})
	task := report.Tasks[0]
	if !task.Agent.Incomplete || task.Agent.ExitCode != streamjson.IncompleteExitCode || task.Report.Status != StatusPass || !report.OK {
		t.Fatalf("expected an incomplete agent and passing workspace, got %#v", task)
	}
}

func TestHarnessReportsErrorForUnknownTaskID(t *testing.T) {
	suitePath := filepath.Join("testdata", "sample_suite.json")
	suite, err := LoadSuite(suitePath)
	if err != nil {
		t.Fatal(err)
	}
	harness := Harness{
		Materializer: Materializer{},
		Agent: AgentRunnerFunc(func(context.Context, AgentRunInput) AgentRunResult {
			t.Fatal("agent should not run for an unknown task id")
			return AgentRunResult{}
		}),
		Runner: Runner{},
	}

	report := harness.Run(context.Background(), suitePath, suite, BenchmarkInput{
		TaskID:   "no-such-task",
		WorkRoot: t.TempDir(),
	})

	if report.OK {
		t.Fatalf("OK = true; report=%#v", report)
	}
	if report.Summary != (BenchmarkSummary{TotalTasks: 1, ErrorTasks: 1}) {
		t.Fatalf("Summary = %#v", report.Summary)
	}
	if len(report.Tasks) != 1 || report.Tasks[0].TaskID != "no-such-task" {
		t.Fatalf("Tasks = %#v", report.Tasks)
	}
	if report.Tasks[0].Report.Status != StatusError {
		t.Fatalf("Report.Status = %q", report.Tasks[0].Report.Status)
	}
	if report.Tasks[0].Agent.ExitCode != -1 || !strings.Contains(report.Tasks[0].Agent.Error, "no-such-task") {
		t.Fatalf("Agent should record non-run selection error, got %#v", report.Tasks[0].Agent)
	}
}

func TestHarnessReportsErrorWhenMaterializationFails(t *testing.T) {
	suite := Suite{
		ID:   "suite-mat",
		Name: "Suite Mat",
		Tasks: []Task{{
			ID:                   "missing-fixture",
			Name:                 "Missing fixture",
			Prompt:               "do work",
			WorkspaceFixture:     "fixtures/does-not-exist",
			ExpectedChangedFiles: []string{"x.txt"},
			VerificationCommands: []Command{{ID: "v", Name: "V", Command: []string{"go", "version"}}},
		}},
	}
	agentCalled := false
	harness := Harness{
		Materializer: Materializer{},
		Agent: AgentRunnerFunc(func(context.Context, AgentRunInput) AgentRunResult {
			agentCalled = true
			return AgentRunResult{ExitCode: 0}
		}),
		Runner: Runner{RunCommand: func(context.Context, string, Command) CommandResult {
			t.Fatal("runner should not score when materialization fails")
			return CommandResult{}
		}},
	}

	report := harness.Run(context.Background(), filepath.Join("testdata", "sample_suite.json"), suite, BenchmarkInput{
		WorkRoot: t.TempDir(),
	})

	if report.OK {
		t.Fatalf("OK = true; report=%#v", report)
	}
	if report.Summary != (BenchmarkSummary{TotalTasks: 1, ErrorTasks: 1}) {
		t.Fatalf("Summary = %#v", report.Summary)
	}
	if report.Tasks[0].Report.Status != StatusError {
		t.Fatalf("Report.Status = %q", report.Tasks[0].Report.Status)
	}
	if !strings.Contains(report.Tasks[0].Report.Error, "materialization failed") {
		t.Fatalf("Report.Error = %q", report.Tasks[0].Report.Error)
	}
	if report.Tasks[0].Agent.ExitCode != -1 || report.Tasks[0].Agent.Error == "" {
		t.Fatalf("Agent should record non-run materialization error, got %#v", report.Tasks[0].Agent)
	}
	if agentCalled {
		t.Fatal("agent should not run when materialization fails")
	}
}

func TestHarnessAppliesPerTaskTimeout(t *testing.T) {
	suitePath := filepath.Join("testdata", "sample_suite.json")
	suite, err := LoadSuite(suitePath)
	if err != nil {
		t.Fatal(err)
	}
	var hadDeadline bool
	harness := Harness{
		Materializer: Materializer{},
		Agent: AgentRunnerFunc(func(ctx context.Context, input AgentRunInput) AgentRunResult {
			_, hadDeadline = ctx.Deadline()
			target := filepath.Join(input.WorkspacePath, "docs", "STREAM_JSON_PROTOCOL.md")
			if err := os.WriteFile(target, []byte("updated"), 0o644); err != nil {
				return AgentRunResult{ExitCode: -1, Error: err.Error()}
			}
			return AgentRunResult{ExitCode: 0}
		}),
		Runner: Runner{
			RunCommand: func(_ context.Context, _ string, command Command) CommandResult {
				return CommandResult{ID: command.ID, ExitCode: 0}
			},
		},
	}

	report := harness.Run(context.Background(), suitePath, suite, BenchmarkInput{
		TaskID:   "document-stream-json-verify-events",
		WorkRoot: t.TempDir(),
		Timeout:  30 * time.Second,
	})

	if !report.OK {
		t.Fatalf("OK = false; report=%#v", report)
	}
	if !hadDeadline {
		t.Fatal("expected agent context to carry a deadline when Timeout is set")
	}
}

func TestHarnessTimeoutCancelsBlockedAgent(t *testing.T) {
	suitePath := filepath.Join("testdata", "sample_suite.json")
	suite, err := LoadSuite(suitePath)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agentReached := false
	hadDeadline := false
	sawCancel := false
	harness := Harness{
		Materializer: Materializer{},
		Agent: AgentRunnerFunc(func(ctx context.Context, _ AgentRunInput) AgentRunResult {
			agentReached = true
			_, hadDeadline = ctx.Deadline()
			cancel()
			<-ctx.Done()
			sawCancel = ctx.Err() != nil
			return AgentRunResult{ExitCode: -1, Error: ctx.Err().Error()}
		}),
		Runner: Runner{RunCommand: func(context.Context, string, Command) CommandResult {
			t.Fatal("runner should not score after a timed-out agent run")
			return CommandResult{}
		}},
	}

	report := harness.Run(runCtx, suitePath, suite, BenchmarkInput{
		TaskID:   "document-stream-json-verify-events",
		WorkRoot: t.TempDir(),
		Timeout:  time.Minute,
	})

	if !agentReached {
		t.Fatal("agent was never reached; the timeout fired before the agent ran")
	}
	if !hadDeadline {
		t.Fatal("agent context did not carry the benchmark timeout deadline")
	}
	if !sawCancel {
		t.Fatal("agent ran but never observed context cancellation")
	}
	if report.OK {
		t.Fatalf("OK = true; expected the timeout to fail the task; report=%#v", report)
	}
	if report.Tasks[0].Report.Status != StatusBlocked {
		t.Fatalf("Report.Status = %q, want blocked after agent timeout", report.Tasks[0].Report.Status)
	}
}

func TestHarnessAppliesHiddenFilesAfterAgentAndOverwrites(t *testing.T) {
	suitePath := writeBenchmarkLayout(t, map[string]string{
		"target.txt": "public",
	}, map[string]string{
		"target.txt":      "hidden",
		"hidden-only.txt": "hidden",
	})
	suite := Suite{
		ID:   "hidden-suite",
		Name: "Hidden suite",
		Tasks: []Task{{
			ID:                     "hidden-task",
			Name:                   "Hidden task",
			Prompt:                 "change the workspace",
			WorkspaceFixture:       "fixtures/source",
			HiddenFiles:            "hidden",
			AllowExtraChangedFiles: true,
			VerificationCommands:   []Command{{ID: "verify", Name: "Verify", Command: []string{"verify"}}},
		}},
	}
	harness := Harness{
		Materializer: Materializer{},
		Agent:        CommandAgentRunner{Command: helperCommand("hidden-agent")},
		Runner: Runner{RunCommand: func(_ context.Context, workspace string, command Command) CommandResult {
			target, targetErr := os.ReadFile(filepath.Join(workspace, "target.txt"))
			hidden, hiddenErr := os.ReadFile(filepath.Join(workspace, "hidden-only.txt"))
			if targetErr != nil || hiddenErr != nil || string(target) != "hidden" || string(hidden) != "hidden" {
				return CommandResult{ID: command.ID, ExitCode: 1, Stderr: "hidden files were not applied over the agent workspace"}
			}
			return CommandResult{ID: command.ID, ExitCode: 0}
		}},
	}

	report := harness.Run(context.Background(), suitePath, suite, BenchmarkInput{WorkRoot: t.TempDir()})

	if !report.OK || report.Tasks[0].Report.Status != StatusPass {
		t.Fatalf("expected hidden-file verification to pass, got %#v", report.Tasks[0])
	}
}

func TestHarnessRepeatUsesIndependentCleanWorkspaces(t *testing.T) {
	suitePath := writeBenchmarkLayout(t, map[string]string{"target.txt": "base"}, nil)
	suite := Suite{
		ID:   "repeat-suite",
		Name: "Repeat suite",
		Tasks: []Task{{
			ID:                     "repeat-task",
			Name:                   "Repeat task",
			Prompt:                 "change the target",
			WorkspaceFixture:       "fixtures/source",
			AllowExtraChangedFiles: true,
			VerificationCommands:   []Command{{ID: "verify", Name: "Verify", Command: []string{"verify"}}},
		}},
	}
	harness := Harness{
		Materializer: Materializer{},
		Agent:        CommandAgentRunner{Command: helperCommand("repeat-agent")},
		Runner: Runner{RunCommand: func(_ context.Context, _ string, command Command) CommandResult {
			return CommandResult{ID: command.ID, ExitCode: 0}
		}},
	}

	report := harness.Run(context.Background(), suitePath, suite, BenchmarkInput{WorkRoot: t.TempDir(), Repeat: 3})

	if !report.OK {
		t.Fatalf("expected repeated benchmark to pass, got %#v", report)
	}
	if len(report.Tasks) != 3 {
		t.Fatalf("round count = %d, want 3", len(report.Tasks))
	}
	paths := map[string]bool{}
	for index, task := range report.Tasks {
		if task.Round != index+1 {
			t.Fatalf("round at index %d = %d", index, task.Round)
		}
		paths[task.WorkspacePath] = true
	}
	if len(paths) != 3 {
		t.Fatalf("workspace paths were not independent: %#v", paths)
	}
	if report.Summary.HitRate != 1 || report.TaskAggregates[0].HitRate != 1 || report.TaskAggregates[0].Rounds != 3 {
		t.Fatalf("unexpected hit-rate aggregation: summary=%#v aggregates=%#v", report.Summary, report.TaskAggregates)
	}
}

func TestHarnessRepeatReportsFractionalHitRatePerTask(t *testing.T) {
	suitePath := writeBenchmarkLayout(t, map[string]string{"target.txt": "base"}, nil)
	suite := Suite{
		ID:   "hit-rate-suite",
		Name: "Hit rate suite",
		Tasks: []Task{{
			ID:                     "hit-rate-task",
			Name:                   "Hit rate task",
			Prompt:                 "try the task",
			WorkspaceFixture:       "fixtures/source",
			AllowExtraChangedFiles: true,
			VerificationCommands:   []Command{{ID: "verify", Name: "Verify", Command: []string{"verify"}}},
		}},
	}
	verificationCalls := 0
	harness := Harness{
		Materializer: Materializer{},
		Agent:        CommandAgentRunner{Command: helperCommand("noop")},
		Runner: Runner{RunCommand: func(_ context.Context, _ string, command Command) CommandResult {
			verificationCalls++
			if verificationCalls == 1 {
				return CommandResult{ID: command.ID, ExitCode: 0}
			}
			return CommandResult{ID: command.ID, ExitCode: 1}
		}},
	}

	report := harness.Run(context.Background(), suitePath, suite, BenchmarkInput{WorkRoot: t.TempDir(), Repeat: 2})

	if report.Summary.TotalTasks != 2 || report.Summary.PassedTasks != 1 || report.Summary.FailedTasks != 1 {
		t.Fatalf("unexpected summary: %#v", report.Summary)
	}
	if report.Summary.HitRate != 0.5 {
		t.Fatalf("summary hit rate = %v, want 0.5", report.Summary.HitRate)
	}
	if len(report.TaskAggregates) != 1 {
		t.Fatalf("task aggregates = %#v", report.TaskAggregates)
	}
	aggregate := report.TaskAggregates[0]
	if aggregate.Rounds != 2 || aggregate.PassedRounds != 1 || aggregate.HitRate != 0.5 {
		t.Fatalf("task aggregate = %#v, want 1/2 hit rate", aggregate)
	}
}

func TestHarnessAggregatesUsageTokensCostsAndWallTime(t *testing.T) {
	suitePath := writeBenchmarkLayout(t, map[string]string{"target.txt": "base"}, nil)
	suite := Suite{
		ID:   "metrics-suite",
		Name: "Metrics suite",
		Tasks: []Task{{
			ID:                     "metrics-task",
			Name:                   "Metrics task",
			Prompt:                 "measure the task",
			WorkspaceFixture:       "fixtures/source",
			AllowExtraChangedFiles: true,
			VerificationCommands:   []Command{{ID: "verify", Name: "Verify", Command: []string{"verify"}}},
		}},
	}
	harness := Harness{
		Materializer: Materializer{},
		Agent:        CommandAgentRunner{Command: helperCommand("usage-agent")},
		Runner: Runner{RunCommand: func(_ context.Context, _ string, command Command) CommandResult {
			return CommandResult{ID: command.ID, ExitCode: 0}
		}},
	}

	report := harness.Run(context.Background(), suitePath, suite, BenchmarkInput{WorkRoot: t.TempDir(), Repeat: 2})

	if len(report.Tasks) != 2 || !report.OK {
		t.Fatalf("expected two passing metric rounds, got %#v", report)
	}
	for _, round := range report.Tasks {
		if round.Metrics.WallTimeMs <= 0 {
			t.Fatalf("round wall time was not measured: %#v", round.Metrics)
		}
		if round.Metrics.InputTokens != 150 || round.Metrics.CachedInputTokens != 35 || round.Metrics.CacheWriteTokens != 12 || round.Metrics.OutputTokens != 25 {
			t.Fatalf("round token metrics = %#v", round.Metrics)
		}
		wantRoundCosts := []CostAmount{{Amount: 2, Currency: "BRL"}, {Amount: 0.25, Currency: "USD"}}
		if !reflect.DeepEqual(round.Metrics.Costs, wantRoundCosts) {
			t.Fatalf("round costs = %#v, want %#v", round.Metrics.Costs, wantRoundCosts)
		}
	}
	metrics := report.Metrics
	if metrics.WallTimeMs <= 0 || metrics.WallTimeMsPerRound <= 0 {
		t.Fatalf("aggregate wall time metrics = %#v", metrics)
	}
	if metrics.InputTokens != 300 || metrics.CachedInputTokens != 70 || metrics.CacheWriteTokens != 24 || metrics.OutputTokens != 50 {
		t.Fatalf("aggregate token metrics = %#v", metrics)
	}
	wantCosts := []CostAmount{{Amount: 4, Currency: "BRL"}, {Amount: 0.5, Currency: "USD"}}
	if !reflect.DeepEqual(metrics.Costs, wantCosts) {
		t.Fatalf("aggregate costs = %#v, want %#v", metrics.Costs, wantCosts)
	}
	wantPerRound := []CostAmount{{Amount: 2, Currency: "BRL"}, {Amount: 0.25, Currency: "USD"}}
	if !reflect.DeepEqual(metrics.CostPerRound, wantPerRound) {
		t.Fatalf("cost per round = %#v, want %#v", metrics.CostPerRound, wantPerRound)
	}
	if !reflect.DeepEqual(metrics.CostPerSolvedTask, wantPerRound) {
		t.Fatalf("cost per solved task = %#v, want %#v", metrics.CostPerSolvedTask, wantPerRound)
	}
}

func TestHarnessStopsStartingRoundsAtMaxCost(t *testing.T) {
	tests := []struct {
		name       string
		maxCost    string
		wantRounds int
		wantSpent  float64
	}{
		{name: "exact limit", maxCost: "60BRL", wantRounds: 2, wantSpent: 60},
		{name: "one round already in progress", maxCost: "65BRL", wantRounds: 3, wantSpent: 90},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			suitePath := writeBenchmarkLayout(t, map[string]string{"target.txt": "base"}, nil)
			suite := Suite{
				ID:   "cost-suite",
				Name: "Cost suite",
				Tasks: []Task{{
					ID:                     "cost-task",
					Name:                   "Cost task",
					Prompt:                 "spend budget",
					WorkspaceFixture:       "fixtures/source",
					AllowExtraChangedFiles: true,
					VerificationCommands:   []Command{{ID: "verify", Name: "Verify", Command: []string{"verify"}}},
				}},
			}
			harness := Harness{
				Materializer: Materializer{},
				Agent:        CommandAgentRunner{Command: helperCommand("cost-agent")},
				Runner: Runner{RunCommand: func(_ context.Context, _ string, command Command) CommandResult {
					return CommandResult{ID: command.ID, ExitCode: 0}
				}},
			}
			maxCost, err := ParseCostAmount(tt.maxCost)
			if err != nil {
				t.Fatalf("ParseCostAmount: %v", err)
			}

			report := harness.Run(context.Background(), suitePath, suite, BenchmarkInput{
				WorkRoot: t.TempDir(),
				Repeat:   5,
				MaxCost:  &maxCost,
			})

			if len(report.Tasks) != tt.wantRounds {
				t.Fatalf("rounds = %d, want %d; report=%#v", len(report.Tasks), tt.wantRounds, report)
			}
			if !report.Partial || report.OK {
				t.Fatalf("expected a partial non-OK report, got partial=%v ok=%v", report.Partial, report.OK)
			}
			if !strings.Contains(report.PartialReason, "cost limit reached") || !strings.Contains(report.PartialReason, "BRL") {
				t.Fatalf("partial reason = %q", report.PartialReason)
			}
			costs := report.Metrics.Costs
			if len(costs) != 1 || costs[0].Currency != "BRL" || costs[0].Amount != tt.wantSpent {
				t.Fatalf("spent costs = %#v, want %v BRL", costs, tt.wantSpent)
			}
		})
	}
}

func TestHarnessRepeatRunsRoundFirstAndAggregatesByTaskAndModel(t *testing.T) {
	suitePath := writeBenchmarkLayout(t, map[string]string{"target.txt": "base"}, nil)
	tasks := []Task{}
	for _, id := range []string{"task-a", "task-b"} {
		tasks = append(tasks, Task{ID: id, Name: id, Prompt: "p", WorkspaceFixture: "fixtures/source", AllowExtraChangedFiles: true, VerificationCommands: []Command{{ID: "verify", Name: "Verify", Command: []string{"verify"}}}})
	}
	suite := Suite{ID: "s", Name: "S", Tasks: tasks}
	h := Harness{Materializer: Materializer{}, Agent: CommandAgentRunner{Command: helperCommand("usage-agent")}, Runner: Runner{RunCommand: func(_ context.Context, _ string, command Command) CommandResult {
		return CommandResult{ID: command.ID, ExitCode: 0}
	}}}
	report := h.Run(context.Background(), suitePath, suite, BenchmarkInput{WorkRoot: t.TempDir(), Repeat: 2, Models: []string{"m1", "m2"}})
	got := make([]string, 0, len(report.Tasks))
	for _, round := range report.Tasks {
		got = append(got, fmt.Sprintf("%d:%s:%s", round.Round, round.TaskID, round.Model))
	}
	want := []string{"1:task-a:m1", "1:task-a:m2", "1:task-b:m1", "1:task-b:m2", "2:task-a:m1", "2:task-a:m2", "2:task-b:m1", "2:task-b:m2"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order=%v want %v", got, want)
	}
	if len(report.TaskAggregates) != 4 {
		t.Fatalf("aggregates=%#v", report.TaskAggregates)
	}
	for _, aggregate := range report.TaskAggregates {
		if aggregate.Model == "" || len(aggregate.Costs) == 0 || len(aggregate.CostPerSolvedRound) == 0 {
			t.Fatalf("aggregate=%#v", aggregate)
		}
	}
}

func TestHarnessCostGuardRejectsQGExecWithoutStreamJSONBeforeFirstRound(t *testing.T) {
	suitePath := writeBenchmarkLayout(t, map[string]string{"target.txt": "base"}, nil)
	suite := Suite{ID: "s", Name: "S", Tasks: []Task{{ID: "task", Name: "Task", Prompt: "p", WorkspaceFixture: "fixtures/source", AllowExtraChangedFiles: true, VerificationCommands: []Command{{ID: "verify", Name: "Verify", Command: []string{"verify"}}}}}}
	maxCost, _ := ParseCostAmount("65BRL")
	h := Harness{Materializer: Materializer{}, Agent: CommandAgentRunner{Command: []string{"qg", "exec", "{prompt}"}}, Runner: Runner{}}
	report := h.Run(context.Background(), suitePath, suite, BenchmarkInput{WorkRoot: t.TempDir(), MaxCost: &maxCost})
	if len(report.Tasks) != 0 || !report.Partial || !strings.Contains(report.PartialReason, "stream-json") {
		t.Fatalf("tasks=%d partial=%v reason=%q", len(report.Tasks), report.Partial, report.PartialReason)
	}
}

func runCostLimitedQGExecPreflight(t *testing.T, command []string) BenchmarkReport {
	t.Helper()
	suitePath := writeBenchmarkLayout(t, map[string]string{"target.txt": "base"}, nil)
	suite := Suite{ID: "cost-preflight", Name: "Cost preflight", Tasks: []Task{{
		ID: "task", Name: "Task", Prompt: "p", WorkspaceFixture: "fixtures/source", AllowExtraChangedFiles: true,
		VerificationCommands: []Command{{ID: "verify", Name: "Verify", Command: []string{"verify"}}},
	}}}
	maxCost, err := ParseCostAmount("65BRL")
	if err != nil {
		t.Fatal(err)
	}
	h := Harness{Materializer: Materializer{}, Agent: CommandAgentRunner{Command: command}, Runner: Runner{RunCommand: func(_ context.Context, _ string, command Command) CommandResult {
		return CommandResult{ID: command.ID, ExitCode: 0}
	}}}
	return h.Run(context.Background(), suitePath, suite, BenchmarkInput{WorkRoot: t.TempDir(), MaxCost: &maxCost})
}

func TestHarnessCostPreflightQGExec(t *testing.T) {
	qgPath := buildUsageQGExecutable(t)
	tests := []struct {
		name       string
		args       []string
		wantReason string
		accept     bool
	}{
		{name: "missing output format", args: []string{"--enabled-tools", "read_file", "{prompt}"}, wantReason: "stream-json"},
		{name: "last long output format wins and rejects json", args: []string{"--output-format", "stream-json", "--output-format", "json", "--enabled-tools", "read_file", "{prompt}"}, wantReason: "stream-json"},
		{name: "last short output format wins and rejects text", args: []string{"--output-format", "stream-json", "-o", "text", "--enabled-tools", "read_file", "{prompt}"}, wantReason: "stream-json"},
		{name: "last inline output format wins and rejects json", args: []string{"--output-format=stream-json", "--output-format=json", "--enabled-tools", "read_file", "{prompt}"}, wantReason: "stream-json"},
		{name: "output format after double dash is ignored", args: []string{"--enabled-tools", "read_file", "--", "--output-format", "stream-json", "{prompt}"}, wantReason: "stream-json"},
		{name: "last output format stream json accepted", args: []string{"--output-format", "json", "-o", "stream-json", "--enabled-tools", "read_file", "{prompt}"}, accept: true},
		{name: "output format after delimiter does not override stream json", args: []string{"--output-format", "stream-json", "--enabled-tools", "read_file", "--", "-o", "text", "{prompt}"}, accept: true},
		{name: "missing enabled tools", args: []string{"--output-format", "stream-json", "{prompt}"}, wantReason: "--enabled-tools"},
		{name: "empty enabled tools separate", args: []string{"--output-format", "stream-json", "--enabled-tools", "", "{prompt}"}, wantReason: "--enabled-tools"},
		{name: "empty enabled tools inline", args: []string{"--output-format", "stream-json", "--enabled-tools=", "{prompt}"}, wantReason: "--enabled-tools"},
		{name: "enabled tools after double dash", args: []string{"--output-format", "stream-json", "--", "--enabled-tools", "read_file", "{prompt}"}, wantReason: "--enabled-tools"},
		{name: "forbidden task", args: []string{"--output-format", "stream-json", "--enabled-tools", "read_file,Task", "{prompt}"}, wantReason: "Task"},
		{name: "forbidden swarm spawn", args: []string{"--output-format", "stream-json", "--enabled-tools=read_file,swarm_spawn", "{prompt}"}, wantReason: "swarm_spawn"},
		{name: "forbidden swarm handoff", args: []string{"--output-format", "stream-json", "--enabled-tools=read_file,swarm_handoff", "{prompt}"}, wantReason: "swarm_handoff"},
		{name: "forbidden swarm schedule", args: []string{"--output-format", "stream-json", "--enabled-tools=read_file,swarm_schedule", "{prompt}"}, wantReason: "swarm_schedule"},
		{name: "forbidden generate image", args: []string{"--output-format", "stream-json", "--enabled-tools=read_file,generate_image", "{prompt}"}, wantReason: "generate_image"},
		{name: "forbidden generate video", args: []string{"--output-format", "stream-json", "--enabled-tools=read_file,generate_video", "{prompt}"}, wantReason: "generate_video"},
		{name: "forbidden task after unicode nbsp", args: []string{"--output-format", "stream-json", "--enabled-tools", "read_file,\u00a0Task", "{prompt}"}, wantReason: "Task"},
		{name: "forbidden task after form feed", args: []string{"--output-format", "stream-json", "--enabled-tools", "read_file,\fTask", "{prompt}"}, wantReason: "Task"},
		{name: "forbidden generate image after vertical tab", args: []string{"--output-format", "stream-json", "--enabled-tools", "read_file,\vgenerate_image", "{prompt}"}, wantReason: "generate_image"},
		{name: "last enabled tools wins and rejects forbidden task", args: []string{"--output-format", "stream-json", "--enabled-tools", "read_file", "--enabled-tools", "Task", "{prompt}"}, wantReason: "Task"},
		{name: "last enabled tools wins and accepts clean list", args: []string{"--output-format", "stream-json", "--enabled-tools", "Task", "--enabled-tools", "read_file", "{prompt}"}, accept: true},
		{name: "clean enabled tools accepted", args: []string{"--output-format", "stream-json", "--enabled-tools", "read_file,edit_file,bash", "{prompt}"}, accept: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			command := append([]string{qgPath, "exec"}, tt.args...)
			report := runCostLimitedQGExecPreflight(t, command)
			if tt.accept {
				if len(report.Tasks) != 1 {
					t.Fatalf("tasks = %d, want 1; report=%#v", len(report.Tasks), report)
				}
				if !report.OK || report.Partial {
					t.Fatalf("ok=%v partial=%v reason=%q report=%#v", report.OK, report.Partial, report.PartialReason, report)
				}
				if report.Tasks[0].Agent.ExitCode != 0 || report.Tasks[0].Agent.Error != "" {
					t.Fatalf("agent = %#v", report.Tasks[0].Agent)
				}
				return
			}
			if !report.Partial || report.OK {
				t.Fatalf("partial=%v ok=%v reason=%q", report.Partial, report.OK, report.PartialReason)
			}
			if len(report.Tasks) != 0 {
				t.Fatalf("tasks = %d, want 0", len(report.Tasks))
			}
			if !strings.Contains(report.PartialReason, tt.wantReason) {
				t.Fatalf("partial reason = %q, want substring %q", report.PartialReason, tt.wantReason)
			}
		})
	}
}

func buildUsageQGExecutable(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	sourcePath := filepath.Join(root, "main.go")
	source := "package main\n\nimport \"os\"\n\nfunc main() { _, _ = os.Stdout.WriteString(\"{\\\"schemaVersion\\\":2,\\\"type\\\":\\\"usage\\\",\\\"promptTokens\\\":10,\\\"costBrl\\\":1}\\n\") }\n"
	if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
		t.Fatalf("write fake qg source: %v", err)
	}
	name := "qg"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	outputPath := filepath.Join(root, name)
	cmd := exec.Command("go", "build", "-o", outputPath, sourcePath)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fake qg: %v\n%s", err, output)
	}
	return outputPath
}

func TestHarnessChangedFilesExcludeHiddenOverlayButCatchForbiddenAgentWrites(t *testing.T) {
	tests := []struct {
		name      string
		agentMode string
		wantPass  bool
		wantFiles []string
	}{
		{name: "clean agent hidden forbidden", agentMode: "noop", wantPass: true, wantFiles: []string{}},
		{name: "agent writes forbidden hidden file", agentMode: "hidden-agent", wantPass: false, wantFiles: []string{"agent-visible.txt", "target.txt"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			suitePath := writeBenchmarkLayout(t, map[string]string{"target.txt": "public"}, map[string]string{"target.txt": "hidden"})
			suite := Suite{ID: "s", Name: "S", Tasks: []Task{{
				ID: "task", Name: "Task", Prompt: "p", WorkspaceFixture: "fixtures/source", HiddenFiles: "hidden",
				AllowExtraChangedFiles: true, ForbiddenChangedFiles: []string{"target.txt"},
				VerificationCommands: []Command{{ID: "verify", Name: "Verify", Command: []string{"verify"}}},
			}}}
			h := Harness{Materializer: Materializer{}, Agent: CommandAgentRunner{Command: helperCommand(tt.agentMode)}, Runner: Runner{RunCommand: func(_ context.Context, _ string, command Command) CommandResult {
				return CommandResult{ID: command.ID, ExitCode: 0}
			}}}
			report := h.Run(context.Background(), suitePath, suite, BenchmarkInput{WorkRoot: t.TempDir()})
			gotPass := report.Tasks[0].Report.OK
			if gotPass != tt.wantPass {
				t.Fatalf("pass=%v report=%#v", gotPass, report.Tasks[0].Report)
			}
			if !reflect.DeepEqual(report.Tasks[0].Report.ChangedFiles, tt.wantFiles) {
				t.Fatalf("changed files = %#v, want %#v", report.Tasks[0].Report.ChangedFiles, tt.wantFiles)
			}
		})
	}
}

func TestHarnessCostGuardFailsClosed(t *testing.T) {
	tests := []struct {
		name string
		mode string
		want string
	}{
		{name: "usage without cost", mode: "usage-nocost-agent", want: "without finite non-negative BRL cost"},
		{name: "different currency", mode: "usage-usd-agent", want: "without finite non-negative BRL cost"},
		{name: "zero usage events", mode: "noop", want: "no usage cost in BRL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report := runCostGuardBenchmark(t, tt.mode, "65BRL")
			if !report.Partial || report.OK || !strings.Contains(report.PartialReason, tt.want) {
				t.Fatalf("partial=%v ok=%v reason=%q", report.Partial, report.OK, report.PartialReason)
			}
		})
	}
}

func TestHarnessStreamsUsageBeyondOutputCapAndCancelsAtCostLimit(t *testing.T) {
	report := runCostGuardBenchmark(t, "big-usage-agent", "65BRL")
	if len(report.Tasks) != 1 || !report.Tasks[0].Metrics.MetricsLost {
		t.Fatalf("streamed usage metrics lost = %#v", report.Tasks)
	}
	if !report.Partial || !strings.Contains(report.PartialReason, "truncated or malformed") {
		t.Fatalf("expected fail-closed truncation partial, got %q", report.PartialReason)
	}

	started := time.Now()
	report = runCostGuardBenchmark(t, "live-cost-agent", "65BRL")
	if time.Since(started) > 2*time.Second {
		t.Fatalf("live cost cancellation took %v", time.Since(started))
	}
	if !report.Partial || !strings.Contains(report.PartialReason, "cost limit reached") {
		t.Fatalf("partial=%v reason=%q", report.Partial, report.PartialReason)
	}
}

func TestHarnessAllowsStdoutOverCapWhenStreamingUsageSucceeds(t *testing.T) {
	report := runCostGuardBenchmarkWithCommand(t, helperCommand("many-lines-usage-agent"), "65BRL", 2)
	if len(report.Tasks) != 2 {
		t.Fatalf("tasks = %d, want 2; report=%#v", len(report.Tasks), report)
	}
	if !report.OK {
		t.Fatalf("OK = false; report=%#v", report)
	}
	if report.Partial {
		t.Fatalf("Partial = true, reason=%q", report.PartialReason)
	}
	if !report.Tasks[0].Agent.StdoutTruncated {
		t.Fatalf("StdoutTruncated = false; agent=%#v", report.Tasks[0].Agent)
	}
	if report.Tasks[0].Metrics.MetricsLost {
		t.Fatalf("MetricsLost = true; metrics=%#v", report.Tasks[0].Metrics)
	}
	if got := costAmountForCurrency(report.Metrics.Costs, "BRL"); got != 4 {
		t.Fatalf("BRL cost = %v, want 4", got)
	}

	suitePath := writeBenchmarkLayout(t, map[string]string{"target.txt": "base"}, nil)
	suite := Suite{ID: "cost-guard", Name: "Cost guard", Tasks: []Task{{
		ID: "task", Name: "Task", Prompt: "p", WorkspaceFixture: "fixtures/source", AllowExtraChangedFiles: true,
		VerificationCommands: []Command{{ID: "verify", Name: "Verify", Command: []string{"verify"}}},
	}}}
	maxCost, err := ParseCostAmount("65BRL")
	if err != nil {
		t.Fatal(err)
	}
	h := Harness{Materializer: Materializer{}, Agent: AgentRunnerFunc(func(context.Context, AgentRunInput) AgentRunResult {
		return AgentRunResult{
			ExitCode:        0,
			StdoutTruncated: true,
			Stdout:          "{\"schemaVersion\":2,\"type\":\"usage\",\"promptTokens\":10,\"costBrl\":2}\n",
		}
	}), Runner: Runner{RunCommand: func(_ context.Context, _ string, command Command) CommandResult {
		return CommandResult{ID: command.ID, ExitCode: 0}
	}}}
	fallback := h.Run(context.Background(), suitePath, suite, BenchmarkInput{WorkRoot: t.TempDir(), MaxCost: &maxCost})
	if !fallback.Partial || fallback.OK || !strings.Contains(fallback.PartialReason, "truncated or malformed") {
		t.Fatalf("fallback partial=%v ok=%v reason=%q", fallback.Partial, fallback.OK, fallback.PartialReason)
	}
}

func TestHarnessCancelsLiveInRoundTwoUsingCumulativeSpend(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "state")
	started := time.Now()
	report := runCostGuardBenchmarkWithCommand(t, helperCommand("live-cost-round2-agent", stateFile), "65BRL", 3)
	elapsed := time.Since(started)

	if elapsed >= 3500*time.Millisecond {
		t.Fatalf("live cancellation took %v", elapsed)
	}
	if len(report.Tasks) != 2 {
		t.Fatalf("tasks = %d, want 2; report=%#v", len(report.Tasks), report)
	}
	if !report.Tasks[0].Report.OK || report.Tasks[0].Agent.Error != "" {
		t.Fatalf("round 1 = %#v", report.Tasks[0])
	}
	if report.Tasks[1].Agent.Error == "" {
		t.Fatalf("round 2 agent error is empty: %#v", report.Tasks[1].Agent)
	}
	if !report.Partial || report.OK {
		t.Fatalf("partial=%v ok=%v", report.Partial, report.OK)
	}
	if !strings.Contains(report.PartialReason, "cost limit reached") {
		t.Fatalf("partial reason = %q", report.PartialReason)
	}
	if got := costAmountForCurrency(report.Metrics.Costs, "BRL"); got != 65 {
		t.Fatalf("BRL cost = %v, want 65", got)
	}
}

func TestHarnessCancelsLiveOnMissingCostAndMetricsLostAndPreservesLimitReasonOnSlicedTail(t *testing.T) {
	t.Run("live cancel on missing cost", func(t *testing.T) {
		started := time.Now()
		report := runCostGuardBenchmark(t, "live-nocost-agent", "65BRL")
		if elapsed := time.Since(started); elapsed >= 3500*time.Millisecond {
			t.Fatalf("live cancellation took %v", elapsed)
		}
		if len(report.Tasks) != 1 || report.Tasks[0].Agent.Error == "" {
			t.Fatalf("tasks=%#v", report.Tasks)
		}
		if !report.Partial || report.OK {
			t.Fatalf("partial=%v ok=%v", report.Partial, report.OK)
		}
		if !strings.Contains(report.PartialReason, "without finite non-negative BRL cost") {
			t.Fatalf("partial reason = %q", report.PartialReason)
		}
	})
	t.Run("live cancel on metrics lost", func(t *testing.T) {
		started := time.Now()
		report := runCostGuardBenchmark(t, "live-oversized-line-agent", "65BRL")
		if elapsed := time.Since(started); elapsed >= 3500*time.Millisecond {
			t.Fatalf("live cancellation took %v", elapsed)
		}
		if len(report.Tasks) != 1 || report.Tasks[0].Agent.Error == "" {
			t.Fatalf("tasks=%#v", report.Tasks)
		}
		if !report.Partial || report.OK {
			t.Fatalf("partial=%v ok=%v", report.Partial, report.OK)
		}
		if !strings.Contains(report.PartialReason, "truncated or malformed") {
			t.Fatalf("partial reason = %q", report.PartialReason)
		}
	})
	t.Run("sliced tail preserves cost limit reason", func(t *testing.T) {
		started := time.Now()
		report := runCostGuardBenchmark(t, "live-cost-sliced-tail-agent", "65BRL")
		if elapsed := time.Since(started); elapsed >= 3500*time.Millisecond {
			t.Fatalf("live cancellation took %v", elapsed)
		}
		if len(report.Tasks) != 1 || !report.Tasks[0].Metrics.MetricsLost {
			t.Fatalf("tasks=%#v", report.Tasks)
		}
		if !report.Partial || report.OK {
			t.Fatalf("partial=%v ok=%v", report.Partial, report.OK)
		}
		if !strings.Contains(report.PartialReason, "cost limit reached") {
			t.Fatalf("partial reason = %q", report.PartialReason)
		}
	})
}

func TestHarnessKillsOrphanGrandchildAfterZeroExitWithoutBlockingRound(t *testing.T) {
	readyFile := filepath.Join(t.TempDir(), "ready")
	markerFile := filepath.Join(t.TempDir(), "marker")
	started := time.Now()
	report := runCostGuardBenchmarkWithCommand(t, helperCommand("p4-orphan-agent", readyFile, markerFile), "65BRL", 1)

	if !report.OK || report.Partial {
		t.Fatalf("ok=%v partial=%v reason=%q report=%#v", report.OK, report.Partial, report.PartialReason, report)
	}
	if len(report.Tasks) != 1 {
		t.Fatalf("tasks = %d, want 1", len(report.Tasks))
	}
	if report.Tasks[0].Report.Status != StatusPass {
		t.Fatalf("report status = %q, want %q", report.Tasks[0].Report.Status, StatusPass)
	}
	if report.Tasks[0].Agent.ExitCode != 0 || report.Tasks[0].Agent.Error != "" {
		t.Fatalf("agent = %#v", report.Tasks[0].Agent)
	}
	for time.Since(started) < 4100*time.Millisecond {
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(markerFile); !os.IsNotExist(err) {
		t.Fatalf("orphan grandchild survived cleanup, stat err=%v", err)
	}
}

func runCostGuardBenchmark(t *testing.T, mode string, maxCostValue string) BenchmarkReport {
	t.Helper()
	return runCostGuardBenchmarkWithCommand(t, helperCommand(mode), maxCostValue, 1)
}

func runCostGuardBenchmarkWithCommand(t *testing.T, command []string, maxCostValue string, repeat int) BenchmarkReport {
	t.Helper()
	suitePath := writeBenchmarkLayout(t, map[string]string{"target.txt": "base"}, nil)
	suite := Suite{ID: "cost-guard", Name: "Cost guard", Tasks: []Task{{
		ID: "task", Name: "Task", Prompt: "p", WorkspaceFixture: "fixtures/source", AllowExtraChangedFiles: true,
		VerificationCommands: []Command{{ID: "verify", Name: "Verify", Command: []string{"verify"}}},
	}}}
	maxCost, err := ParseCostAmount(maxCostValue)
	if err != nil {
		t.Fatal(err)
	}
	h := Harness{Materializer: Materializer{}, Agent: CommandAgentRunner{Command: command}, Runner: Runner{RunCommand: func(_ context.Context, _ string, command Command) CommandResult {
		return CommandResult{ID: command.ID, ExitCode: 0}
	}}}
	return h.Run(context.Background(), suitePath, suite, BenchmarkInput{WorkRoot: t.TempDir(), Repeat: repeat, MaxCost: &maxCost})
}

func TestHarnessRemovesWorkspacesByDefaultAndKeepsWhenRequested(t *testing.T) {
	suitePath := filepath.Join("testdata", "sample_suite.json")
	suite, err := LoadSuite(suitePath)
	if err != nil {
		t.Fatal(err)
	}
	harness := Harness{
		Materializer: Materializer{},
		Agent: AgentRunnerFunc(func(_ context.Context, input AgentRunInput) AgentRunResult {
			target := filepath.Join(input.WorkspacePath, "docs", "STREAM_JSON_PROTOCOL.md")
			if err := os.WriteFile(target, []byte("updated"), 0o644); err != nil {
				return AgentRunResult{ExitCode: -1, Error: err.Error()}
			}
			return AgentRunResult{ExitCode: 0}
		}),
		Runner: Runner{
			RunCommand: func(_ context.Context, _ string, command Command) CommandResult {
				return CommandResult{ID: command.ID, ExitCode: 0}
			},
		},
	}

	removed := harness.Run(context.Background(), suitePath, suite, BenchmarkInput{
		TaskID:   "document-stream-json-verify-events",
		WorkRoot: t.TempDir(),
	})
	if !removed.OK {
		t.Fatalf("expected passing report, got %#v", removed)
	}
	if _, err := os.Stat(removed.Tasks[0].WorkspacePath); !os.IsNotExist(err) {
		t.Fatalf("default run should remove workspace, stat err=%v", err)
	}

	kept := harness.Run(context.Background(), suitePath, suite, BenchmarkInput{
		TaskID:         "document-stream-json-verify-events",
		WorkRoot:       t.TempDir(),
		KeepWorkspaces: true,
	})
	if !kept.OK {
		t.Fatalf("expected passing report, got %#v", kept)
	}
	if _, err := os.Stat(kept.Tasks[0].WorkspacePath); err != nil {
		t.Fatalf("keep-workspaces should preserve workspace: %v", err)
	}
}

func writeBenchmarkLayout(t *testing.T, fixtureFiles map[string]string, hiddenFiles map[string]string) string {
	t.Helper()
	root := t.TempDir()
	writeBenchmarkLayoutFiles(t, filepath.Join(root, "fixtures", "source"), fixtureFiles)
	writeBenchmarkLayoutFiles(t, filepath.Join(root, "hidden"), hiddenFiles)
	return filepath.Join(root, "suite.json")
}

func writeBenchmarkLayoutFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir layout file: %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write layout file: %v", err)
		}
	}
}
