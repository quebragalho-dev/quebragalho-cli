package daemon

import (
	"os"
	"path/filepath"
	"strings"
)

func DefaultDir() (string, error) {
	if rt := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); rt != "" {
		return filepath.Join(rt, "qg"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".qg"), nil
}

type Paths struct {
	Socket string
	Lock   string
	Status string
}

func DefaultPaths() (Paths, error) {
	dir, err := DefaultDir()
	if err != nil {
		return Paths{}, err
	}
	return Paths{
		Socket: filepath.Join(dir, "daemon.sock"),
		Lock:   filepath.Join(dir, "daemon.lock"),
		Status: filepath.Join(dir, "daemon.status"),
	}, nil
}
