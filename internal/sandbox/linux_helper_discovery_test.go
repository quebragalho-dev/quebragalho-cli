package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSelectLinuxBackendResolvesHelper(t *testing.T) {
	restore := osExecutable
	defer func() { osExecutable = restore }()
	stubLinuxBwrapProbe(t, nil)
	missing := func(string) (string, error) { return "", errors.New("missing") }
	pathLookup := func(name string) (string, error) {
		if name == LinuxSandboxHelperName || name == "bwrap" {
			return "/usr/bin/" + name, nil
		}
		return "", errors.New("missing")
	}

	tests := []struct {
		name           string
		adjacent       string
		lookup         func(string) (string, error)
		wantExecutable string
		wantAvailable  bool
		wantName       BackendName
		wantMessage    string
		skipWindows    string
	}{
		{
			name:           "adjacent executable wins over PATH",
			adjacent:       "exec",
			lookup:         func(name string) (string, error) { return "/decoy/" + name, nil },
			wantExecutable: "adjacent",
			wantAvailable:  true,
			wantName:       BackendLinuxBwrap,
			skipWindows:    "adjacent-executable fixture needs Unix exec bits",
		},
		{
			name:           "helper beside binary without PATH entry is available",
			adjacent:       "exec",
			lookup:         func(name string) (string, error) { return "/usr/bin/bwrap", nil },
			wantExecutable: "adjacent",
			wantAvailable:  true,
			wantName:       BackendLinuxBwrap,
			skipWindows:    "adjacent-executable fixture needs Unix exec bits",
		},
		{
			name:           "helper on PATH without adjacent entry is available",
			lookup:         pathLookup,
			wantExecutable: "/usr/bin/" + LinuxSandboxHelperName,
			wantAvailable:  true,
			wantName:       BackendLinuxBwrap,
		},
		{
			name:           "non-executable adjacent entry falls back to PATH",
			adjacent:       "plain",
			lookup:         pathLookup,
			wantExecutable: "/usr/bin/" + LinuxSandboxHelperName,
			wantAvailable:  true,
			wantName:       BackendLinuxBwrap,
		},
		{
			name:          "no helper is unavailable with the helper message",
			lookup:        missing,
			wantAvailable: false,
			wantName:      BackendUnavailable,
			wantMessage:   "Linux sandbox helper is not available",
		},
		{
			name:          "missing bwrap is unavailable with the bwrap message",
			adjacent:      "exec",
			lookup:        missing,
			wantAvailable: false,
			wantName:      BackendUnavailable,
			wantMessage:   "bubblewrap is not installed",
			skipWindows:   "reaching the bwrap-missing branch needs an adjacent-executable helper, which needs Unix exec bits",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.skipWindows != "" && runtime.GOOS == "windows" {
				t.Skip(tc.skipWindows)
			}
			dir := t.TempDir()
			switch tc.adjacent {
			case "exec":
				writeFile(t, filepath.Join(dir, LinuxSandboxHelperName))
			case "plain":
				if err := os.WriteFile(filepath.Join(dir, LinuxSandboxHelperName), []byte("stub"), 0o644); err != nil {
					t.Fatalf("write plain helper: %v", err)
				}
			}
			osExecutable = func() (string, error) { return filepath.Join(dir, "qg"), nil }
			backend := SelectBackend(BackendOptions{
				GOOS:             "linux",
				LookupExecutable: tc.lookup,
				DetectWSL:        func() WSLInfo { return WSLInfo{} },
			})
			if backend.Name != tc.wantName || backend.Available != tc.wantAvailable {
				t.Fatalf("backend = %#v, want name %q available %v", backend, tc.wantName, tc.wantAvailable)
			}
			wantExecutable := tc.wantExecutable
			if wantExecutable == "adjacent" {
				wantExecutable = filepath.Join(dir, LinuxSandboxHelperName)
			}
			if backend.Executable != wantExecutable {
				t.Fatalf("executable = %q, want %q", backend.Executable, wantExecutable)
			}
			if tc.wantMessage != "" && backend.Message != tc.wantMessage {
				t.Fatalf("message = %q, want %q", backend.Message, tc.wantMessage)
			}
		})
	}
}
