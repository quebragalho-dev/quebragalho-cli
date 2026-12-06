package sandbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/filelock"
	"github.com/quebragalho-dev/quebragalho-cli/internal/fsutil"
)

const windowsUnelevatedSetupMarkerSchemaVersion = 2

const windowsUnelevatedSetupMarkerMaxPlans = 64

type WindowsUnelevatedAppliedPlan struct {
	ACLPlanHash    string `json:"aclPlanHash"`
	ACLPlanEntries int    `json:"aclPlanEntries"`
}

type WindowsUnelevatedSetupMarker struct {
	SchemaVersion int                            `json:"schemaVersion"`
	AppliedPlans  []WindowsUnelevatedAppliedPlan `json:"appliedPlans,omitempty"`
}

func WindowsUnelevatedSetupMarkerPath(sandboxHome string) string {
	return filepath.Join(filepath.Clean(sandboxHome), "windows-unelevated-setup.json")
}

func buildWindowsUnelevatedAppliedPlan(config WindowsSandboxCommandConfig) (WindowsUnelevatedAppliedPlan, WindowsACLPlan, error) {
	plan, err := BuildWindowsACLPlan(config)
	if err != nil {
		return WindowsUnelevatedAppliedPlan{}, WindowsACLPlan{}, err
	}
	hash, err := WindowsACLPlanHash(plan)
	if err != nil {
		return WindowsUnelevatedAppliedPlan{}, WindowsACLPlan{}, err
	}
	return WindowsUnelevatedAppliedPlan{
		ACLPlanHash:    hash,
		ACLPlanEntries: len(plan.Entries),
	}, plan, nil
}

func loadWindowsUnelevatedSetupMarker(sandboxHome string) (WindowsUnelevatedSetupMarker, error) {
	sandboxHome = strings.TrimSpace(sandboxHome)
	if sandboxHome == "" {
		return WindowsUnelevatedSetupMarker{}, errors.New("windows sandbox home is required")
	}
	path := WindowsUnelevatedSetupMarkerPath(sandboxHome)
	bytes, err := fsutil.ReadFileWithRetry(path, nil)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return WindowsUnelevatedSetupMarker{SchemaVersion: windowsUnelevatedSetupMarkerSchemaVersion}, nil
		}
		return WindowsUnelevatedSetupMarker{}, fmt.Errorf("read windows unelevated setup marker: %w", err)
	}
	var marker WindowsUnelevatedSetupMarker
	if err := json.Unmarshal(bytes, &marker); err != nil {
		return WindowsUnelevatedSetupMarker{SchemaVersion: windowsUnelevatedSetupMarkerSchemaVersion}, nil
	}
	if marker.SchemaVersion != windowsUnelevatedSetupMarkerSchemaVersion {
		return WindowsUnelevatedSetupMarker{SchemaVersion: windowsUnelevatedSetupMarkerSchemaVersion}, nil
	}
	return marker, nil
}

func (marker WindowsUnelevatedSetupMarker) contains(applied WindowsUnelevatedAppliedPlan) bool {
	if strings.TrimSpace(applied.ACLPlanHash) == "" {
		return false
	}
	for _, plan := range marker.AppliedPlans {
		if plan.ACLPlanHash == applied.ACLPlanHash && plan.ACLPlanEntries == applied.ACLPlanEntries {
			return true
		}
	}
	return false
}

func lockWindowsUnelevatedSetupMarkerFile(path string) (func(), error) {
	lockPath := path + ".lockfile"
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(grantLockTimeout)
	for {
		locked, err := filelock.TryLockExclusive(file)
		if err != nil {
			_ = file.Close()
			return nil, err
		}
		if locked {
			return func() {
				_ = filelock.Unlock(file)
				_ = file.Close()
			}, nil
		}
		if time.Now().After(deadline) {
			_ = file.Close()
			return nil, fmt.Errorf("timed out waiting for windows unelevated setup marker lock at %s", lockPath)
		}
		time.Sleep(grantLockRetry)
	}
}

func recordWindowsUnelevatedAppliedPlan(sandboxHome string, applied WindowsUnelevatedAppliedPlan) error {
	sandboxHome = strings.TrimSpace(sandboxHome)
	if sandboxHome == "" {
		return errors.New("windows sandbox home is required")
	}
	unlock, err := lockWindowsUnelevatedSetupMarkerFile(WindowsUnelevatedSetupMarkerPath(sandboxHome))
	if err != nil {
		return err
	}
	defer unlock()
	marker, err := loadWindowsUnelevatedSetupMarker(sandboxHome)
	if err != nil {
		return err
	}
	if marker.contains(applied) {
		return nil
	}
	marker.SchemaVersion = windowsUnelevatedSetupMarkerSchemaVersion
	marker.AppliedPlans = append(marker.AppliedPlans, applied)
	if overflow := len(marker.AppliedPlans) - windowsUnelevatedSetupMarkerMaxPlans; overflow > 0 {
		marker.AppliedPlans = append([]WindowsUnelevatedAppliedPlan(nil), marker.AppliedPlans[overflow:]...)
	}
	path := WindowsUnelevatedSetupMarkerPath(sandboxHome)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create windows unelevated setup marker dir: %w", err)
	}
	bytes, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal windows unelevated setup marker: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".windows-unelevated-setup-*.tmp")
	if err != nil {
		return fmt.Errorf("create windows unelevated setup marker temp file: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(bytes); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write windows unelevated setup marker temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close windows unelevated setup marker temp file: %w", err)
	}
	if err := fsutil.RenameWithLongRetry(tmpPath, path, nil); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("replace windows unelevated setup marker: %w", err)
	}
	return nil
}
