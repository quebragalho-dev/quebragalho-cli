package agent

import (
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

func planUpdateTurn(status string) qgruntime.CollectedStream {
	return qgruntime.CollectedStream{ToolCalls: []qgruntime.ToolCall{
		{Name: "update_plan", Arguments: `{"plan":[{"content":"step one","status":"` + status + `"}]}`},
	}}
}

func TestPlanReminderFiresOnTurnStaleness(t *testing.T) {
	state := newGuardState()
	state.observeTurn(planUpdateTurn("in_progress"))

	for range stalePlanTurnThreshold {
		state.observeTurn(qgruntime.CollectedStream{Text: "still working…"})
	}

	if state.toolCallsSincePlanUpdate >= staleToolCallThreshold {
		t.Fatalf("precondition: the tool-call trigger must not fire (%d calls)", state.toolCallsSincePlanUpdate)
	}
	if got := state.planReminder(stalePlanTurnThreshold + 2); !strings.Contains(got, planStaleReminderMarker) {
		t.Fatalf("expected a turn-based stale reminder, got %q", got)
	}
}

func TestPlanReminderSkipsTurnStalenessWhenComplete(t *testing.T) {
	state := newGuardState()
	state.observeTurn(planUpdateTurn("completed"))

	for range stalePlanTurnThreshold + 3 {
		state.observeTurn(qgruntime.CollectedStream{Text: "wrapping up…"})
	}

	if got := state.planReminder(stalePlanTurnThreshold + 5); got != "" {
		t.Fatalf("a completed plan must not draw a stale reminder, got %q", got)
	}
}

func TestPlanUpdateResetsTurnStaleness(t *testing.T) {
	state := newGuardState()
	state.observeTurn(planUpdateTurn("in_progress"))
	for range stalePlanTurnThreshold - 1 {
		state.observeTurn(qgruntime.CollectedStream{Text: "working…"})
	}
	state.observeTurn(planUpdateTurn("in_progress"))
	if got := state.planReminder(stalePlanTurnThreshold + 1); got != "" {
		t.Fatalf("a just-refreshed plan must not be stale, got %q", got)
	}
}
