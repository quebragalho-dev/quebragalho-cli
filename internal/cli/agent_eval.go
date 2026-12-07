package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agenteval"
)

type agentEvalOptions struct {
	Mode           string                `json:"mode"`
	SuitePath      string                `json:"suite_path"`
	TaskID         string                `json:"task_id,omitempty"`
	WorkspacePath  string                `json:"workspace_path,omitempty"`
	WorkRoot       string                `json:"work_root,omitempty"`
	RepoPath       string                `json:"repo_path,omitempty"`
	AgentCommand   []string              `json:"agent_command,omitempty"`
	Models         []string              `json:"models,omitempty"`
	KeepWorkspaces bool                  `json:"keep_workspaces,omitempty"`
	Timeout        time.Duration         `json:"timeout,omitempty"`
	Repeat         int                   `json:"repeat,omitempty"`
	MaxCost        *agenteval.CostAmount `json:"max_cost,omitempty"`
	ReportDir      string                `json:"report_dir,omitempty"`
	JSON           bool                  `json:"json"`
}

type agentEvalRuntimeError struct{ err error }

func (e agentEvalRuntimeError) Error() string { return e.err.Error() }

func (e agentEvalRuntimeError) Unwrap() error { return e.err }

type agentEvalReport struct {
	Suite      string                     `json:"suite"`
	Name       string                     `json:"name,omitempty"`
	TaskID     string                     `json:"task_id,omitempty"`
	Status     string                     `json:"status,omitempty"`
	OK         bool                       `json:"ok"`
	Tasks      int                        `json:"tasks"`
	Checks     int                        `json:"checks"`
	Total      int                        `json:"total"`
	Passed     int                        `json:"passed"`
	Failed     int                        `json:"failed"`
	Blocked    int                        `json:"blocked"`
	Errors     int                        `json:"errors"`
	Truncated  bool                       `json:"truncated,omitempty"`
	WorkRoot   string                     `json:"work_root,omitempty"`
	ReportPath string                     `json:"report_path,omitempty"`
	Failures   []agentEvalFailure         `json:"failures,omitempty"`
	Benchmark  *agenteval.BenchmarkReport `json:"benchmark,omitempty"`
}

type agentEvalFailure struct {
	ID      string `json:"id,omitempty"`
	Message string `json:"message,omitempty"`
}

func runAgentEvalCommand(args []string, stdout io.Writer, stderr io.Writer, deps appDeps) int {
	options, help, err := parseAgentEvalArgs(args)
	if err != nil {
		return writeExecUsageError(stderr, err.Error())
	}
	if help {
		if err := writeAgentEvalHelp(stdout); err != nil {
			return exitCrash
		}
		return exitSuccess
	}
	ctx, stop := signalContext()
	defer stop()
	report, err := deps.runAgentEval(ctx, options)
	if err != nil {
		var runtimeErr agentEvalRuntimeError
		if errors.As(err, &runtimeErr) {
			return writeAppError(stderr, runtimeErr.Error(), exitCrash)
		}
		return writeExecUsageError(stderr, err.Error())
	}
	if options.ReportDir != "" {
		report.ReportPath = filepath.Join(options.ReportDir, "agent-eval-report.json")
		if err := writeAgentEvalReportFile(options.ReportDir, report); err != nil {
			return writeAppError(stderr, "failed to write eval report: "+err.Error(), exitCrash)
		}
	}
	if options.JSON {
		if err := writePrettyJSON(stdout, report); err != nil {
			return exitCrash
		}
	} else if _, err := fmt.Fprintln(stdout, formatAgentEvalReport(report)); err != nil {
		return exitCrash
	}
	if !report.OK {
		return exitProvider
	}
	return exitSuccess
}

func parseAgentEvalArgs(args []string) (agentEvalOptions, bool, error) {
	options := agentEvalOptions{Mode: "validate"}
	if len(args) > 0 {
		switch args[0] {
		case "bench", "run", "validate":
			options.Mode = args[0]
			args = args[1:]
		}
	}
	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == "-h" || arg == "--help" || arg == "help":
			return options, true, nil
		case arg == "--json":
			options.JSON = true
		case arg == "--suite":
			value, next, err := nextFlagValue(args, index, arg)
			if err != nil {
				return options, false, err
			}
			options.SuitePath = strings.TrimSpace(value)
			index = next
		case strings.HasPrefix(arg, "--suite="):
			options.SuitePath = strings.TrimSpace(strings.TrimPrefix(arg, "--suite="))
		case arg == "--task":
			if options.Mode != "run" && options.Mode != "bench" {
				return options, false, execUsageError{"--task is only valid for eval run or eval bench"}
			}
			value, next, err := nextFlagValue(args, index, arg)
			if err != nil {
				return options, false, err
			}
			options.TaskID = strings.TrimSpace(value)
			index = next
		case strings.HasPrefix(arg, "--task="):
			if options.Mode != "run" && options.Mode != "bench" {
				return options, false, execUsageError{"--task is only valid for eval run or eval bench"}
			}
			value, err := requiredInlineFlagValue(arg, "--task")
			if err != nil {
				return options, false, err
			}
			options.TaskID = strings.TrimSpace(value)
		case arg == "--workspace":
			if options.Mode != "run" {
				return options, false, execUsageError{"--workspace is only valid for eval run"}
			}
			value, next, err := nextFlagValue(args, index, arg)
			if err != nil {
				return options, false, err
			}
			options.WorkspacePath = strings.TrimSpace(value)
			index = next
		case strings.HasPrefix(arg, "--workspace="):
			if options.Mode != "run" {
				return options, false, execUsageError{"--workspace is only valid for eval run"}
			}
			value, err := requiredInlineFlagValue(arg, "--workspace")
			if err != nil {
				return options, false, err
			}
			options.WorkspacePath = strings.TrimSpace(value)
		case arg == "--work-root":
			if options.Mode != "bench" {
				return options, false, execUsageError{"--work-root is only valid for eval bench"}
			}
			value, next, err := nextFlagValue(args, index, arg)
			if err != nil {
				return options, false, err
			}
			options.WorkRoot = strings.TrimSpace(value)
			index = next
		case strings.HasPrefix(arg, "--work-root="):
			if options.Mode != "bench" {
				return options, false, execUsageError{"--work-root is only valid for eval bench"}
			}
			value, err := requiredInlineFlagValue(arg, "--work-root")
			if err != nil {
				return options, false, err
			}
			options.WorkRoot = strings.TrimSpace(value)
		case arg == "--repo":
			if options.Mode != "bench" {
				return options, false, execUsageError{"--repo is only valid for eval bench"}
			}
			value, next, err := nextFlagValue(args, index, arg)
			if err != nil {
				return options, false, err
			}
			options.RepoPath = strings.TrimSpace(value)
			index = next
		case strings.HasPrefix(arg, "--repo="):
			if options.Mode != "bench" {
				return options, false, execUsageError{"--repo is only valid for eval bench"}
			}
			value, err := requiredInlineFlagValue(arg, "--repo")
			if err != nil {
				return options, false, err
			}
			options.RepoPath = strings.TrimSpace(value)
		case arg == "--model":
			if options.Mode != "bench" {
				return options, false, execUsageError{"--model is only valid for eval bench"}
			}
			value, next, err := nextFlagValue(args, index, arg)
			if err != nil {
				return options, false, err
			}
			options.Models = appendAgentEvalModel(options.Models, value)
			index = next
		case strings.HasPrefix(arg, "--model="):
			if options.Mode != "bench" {
				return options, false, execUsageError{"--model is only valid for eval bench"}
			}
			value, err := requiredInlineFlagValue(arg, "--model")
			if err != nil {
				return options, false, err
			}
			options.Models = appendAgentEvalModel(options.Models, value)
		case arg == "--models":
			if options.Mode != "bench" {
				return options, false, execUsageError{"--models is only valid for eval bench"}
			}
			value, next, err := nextFlagValue(args, index, arg)
			if err != nil {
				return options, false, err
			}
			options.Models = appendAgentEvalModels(options.Models, value)
			index = next
		case strings.HasPrefix(arg, "--models="):
			if options.Mode != "bench" {
				return options, false, execUsageError{"--models is only valid for eval bench"}
			}
			value, err := requiredInlineFlagValue(arg, "--models")
			if err != nil {
				return options, false, err
			}
			options.Models = appendAgentEvalModels(options.Models, value)
		case arg == "--timeout":
			if options.Mode != "bench" {
				return options, false, execUsageError{"--timeout is only valid for eval bench"}
			}
			value, next, err := nextFlagValue(args, index, arg)
			if err != nil {
				return options, false, err
			}
			duration, err := parseEvalTimeout(value)
			if err != nil {
				return options, false, err
			}
			options.Timeout = duration
			index = next
		case strings.HasPrefix(arg, "--timeout="):
			if options.Mode != "bench" {
				return options, false, execUsageError{"--timeout is only valid for eval bench"}
			}
			value, err := requiredInlineFlagValue(arg, "--timeout")
			if err != nil {
				return options, false, err
			}
			duration, err := parseEvalTimeout(value)
			if err != nil {
				return options, false, err
			}
			options.Timeout = duration
		case arg == "--repeat":
			if options.Mode != "bench" {
				return options, false, execUsageError{"--repeat is only valid for eval bench"}
			}
			value, next, err := nextFlagValue(args, index, arg)
			if err != nil {
				return options, false, err
			}
			repeat, err := parseEvalRepeat(value)
			if err != nil {
				return options, false, err
			}
			options.Repeat = repeat
			index = next
		case strings.HasPrefix(arg, "--repeat="):
			if options.Mode != "bench" {
				return options, false, execUsageError{"--repeat is only valid for eval bench"}
			}
			value, err := requiredInlineFlagValue(arg, "--repeat")
			if err != nil {
				return options, false, err
			}
			repeat, err := parseEvalRepeat(value)
			if err != nil {
				return options, false, err
			}
			options.Repeat = repeat
		case arg == "--max-cost":
			if options.Mode != "bench" {
				return options, false, execUsageError{"--max-cost is only valid for eval bench"}
			}
			value, next, err := nextFlagValue(args, index, arg)
			if err != nil {
				return options, false, err
			}
			maxCost, err := parseEvalMaxCost(value)
			if err != nil {
				return options, false, err
			}
			options.MaxCost = &maxCost
			index = next
		case strings.HasPrefix(arg, "--max-cost="):
			if options.Mode != "bench" {
				return options, false, execUsageError{"--max-cost is only valid for eval bench"}
			}
			value, err := requiredInlineFlagValue(arg, "--max-cost")
			if err != nil {
				return options, false, err
			}
			maxCost, err := parseEvalMaxCost(value)
			if err != nil {
				return options, false, err
			}
			options.MaxCost = &maxCost
		case arg == "--agent-command":
			if options.Mode != "bench" {
				return options, false, execUsageError{"--agent-command is only valid for eval bench"}
			}
			if index+1 >= len(args) {
				return options, false, execUsageError{"--agent-command requires at least one argument"}
			}
			options.AgentCommand = append([]string{}, args[index+1:]...)
			index = len(args)
		case strings.HasPrefix(arg, "--agent-command="):
			if options.Mode != "bench" {
				return options, false, execUsageError{"--agent-command is only valid for eval bench"}
			}
			value, err := requiredInlineFlagValue(arg, "--agent-command")
			if err != nil {
				return options, false, err
			}
			options.AgentCommand = []string{value}
		case arg == "--keep-workspaces":
			if options.Mode != "bench" {
				return options, false, execUsageError{"--keep-workspaces is only valid for eval bench"}
			}
			options.KeepWorkspaces = true
		case arg == "--report-dir":
			if options.Mode != "run" && options.Mode != "bench" {
				return options, false, execUsageError{"--report-dir is only valid for eval run or eval bench"}
			}
			value, next, err := nextFlagValue(args, index, arg)
			if err != nil {
				return options, false, err
			}
			options.ReportDir = strings.TrimSpace(value)
			index = next
		case strings.HasPrefix(arg, "--report-dir="):
			if options.Mode != "run" && options.Mode != "bench" {
				return options, false, execUsageError{"--report-dir is only valid for eval run or eval bench"}
			}
			value, err := requiredInlineFlagValue(arg, "--report-dir")
			if err != nil {
				return options, false, err
			}
			options.ReportDir = strings.TrimSpace(value)
		case strings.HasPrefix(arg, "-"):
			return options, false, execUsageError{fmt.Sprintf("unknown eval flag %q", arg)}
		default:
			return options, false, execUsageError{fmt.Sprintf("unexpected eval argument %q", arg)}
		}
	}
	if options.SuitePath == "" {
		return options, false, execUsageError{"--suite requires a path"}
	}
	if options.Mode == "run" && options.WorkspacePath == "" {
		return options, false, execUsageError{"--workspace requires a path for eval run"}
	}
	return options, false, nil
}

func appendAgentEvalModel(models []string, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return models
	}
	for _, model := range models {
		if model == value {
			return models
		}
	}
	return append(models, value)
}

func appendAgentEvalModels(models []string, value string) []string {
	for _, model := range strings.Split(value, ",") {
		models = appendAgentEvalModel(models, model)
	}
	return models
}

func parseEvalTimeout(value string) (time.Duration, error) {
	value = strings.TrimSpace(value)
	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0, execUsageError{fmt.Sprintf("--timeout must be a Go duration such as 90s or 5m: %v", err)}
	}
	if duration < 0 {
		return 0, execUsageError{"--timeout must not be negative"}
	}
	return duration, nil
}

func parseEvalRepeat(value string) (int, error) {
	repeat, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, execUsageError{"--repeat must be a positive integer"}
	}
	if repeat < 1 {
		return 0, execUsageError{"--repeat must be a positive integer"}
	}
	return repeat, nil
}

func parseEvalMaxCost(value string) (agenteval.CostAmount, error) {
	cost, err := agenteval.ParseCostAmount(value)
	if err != nil {
		return agenteval.CostAmount{}, execUsageError{"--max-cost must be an amount followed by a three-letter currency, such as 65BRL"}
	}
	return cost, nil
}

func formatAgentEvalReport(report agentEvalReport) string {
	lines := []string{
		"QG agent eval",
		"suite: " + report.Suite,
	}
	if report.Name != "" {
		lines = append(lines, "name: "+report.Name)
	}
	if report.TaskID != "" {
		lines = append(lines, "task: "+report.TaskID)
	}
	if report.Checks > 0 {
		lines = append(lines, fmt.Sprintf("summary: %d tasks, %d checks", report.Tasks, report.Checks))
	} else {
		lines = append(lines, fmt.Sprintf("summary: %d total, %d passed, %d failed, %d blocked, %d errors", report.Total, report.Passed, report.Failed, report.Blocked, report.Errors))
	}
	status := strings.TrimSpace(report.Status)
	if status == "" {
		if report.OK {
			status = "passed"
		} else {
			status = "failed"
		}
	}
	lines = append(lines, "status: "+status)
	if report.Benchmark != nil {
		lines = append(lines, fmt.Sprintf("hit-rate: %.1f%%", report.Benchmark.Summary.HitRate*100))
		if report.Benchmark.Partial {
			lines = append(lines, "partial: "+report.Benchmark.PartialReason)
		}
		for _, cost := range report.Benchmark.Metrics.Costs {
			lines = append(lines, fmt.Sprintf("cost: %.4f %s", cost.Amount, cost.Currency))
		}
	}
	if report.WorkRoot != "" {
		lines = append(lines, "work-root: "+report.WorkRoot)
	}
	if report.ReportPath != "" {
		lines = append(lines, "report: "+report.ReportPath)
	}
	if report.Truncated {
		lines = append(lines, "note: agent output was truncated")
	}
	if len(report.Failures) > 0 {
		lines = append(lines, "failures:")
	}
	for _, failure := range report.Failures {
		detail := strings.TrimSpace(failure.ID)
		message := strings.TrimSpace(failure.Message)
		if detail == "" {
			detail = "failure"
		}
		if message != "" {
			detail += " - " + message
		}
		lines = append(lines, "  "+detail)
	}
	return strings.Join(lines, "\n")
}

func writeAgentEvalHelp(w io.Writer) error {
	_, err := fmt.Fprint(w, `Uso:
  qg eval --suite <path> [flags]
  qg eval run --suite <path> [flags]
  qg eval bench --suite <path> [flags] [--model <id>]
      [--agent-command <argv...>]

Valida suítes offline de eval, pontua uma pasta de trabalho existente ou
compara um comando de agente com pastas de trabalho de referência.

Opções:
      --suite <path>          Arquivo JSON da suíte de eval
      --task <id>             Executa uma tarefa (eval run ou eval bench)
      --workspace <path>      Pasta de trabalho para pontuação local (só eval
                              run, obrigatório)
      --work-root <path>      Raiz para pastas de benchmark materializadas
                              (só eval bench)
      --repo <path>           Repositório git local para tarefas workspaceGit
                              (só eval bench)
      --model <id>            Modelo para matriz do eval bench; repetível
      --models <ids>          Modelos separados por vírgula (bench)
      --timeout <duration>    Timeout por rodada (ex. 90s, 5m)
      --repeat <n>            Repete cada tarefa n vezes em workspaces limpos
      --max-cost <valor>      Interrompe novas rodadas ao atingir o custo;
                              moeda explícita, ex. 65BRL ou 10USD
      --keep-workspaces       Mantém pastas do benchmark (só bench)
      --report-dir <path>     Grava agent-eval-report.json (eval run
                              ou eval bench)
      --agent-command <argv>  Comando do agente para bench; aceita {prompt},
                              {workspace}, {task_id} e {model}; último, pois
                              consome o resto dos argumentos
      --json                  Imprime a saída em JSON
  -h, --help                  Mostra esta ajuda
`)
	return err
}

func defaultRunAgentEval(ctx context.Context, options agentEvalOptions) (agentEvalReport, error) {
	suite, err := agenteval.LoadSuite(options.SuitePath)
	if err != nil {
		return agentEvalReport{}, err
	}
	if options.Mode == "run" {
		report := (agenteval.Runner{}).Run(ctx, suite, agenteval.RunInput{
			TaskID:        options.TaskID,
			WorkspacePath: options.WorkspacePath,
		})
		return agentEvalReportFromRunner(suite, report), nil
	}
	if options.Mode == "bench" {
		workRoot, cleanup, err := agentEvalBenchWorkRoot(options)
		if err != nil {
			return agentEvalReport{}, err
		}
		if cleanup != "" {
			defer func() { _ = os.RemoveAll(cleanup) }()
		}
		harness := agenteval.Harness{}
		if len(options.AgentCommand) > 0 {
			harness.Agent = agenteval.CommandAgentRunner{Command: options.AgentCommand}
		}
		report := harness.Run(ctx, options.SuitePath, suite, agenteval.BenchmarkInput{
			TaskID:         options.TaskID,
			WorkRoot:       workRoot,
			RepoPath:       options.RepoPath,
			Models:         options.Models,
			KeepWorkspaces: options.KeepWorkspaces,
			Timeout:        options.Timeout,
			Repeat:         options.Repeat,
			MaxCost:        options.MaxCost,
		})
		converted := agentEvalReportFromBenchmark(suite, report)
		if options.KeepWorkspaces {
			converted.WorkRoot = workRoot
		}
		return converted, nil
	}
	checks := 0
	for _, task := range suite.Tasks {
		checks += agentEvalTaskCheckCount(task)
	}
	return agentEvalReport{
		Suite:  suite.ID,
		Name:   suite.Name,
		Status: "valid",
		OK:     true,
		Tasks:  len(suite.Tasks),
		Checks: checks,
	}, nil
}

func agentEvalBenchWorkRoot(options agentEvalOptions) (string, string, error) {
	workRoot := strings.TrimSpace(options.WorkRoot)
	if workRoot != "" {
		return workRoot, "", nil
	}
	created, err := os.MkdirTemp("", "qg-eval-")
	if err != nil {
		return "", "", agentEvalRuntimeError{fmt.Errorf("create benchmark work root: %w", err)}
	}
	if options.KeepWorkspaces {
		return created, "", nil
	}
	return created, created, nil
}

func agentEvalReportFromBenchmark(suite agenteval.Suite, report agenteval.BenchmarkReport) agentEvalReport {
	converted := agentEvalReport{
		Suite:     report.SuiteID,
		Name:      suite.Name,
		Status:    benchmarkStatus(report),
		OK:        report.OK,
		Tasks:     report.Summary.TotalTasks,
		Total:     report.Summary.TotalTasks,
		Passed:    report.Summary.PassedTasks,
		Failed:    report.Summary.FailedTasks,
		Blocked:   report.Summary.BlockedTasks,
		Errors:    report.Summary.ErrorTasks,
		Benchmark: &report,
	}
	if converted.Suite == "" {
		converted.Suite = suite.ID
	}
	if len(report.Tasks) == 1 {
		converted.TaskID = report.Tasks[0].TaskID
	}
	for _, task := range report.Tasks {
		if task.Agent.Truncated {
			converted.Truncated = true
		}
		converted.Failures = append(converted.Failures, agentEvalFailuresFromTaskReport(task, report.Repeat > 1)...)
	}
	return converted
}

func benchmarkStatus(report agenteval.BenchmarkReport) string {
	if report.Partial {
		return "partial"
	}
	switch {
	case report.Summary.BlockedTasks > 0:
		return string(agenteval.StatusBlocked)
	case report.Summary.ErrorTasks > 0:
		return string(agenteval.StatusError)
	case report.Summary.FailedTasks > 0:
		return string(agenteval.StatusFail)
	default:
		return string(agenteval.StatusPass)
	}
}

func agentEvalFailuresFromTaskReport(task agenteval.BenchmarkTaskReport, includeRound bool) []agentEvalFailure {
	failures := []agentEvalFailure{}
	seen := map[string]struct{}{}
	appendUnique := func(id string, message string) {
		key := strings.TrimSpace(id) + "\x00" + strings.TrimSpace(message)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		failures = append(failures, agentEvalFailure{ID: id, Message: message})
	}
	taskID := benchmarkFailureTaskID(task, includeRound)
	if task.Agent.Error != "" {
		appendUnique(taskID, task.Agent.Error)
	}
	for _, result := range task.Report.Results {
		if result.Status == agenteval.StatusPass {
			continue
		}
		id := taskID
		if result.ID != "" {
			id += "." + result.ID
		}
		appendUnique(id, agentEvalResultMessage(result))
	}
	if task.Report.Error != "" {
		appendUnique(taskID, task.Report.Error)
	}
	return failures
}

func benchmarkFailureTaskID(task agenteval.BenchmarkTaskReport, includeRound bool) string {
	id := task.TaskID
	if task.Model != "" {
		id = task.Model + "." + id
	}
	if includeRound && task.Round > 0 {
		id += fmt.Sprintf(".round%d", task.Round)
	}
	return id
}

func agentEvalReportFromRunner(suite agenteval.Suite, report agenteval.Report) agentEvalReport {
	converted := agentEvalReport{
		Suite:   report.SuiteID,
		Name:    suite.Name,
		TaskID:  report.TaskID,
		Status:  string(report.Status),
		OK:      report.OK,
		Total:   report.Summary.Total,
		Passed:  report.Summary.Passed,
		Failed:  report.Summary.Failed,
		Blocked: report.Summary.Blocked,
		Errors:  report.Summary.Errors,
	}
	if converted.Suite == "" {
		converted.Suite = suite.ID
	}
	if report.Error != "" {
		converted.Failures = append(converted.Failures, agentEvalFailure{
			ID:      "task",
			Message: report.Error,
		})
	}
	for _, result := range report.Results {
		if result.Status == agenteval.StatusPass {
			continue
		}
		converted.Failures = append(converted.Failures, agentEvalFailure{
			ID:      result.ID,
			Message: agentEvalResultMessage(result),
		})
	}
	return converted
}

func agentEvalResultMessage(result agenteval.Result) string {
	for _, value := range []string{result.Message, result.Stderr, string(result.Status)} {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}

func writeAgentEvalReportFile(reportDir string, report agentEvalReport) error {
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(report.ReportPath, append(data, '\n'), 0o644)
}

func agentEvalTaskCheckCount(task agenteval.Task) int {
	checks := len(task.VerificationCommands) + 1
	if len(task.ForbiddenChangedFiles) > 0 {
		checks++
	}
	if len(task.ContextChecks.RequiredFiles) > 0 || len(task.ContextChecks.ForbiddenFiles) > 0 {
		checks++
	}
	if len(task.RequiredTraceEvents) > 0 {
		checks++
	}
	return checks
}
