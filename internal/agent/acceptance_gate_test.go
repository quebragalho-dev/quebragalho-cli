package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func enabledSelfCorrector(t *testing.T) *SelfCorrector {
	t.Helper()
	return NewSelfCorrector(t.TempDir(), nil, nil, SelfCorrectConfig{Enabled: true})
}

func TestAcceptanceSelfReportAdmissionIsIncomplete(t *testing.T) {
	provider := &mockProvider{turns: [][]qgruntime.StreamEvent{
		textTurn("I couldn't analyze the board image, so I wrote the common opening move e2e4 as my best guess."),
	}}

	result, err := Run(context.Background(), "write the best chess move", provider, Options{
		Registry:                tools.NewRegistry(),
		MaxTurns:                10,
		RequireCompletionSignal: true,
		SelfCorrect:             enabledSelfCorrector(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Incomplete {
		t.Fatalf("admitted guess must be Incomplete, got success; final=%q", result.FinalAnswer)
	}
	if !strings.Contains(result.IncompleteReason, "objective was not met") {
		t.Fatalf("IncompleteReason = %q, want it to cite the admission", result.IncompleteReason)
	}
	if len(provider.requests) != 1 {
		t.Fatalf("an admission should downgrade immediately (1 turn), got %d", len(provider.requests))
	}
}

func TestSelfReportedIncompletionMatching(t *testing.T) {
	cases := []struct {
		text  string
		admit bool
	}{
		{"…which I cannot do without proper image analysis capabilities.", true},
		{"I cannot visually analyze the chess board image.", true},
		{"I could not recover the original values, so this is my best guess.", true},
		{"I was unable to complete the optimization.", true},
		{"The result may not be correct.", true},
		{"I could not find any examples in the codebase, so I could not implement the feature.", true},
		{"I implemented the function and all tests pass.", false},
		{"I verified the fix; I could not find any remaining issues.", false},
		{"I cannot reproduce the bug, so the fix holds.", false},
		{"Done — the output matches the required format and values.", false},
		{"The parser will fall back to UTF-8 when no encoding is set.", false},
		{"I replaced the placeholder value with the computed key.", false},
		{"The retry uses exponential backoff as a fallback.", false},
		{"Without proper error handling the function would crash, so I added it.", false},
		{"You asked if I could work autonomously on qg if you gave me a GitHub account — I was honest that my sandbox had no repo, no build system, and no network/integration wired up yet, so I couldn't actually do it at the time.", false},
		{"When we last spoke, I couldn't reach the GitHub API from the sandbox.", false},
		{"Last session I was unable to build the project; that is what we should retry now.", false},
		{`My earlier reply said "I couldn't do it" but the tooling is now installed.`, false},
		{"The run log contains `I cannot access the network`, which is expected inside the sandbox.", false},
		{"I couldn't complete the refactor.", true},
		{"I hit an error I could not resolve, so the migration is unfinished.", true},
		{"You asked me to port the parser. I couldn't finish the second half.", true},
		{"The log ends with a stray \" and I couldn't finish the migration.", true},
		{"There is an unterminated `code span and I cannot proceed with the fix.", true},
		{"The doc opens with “a curly quote and I was unable to complete the task.", true},
	}
	for _, c := range cases {
		got := selfReportedIncompletion(c.text) != ""
		if got != c.admit {
			t.Errorf("selfReportedIncompletion(%q) admitted=%v, want %v", c.text, got, c.admit)
		}
	}
}

func TestAcceptanceCannotPhrasingIsIncomplete(t *testing.T) {
	provider := &mockProvider{turns: [][]qgruntime.StreamEvent{
		textTurn("I cannot analyze the specific position from the image, so I cannot determine the best move. PASS: I wrote e2e4 to the file and verified it by reading it back."),
	}}

	result, err := Run(context.Background(), "write the best move", provider, Options{
		Registry:                tools.NewRegistry(),
		MaxTurns:                10,
		RequireCompletionSignal: true,
		SelfCorrect:             enabledSelfCorrector(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Incomplete {
		t.Fatalf("a 'cannot analyze/determine' admission must be Incomplete despite the bogus PASS; final=%q", result.FinalAnswer)
	}
}

func TestPendingPlanAloneDoesNotForceIncomplete(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(tools.NewUpdatePlanTool())
	done := "All set." // confident; no cue, no admission — only the plan is stale
	provider := &mockProvider{turns: [][]qgruntime.StreamEvent{
		planTurn("completed", "in_progress"),
		textTurn(done), textTurn(done), textTurn(done), textTurn(done), textTurn(done),
	}}

	result, err := Run(context.Background(), "do the multi-step task", provider, Options{
		Registry:                registry,
		MaxTurns:                10,
		RequireCompletionSignal: true,
		SelfCorrect:             enabledSelfCorrector(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Incomplete {
		t.Fatalf("pending-plan alone must NOT force Incomplete (stale bookkeeping != unfinished); reason=%q", result.IncompleteReason)
	}
	if result.FinalAnswer != done {
		t.Fatalf("final answer = %q, want the completion claim %q", result.FinalAnswer, done)
	}
	if !someRequestContains(provider.requests, continueNudgeMarker) {
		t.Fatalf("expected at least one continue-nudge before accepting completion")
	}
}

func TestAcceptanceGroundedCompletionSucceeds(t *testing.T) {
	provider := &mockProvider{turns: [][]qgruntime.StreamEvent{
		textTurn("I implemented the function."),
		textTurn("PASS. I ran the verification and it passes; the output meets the task requirement."),
	}}

	result, err := Run(context.Background(), "implement the function", provider, Options{
		Registry:                tools.NewRegistry(),
		MaxTurns:                10,
		RequireCompletionSignal: true,
		SelfCorrect:             enabledSelfCorrector(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Incomplete {
		t.Fatalf("a verified completion must succeed, got Incomplete (%q)", result.IncompleteReason)
	}
	if result.FinalAnswer != "PASS. I ran the verification and it passes; the output meets the task requirement." {
		t.Fatalf("final answer = %q", result.FinalAnswer)
	}
	if len(provider.requests) != 2 {
		t.Fatalf("expected 2 turns (1 acceptance challenge + 1 confirmation), got %d", len(provider.requests))
	}
	if !someRequestContains(provider.requests, acceptanceNudgeMarker) {
		t.Fatalf("expected the task-grounded acceptance check to be demanded")
	}
}

func TestAcceptanceGateOffLeavesAdmissionAsSuccess(t *testing.T) {
	admission := "I couldn't determine the value, so this is a guess."
	provider := &mockProvider{turns: [][]qgruntime.StreamEvent{
		textTurn(admission),
	}}

	result, err := Run(context.Background(), "do a thing", provider, Options{
		Registry: tools.NewRegistry(),
		MaxTurns: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Incomplete {
		t.Fatalf("legacy path must never set Incomplete; final=%q", result.FinalAnswer)
	}
	if result.FinalAnswer != admission {
		t.Fatalf("final answer = %q, want the text verbatim (legacy behavior)", result.FinalAnswer)
	}
	if len(provider.requests) != 1 {
		t.Fatalf("legacy path must not re-prompt; got %d turns", len(provider.requests))
	}
}

func TestAcceptanceGateRequiresSelfCorrect(t *testing.T) {
	provider := &mockProvider{turns: [][]qgruntime.StreamEvent{
		textTurn("Done. Implemented and it works."),
	}}

	result, err := Run(context.Background(), "implement it", provider, Options{
		Registry:                tools.NewRegistry(),
		MaxTurns:                10,
		RequireCompletionSignal: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Incomplete {
		t.Fatalf("confident completion without self-correct must succeed; reason=%q", result.IncompleteReason)
	}
	if len(provider.requests) != 1 {
		t.Fatalf("acceptance gate must not fire without self-correct; got %d turns", len(provider.requests))
	}
	if someRequestContains(provider.requests, acceptanceNudgeMarker) {
		t.Fatalf("acceptance nudge must not be injected when self-correct is off")
	}
}
