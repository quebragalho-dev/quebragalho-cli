package swarm

import (
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func TestSwarmToolsAreDeferred(t *testing.T) {
	registry := tools.NewRegistry()
	RegisterTools(registry, &Swarm{})
	for _, tool := range registry.All() {
		if !tools.IsDeferred(tool) {
			t.Errorf("swarm tool %q is NOT deferred-eligible (would bloat the eager prefix)", tool.Name())
		}
	}
	if len(registry.All()) != 7 {
		t.Fatalf("expected 7 swarm tools registered, got %d", len(registry.All()))
	}
	for _, tool := range registry.All() {
		if !tools.IsDeferralEligible(tool) {
			t.Errorf("swarm tool %q should be deferral-eligible", tool.Name())
		}
	}
}

func TestSwarmCoordinationToolsUndeferWhenActive(t *testing.T) {
	reg, sw := newToolSwarm(t, newLauncher(okFor))

	for _, tool := range reg.All() {
		if !tools.IsDeferred(tool) {
			t.Errorf("with no active swarm, %q should be deferred", tool.Name())
		}
	}

	if _, err := sw.Coordinator().Register("t1", "teammate-1", "default", "do work"); err != nil {
		t.Fatalf("register task: %v", err)
	}

	undeferred := map[string]bool{SendToolName: true, StatusToolName: true, InboxToolName: true, CollectToolName: true}
	stillDeferred := map[string]bool{SpawnToolName: true, ScheduleToolName: true, HandoffToolName: true}
	eligibleCount := 0
	for _, tool := range reg.All() {
		name := tool.Name()
		got := tools.IsDeferred(tool)
		if !tools.IsDeferralEligible(tool) {
			t.Errorf("swarm tool %q must stay deferral-eligible even when un-deferred", name)
		} else {
			eligibleCount++
		}
		switch {
		case undeferred[name] && got:
			t.Errorf("with an active swarm, coordination tool %q should NOT be deferred", name)
		case stillDeferred[name] && !got:
			t.Errorf("entry/handoff tool %q must stay deferred", name)
		}
	}
	if eligibleCount != 7 {
		t.Fatalf("expected all 7 swarm tools deferral-eligible while active, got %d", eligibleCount)
	}
}

func TestHasActiveSwarmNilSafe(t *testing.T) {
	var nilSwarm *Swarm
	if nilSwarm.hasActiveSwarm() {
		t.Error("nil swarm should report inactive")
	}
	if (&Swarm{}).hasActiveSwarm() {
		t.Error("zero-value swarm (nil coord) should report inactive")
	}
}
