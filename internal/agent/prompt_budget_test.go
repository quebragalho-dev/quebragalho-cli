package agent

import (
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

const (
	maxBaseSystemPromptTokens = 3500
	// Raised deliberately from 3550 on 2026-08-08. view_image (#843) took the set
	// to 3588, and #867 trimmed it back to 3578: still 28 tokens over.
	//
	// The overrun is a rounding error rather than a regression. view_image costs
	// 82 tokens, the second cheapest tool in the set, against exec_command's 909
	// and request_permissions' 397; it is simply the one that crossed the line.
	// Raised rather than paid down because the alternative was trimming a
	// description to claw back 28 tokens, degrading a tool's usability to satisfy
	// a line drawn against a 2026-07 measurement that predates two tools.
	//
	// The ratchet did its job: it caught the creep and forced a decision instead
	// of a drift. That is the point of it, so keep raising it deliberately rather
	// than reflexively.
	//
	// THIS COUNTS THE SCHEMAS ONLY, NOT THE HOST'S SHELL GUIDANCE. Until
	// 2026-09-07 it counted both, and that made it a different measurement on
	// every machine: exec_command appends shell guidance whose size depends on
	// which shell was detected, so the same tree measured 3498 on Linux, ~3600 on
	// a Windows host with pwsh 7, and 3653 on Windows PowerShell 5.1, which is
	// stock Windows. The 5.1 case has been over this ceiling since view_image
	// landed, so `go test ./...` failed for anyone on a stock Windows box while
	// CI stayed green, because the runners have pwsh 7 and take the cheaper
	// branch. A budget that passes or fails on which PowerShell happens to be
	// installed is not ratcheting anything.
	maxEagerToolSchemaTokens          = 3650
	maxExecCommandShellGuidanceTokens = 200
)

func TestSystemPromptTokenBudget(t *testing.T) {
	prompt := buildSystemPrompt(Options{Model: "claude-opus-4-8"})
	got := ApproxTextTokens(prompt)
	t.Logf("base system prompt: %d tokens (%d bytes)", got, len(prompt))
	if got > maxBaseSystemPromptTokens {
		t.Fatalf("base system prompt is %d tokens, over the %d ceiling — trim it or raise the ceiling deliberately", got, maxBaseSystemPromptTokens)
	}
}

func TestEagerToolSchemaTokenBudget(t *testing.T) {
	registry := tools.NewRegistry()
	for _, tool := range tools.CoreToolsScoped(t.TempDir(), nil) {
		registry.Register(tool)
	}
	exposed, _ := partitionTools(registry, PermissionModeAuto, Options{}, map[string]bool{})
	total := estimateToolDefTokens(exposed)
	guidance := tools.HostExecCommandShellGuidance()
	schemas := make([]qgruntime.ToolDefinition, len(exposed))
	copy(schemas, exposed)
	stripped := 0
	for index := range schemas {
		without := strings.TrimSuffix(schemas[index].Description, guidance)
		if without != schemas[index].Description {
			stripped++
		}
		schemas[index].Description = without
	}
	if guidance != "" && stripped != 1 {
		t.Fatalf("SETUP INVALID: this host's shell guidance came off %d descriptions, want exactly exec_command's; internal/tools pins it as that description's tail", stripped)
	}
	got := estimateToolDefTokens(schemas)
	guidanceTokens := ApproxTextTokens(guidance)
	t.Logf("eager core tool schemas: %d tokens across %d tools (%d total, %d host shell guidance)", got, len(exposed), total, guidanceTokens)
	if got > maxEagerToolSchemaTokens {
		t.Fatalf("eager tool schemas are %d tokens, over the %d ceiling — trim a schema, drop a core tool, or raise the ceiling deliberately (deferring will NOT help: this test disables deferral)", got, maxEagerToolSchemaTokens)
	}
	if guidanceTokens > maxExecCommandShellGuidanceTokens {
		t.Fatalf("this host's exec_command shell guidance is %d tokens, over the %d ceiling — trim the guidance in internal/tools/shell_runtime.go or raise the ceiling deliberately", guidanceTokens, maxExecCommandShellGuidanceTokens)
	}
}

func TestAgentAdvertisesBothEditTools(t *testing.T) {
	registry := tools.NewRegistry()
	for _, tool := range tools.CoreToolsScoped(t.TempDir(), nil) {
		registry.Register(tool)
	}
	exposed, _ := partitionTools(registry, PermissionModeAsk, Options{}, map[string]bool{})
	names := make(map[string]bool, len(exposed))
	for _, definition := range exposed {
		names[definition.Name] = true
	}
	if !names["apply_patch"] {
		t.Fatal("agent must retain apply_patch for multi-hunk changes")
	}
	if !names["edit_file"] {
		t.Fatal("agent must receive edit_file for targeted exact replacements")
	}
}
