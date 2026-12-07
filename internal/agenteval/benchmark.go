package agenteval

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/specialist"
	"github.com/quebragalho-dev/quebragalho-cli/internal/swarm"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

type BenchmarkInput struct {
	TaskID         string
	WorkRoot       string
	RepoPath       string
	Models         []string
	KeepWorkspaces bool
	Timeout        time.Duration
	Repeat         int
	MaxCost        *CostAmount
}

type BenchmarkReport struct {
	Contract       string                   `json:"contract"`
	SuiteID        string                   `json:"suiteId"`
	OK             bool                     `json:"ok"`
	Partial        bool                     `json:"partial,omitempty"`
	PartialReason  string                   `json:"partialReason,omitempty"`
	Repeat         int                      `json:"repeat,omitempty"`
	Summary        BenchmarkSummary         `json:"summary"`
	Metrics        BenchmarkMetricsSummary  `json:"metrics"`
	TaskAggregates []BenchmarkTaskAggregate `json:"taskAggregates,omitempty"`
	Tasks          []BenchmarkTaskReport    `json:"tasks"`
}

type BenchmarkTaskReport struct {
	TaskID        string         `json:"taskId"`
	Model         string         `json:"model,omitempty"`
	Round         int            `json:"round"`
	WorkspacePath string         `json:"workspacePath"`
	FixturePath   string         `json:"fixturePath"`
	Metrics       RoundMetrics   `json:"metrics"`
	Agent         AgentRunResult `json:"agent"`
	Report        Report         `json:"report"`
}

type BenchmarkTaskAggregate struct {
	TaskID             string       `json:"taskId"`
	Model              string       `json:"model,omitempty"`
	Rounds             int          `json:"rounds"`
	PassedRounds       int          `json:"passedRounds"`
	HitRate            float64      `json:"hitRate"`
	Costs              []CostAmount `json:"costs,omitempty"`
	CostPerSolvedRound []CostAmount `json:"costPerSolvedRound,omitempty"`
}

type BenchmarkSummary struct {
	TotalTasks   int     `json:"totalTasks"`
	PassedTasks  int     `json:"passedTasks"`
	FailedTasks  int     `json:"failedTasks"`
	BlockedTasks int     `json:"blockedTasks"`
	ErrorTasks   int     `json:"errorTasks"`
	HitRate      float64 `json:"hitRate"`
}

var outOfStreamCostTools = map[string]string{
	strings.ToLower(specialist.TaskToolName):     specialist.TaskToolName,
	strings.ToLower(swarm.SpawnToolName):         swarm.SpawnToolName,
	strings.ToLower(swarm.HandoffToolName):       swarm.HandoffToolName,
	strings.ToLower(swarm.ScheduleToolName):      swarm.ScheduleToolName,
	strings.ToLower(tools.GenerateImageToolName): tools.GenerateImageToolName,
	strings.ToLower(tools.GenerateVideoToolName): tools.GenerateVideoToolName,
}

type Harness struct {
	Materializer Materializer
	Agent        AgentRunner
	Runner       Runner
}

func (harness Harness) Run(ctx context.Context, suitePath string, suite Suite, input BenchmarkInput) BenchmarkReport {
	if ctx == nil {
		ctx = context.Background()
	}
	report := BenchmarkReport{
		Contract: ReportContractVersion,
		SuiteID:  suite.ID,
	}
	tasks, err := selectBenchmarkTasks(suite, input.TaskID)
	if err != nil {
		taskID := input.TaskID
		report.Tasks = append(report.Tasks, BenchmarkTaskReport{
			TaskID: taskID,
			Agent:  AgentRunResult{ExitCode: -1, Error: err.Error()},
			Report: Report{
				Contract: ReportContractVersion,
				SuiteID:  suite.ID,
				TaskID:   taskID,
				Status:   StatusError,
				OK:       false,
				Summary:  Summary{Total: 1, Errors: 1},
				Error:    err.Error(),
				Results: []Result{{
					ID:      "task",
					Name:    "Task selection",
					Kind:    ResultChangedFiles,
					Status:  StatusError,
					Message: err.Error(),
				}},
			},
		})
		report.finishSummary()
		return report
	}

	repeat := input.Repeat
	if repeat <= 0 {
		repeat = 1
	}
	report.Repeat = repeat
	if input.MaxCost != nil {
		if commandRunner, ok := harness.Agent.(CommandAgentRunner); ok && isQGExec(commandRunner.Command) {
			if reason := validateCostLimitedQGExecCommand(commandRunner.Command); reason != "" {
				report.Partial = true
				report.PartialReason = reason
				report.finishSummary()
				return report
			}
		}
	}
	spent := []CostAmount{}
	maxCostCurrency := inputMaxCostCurrency(input.MaxCost)
costLoop:
	for round := 1; round <= repeat; round++ {
		for _, task := range tasks {
			for _, model := range benchmarkModels(input.Models) {
				if input.MaxCost != nil && costAmountForCurrency(spent, maxCostCurrency) >= input.MaxCost.Amount {
					spentAmount := costAmountForCurrency(spent, maxCostCurrency)
					report.Partial = true
					report.PartialReason = fmt.Sprintf("cost limit reached: spent %g %s of %g %s", spentAmount, maxCostCurrency, input.MaxCost.Amount, maxCostCurrency)
					break costLoop
				}
				taskReport, canceledAtCostLimit := harness.runTask(ctx, suitePath, suite, task, model, round, input, costAmountForCurrency(spent, maxCostCurrency))
				report.Tasks = append(report.Tasks, taskReport)
				spent = addCostAmounts(spent, taskReport.Metrics.Costs)
				if input.MaxCost != nil {
					if canceledAtCostLimit {
						spentAmount := costAmountForCurrency(spent, maxCostCurrency)
						report.Partial = true
						report.PartialReason = fmt.Sprintf("cost limit reached: spent %g %s of %g %s", spentAmount, maxCostCurrency, input.MaxCost.Amount, maxCostCurrency)
						break costLoop
					}
					if taskReport.WorkspacePath != "" {
						if reason := costGuardFailure(taskReport, maxCostCurrency); reason != "" {
							report.Partial = true
							report.PartialReason = reason
							break costLoop
						}
					}
					if costAmountForCurrency(spent, maxCostCurrency) >= input.MaxCost.Amount {
						spentAmount := costAmountForCurrency(spent, maxCostCurrency)
						report.Partial = true
						report.PartialReason = fmt.Sprintf("cost limit reached: spent %g %s of %g %s", spentAmount, maxCostCurrency, input.MaxCost.Amount, maxCostCurrency)
						break costLoop
					}
				}
			}
		}
	}
	report.finishSummary()
	return report
}

func (harness Harness) runTask(ctx context.Context, suitePath string, suite Suite, task Task, model string, round int, input BenchmarkInput, spentBeforeRound float64) (taskReport BenchmarkTaskReport, canceledAtCostLimit bool) {
	started := time.Now()
	defer func() {
		taskReport.Metrics.WallTimeMs = float64(time.Since(started)) / float64(time.Millisecond)
	}()
	if input.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, input.Timeout)
		defer cancel()
	}
	var roundCanceled atomic.Bool
	var costLimitReached atomic.Bool
	roundCtx, cancelRound := context.WithCancel(ctx)
	defer cancelRound()
	ctx = roundCtx
	taskReport = BenchmarkTaskReport{
		TaskID: task.ID,
		Model:  model,
		Round:  round,
		Agent:  AgentRunResult{ExitCode: -1},
	}
	if harness.Agent == nil {
		taskReport.Agent = AgentRunResult{ExitCode: -1, Error: "agent command is required"}
		taskReport.Report = Score(suite, ScoreInput{
			TaskID:      task.ID,
			Blocked:     true,
			BlockReason: taskReport.Agent.Error,
		})
		return taskReport, canceledAtCostLimit
	}

	workspace, err := harness.Materializer.MaterializeTask(ctx, suitePath, task, MaterializeInput{
		WorkRoot: input.WorkRoot,
		RepoPath: input.RepoPath,
	})
	if err != nil {
		taskReport.Agent.Error = err.Error()
		taskReport.Report = errorReport(suite.ID, task.ID, fmt.Sprintf("workspace materialization failed: %v", err))
		return taskReport, canceledAtCostLimit
	}
	taskReport.WorkspacePath = workspace.Path
	taskReport.FixturePath = workspace.FixturePath
	if !input.KeepWorkspaces {
		defer func() { _ = os.RemoveAll(workspace.Path) }()
	}

	agentResult := harness.Agent.Run(ctx, AgentRunInput{
		TaskID:        task.ID,
		Model:         model,
		Prompt:        task.Prompt,
		WorkspacePath: workspace.Path,
		UsageHandler: func(usage RoundMetrics) {
			if input.MaxCost == nil || roundCanceled.Load() {
				return
			}
			currency := normalizeCurrency(input.MaxCost.Currency)
			roundCost := costAmountForCurrency(usage.Costs, currency)
			if spentBeforeRound+roundCost >= input.MaxCost.Amount {
				if roundCanceled.CompareAndSwap(false, true) {
					costLimitReached.Store(true)
					cancelRound()
				}
				return
			}
			if missingCostEventsForCurrency(usage, currency) > 0 || usage.MetricsLost {
				if roundCanceled.CompareAndSwap(false, true) {
					cancelRound()
				}
			}
		},
	})
	taskReport.Agent = agentResult
	canceledAtCostLimit = costLimitReached.Load()
	var usage RoundMetrics
	if agentResult.Usage != nil {
		usage = *agentResult.Usage
	} else {
		usage = parseUsageMetrics(agentResult.Stdout)
		usage.MetricsLost = usage.MetricsLost || agentResult.StdoutTruncated
	}
	taskReport.Metrics.InputTokens = usage.InputTokens
	taskReport.Metrics.CachedInputTokens = usage.CachedInputTokens
	taskReport.Metrics.CacheWriteTokens = usage.CacheWriteTokens
	taskReport.Metrics.OutputTokens = usage.OutputTokens
	taskReport.Metrics.Costs = usage.Costs
	taskReport.Metrics.UsageEvents = usage.UsageEvents
	taskReport.Metrics.CostEvents = usage.CostEvents
	taskReport.Metrics.MissingCostEvents = usage.MissingCostEvents
	taskReport.Metrics.MetricsLost = usage.MetricsLost
	if agentResult.Error != "" || (agentResult.ExitCode != 0 && !agentResult.Incomplete) {
		reason := firstNonEmptyExact(agentResult.Error, strings.TrimSpace(agentResult.Stderr), fmt.Sprintf("agent exited with code %d", agentResult.ExitCode))
		taskReport.Report = Score(suite, ScoreInput{
			TaskID:      task.ID,
			Blocked:     true,
			BlockReason: reason,
		})
		return taskReport, canceledAtCostLimit
	}
	changedFiles, err := harness.Runner.changedFiles(ctx, workspace.Path)
	if err != nil {
		reason := fmt.Sprintf("changed files collection failed: %v", err)
		taskReport.Report = Score(suite, ScoreInput{TaskID: task.ID, Blocked: true, BlockReason: reason})
		return taskReport, canceledAtCostLimit
	}
	if workspace.HiddenPath != "" {
		if err := copyHiddenFilesDir(workspace.HiddenPath, workspace.Path); err != nil {
			taskReport.Report = errorReport(suite.ID, task.ID, fmt.Sprintf("hidden files application failed: %v", err))
			return taskReport, canceledAtCostLimit
		}
	}

	taskReport.Report = harness.Runner.Run(ctx, suite, RunInput{
		TaskID:            task.ID,
		WorkspacePath:     workspace.Path,
		TraceStdout:       agentResult.Stdout,
		ChangedFiles:      changedFiles,
		ChangedFilesReady: true,
	})
	return taskReport, canceledAtCostLimit
}

func (report *BenchmarkReport) finishSummary() {
	report.Summary = BenchmarkSummary{TotalTasks: len(report.Tasks)}
	for _, task := range report.Tasks {
		switch {
		case task.Report.OK:
			report.Summary.PassedTasks++
		case task.Report.Status == StatusBlocked:
			report.Summary.BlockedTasks++
		case task.Report.Status == StatusError:
			report.Summary.ErrorTasks++
		default:
			report.Summary.FailedTasks++
		}
	}
	if report.Summary.TotalTasks > 0 {
		report.Summary.HitRate = float64(report.Summary.PassedTasks) / float64(report.Summary.TotalTasks)
	}
	report.OK = report.Summary.TotalTasks > 0 &&
		report.Summary.FailedTasks == 0 &&
		report.Summary.BlockedTasks == 0 &&
		report.Summary.ErrorTasks == 0 &&
		!report.Partial
	report.Metrics = summarizeBenchmarkMetrics(report.Tasks)
	report.TaskAggregates = aggregateBenchmarkTasks(report.Tasks)
}

func aggregateBenchmarkTasks(rounds []BenchmarkTaskReport) []BenchmarkTaskAggregate {
	order := []string{}
	byKey := map[string]*BenchmarkTaskAggregate{}
	for _, round := range rounds {
		key := round.TaskID + "\x00" + round.Model
		aggregate := byKey[key]
		if aggregate == nil {
			aggregate = &BenchmarkTaskAggregate{TaskID: round.TaskID, Model: round.Model}
			byKey[key] = aggregate
			order = append(order, key)
		}
		aggregate.Rounds++
		aggregate.Costs = addCostAmounts(aggregate.Costs, round.Metrics.Costs)
		if round.Report.OK {
			aggregate.PassedRounds++
		}
	}
	aggregates := make([]BenchmarkTaskAggregate, 0, len(order))
	for _, key := range order {
		aggregate := byKey[key]
		aggregate.HitRate = float64(aggregate.PassedRounds) / float64(aggregate.Rounds)
		if aggregate.PassedRounds > 0 {
			aggregate.CostPerSolvedRound = scaleCostAmounts(aggregate.Costs, 1/float64(aggregate.PassedRounds))
		}
		aggregates = append(aggregates, *aggregate)
	}
	return aggregates
}

func inputMaxCostCurrency(maxCost *CostAmount) string {
	if maxCost == nil {
		return ""
	}
	return normalizeCurrency(maxCost.Currency)
}

func costGuardFailure(task BenchmarkTaskReport, currency string) string {
	currency = normalizeCurrency(currency)
	if missingCostEventsForCurrency(task.Metrics, currency) > 0 {
		return fmt.Sprintf("cost guard failed closed: usage event without finite non-negative %s cost in task %s round %d", currency, task.TaskID, task.Round)
	}
	if task.Metrics.MetricsLost {
		return fmt.Sprintf("cost guard failed closed: usage metrics were truncated or malformed in task %s round %d", task.TaskID, task.Round)
	}
	if costEventsForCurrency(task.Metrics, currency) == 0 {
		return fmt.Sprintf("cost guard failed closed: no usage cost in %s for task %s round %d", currency, task.TaskID, task.Round)
	}
	return ""
}

func validateCostLimitedQGExecCommand(command []string) string {
	if !agentCommandUsesStreamJSON(command) {
		return "cost limit requires qg exec to emit stream-json usage events"
	}
	args := []string{}
	if len(command) > 2 {
		args = command[2:]
	}
	enabledSet := false
	enabledTools := []string{}
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if arg == "--" {
			break
		}
		switch {
		case arg == "--enabled-tools":
			enabledSet = true
			value := ""
			if index+1 < len(args) && !strings.HasPrefix(args[index+1], "-") {
				value = args[index+1]
				index++
			}
			enabledTools = tools.ParseToolList(value)
		case strings.HasPrefix(arg, "--enabled-tools="):
			enabledSet = true
			enabledTools = tools.ParseToolList(strings.TrimSpace(strings.TrimPrefix(arg, "--enabled-tools=")))
		}
	}
	if !enabledSet || len(enabledTools) == 0 {
		return "cost limit requires qg exec to set --enabled-tools explicitly without out-of-stream cost tools"
	}
	for _, tool := range enabledTools {
		if forbidden, ok := outOfStreamCostTools[strings.ToLower(tool)]; ok {
			return fmt.Sprintf("cost limit forbids out-of-stream cost tool %s in --enabled-tools", forbidden)
		}
	}
	return ""
}

func agentCommandUsesStreamJSON(command []string) bool {
	args := []string{}
	if len(command) > 2 {
		args = command[2:]
	}
	outputFormat := ""
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if arg == "--" {
			break
		}
		switch {
		case arg == "-o" || arg == "--output-format":
			if index+1 < len(args) && !strings.HasPrefix(args[index+1], "-") {
				outputFormat = strings.TrimSpace(args[index+1])
				index++
			} else {
				outputFormat = ""
			}
		case strings.HasPrefix(arg, "--output-format="):
			outputFormat = strings.TrimSpace(strings.TrimPrefix(arg, "--output-format="))
		}
	}
	return strings.EqualFold(outputFormat, "stream-json")
}

func selectBenchmarkTasks(suite Suite, taskID string) ([]Task, error) {
	if taskID == "" {
		tasks := make([]Task, 0, len(suite.Tasks))
		for _, task := range suite.Tasks {
			tasks = append(tasks, normalizeTask(task))
		}
		return tasks, nil
	}
	task, err := selectTask(suite, taskID)
	if err != nil {
		return nil, err
	}
	return []Task{task}, nil
}

func benchmarkModels(models []string) []string {
	normalized := make([]string, 0, len(models))
	seen := map[string]bool{}
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model == "" || seen[model] {
			continue
		}
		seen[model] = true
		normalized = append(normalized, model)
	}
	if len(normalized) == 0 {
		return []string{""}
	}
	return normalized
}

func errorReport(suiteID string, taskID string, message string) Report {
	return Report{
		Contract: ReportContractVersion,
		SuiteID:  suiteID,
		TaskID:   taskID,
		Status:   StatusError,
		OK:       false,
		Summary:  Summary{Total: 1, Errors: 1},
		Error:    message,
		Results: []Result{{
			ID:      "benchmark",
			Name:    "Benchmark harness",
			Kind:    ResultChangedFiles,
			Status:  StatusError,
			Message: message,
		}},
	}
}
