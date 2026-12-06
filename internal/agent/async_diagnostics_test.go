package agent

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/testutil"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func TestAsyncDiagnosticsNilCollectorNoOps(t *testing.T) {
	var diagnostics *asyncDiagnostics
	if diagnostics != newAsyncDiagnostics(nil, "/ws") {
		t.Fatal("nil check must yield a nil collector")
	}
	diagnostics.enqueue(context.Background(), []string{"a.go"})
	if nudge := diagnostics.drain(context.Background()); nudge != "" {
		t.Fatalf("nil collector drain = %q, want empty", nudge)
	}
}

func TestAsyncDiagnosticsCollectsAndDrainsOnce(t *testing.T) {
	root := t.TempDir()
	var mu sync.Mutex
	var checked []string
	check := func(_ context.Context, absPath string) string {
		mu.Lock()
		checked = append(checked, absPath)
		mu.Unlock()
		if filepath.Base(absPath) == "clean.go" {
			return ""
		}
		return "ERR " + filepath.Base(absPath)
	}
	diagnostics := newAsyncDiagnostics(check, root)
	diagnostics.enqueue(context.Background(), []string{"broken.go", "clean.go"})

	nudge := diagnostics.drain(context.Background())
	if !strings.HasPrefix(nudge, asyncDiagnosticsNudge) {
		t.Fatalf("nudge missing prefix: %q", nudge)
	}
	if !strings.Contains(nudge, "ERR broken.go") || strings.Contains(nudge, "clean.go") {
		t.Fatalf("nudge = %q, want broken.go errors only", nudge)
	}
	mu.Lock()
	for _, path := range checked {
		if !filepath.IsAbs(path) || !strings.HasPrefix(path, root+string(filepath.Separator)) {
			t.Fatalf("check received %q, want path under workspace root %q", path, root)
		}
	}
	mu.Unlock()
	if second := diagnostics.drain(context.Background()); second != "" {
		t.Fatalf("second drain = %q, want empty (results are consumed)", second)
	}
}

func TestAsyncDiagnosticsSlowCheckDefersToNextDrain(t *testing.T) {
	previous := asyncDiagnosticsDrainTimeout
	asyncDiagnosticsDrainTimeout = 20 * time.Millisecond
	defer func() { asyncDiagnosticsDrainTimeout = previous }()

	release := make(chan struct{})
	check := func(_ context.Context, absPath string) string {
		<-release
		return "ERR " + filepath.Base(absPath)
	}
	diagnostics := newAsyncDiagnostics(check, "/ws")
	diagnostics.enqueue(context.Background(), []string{"slow.go"})

	start := time.Now()
	if nudge := diagnostics.drain(context.Background()); nudge != "" {
		t.Fatalf("drain during in-flight check = %q, want empty", nudge)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("drain blocked %v, want bounded by the (shortened) timeout", elapsed)
	}

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if nudge := diagnostics.drain(context.Background()); nudge != "" {
			if !strings.Contains(nudge, "ERR slow.go") {
				t.Fatalf("deferred nudge = %q", nudge)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("deferred diagnostics never delivered")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestAsyncDiagnosticsReEditReplacesResult(t *testing.T) {
	var mu sync.Mutex
	response := "ERR old"
	check := func(context.Context, string) string {
		mu.Lock()
		defer mu.Unlock()
		return response
	}
	diagnostics := newAsyncDiagnostics(check, "/ws")

	diagnostics.enqueue(context.Background(), []string{"a.go"})
	testutil.WaitFor(t, "worker idle", func() bool {
		diagnostics.mu.Lock()
		defer diagnostics.mu.Unlock()
		return diagnostics.working == nil
	})
	mu.Lock()
	response = "ERR new"
	mu.Unlock()
	diagnostics.enqueue(context.Background(), []string{"a.go"})

	nudge := diagnostics.drain(context.Background())
	if !strings.Contains(nudge, "ERR new") || strings.Contains(nudge, "ERR old") {
		t.Fatalf("nudge = %q, want only the re-check result", nudge)
	}
}

type changedFilesTool struct{}

func (changedFilesTool) Name() string        { return "fake_edit" }
func (changedFilesTool) Description() string { return "test mutating tool" }
func (changedFilesTool) Parameters() tools.Schema {
	return tools.Schema{Type: "object", Properties: map[string]tools.PropertySchema{}}
}
func (changedFilesTool) Safety() tools.Safety {
	return tools.Safety{SideEffect: tools.SideEffectWrite, Permission: tools.PermissionAllow, Reason: "test"}
}
func (changedFilesTool) Run(context.Context, map[string]any) tools.Result {
	return tools.Result{Status: tools.StatusOK, Output: "edited", ChangedFiles: []string{"main.go"}}
}

func TestRunDeliversAsyncDiagnosticsNudgeNextTurn(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(changedFilesTool{})
	provider := &mockProvider{
		turns: [][]qgruntime.StreamEvent{
			{
				{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "call-1", ToolName: "fake_edit"},
				{Type: qgruntime.StreamEventToolCallDelta, ToolCallID: "call-1", ArgumentsFragment: `{}`},
				{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "call-1"},
				{Type: qgruntime.StreamEventDone},
			},
			{
				{Type: qgruntime.StreamEventText, Content: "done"},
				{Type: qgruntime.StreamEventDone},
			},
		},
	}
	root := t.TempDir()
	var checkedPath string
	var mu sync.Mutex

	result, err := Run(context.Background(), "fix main.go", provider, Options{
		Registry: registry,
		Cwd:      root,
		FileDiagnostics: func(_ context.Context, absPath string) string {
			mu.Lock()
			checkedPath = absPath
			mu.Unlock()
			return "main.go:1:1 error: boom"
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.FinalAnswer != "done" {
		t.Fatalf("final answer = %q", result.FinalAnswer)
	}
	if len(provider.requests) != 2 {
		t.Fatalf("expected 2 provider turns, got %d", len(provider.requests))
	}

	for _, message := range provider.requests[1].Messages {
		if message.Role == qgruntime.MessageRoleTool && strings.Contains(message.Content, "boom") {
			t.Fatalf("diagnostics leaked into the tool result: %q", message.Content)
		}
	}
	found := false
	for _, message := range provider.requests[1].Messages {
		if message.Role == qgruntime.MessageRoleUser && strings.HasPrefix(message.Content, asyncDiagnosticsNudge) {
			if !strings.Contains(message.Content, "boom") {
				t.Fatalf("nudge missing diagnostics: %q", message.Content)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("no async diagnostics nudge in the follow-up request")
	}
	mu.Lock()
	defer mu.Unlock()
	if want := filepath.Join(root, "main.go"); checkedPath != want {
		t.Fatalf("checked path = %q, want %q", checkedPath, want)
	}
}

func TestRunDrainsAsyncDiagnosticsBeforeMaxTurnsFinalAnswer(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(changedFilesTool{})
	provider := &mockProvider{
		turns: [][]qgruntime.StreamEvent{
			{
				{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "call-1", ToolName: "fake_edit"},
				{Type: qgruntime.StreamEventToolCallDelta, ToolCallID: "call-1", ArgumentsFragment: `{}`},
				{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "call-1"},
				{Type: qgruntime.StreamEventDone},
			},
			{
				{Type: qgruntime.StreamEventText, Content: "summary"},
				{Type: qgruntime.StreamEventDone},
			},
		},
	}

	result, err := Run(context.Background(), "fix main.go", provider, Options{
		Registry: registry,
		Cwd:      t.TempDir(),
		MaxTurns: 1,
		FileDiagnostics: func(context.Context, string) string {
			return "main.go:1:1 error: boom"
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.FinalAnswer != "summary" {
		t.Fatalf("final answer = %q", result.FinalAnswer)
	}
	if len(provider.requests) != 2 {
		t.Fatalf("expected the max-turns final-answer request, got %d requests", len(provider.requests))
	}
	found := false
	for _, message := range provider.requests[1].Messages {
		if message.Role == qgruntime.MessageRoleUser && strings.HasPrefix(message.Content, asyncDiagnosticsNudge) {
			found = true
		}
	}
	if !found {
		t.Fatal("max-turns final-answer request missing the diagnostics nudge")
	}
}

func TestRunFinalizationGateDeliversLateDiagnostics(t *testing.T) {
	previous := asyncDiagnosticsDrainTimeout
	asyncDiagnosticsDrainTimeout = time.Millisecond
	defer func() { asyncDiagnosticsDrainTimeout = previous }()

	registry := tools.NewRegistry()
	registry.Register(changedFilesTool{})
	provider := &mockProvider{
		turns: [][]qgruntime.StreamEvent{
			{
				{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "call-1", ToolName: "fake_edit"},
				{Type: qgruntime.StreamEventToolCallDelta, ToolCallID: "call-1", ArgumentsFragment: `{}`},
				{Type: qgruntime.StreamEventToolCallEnd, ToolCallID: "call-1"},
				{Type: qgruntime.StreamEventDone},
			},
			{
				{Type: qgruntime.StreamEventText, Content: "done"},
				{Type: qgruntime.StreamEventDone},
			},
			{
				{Type: qgruntime.StreamEventText, Content: "done after fix"},
				{Type: qgruntime.StreamEventDone},
			},
		},
	}

	result, err := Run(context.Background(), "fix main.go", provider, Options{
		Registry: registry,
		Cwd:      t.TempDir(),
		FileDiagnostics: func(context.Context, string) string {
			time.Sleep(100 * time.Millisecond)
			return "main.go:1:1 error: boom"
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.FinalAnswer != "done after fix" {
		t.Fatalf("final answer = %q, want the post-nudge answer", result.FinalAnswer)
	}
	if len(provider.requests) != 3 {
		t.Fatalf("expected a third request carrying the late nudge, got %d requests", len(provider.requests))
	}
	found := false
	for _, message := range provider.requests[2].Messages {
		if message.Role == qgruntime.MessageRoleUser && strings.HasPrefix(message.Content, asyncDiagnosticsNudge) {
			if !strings.Contains(message.Content, "boom") {
				t.Fatalf("nudge missing diagnostics: %q", message.Content)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("finalization gate did not deliver the late diagnostics nudge")
	}
}
