package verify

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/testrunner"
)

func TestDetectPlanFindsBunAndGoChecks(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/qg\n")
	writeFile(t, filepath.Join(root, "bun.lock"), "")
	writeFile(t, filepath.Join(root, "package.json"), `{
		"scripts": {
			"test": "bun test ./tests",
			"typecheck": "tsc --noEmit",
			"build": "go run ./cmd/qg-release build",
			"lint": "eslint ."
		}
	}`)

	plan, err := DetectPlan(root)
	if err != nil {
		t.Fatalf("DetectPlan returned error: %v", err)
	}

	ids := checkIDs(plan.Checks)
	for _, want := range []string{"go.test", "bun.typecheck", "bun.test", "bun.build", "bun.lint"} {
		if !contains(ids, want) {
			t.Fatalf("expected check %q in %#v", want, ids)
		}
	}
	if plan.Checks[0].Command[0] != "go" || strings.Join(plan.Checks[0].Command, " ") != "go test ./..." {
		t.Fatalf("first check = %#v, want go test ./...", plan.Checks[0])
	}
	byID := checksByID(plan.Checks)
	if byID["go.test"].Kind != testrunner.KindTest || byID["go.test"].Framework != testrunner.FrameworkGo {
		t.Fatalf("go.test metadata = %#v", byID["go.test"])
	}
	if byID["bun.typecheck"].Kind != testrunner.KindTypecheck || byID["bun.test"].Framework != testrunner.FrameworkBun {
		t.Fatalf("bun metadata = typecheck %#v test %#v", byID["bun.typecheck"], byID["bun.test"])
	}
}

func TestRunExecutesPlanAndRedactsOutput(t *testing.T) {
	root := t.TempDir()
	plan := Plan{Root: root, Checks: []Check{
		{ID: "go.test", Name: "Go tests", Command: []string{"go", "test", "./..."}},
		{ID: "bun.test", Name: "Bun tests", Command: []string{"bun", "test"}},
	}}
	runner := &fakeCommandRunner{results: []CommandResult{
		{ExitCode: 0, Stdout: "ok\n"},
		{ExitCode: 1, Stdout: "token sk-proj-secret1234567890", Stderr: "fail\n"},
	}}

	report := Run(context.Background(), plan, RunOptions{
		Runner:    runner.Run,
		Now:       fixedVerifyTime("2026-06-05T10:45:00Z"),
		TimeoutMS: 5000,
	})

	if report.OK {
		t.Fatalf("report.OK = true, want false")
	}
	if report.Summary.Total != 2 || report.Summary.Passed != 1 || report.Summary.Failed != 1 {
		t.Fatalf("unexpected summary: %#v", report.Summary)
	}
	if report.Results[1].Status != StatusFail || report.Results[1].ExitCode != 1 {
		t.Fatalf("unexpected failing result: %#v", report.Results[1])
	}
	if strings.Contains(report.Results[1].Stdout, "sk-proj-secret") || !strings.Contains(report.Results[1].Stdout, "[REDACTED]") {
		t.Fatalf("expected redacted stdout, got %q", report.Results[1].Stdout)
	}
	if got := runner.calls[0].dir; got != root {
		t.Fatalf("runner dir = %q, want %q", got, root)
	}
}

func TestRunParsesStructuredFailureSummary(t *testing.T) {
	root := t.TempDir()
	plan := Plan{Root: root, Checks: []Check{
		{ID: "go.test", Name: "Go tests", Command: []string{"go", "test", "./..."}, Kind: testrunner.KindTest, Framework: testrunner.FrameworkGo},
	}}
	runner := &fakeCommandRunner{results: []CommandResult{{
		ExitCode: 1,
		Stdout: strings.Join([]string{
			"--- FAIL: TestSecret (0.00s)",
			"    secret_test.go:12: token sk-proj-abcdefghijklmnopqrstuvwxyz",
			"FAIL",
		}, "\n"),
	}}}

	report := Run(context.Background(), plan, RunOptions{
		Runner: runner.Run,
		Now:    fixedVerifyTime("2026-06-05T11:15:00Z"),
	})

	if report.Results[0].OutputSummary == nil {
		t.Fatalf("expected output summary, got %#v", report.Results[0])
	}
	lines := strings.Join(report.Results[0].OutputSummary.Lines, "\n")
	if !strings.Contains(lines, "TestSecret") || !strings.Contains(lines, "[REDACTED]") {
		t.Fatalf("expected redacted failure summary lines, got %q", lines)
	}
	if strings.Contains(lines, "sk-proj-abcdefghijklmnopqrstuvwxyz") {
		t.Fatalf("failure summary leaked secret: %q", lines)
	}
	if report.Results[0].TestSummary == nil {
		t.Fatalf("expected parsed test summary, got %#v", report.Results[0])
	}
	if report.Results[0].TestSummary.Total != 1 || report.Results[0].TestSummary.Failed != 1 {
		t.Fatalf("unexpected parsed test summary: %#v", report.Results[0].TestSummary)
	}
	if got := report.Results[0].TestSummary.Failures[0]; got.Name != "TestSecret" || got.File != "secret_test.go:12" || !strings.Contains(got.Message, "[REDACTED]") {
		t.Fatalf("unexpected parsed failure detail: %#v", got)
	}
}

func TestRunSkipsStructuredSummaryForNonTestChecks(t *testing.T) {
	root := t.TempDir()
	plan := Plan{Root: root, Checks: []Check{
		{ID: "bun.typecheck", Name: "Bun typecheck", Command: []string{"bun", "run", "typecheck"}, Kind: testrunner.KindTypecheck, Framework: testrunner.FrameworkBun},
	}}
	runner := &fakeCommandRunner{results: []CommandResult{{
		ExitCode: 1,
		Stdout:   "1 failed, 2 passed while checking types\n",
	}}}

	report := Run(context.Background(), plan, RunOptions{
		Runner: runner.Run,
		Now:    fixedVerifyTime("2026-06-05T11:15:30Z"),
	})

	if report.Results[0].TestSummary != nil {
		t.Fatalf("non-test check should not have a parsed test summary: %#v", report.Results[0].TestSummary)
	}
	if report.Results[0].OutputSummary == nil {
		t.Fatalf("expected ordinary failure output summary, got %#v", report.Results[0])
	}
}

func TestRunSummarizesPlainCommandErrors(t *testing.T) {
	root := t.TempDir()
	plan := Plan{Root: root, Checks: []Check{
		{ID: "bun.test", Name: "Bun tests", Command: []string{"bun", "test"}},
	}}

	report := Run(context.Background(), plan, RunOptions{
		Runner: func(context.Context, string, []string, time.Duration) (CommandResult, error) {
			return CommandResult{}, errors.New(`exec: "bun": executable file not found in $PATH`)
		},
		Now: fixedVerifyTime("2026-06-05T11:16:00Z"),
	})

	summary := report.Results[0].OutputSummary
	if summary == nil {
		t.Fatalf("expected plain command error summary, got %#v", report.Results[0])
	}
	if len(summary.Lines) != 1 || !strings.Contains(summary.Lines[0], "executable file not found") {
		t.Fatalf("unexpected plain command error summary: %#v", summary)
	}
	if summary.Truncated {
		t.Fatalf("plain command error summary should not be truncated: %#v", summary)
	}
}

func TestRunFailureSummaryTruncatesOnlyOnOverflow(t *testing.T) {
	lines := []string{}
	for index := 0; index < maxOutputSummaryLines; index++ {
		lines = append(lines, "--- FAIL: TestExact (0.00s)")
	}
	exact := summarizeOutput(strings.Join(lines, "\n"))
	if exact == nil || len(exact.Lines) != maxOutputSummaryLines {
		t.Fatalf("expected exact-limit summary, got %#v", exact)
	}
	if exact.Truncated {
		t.Fatalf("exact-limit summary should not be truncated: %#v", exact)
	}

	overflowLines := append(append([]string{}, lines...), "--- FAIL: TestOverflow (0.00s)")
	overflow := summarizeOutput(strings.Join(overflowLines, "\n"))
	if overflow == nil || len(overflow.Lines) != maxOutputSummaryLines {
		t.Fatalf("expected capped overflow summary, got %#v", overflow)
	}
	if !overflow.Truncated {
		t.Fatalf("overflow summary should be truncated: %#v", overflow)
	}
}

func TestRunLoopRetriesUntilVerificationPasses(t *testing.T) {
	root := t.TempDir()
	plan := Plan{Root: root, Checks: []Check{
		{ID: "go.test", Name: "Go tests", Command: []string{"go", "test", "./..."}},
	}}
	runner := &fakeCommandRunner{results: []CommandResult{
		{ExitCode: 1, Stdout: "--- FAIL: TestOne\nFAIL\n"},
		{ExitCode: 0, Stdout: "ok\n"},
	}}
	retryCount := 0

	report := RunLoop(context.Background(), plan, LoopOptions{
		RunOptions: RunOptions{
			Runner: runner.Run,
			Now:    fixedVerifyTime("2026-06-05T11:20:00Z"),
		},
		MaxAttempts: 2,
		OnFailure: func(ctx context.Context, attempt Attempt) error {
			retryCount++
			if attempt.Number != 1 || attempt.Report.OK {
				t.Fatalf("unexpected failed attempt passed to hook: %#v", attempt)
			}
			return nil
		},
	})

	if !report.OK {
		t.Fatalf("expected loop to pass, got %#v", report)
	}
	if len(report.Attempts) != 2 || !report.Attempts[1].Report.OK {
		t.Fatalf("unexpected attempts: %#v", report.Attempts)
	}
	if retryCount != 1 {
		t.Fatalf("retry hook called %d times, want 1", retryCount)
	}
}

func blockingVerifyHelperPlan(t *testing.T, root string) Plan {
	t.Helper()
	t.Setenv("QG_VERIFY_TIMEOUT_HELPER", "1")
	return Plan{Root: root, Checks: []Check{{
		ID:      "go.test",
		Name:    "Go tests",
		Command: []string{os.Args[0], "-test.run=^TestVerifyTimeoutHelperProcess$"},
	}}}
}

func TestRunMarksCommandTimeoutWithoutChangingReportFailure(t *testing.T) {
	root := t.TempDir()
	plan := blockingVerifyHelperPlan(t, root)

	report := Run(context.Background(), plan, RunOptions{TimeoutMS: 20})

	if report.OK {
		t.Fatalf("timeout report.OK = true, want false so explicit verification keeps failing")
	}
	if report.Summary.Total != 1 || report.Summary.Errors != 1 || report.Summary.Failed != 0 {
		t.Fatalf("unexpected timeout summary: %#v", report.Summary)
	}
	if len(report.Results) != 1 {
		t.Fatalf("expected one result, got %#v", report.Results)
	}
	result := report.Results[0]
	if result.Status != StatusError || !result.TimedOut {
		t.Fatalf("timeout result status = %s timedOut=%v, want error/true", result.Status, result.TimedOut)
	}
	if !strings.Contains(result.Error, "command timed out") {
		t.Fatalf("timeout result should retain the timeout error, got %q", result.Error)
	}
	snapshot := SnapshotFromReport(report)
	if len(snapshot.Results) != 1 || !snapshot.Results[0].TimedOut {
		t.Fatalf("snapshot did not preserve the structured timeout marker: %#v", snapshot.Results)
	}
	if len(snapshot.Events) < 2 || !snapshot.Events[1].TimedOut {
		t.Fatalf("check event did not preserve the structured timeout marker: %#v", snapshot.Events)
	}
}

func TestCommandTimedOutRequiresRunErrorAndOwnDeadline(t *testing.T) {
	runErr := errors.New("process killed")
	if !commandTimedOut(runErr, nil, context.DeadlineExceeded) {
		t.Fatal("an errored command killed by its own deadline should be a check timeout")
	}
	if commandTimedOut(nil, nil, context.DeadlineExceeded) {
		t.Fatal("a command that finished successfully must not become a check timeout")
	}
	if commandTimedOut(runErr, nil, context.Canceled) {
		t.Fatal("context cancellation must not become a check timeout")
	}
	if commandTimedOut(runErr, context.DeadlineExceeded, context.DeadlineExceeded) {
		t.Fatal("the parent context deadline must not become a check timeout")
	}
}

type controlledDeadlineContext struct {
	context.Context
	done chan struct{}
}

func (c *controlledDeadlineContext) Done() <-chan struct{} {
	return c.done
}

func (c *controlledDeadlineContext) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func (c *controlledDeadlineContext) expire() {
	close(c.done)
}

func TestRunDoesNotMarkParentCancellationAsCheckTimeout(t *testing.T) {
	root := t.TempDir()
	plan := blockingVerifyHelperPlan(t, root)
	ready := filepath.Join(t.TempDir(), "helper-ready")
	t.Setenv("QG_VERIFY_TIMEOUT_READY", ready)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reports := make(chan Report, 1)
	go func() {
		reports <- Run(ctx, plan, RunOptions{TimeoutMS: 5000})
	}()

	waitForVerifyHelperReady(t, ready, cancel)
	cancel()
	report := awaitVerifyReport(t, reports)

	assertResultHasNoCheckTimeout(t, report)
}

func TestRunDoesNotMarkParentDeadlineAsCheckTimeout(t *testing.T) {
	root := t.TempDir()
	plan := blockingVerifyHelperPlan(t, root)
	ready := filepath.Join(t.TempDir(), "helper-ready")
	t.Setenv("QG_VERIFY_TIMEOUT_READY", ready)
	ctx := &controlledDeadlineContext{Context: context.Background(), done: make(chan struct{})}
	reports := make(chan Report, 1)
	go func() {
		reports <- Run(ctx, plan, RunOptions{TimeoutMS: 5000})
	}()

	waitForVerifyHelperReady(t, ready, ctx.expire)
	ctx.expire()
	report := awaitVerifyReport(t, reports)

	assertResultHasNoCheckTimeout(t, report)
}

func waitForVerifyHelperReady(t *testing.T, path string, stop func()) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			stop()
			t.Fatalf("verify helper never became ready at %s", path)
		}
		time.Sleep(time.Millisecond)
	}
}

func awaitVerifyReport(t *testing.T, reports <-chan Report) Report {
	t.Helper()
	select {
	case report := <-reports:
		return report
	case <-time.After(5 * time.Second):
		t.Fatal("verification did not stop after the parent context ended")
		return Report{}
	}
}

func assertResultHasNoCheckTimeout(t *testing.T, report Report) {
	t.Helper()
	if len(report.Results) != 1 {
		t.Fatalf("expected one result, got %#v", report.Results)
	}
	result := report.Results[0]
	if result.TimedOut {
		t.Fatalf("parent context result was marked as a check timeout: %#v", result)
	}
	if strings.Contains(result.Error, "command timed out") {
		t.Fatalf("parent context result kept the check timeout error: %q", result.Error)
	}
}

func TestVerifyTimeoutHelperProcess(t *testing.T) {
	if os.Getenv("QG_VERIFY_TIMEOUT_HELPER") != "1" {
		t.Skip("helper process for verify timeout tests")
	}
	if ready := os.Getenv("QG_VERIFY_TIMEOUT_READY"); ready != "" {
		if err := os.WriteFile(ready, []byte("ready"), 0o600); err != nil {
			t.Fatalf("write readiness file: %v", err)
		}
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("create blocking pipe: %v", err)
	}
	defer reader.Close()
	defer writer.Close()
	_, _ = reader.Read(make([]byte, 1))
}

func TestRunFiltersChecksByID(t *testing.T) {
	root := t.TempDir()
	plan := Plan{Root: root, Checks: []Check{
		{ID: "go.test", Name: "Go tests", Command: []string{"go", "test", "./..."}},
		{ID: "bun.test", Name: "Bun tests", Command: []string{"bun", "test"}},
	}}
	runner := &fakeCommandRunner{results: []CommandResult{{ExitCode: 0, Stdout: "ok\n"}}}

	report := Run(context.Background(), plan, RunOptions{
		Only:   []string{"bun.test"},
		Runner: runner.Run,
		Now:    fixedVerifyTime("2026-06-05T10:50:00Z"),
	})

	if report.Summary.Total != 1 || report.Results[0].ID != "bun.test" {
		t.Fatalf("unexpected filtered report: %#v", report)
	}
	if got := strings.Join(runner.calls[0].args, " "); got != "bun test" {
		t.Fatalf("runner command = %q, want bun test", got)
	}
}

func TestRunReportsUnknownOnlyChecks(t *testing.T) {
	root := t.TempDir()
	plan := Plan{Root: root, Checks: []Check{
		{ID: "go.test", Name: "Go tests", Command: []string{"go", "test", "./..."}},
	}}

	report := Run(context.Background(), plan, RunOptions{
		Only: []string{"missing.check"},
		Now:  fixedVerifyTime("2026-06-05T10:55:00Z"),
	})

	if report.OK {
		t.Fatalf("report.OK = true, want false")
	}
	if report.Summary.Total != 1 || report.Summary.Errors != 1 {
		t.Fatalf("unexpected summary for unknown check: %#v", report.Summary)
	}
	if report.Results[0].Status != StatusError || !strings.Contains(report.Results[0].Error, "unknown verification check") {
		t.Fatalf("unexpected unknown check result: %#v", report.Results[0])
	}
}

func TestRunReportsUnknownOnlyChecksInStableOrder(t *testing.T) {
	root := t.TempDir()
	plan := Plan{Root: root}

	report := Run(context.Background(), plan, RunOptions{
		Only: []string{"missing.z", "missing.a"},
		Now:  fixedVerifyTime("2026-06-05T10:56:00Z"),
	})

	if len(report.Results) != 2 {
		t.Fatalf("expected two unknown check results, got %#v", report.Results)
	}
	if report.Results[0].ID != "missing.a" || report.Results[1].ID != "missing.z" {
		t.Fatalf("unknown checks are not stable sorted: %#v", report.Results)
	}
}

func TestDetectPlanRejectsMissingRoot(t *testing.T) {
	_, err := DetectPlan(filepath.Join(t.TempDir(), "missing"))
	if err == nil || !strings.Contains(err.Error(), "verify root must be an existing directory") {
		t.Fatalf("expected missing root error, got %v", err)
	}
}

type fakeCommandRunner struct {
	calls   []commandCall
	results []CommandResult
}

func (runner *fakeCommandRunner) Run(ctx context.Context, dir string, command []string, timeout time.Duration) (CommandResult, error) {
	runner.calls = append(runner.calls, commandCall{dir: dir, args: append([]string{}, command...)})
	if len(runner.results) == 0 {
		return CommandResult{}, nil
	}
	result := runner.results[0]
	runner.results = runner.results[1:]
	return result, nil
}

type commandCall struct {
	dir  string
	args []string
}

func checkIDs(checks []Check) []string {
	ids := make([]string, 0, len(checks))
	for _, check := range checks {
		ids = append(ids, check.ID)
	}
	return ids
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func checksByID(checks []Check) map[string]Check {
	byID := map[string]Check{}
	for _, check := range checks {
		byID[check.ID] = check
	}
	return byID
}

func writeFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func fixedVerifyTime(value string) func() time.Time {
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		panic(err)
	}
	return func() time.Time { return parsed }
}
