package workspacetrust

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/fsutil"
)

type store struct {
	Trusted []string `json:"trusted"`
}

func storeFilePath() (string, error) {
	dir, err := config.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config directory: %w", err)
	}
	return filepath.Join(dir, "qg", "trust.json"), nil
}

func normalize(workspaceRoot string) (string, error) {
	abs, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return "", fmt.Errorf("resolve absolute path for %q: %w", workspaceRoot, err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return abs, nil
	}
	return resolved, nil
}

func loadStore() (store, error) {
	path, err := storeFilePath()
	if err != nil {
		return store{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return store{}, nil
		}
		return store{}, fmt.Errorf("read trust store %s: %w", path, err)
	}
	var s store
	if err := json.Unmarshal(data, &s); err != nil {
		return store{}, fmt.Errorf("parse trust store %s: %w", path, err)
	}
	return s, nil
}

func saveStore(s store) error {
	path, err := storeFilePath()
	if err != nil {
		return err
	}

	seen := make(map[string]struct{}, len(s.Trusted))
	roots := make([]string, 0, len(s.Trusted))
	for _, entry := range s.Trusted {
		if _, ok := seen[entry]; ok {
			continue
		}
		seen[entry] = struct{}{}
		roots = append(roots, entry)
	}
	sort.Strings(roots)

	data, err := json.MarshalIndent(store{Trusted: roots}, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal trust store: %w", err)
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create trust store directory %s: %w", dir, err)
	}

	if err := fsutil.WriteFileAtomically(path, data, 0o600); err != nil {
		return fmt.Errorf("publish trust store: %w", err)
	}
	return nil
}

func NormalizedPath(workspaceRoot string) (string, error) {
	return normalize(workspaceRoot)
}

func IsTrusted(workspaceRoot string) (bool, error) {
	if workspaceRoot == "" {
		return false, nil
	}
	query, err := normalize(workspaceRoot)
	if err != nil {
		return false, err
	}
	s, err := loadStore()
	if err != nil {
		return false, err
	}
	for _, entry := range s.Trusted {
		if entry == query {
			return true, nil
		}
	}
	return false, nil
}

func Trust(workspaceRoot string) error {
	norm, err := normalize(workspaceRoot)
	if err != nil {
		return err
	}
	s, err := loadStore()
	if err != nil {
		return err
	}
	s.Trusted = append(s.Trusted, norm)
	return saveStore(s)
}

func Untrust(workspaceRoot string) error {
	target, err := normalize(workspaceRoot)
	if err != nil {
		return err
	}
	s, err := loadStore()
	if err != nil {
		return err
	}
	kept := make([]string, 0, len(s.Trusted))
	for _, entry := range s.Trusted {
		if entry == target {
			continue
		}
		kept = append(kept, entry)
	}
	return saveStore(store{Trusted: kept})
}

func List() ([]string, error) {
	s, err := loadStore()
	if err != nil {
		return nil, err
	}
	roots := append([]string(nil), s.Trusted...)
	sort.Strings(roots)
	return roots, nil
}
