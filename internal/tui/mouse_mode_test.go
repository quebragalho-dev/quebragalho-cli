package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func envFrom(pairs map[string]string) func(string) string {
	return func(key string) string { return pairs[key] }
}

func TestMouseModeFallsBackWhereAllMotionIsUnreliable(t *testing.T) {
	tests := []struct {
		name       string
		goos       string
		env        map[string]string
		underPRoot bool
		want       tea.MouseMode
	}{
		{
			name: "linux terminal",
			goos: "linux",
			want: tea.MouseModeAllMotion,
		},
		{
			name: "macOS terminal",
			goos: "darwin",
			want: tea.MouseModeAllMotion,
		},
		{
			name:       "under PRoot",
			goos:       "linux",
			underPRoot: true,
			want:       tea.MouseModeCellMotion,
		},
		{
			name: "legacy Windows console",
			goos: "windows",
			want: tea.MouseModeCellMotion,
		},
		{
			name: "Windows Terminal",
			goos: "windows",
			env:  map[string]string{"WT_SESSION": "d1c2-session"},
			want: tea.MouseModeAllMotion,
		},
		{
			name: "VS Code terminal on Windows",
			goos: "windows",
			env:  map[string]string{"TERM_PROGRAM": "vscode"},
			want: tea.MouseModeAllMotion,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := mouseModeFor(test.goos, envFrom(test.env), test.underPRoot)
			if got != test.want {
				t.Fatalf("mouseModeFor(%q) = %v, want %v", test.goos, got, test.want)
			}
		})
	}
}

func TestInheritedWindowsTerminalEnvStillAsksForAllMotion(t *testing.T) {
	for _, env := range []map[string]string{
		{"WT_SESSION": "inherited-from-an-ancestor"},
		{"TERM_PROGRAM": "vscode"},
	} {
		if got := mouseModeFor("windows", envFrom(env), false); got != tea.MouseModeAllMotion {
			t.Fatalf("mouseModeFor(windows, %v) = %v; if this now returns CellMotion the "+
				"inherited-environment limit has been fixed, so delete this test and its note", env, got)
		}
		withOverride := map[string]string{mouseModeEnv: "cell"}
		for key, value := range env {
			withOverride[key] = value
		}
		if got := mouseModeFor("windows", envFrom(withOverride), false); got != tea.MouseModeCellMotion {
			t.Fatalf("QG_MOUSE_MODE=cell did not override inherited %v, so an affected user has no recourse", env)
		}
	}
}

func TestMouseModeOverrideWins(t *testing.T) {
	tests := []struct {
		value string
		want  tea.MouseMode
	}{
		{"cell", tea.MouseModeCellMotion},
		{"CELL", tea.MouseModeCellMotion},
		{" cell ", tea.MouseModeCellMotion},
		{"all", tea.MouseModeAllMotion},
		{"off", tea.MouseModeNone},
		{"none", tea.MouseModeNone},
	}
	for _, test := range tests {
		t.Run(test.value, func(t *testing.T) {
			got := mouseModeFor("windows", envFrom(map[string]string{mouseModeEnv: test.value}), true)
			if got != test.want {
				t.Fatalf("%s=%q gave %v, want %v", mouseModeEnv, test.value, got, test.want)
			}
		})
	}
}

func TestMouseModeIgnoresAnUnknownOverride(t *testing.T) {
	got := mouseModeFor("linux", envFrom(map[string]string{mouseModeEnv: "sideways"}), false)
	if got != tea.MouseModeAllMotion {
		t.Fatalf("an unknown override changed the mode to %v, want the normal AllMotion", got)
	}
}
