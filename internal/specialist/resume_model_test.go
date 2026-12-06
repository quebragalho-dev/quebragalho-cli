package specialist

import (
	"context"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/streamjson"
)

func argValue(args []string, flag string) (string, bool) {
	for index, arg := range args {
		if arg == flag && index+1 < len(args) {
			return args[index+1], true
		}
	}
	return "", false
}

func pinnedManifest(model string, effort string) Manifest {
	return Manifest{
		Metadata: Metadata{
			Name:            "skim",
			Description:     "Bounded read-only lookups.",
			Model:           model,
			ReasoningEffort: effort,
			Tools:           []string{"read_file"},
		},
		SystemPrompt:  "Find the thing and stop.",
		ResolvedTools: []string{"read_file"},
	}
}

func TestAResumedSpecialistKeepsItsPinnedModel(t *testing.T) {
	manifest := pinnedManifest("claude-haiku-4.5", "")

	fresh, err := (Executor{}).BuildArgs(BuildArgsInput{
		Manifest:     manifest,
		Prompt:       "find the thing",
		CurrentDepth: 0,
		ParentModel:  "claude-opus-4.1",
	})
	if err != nil {
		t.Fatalf("BuildArgs: %v", err)
	}
	freshModel, ok := argValue(fresh.Args, "--model")
	if !ok || freshModel != "claude-haiku-4.5" {
		t.Fatalf("SETUP INVALID: the fresh path passed --model %q (present=%t), want the manifest's model", freshModel, ok)
	}

	resumed, err := (Executor{}).BuildResumeArgs(BuildResumeArgsInput{
		SessionID:    "01HZZZZZZZZZZZZZZZZZZZZZZZ",
		Prompt:       "keep going",
		CurrentDepth: 0,
		Manifest:     manifest,
		ParentModel:  "claude-opus-4.1",
	})
	if err != nil {
		t.Fatalf("BuildResumeArgs: %v", err)
	}
	resumedModel, ok := argValue(resumed.Args, "--model")
	if !ok {
		t.Fatalf("a resumed specialist carries no --model at all, so it reverts to the parent's configured model: %v", resumed.Args)
	}
	if resumedModel != "claude-haiku-4.5" {
		t.Fatalf("a resumed specialist runs on %q, want the manifest's pinned %q", resumedModel, "claude-haiku-4.5")
	}
}

func TestAResumedSpecialistWithNoPinInheritsTheParentModel(t *testing.T) {
	resumed, err := (Executor{}).BuildResumeArgs(BuildResumeArgsInput{
		SessionID:    "01HZZZZZZZZZZZZZZZZZZZZZZZ",
		Prompt:       "keep going",
		CurrentDepth: 0,
		Manifest:     pinnedManifest("", ""),
		ParentModel:  "claude-opus-4.1",
	})
	if err != nil {
		t.Fatalf("BuildResumeArgs: %v", err)
	}
	model, ok := argValue(resumed.Args, "--model")
	if !ok || model != "claude-opus-4.1" {
		t.Fatalf("a resumed specialist with no pinned model passed --model %q (present=%t), want the parent's", model, ok)
	}
}

func TestAResumedSpecialistFollowsTheSameReasoningEffortRule(t *testing.T) {
	t.Run("pinned model does not inherit parent effort", func(t *testing.T) {
		resumed, err := (Executor{}).BuildResumeArgs(BuildResumeArgsInput{
			SessionID:             "01HZZZZZZZZZZZZZZZZZZZZZZZ",
			Prompt:                "keep going",
			CurrentDepth:          0,
			Manifest:              pinnedManifest("claude-haiku-4.5", ""),
			ParentModel:           "claude-opus-4.1",
			ParentReasoningEffort: "high",
		})
		if err != nil {
			t.Fatalf("BuildResumeArgs: %v", err)
		}
		if effort, ok := argValue(resumed.Args, "--reasoning-effort"); ok {
			t.Fatalf("a manifest that pinned its own model inherited the parent's effort %q", effort)
		}
	})

	t.Run("no pinned model inherits parent effort", func(t *testing.T) {
		resumed, err := (Executor{}).BuildResumeArgs(BuildResumeArgsInput{
			SessionID:             "01HZZZZZZZZZZZZZZZZZZZZZZZ",
			Prompt:                "keep going",
			CurrentDepth:          0,
			Manifest:              pinnedManifest("", ""),
			ParentModel:           "claude-opus-4.1",
			ParentReasoningEffort: "high",
		})
		if err != nil {
			t.Fatalf("BuildResumeArgs: %v", err)
		}
		effort, ok := argValue(resumed.Args, "--reasoning-effort")
		if !ok || effort != "high" {
			t.Fatalf("a manifest pinning nothing passed --reasoning-effort %q (present=%t), want the parent's", effort, ok)
		}
	})
}

func TestBothBuildersPlaceTheModelBeforeTheAutonomyFlag(t *testing.T) {
	manifest := pinnedManifest("claude-haiku-4.5", "")
	fresh, err := (Executor{}).BuildArgs(BuildArgsInput{Manifest: manifest, Prompt: "go", CurrentDepth: 0})
	if err != nil {
		t.Fatalf("BuildArgs: %v", err)
	}
	resumed, err := (Executor{}).BuildResumeArgs(BuildResumeArgsInput{
		SessionID: "01HZZZZZZZZZZZZZZZZZZZZZZZ", Prompt: "go", CurrentDepth: 0, Manifest: manifest,
	})
	if err != nil {
		t.Fatalf("BuildResumeArgs: %v", err)
	}
	for _, argv := range [][]string{fresh.Args, resumed.Args} {
		model := indexOf(argv, "--model")
		auto := indexOf(argv, "--auto")
		if model < 0 || auto < 0 || model > auto {
			t.Fatalf("--model at %d, --auto at %d in %s", model, auto, strings.Join(argv, " "))
		}
	}
}

func indexOf(args []string, want string) int {
	for index, arg := range args {
		if arg == want {
			return index
		}
	}
	return -1
}

func TestRunResumePassesTheParentModelThroughToTheChild(t *testing.T) {
	store := sessions.NewStore(sessions.StoreOptions{RootDir: t.TempDir()})
	parent, err := store.Create(sessions.CreateInput{SessionID: "parent_session"})
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	if _, err := store.Create(sessions.CreateInput{
		SessionID:       "child_task",
		SessionKind:     sessions.SessionKindChild,
		Tag:             SessionTagSpecialist,
		Depth:           1,
		ParentSessionID: parent.SessionID,
		AgentName:       "skim",
		TaskID:          "child_task",
	}); err != nil {
		t.Fatalf("create child: %v", err)
	}

	qg := 0
	var captured []string
	executor := Executor{
		BinaryPath:   "/usr/local/bin/qg",
		SessionStore: store,
		NewSessionID: func() (string, error) { return "child_task", nil },
		Load: func(LoadOptions) (LoadResult, error) {
			return LoadResult{Specialists: []Manifest{pinnedManifest("", "")}}, nil
		},
		RunChild: func(_ context.Context, _ string, args []string, _ func(streamjson.Event)) (ChildRunResult, error) {
			captured = append([]string(nil), args...)
			return ChildRunResult{
				Events: []streamjson.Event{
					{Type: streamjson.EventRunStart, RunID: "run_1", SessionID: "child_task"},
					{Type: streamjson.EventFinal, RunID: "run_1", Text: "done"},
					{Type: streamjson.EventRunEnd, RunID: "run_1", Status: "success", ExitCode: &qg},
				},
			}, nil
		},
	}

	if _, err := executor.Run(context.Background(), TaskParameters{
		Name:   "skim",
		Prompt: "keep going",
		Resume: "child_task",
	}, TaskRunOptions{
		ParentSessionID: parent.SessionID,
		ParentModel:     "claude-opus-4.1",
	}); err != nil {
		t.Fatalf("Run(resume): %v", err)
	}

	if index := indexOf(captured, "--resume"); index < 0 {
		t.Fatalf("SETUP INVALID: the child was not resumed: %v", captured)
	}
	model, ok := argValue(captured, "--model")
	if !ok {
		t.Fatalf("the resumed child was launched with no --model, so it runs on whatever the config default resolves to: %v", captured)
	}
	if model != "claude-opus-4.1" {
		t.Fatalf("the resumed child was launched with --model %q, want the parent's %q", model, "claude-opus-4.1")
	}
}

func TestRunFreshPassesTheParentModelThroughToTheChild(t *testing.T) {
	store := sessions.NewStore(sessions.StoreOptions{RootDir: t.TempDir()})
	parent, err := store.Create(sessions.CreateInput{SessionID: "parent_session"})
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}

	qg := 0
	var captured []string
	executor := Executor{
		BinaryPath:   "/usr/local/bin/qg",
		SessionStore: store,
		NewSessionID: func() (string, error) { return "child_task", nil },
		Load: func(LoadOptions) (LoadResult, error) {
			return LoadResult{Specialists: []Manifest{pinnedManifest("", "")}}, nil
		},
		RunChild: func(_ context.Context, _ string, args []string, _ func(streamjson.Event)) (ChildRunResult, error) {
			captured = append([]string(nil), args...)
			return ChildRunResult{
				Events: []streamjson.Event{
					{Type: streamjson.EventRunStart, RunID: "run_1", SessionID: "child_task"},
					{Type: streamjson.EventFinal, RunID: "run_1", Text: "done"},
					{Type: streamjson.EventRunEnd, RunID: "run_1", Status: "success", ExitCode: &qg},
				},
			}, nil
		},
	}

	if _, err := executor.Run(context.Background(), TaskParameters{
		Name:   "skim",
		Prompt: "find the thing",
	}, TaskRunOptions{
		ParentSessionID: parent.SessionID,
		ParentModel:     "claude-opus-4.1",
	}); err != nil {
		t.Fatalf("Run(fresh): %v", err)
	}

	if indexOf(captured, "--resume") >= 0 {
		t.Fatalf("SETUP INVALID: the child was resumed rather than freshly spawned: %v", captured)
	}
	model, ok := argValue(captured, "--model")
	if !ok || model != "claude-opus-4.1" {
		t.Fatalf("the fresh child was launched with --model %q (present=%t), want the parent's", model, ok)
	}
}
