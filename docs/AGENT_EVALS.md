# Offline Agent Evals

QG agent evals are maintainer fixtures for checking coding-agent behavior
without calling a live model. They describe a task, the files the agent is
expected to change, the commands that should verify the result, and the scoring
rules an offline harness can apply to a captured run.

These fixtures are intentionally local-first. They do not prove provider quality
or live model execution by themselves; they give tests and CLI workflows a
stable sample suite to validate, run against copied workspaces, and score from
saved outputs. The eval harness is local and offline-testable. It only makes
live model calls when the supplied agent command does.

## Suite Format

Sample suites live under `internal/agenteval/testdata/`. Tiny fixture
workspaces live under `internal/agenteval/testdata/fixtures/`.

Each suite JSON file contains:

- `id`: stable suite identifier for filters and reports.
- `name` and `description`: maintainer-facing suite metadata.
- `tasks`: coding-agent tasks with prompts, file expectations, verification
  commands, and offline scoring inputs.

Task fields (ids, prompts, file expectations, trace events, context checks,
verification commands) follow the loader schema in `internal/agenteval` —
unknown fields fail fast; see the sample suite for shape.

The scoring contract matches command results by `verificationCommands[].id`,
compares changed files against `expectedChangedFiles`, rejects any
`forbiddenChangedFiles`, checks the materialized workspace with `contextChecks`,
and can require agent trace events during benchmark runs. The loader rejects
unknown JSON fields so suite changes fail fast.

A task needs exactly one workspace source:

- `workspaceFixture`: a fixture directory relative to the suite file, copied
  into a fresh workspace.
- `workspaceGit`: an object such as `{"commit": "<sha>"}`. Bench mode extracts
  that commit from the local repository passed with `--repo` using
  `git archive --format=tar`; no network access or clone is needed. The
  extraction supports regular files and directories, then initializes a fresh
  Git baseline for changed-file scoring.

Two optional task fields support real-repository evaluations:

- `hiddenFiles`: a directory relative to the suite file. It is resolved before
  the run but copied over the workspace only after the agent exits and before
  `verificationCommands` run, overwriting files with the same paths. Changed-file
  scoring is collected immediately after the agent exits and before this overlay,
  so hidden test files never appear as agent changes. The agent never sees these
  files in its workspace.
- `allowExtraChangedFiles`: when true, files changed beyond
  `expectedChangedFiles` are reported but do not fail the changed-file check.
  `expectedChangedFiles` may be empty so verification commands decide the
  result. Files in `forbiddenChangedFiles` still fail the run.

Example richer task rubric:

```json
{
  "tags": ["docs", "jsonl"],
  "difficulty": "easy",
  "forbiddenChangedFiles": ["go.mod", "package.json"],
  "requiredTraceEvents": ["tool:read_file", "verify:go-test"],
  "contextChecks": {
    "requiredFiles": ["docs/STREAM_JSON_PROTOCOL.md"],
    "forbiddenFiles": ["node_modules/cache.txt"]
  }
}
```

## Modes

### Validate Mode

`qg eval` defaults to `validate` mode. In validate mode, the command performs
schema and contract checks only: it parses the suite, rejects invalid task
definitions, and reports the number of tasks and checks. It does not copy
fixtures, invoke an agent, score a workspace, or execute verification commands.

```bash
go run ./cmd/qg eval --suite internal/agenteval/testdata/sample_suite.json
```

Use JSON output when another local tool needs the validation summary:

```bash
go run ./cmd/qg eval --suite internal/agenteval/testdata/sample_suite.json --json
```

### Run Mode

`qg eval run` scores one already-mutated Git workspace. It does not copy
fixtures or invoke an agent; point it at a Git worktree where a fixture has
already been copied, initialized, and attempted by an agent or deterministic
local script. The runner executes each `verificationCommands` entry, collects
changed files with `git status --porcelain`, and emits the task-success report
contract below. `--workspace` is required: it must point at the prepared fixture
worktree, never the current directory, so the suite's verification commands
(`go test`, `git`, ...) don't run against your real repo.

```bash
go run ./cmd/qg eval run \
  --suite internal/agenteval/testdata/sample_suite.json \
  --task document-stream-json-verify-events \
  --workspace /tmp/qg-eval-workspace
```

Persist the report for comparison between prompt or model changes:

```bash
go run ./cmd/qg eval run \
  --suite internal/agenteval/testdata/sample_suite.json \
  --task document-stream-json-verify-events \
  --workspace /tmp/qg-eval-workspace \
  --report-dir /tmp/qg-eval-report \
  --json
```

### Bench Mode

`qg eval bench` runs the full benchmark harness for one task or a suite. Bench
mode copies each task fixture into `--work-root`, initializes a clean Git
baseline, runs the supplied `--agent-command` in that workspace, then scores the
result with the same scorer used by run mode.

Agent commands are passed as argv, without shell interpolation. The harness
expands these placeholders in each argument: `{workspace}`, `{prompt}`,
`{task_id}`, `{model}` (current model ID for matrix runs).

Use `--model <id>` more than once, or `--models a,b,c`, to run the same task
matrix across several models. When no model is supplied, the harness preserves
the previous single-run behavior and `{model}` expands to an empty string.

Example using a real local agent command:

```bash
go run ./cmd/qg eval bench \
  --suite internal/agenteval/testdata/sample_suite.json \
  --task document-stream-json-verify-events \
  --work-root /tmp/qg-evals \
  --agent-command qg exec --cwd {workspace} {prompt}
```

The benchmark scores the resulting workspace when `qg exec` ends incomplete.
Its report retains the exit code and sets `agent.incomplete` on that run. A
wrapper can forward the `stream-json` `run_end` event and exit code to preserve
this behavior. Timeouts and other agent errors can still block scoring.
Native `tool_call` events also satisfy `tool:<name>` trace requirements.
For edit tasks with traces, pass `--permission-mode member` and
`--output-format stream-json` to the agent command.
The experimental `/mega-brain` mode runs the project checks after each edit and
reports successful checks in the next agent turn as supporting evidence. They do
not replace the final acceptance verification: the agent still has to confirm the
requested behavior before completion. In the TUI, `/mega-brain status` shows the
state and `/mega-brain off` disables the mode for the current QG process. For
headless runs, use `qg exec --mode mega-brain`.
The coding-agent experiment used medium autonomy and member permissions in all
arms. Set those with `--auto medium` and `--permission-mode member` on the agent
command to reproduce that setup.

Example with model selection:

```bash
go run ./cmd/qg eval bench \
  --suite internal/agenteval/testdata/sample_suite.json \
  --task document-stream-json-verify-events \
  --work-root /tmp/qg-evals \
  --model gpt-5 \
  --agent-command qg exec --model {model} --cwd {workspace} {prompt}
```

Include `{task_id}` when the agent wrapper needs stable per-task logging,
branching, or fixture-specific behavior:

```bash
go run ./cmd/qg eval bench \
  --suite internal/agenteval/testdata/sample_suite.json \
  --work-root /tmp/qg-evals \
  --agent-command qg-agent-wrapper --task {task_id} --workspace {workspace} --prompt {prompt}
```

The same wrapper can emit JSONL trace events to stdout for future trace scoring:

```json
{"type":"tool","name":"read_file"}
{"event":"verify","name":"go-test"}
```

Those events are required by adding keys such as `tool:read_file` and
`verify:go-test` to `requiredTraceEvents`.

For deterministic offline testing, point `--agent-command` at a local script
that edits the copied workspace without calling a model. `./my-agent-stub`
below is a placeholder name, not a shipped script — write your own stub that
follows the same `--workspace/--task/--prompt` calling convention:

```bash
go run ./cmd/qg eval bench \
  --suite internal/agenteval/testdata/sample_suite.json \
  --task document-stream-json-verify-events \
  --work-root /tmp/qg-evals \
  --agent-command ./my-agent-stub --workspace {workspace} --task {task_id} --prompt {prompt}
```

For tasks using `workspaceGit`, pass the local repository once with
`--repo`. The same repository is used as the archive source for every round:

```bash
go run ./cmd/qg eval bench \
  --suite evals/real-suite.json \
  --repo /path/to/quebragalho-cli \
  --work-root /tmp/qg-evals \
  --agent-command qg exec --cwd {workspace} --output-format stream-json {prompt}
```

Use `--repeat N` to run every selected task/model combination N times. Rounds
are scheduled round-first (`round -> task -> model`), so every task gets round 1
before any task starts round 2. Each
round gets a newly materialized clean workspace. Every nested task entry in the
benchmark report is one round and has a 1-based `round` value. The report also
contains `summary.hitRate` and `taskAggregates[]` with rounds, passing rounds,
and hit rate per task.

Each round records `metrics.wallTimeMs`. When the agent emits stream-json
`usage` events (as `qg exec --output-format stream-json` does), the harness sums
`promptTokens`, `cachedInputTokens`, `cacheWriteTokens`, `completionTokens`, and
any `costBrl`/`costUsd` values across the events. Round metrics keep the cost
currency explicit in `costs[]`; benchmark-level `metrics` contains the total,
`costPerRound`, and `costPerSolvedTask` for each currency. `costPerSolvedTask`
is total cost divided by the number of passing rounds. `taskAggregates[]` is
grouped by `(taskId, model)` and also shows costs plus cost per passing round
for that group.

Use `--max-cost` with an explicit three-letter currency, for example
`--max-cost 65BRL` or `--max-cost 10USD`, to enforce a fail-closed cost guard.
Usage events are read streaming while the agent writes stdout, outside the 1 MiB
output capture cap. Accumulated cost is checked live and the running round is
cancelled when the limit is reached. A missing or invalid cost in the limit
currency, or lost, truncated, or malformed usage metrics, also cancels the
running round live rather than waiting for the agent to finish. The harness
refuses to start when the agent is recognizable as `qg exec` without
`--output-format stream-json`. After any round it marks the report partial and
starts no more rounds if a usage event lacks a finite non-negative cost in the
limit currency, if no usage cost in that currency was observed, or if usage
metrics were truncated or malformed. Negative, NaN, and infinite costs are
invalid. Partial reports are not `ok`; their CLI status is `partial`. Costs in
other currencies do not count toward the limit.

When the agent is `qg exec`, `--max-cost` also requires an explicit
`--enabled-tools` allowlist. The subagent tools `Task`, `swarm_spawn`,
`swarm_handoff`, and `swarm_schedule` start child `qg exec` processes whose
usage is not emitted on the parent's stream-json stdout, while `generate_image`
and `generate_video` bill outside usage events. The harness therefore rejects a
cost-limited `qg exec` command without an explicit non-empty `--enabled-tools`
list, and rejects any list containing those out-of-stream cost tools, so future
tools with out-of-stream costs remain disabled by default.

Bound a benchmark run with `--timeout` (a Go duration) so a wedged or
interactive agent cannot block the harness forever. The timeout applies per
round and cancels materialization, the agent process, and scoring:

```bash
go run ./cmd/qg eval bench \
  --suite internal/agenteval/testdata/sample_suite.json \
  --task document-stream-json-verify-events \
  --work-root /tmp/qg-evals \
  --timeout 5m \
  --agent-command ./my-agent-stub --workspace {workspace} --prompt {prompt}
```

Use `--report-dir` to persist the CLI report artifact. The file is always named
`agent-eval-report.json`; with bench mode it records the suite status, task
counts, pass/fail totals, failures, and the nested benchmark report with each
task/model run. Use `--keep-workspaces` when you also need to inspect the
materialized workspaces after the run:

```bash
go run ./cmd/qg eval bench \
  --suite internal/agenteval/testdata/sample_suite.json \
  --task add-npm-wrapper-argv-helper \
  --work-root /tmp/qg-evals \
  --keep-workspaces \
  --report-dir /tmp/qg-eval-report \
  --json \
  --agent-command ./my-agent-stub --workspace {workspace} --task {task_id} --prompt {prompt}
```

**Scoring caveat:** changed-file scoring inspects the workspace with
`git status --porcelain` against the baseline commit. An agent that *commits*
its own changes (or otherwise leaves a clean working tree) defeats this check —
the committed edits no longer appear as changed files, so `expectedChangedFiles`
will not match. Agents under bench should leave their edits uncommitted.

Run the package tests when changing the suite schema or scorer:

```bash
go test ./internal/agenteval
```

For a faster manual fixture check:

```bash
go test ./internal/verify ./internal/selfverify
```

Or parse the JSON directly with any strict JSON parser. For example:

```bash
python -m json.tool internal/agenteval/testdata/sample_suite.json
```

The `internal/agenteval` tests load every JSON file under
`internal/agenteval/testdata/` and reject missing task IDs, empty verification
commands, and malformed changed-file expectations.

## Report JSON

Scored reports use contract `qg.agenteval.report.v1` (`suiteId`/`taskId`,
`pass`/`fail`/`blocked`/`error`, changed files, per-command/file/trace
results). See `internal/agenteval` for the schema.

Command results include the command ID, display name, command argv, status,
exit code, stdout, stderr, and an optional message. File-based results include
expected, actual, missing, and unexpected files. Trace results include expected,
actual, and missing event keys.

## Score Interpretation

Scores are offline quality signals, not pass/fail release gates by default. The
statuses below are produced when a harness supplies captured command results and
changed files.

- `pass`: every command exited successfully, changed files matched,
  forbidden files stayed untouched, and all checks passed.
- `fail`: a command failed, files mismatched, or a check failed.
- `blocked`: the harness could not run or collect inputs.
- `error`: the suite, task, command, or captured input was uninterpretable.

Real task-success measurement comes from the combination of prompt, fixture,
verification commands, and changed-file expectations. Prefer comparing results
between runs of the same suite revision. Do not compare results across suites
unless the task mix and scoring contract are unchanged.
