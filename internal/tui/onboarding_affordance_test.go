package tui

import (
	"testing"
)

func TestSetupErrorAffordance(t *testing.T) {
	welcome := model{}
	welcome.setup.stage = setupStageWelcome
	if got := welcome.setupErrorAffordance(); got != "" {
		t.Fatalf("welcome stage should have no affordance, got %q", got)
	}
}
