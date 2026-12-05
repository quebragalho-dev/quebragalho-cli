package config

import (
	"os"
	"testing"
)

func TestMaxTurnsEnvMergesIntoConfig(t *testing.T) {
	cfg := &FileConfig{MaxTurns: defaultMaxTurns}
	applyEnv(cfg, map[string]string{MaxTurnsEnv: "150"})
	if cfg.MaxTurns != 150 {
		t.Fatalf("applyEnv MaxTurns = %d, want 150", cfg.MaxTurns)
	}

	t.Setenv(MaxTurnsEnv, "not-a-number")
	cfg = &FileConfig{MaxTurns: defaultMaxTurns}
	applyEnv(cfg, nil)
	if cfg.MaxTurns != defaultMaxTurns {
		t.Fatalf("garbage env clobbered MaxTurns to %d, want default %d", cfg.MaxTurns, defaultMaxTurns)
	}

	if err := os.Setenv(MaxTurnsEnv, "999999"); err != nil {
		t.Fatalf("set: %v", err)
	}
	cfg = &FileConfig{MaxTurns: defaultMaxTurns}
	applyEnv(cfg, nil)
	if cfg.MaxTurns != MaxTurnsCeiling {
		t.Fatalf("applyEnv MaxTurns = %d, want clamped to ceiling %d", cfg.MaxTurns, MaxTurnsCeiling)
	}
}
