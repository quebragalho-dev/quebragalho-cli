package updatenotice

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/fsutil"
)

type State struct {
	LastCheck      time.Time `json:"lastCheck"`
	LatestVersion  string    `json:"latestVersion"`
	SkippedVersion string    `json:"skippedVersion"`
}

func StatePath(env func(string) string) (string, error) {
	root, err := stateDirRoot(runtime.GOOS, env)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "qg", "update.json"), nil
}

func stateDirRoot(goos string, env func(string) string) (string, error) {
	get := func(key string) string {
		if env == nil {
			return strings.TrimSpace(os.Getenv(key))
		}
		return strings.TrimSpace(env(key))
	}
	if goos == "windows" {
		if localAppData := get("LOCALAPPDATA"); localAppData != "" {
			return localAppData, nil
		}
		if profile := get("USERPROFILE"); profile != "" {
			return filepath.Join(profile, "AppData", "Local"), nil
		}
		return "", fmt.Errorf("resolve Windows state directory: set LOCALAPPDATA or USERPROFILE")
	}
	if stateHome := get("XDG_STATE_HOME"); stateHome != "" {
		return stateHome, nil
	}
	home := get("HOME")
	if home == "" {
		home = get("USERPROFILE")
	}
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve user home: %w", err)
		}
	}
	return filepath.Join(home, ".local", "state"), nil
}

func Load(path string) State {
	data, err := os.ReadFile(path)
	if err != nil {
		return State{}
	}
	var state State
	if err := json.Unmarshal(data, &state); err != nil {
		return State{}
	}
	return state
}

func Save(path string, state State) error {
	payload, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomically(path, append(payload, '\n'), 0o600); err != nil {
		return err
	}
	return nil
}
