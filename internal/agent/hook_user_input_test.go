package agent

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/hooks"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
)

const hookCaptureEnv = "HOOKCAPTURE_DIR"

func TestHookCaptureMain(t *testing.T) {
	dir := os.Getenv(hookCaptureEnv)
	if dir == "" {
		t.Skip("helper process only")
	}
	payload, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(2)
	}
	file, err := os.CreateTemp(dir, "payload-*.json")
	if err != nil {
		os.Exit(2)
	}
	_, _ = file.Write(payload)
	_ = file.Close()
	os.Exit(0)
}

func capturingHooks(t *testing.T, events ...hooks.Event) (*hooks.Dispatcher, func() []map[string]any) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv(hookCaptureEnv, dir)
	var definitions []hooks.Definition
	for index, event := range events {
		definitions = append(definitions, hooks.Definition{
			ID:      "capture-" + strconv.Itoa(index),
			Event:   event,
			Command: exe,
			Args:    []string{"-test.run=^TestHookCaptureMain$"},
			Enabled: true,
		})
	}
	dispatcher := hooks.NewDispatcher(hooks.DispatcherOptions{Config: hooks.Config{Enabled: true, Hooks: definitions}, Cwd: dir})
	read := func() []map[string]any {
		files, err := filepath.Glob(filepath.Join(dir, "payload-*.json"))
		if err != nil {
			t.Fatal(err)
		}
		var payloads []map[string]any
		for _, name := range files {
			raw, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			var payload map[string]any
			if err := json.Unmarshal(raw, &payload); err != nil {
				t.Fatalf("hook payload %q is not JSON: %v", raw, err)
			}
			payloads = append(payloads, payload)
		}
		return payloads
	}
	return dispatcher, read
}

func samplePermissionRequest() PermissionRequest {
	return PermissionRequest{
		ToolCallID:     "call-9",
		ToolName:       "bash",
		Permission:     "prompt",
		PermissionMode: PermissionModeAsk,
		Reason:         "installs a package",
		Scope:          "command",
		Risk:           sandbox.Risk{Level: sandbox.RiskLevel("medium")},
		Args:           map[string]any{"command": "npm install left-pad"},
	}
}

func TestRequestPermissionFiresPermissionRequestHookBeforeWaiting(t *testing.T) {
	dispatcher, payloads := capturingHooks(t, hooks.EventPermissionRequest)
	var seenAtPrompt int
	options := Options{
		Hooks:     dispatcher,
		SessionID: "sess-1",
		Cwd:       "/work",
		OnPermissionRequest: func(context.Context, PermissionRequest) (PermissionDecision, error) {
			seenAtPrompt = len(payloads())
			return PermissionDecision{Action: PermissionDecisionDeny, Reason: "no"}, nil
		},
	}

	decision, err := requestPermission(context.Background(), samplePermissionRequest(), options)
	if err != nil || decision.Action != PermissionDecisionDeny {
		t.Fatalf("decision = %#v, err = %v; the hook must not alter the prompt outcome", decision, err)
	}
	if seenAtPrompt != 1 {
		t.Fatalf("hook payloads present when the prompt opened = %d, want 1 (hook runs BEFORE the wait)", seenAtPrompt)
	}
	got := payloads()
	if len(got) != 1 {
		t.Fatalf("payloads = %#v, want exactly one", got)
	}
	for key, want := range map[string]any{
		"event": "permissionRequest", "sessionId": "sess-1", "cwd": "/work", "toolCallId": "call-9",
		"tool": "bash", "permission": "prompt", "permissionMode": string(PermissionModeAsk),
		"reason": "installs a package", "scope": "command",
	} {
		if got[0][key] != want {
			t.Fatalf("payload[%q] = %#v, want %#v (payload %#v)", key, got[0][key], want, got[0])
		}
	}
	if risk, ok := got[0]["risk"].(map[string]any); !ok || risk["level"] != "medium" {
		t.Fatalf("payload risk = %#v, want level medium", got[0]["risk"])
	}
	if _, leaked := got[0]["args"]; leaked {
		t.Fatalf("permissionRequest payload must not carry tool args: %#v", got[0])
	}
}

func TestRequestPermissionHookIsSuppressedInPlanMode(t *testing.T) {
	dispatcher, payloads := capturingHooks(t, hooks.EventPermissionRequest)
	options := Options{
		Hooks:          dispatcher,
		PermissionMode: PermissionModePlan,
		OnPermissionRequest: func(context.Context, PermissionRequest) (PermissionDecision, error) {
			return PermissionDecision{Action: PermissionDecisionAllow}, nil
		},
	}
	decision, err := requestPermission(context.Background(), samplePermissionRequest(), options)
	if err != nil || decision.Action != PermissionDecisionAllow {
		t.Fatalf("decision = %#v, err = %v", decision, err)
	}
	if got := payloads(); len(got) != 0 {
		t.Fatalf("plan mode must suppress advisory hooks, got %#v", got)
	}
}

func TestRequestPermissionWithoutHandlerDoesNotFireHook(t *testing.T) {
	dispatcher, payloads := capturingHooks(t, hooks.EventPermissionRequest)
	decision, _ := requestPermission(context.Background(), samplePermissionRequest(), Options{Hooks: dispatcher})
	if decision.Action != PermissionDecisionDeny {
		t.Fatalf("decision = %#v, want deny without a handler", decision)
	}
	if got := payloads(); len(got) != 0 {
		t.Fatalf("nobody is waiting, so no hook should fire: %#v", got)
	}
}

func TestRunAskUserFiresAskUserHookBeforeWaitingAndSessionStartCarriesPrompt(t *testing.T) {
	dispatcher, payloads := capturingHooks(t, hooks.EventAskUser, hooks.EventSessionStart)
	args := `{"header":"Setup","questions":[{"question":"Which framework?","options":["React","Vue"],"recommended":"React"},{"question":"TypeScript?"}]}`
	provider := providerCallingAskUserThenAnswer(args, "thanks")

	var seenAtPrompt []map[string]any
	_, err := Run(context.Background(), "scaffold the app", provider, Options{
		Registry:  registryWithAskUser(),
		Hooks:     dispatcher,
		SessionID: "sess-2",
		Cwd:       "/work",
		OnAskUser: func(context.Context, AskUserRequest) (AskUserResponse, error) {
			seenAtPrompt = payloads()
			return AskUserResponse{Answers: []string{"React", "yes"}}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	byEvent := map[string]map[string]any{}
	for _, payload := range payloads() {
		byEvent[payload["event"].(string)] = payload
	}
	start := byEvent["sessionStart"]
	if start == nil || start["prompt"] != "scaffold the app" {
		t.Fatalf("sessionStart payload = %#v, want prompt %q", start, "scaffold the app")
	}
	ask := byEvent["askUser"]
	if ask == nil {
		t.Fatalf("askUser hook never fired: %#v", payloads())
	}
	sawAskBeforePrompt := false
	for _, payload := range seenAtPrompt {
		sawAskBeforePrompt = sawAskBeforePrompt || payload["event"] == "askUser"
	}
	if !sawAskBeforePrompt {
		t.Fatalf("askUser hook must run before OnAskUser returns, saw %#v", seenAtPrompt)
	}
	for key, want := range map[string]any{"sessionId": "sess-2", "cwd": "/work", "toolCallId": "call-1", "header": "Setup"} {
		if ask[key] != want {
			t.Fatalf("askUser[%q] = %#v, want %#v", key, ask[key], want)
		}
	}
	if !reflect.DeepEqual(ask["questions"], []any{"Which framework?", "TypeScript?"}) {
		t.Fatalf("askUser questions = %#v, want question text only", ask["questions"])
	}
}

func TestRunAskUserHookSuppressedInPlanModeAndWithoutHandler(t *testing.T) {
	dispatcher, payloads := capturingHooks(t, hooks.EventAskUser)
	provider := providerCallingAskUserThenAnswer(`{"questions":[{"question":"Which?"}]}`, "ok")
	_, err := Run(context.Background(), "plan it", provider, Options{
		Registry:       registryWithAskUser(),
		Hooks:          dispatcher,
		PermissionMode: PermissionModePlan,
		OnAskUser: func(context.Context, AskUserRequest) (AskUserResponse, error) {
			return AskUserResponse{Answers: []string{"a"}}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	provider = providerCallingAskUserThenAnswer(`{"questions":[{"question":"Which?"}]}`, "ok")
	if _, err := Run(context.Background(), "headless", provider, Options{Registry: registryWithAskUser(), Hooks: dispatcher}); err != nil {
		t.Fatal(err)
	}
	if got := payloads(); len(got) != 0 {
		t.Fatalf("askUser must not fire in plan mode or without a handler, got %#v", got)
	}
}
