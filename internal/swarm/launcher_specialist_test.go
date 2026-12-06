package swarm

import (
	"context"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/specialist"
	"github.com/quebragalho-dev/quebragalho-cli/internal/streamjson"
)

func TestSpecialistLauncherRunsUnregisteredSwarmAgent(t *testing.T) {
	qg := 0
	var ran bool
	var gotArgs []string
	executor := specialist.Executor{
		BinaryPath:   "/usr/local/bin/qg",
		NewSessionID: func() (string, error) { return "member_task", nil },
		Load: func(specialist.LoadOptions) (specialist.LoadResult, error) {
			return specialist.LoadResult{}, nil
		},
		RunChild: func(ctx context.Context, binaryPath string, args []string, progress func(streamjson.Event)) (specialist.ChildRunResult, error) {
			ran = true
			gotArgs = append([]string(nil), args...)
			return specialist.ChildRunResult{Events: []streamjson.Event{
				{Type: streamjson.EventRunStart, SessionID: "member_task"},
				{Type: streamjson.EventFinal, Text: "member done"},
				{Type: streamjson.EventRunEnd, Status: "success", ExitCode: &qg},
			}}, nil
		},
	}

	handle, err := NewSpecialistLauncher(executor).Launch(context.Background(), MemberSpec{
		ID:           "m1",
		TaskID:       "m1",
		AgentType:    "subagent",
		Team:         "probe",
		Task:         "count files",
		SystemPrompt: "You are a subagent spawned to complete a specific task.\n\nTask: count files",
	})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	res, err := handle.Wait()
	if err != nil {
		t.Fatalf("member run failed: %v", err)
	}
	if !ran {
		t.Fatal("member never executed (RunChild not called) — the catch-22 is back")
	}
	if !strings.Contains(res.Result, "member done") {
		t.Fatalf("unexpected member result: %q", res.Result)
	}
	if res.SessionID != "member_task" {
		t.Fatalf("session id = %q", res.SessionID)
	}
	if !strings.Contains(strings.Join(gotArgs, " "), "subagent") {
		t.Fatalf("member args missing agent type: %#v", gotArgs)
	}
}

func TestSpecialistLauncherMarksNonZeroExitAsFailed(t *testing.T) {
	four := 4
	executor := specialist.Executor{
		BinaryPath:   "/usr/local/bin/qg",
		NewSessionID: func() (string, error) { return "member_task", nil },
		Load: func(specialist.LoadOptions) (specialist.LoadResult, error) {
			return specialist.LoadResult{}, nil
		},
		RunChild: func(ctx context.Context, binaryPath string, args []string, progress func(streamjson.Event)) (specialist.ChildRunResult, error) {
			return specialist.ChildRunResult{
				Events: []streamjson.Event{
					{Type: streamjson.EventRunStart, SessionID: "member_task"},
					{Type: streamjson.EventFinal, Text: "i could not finish the objective"},
					{Type: streamjson.EventRunEnd, Status: "error", ExitCode: &four},
				},
				ExitCode: 4,
			}, nil
		},
	}

	handle, err := NewSpecialistLauncher(executor).Launch(context.Background(), MemberSpec{
		ID:           "m1",
		TaskID:       "m1",
		AgentType:    "subagent",
		Team:         "probe",
		Task:         "a task too big for the budget",
		SystemPrompt: "You are a subagent spawned to complete a specific task.",
	})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	res, err := handle.Wait()
	if err == nil {
		t.Fatal("a member that exited non-zero must be reported as FAILED, got nil error")
	}
	if !strings.Contains(err.Error(), "exit 4") {
		t.Fatalf("failure should carry the child report (exit 4), got %q", err.Error())
	}
	if res.SessionID != "member_task" {
		t.Fatalf("a failed member must keep its session id for drill-in, got %q", res.SessionID)
	}
}
