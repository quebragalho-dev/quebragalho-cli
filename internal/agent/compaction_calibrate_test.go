package agent

import "testing"

func TestCalibrationConvergesTowardActual(t *testing.T) {
	state := &compactionState{enabled: true}

	if got := state.calibratedTokens(1000); got != 1000 {
		t.Fatalf("uncalibrated tokens = %d, want 1000", got)
	}

	for range 20 {
		state.calibrate(1000, 850)
	}
	got := state.calibratedTokens(1000)
	if got >= 1000 || got < 820 || got > 880 {
		t.Fatalf("calibrated tokens = %d, want ~850 after convergence", got)
	}
}

func TestCalibrateIgnoresDegenerateSamples(t *testing.T) {
	state := &compactionState{enabled: true}
	state.calibrate(0, 500) // qg estimate
	state.calibrate(500, 0) // qg actual
	if state.calibrationRatio != 0 {
		t.Fatalf("degenerate samples must not move the ratio, got %v", state.calibrationRatio)
	}
	disabled := &compactionState{enabled: false}
	disabled.calibrate(1000, 850)
	if disabled.calibrationRatio != 0 {
		t.Fatalf("disabled compaction must not calibrate, got %v", disabled.calibrationRatio)
	}
}

func TestCalibrateClampsOutliers(t *testing.T) {
	state := &compactionState{enabled: true}
	for range 50 {
		state.calibrate(1000, 10000)
	}
	if state.calibrationRatio > 2.0 {
		t.Fatalf("ratio should be clamped at 2.0, got %v", state.calibrationRatio)
	}
}
