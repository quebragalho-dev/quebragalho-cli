package installtxn

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const lockFileName = ".qg-install.lock"

const workspacePrefix = ".qg-install-txn-"

const markerFileName = ".qg-install-txn"

const markerMagic = "qg-install-txn v1"

func Lock(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create install dir: %w", err)
	}
	return lockFile(filepath.Join(dir, lockFileName))
}

func StageDir(dir string) (stage string, cleanup func(), err error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", func() {}, fmt.Errorf("create install dir: %w", err)
	}
	workspace, err := os.MkdirTemp(dir, workspacePrefix)
	if err != nil {
		return "", func() {}, fmt.Errorf("create install staging dir: %w", err)
	}
	return filepath.Join(workspace, "staged"), func() { cleanupWorkspace(workspace) }, nil
}

func CommitDir(target string, staged string, publish func() error) error {
	workspace := filepath.Dir(staged)
	backup := filepath.Join(workspace, "previous")
	hadPrevious := false
	if _, err := os.Stat(target); err == nil {
		if err := os.WriteFile(filepath.Join(workspace, markerFileName), []byte(markerMagic+"\ntarget "+filepath.Base(target)+"\n"), 0o600); err != nil {
			return fmt.Errorf("record install target: %w", err)
		}
		if err := os.Rename(target, backup); err != nil {
			return fmt.Errorf("retain previous install: %w", err)
		}
		hadPrevious = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect previous install: %w", err)
	}

	if err := os.Rename(staged, target); err != nil {
		if hadPrevious {
			if restoreErr := os.Rename(backup, target); restoreErr != nil {
				return errors.Join(fmt.Errorf("publish staged install: %w", err), fmt.Errorf("restore previous install: %w", restoreErr))
			}
		}
		return fmt.Errorf("publish staged install: %w", err)
	}
	if err := publish(); err != nil {
		return rollback(target, backup, hadPrevious, err)
	}
	if hadPrevious {
		_ = os.RemoveAll(backup)
	}
	cleanupWorkspace(workspace)
	return nil
}

func RemoveDir(target string, publish func() error) error {
	workspace, err := os.MkdirTemp(filepath.Dir(target), workspacePrefix)
	if err != nil {
		return fmt.Errorf("create removal staging dir: %w", err)
	}
	defer cleanupWorkspace(workspace)
	backup := filepath.Join(workspace, "previous")
	marker := filepath.Join(workspace, markerFileName)
	if err := os.WriteFile(marker, []byte(markerMagic+"\ntarget "+filepath.Base(target)+"\n"), 0o600); err != nil {
		return fmt.Errorf("record removal target: %w", err)
	}
	if err := os.Rename(target, backup); err != nil {
		return fmt.Errorf("retain removed install: %w", err)
	}
	if err := publish(); err != nil {
		if restoreErr := os.Rename(backup, target); restoreErr != nil {
			return errors.Join(err, fmt.Errorf("restore removed install: %w", restoreErr))
		}
		return err
	}
	if err := os.Remove(marker); err != nil {
		return fmt.Errorf("release removed install: %w", err)
	}
	_ = os.RemoveAll(backup)
	return nil
}

type Phase int

const (
	PhaseUnknown Phase = iota
	PhaseCommitted
	PhasePrePublish
)

type Reconciler func(name string, target string, backup string) (Phase, error)

func Recover(dir string, reconcile Reconciler) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("enumerate install workspaces: %w", err)
	}
	var unresolved []error
	type claim struct {
		workspace string
		name      string
		target    string
		backup    string
	}
	var claims []claim
	claimants := map[string]int{}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), workspacePrefix) {
			continue
		}
		workspace := filepath.Join(dir, entry.Name())
		recorded, ok, err := markerTarget(workspace)
		if err != nil {
			unresolved = append(unresolved, fmt.Errorf("read the transaction marker in %s: %w", workspace, err))
			continue
		}
		if !ok {
			continue
		}
		name, target, ok := recoverableTarget(dir, recorded)
		if !ok {
			continue
		}
		backup := filepath.Join(workspace, "previous")
		info, err := os.Lstat(backup)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			unresolved = append(unresolved, fmt.Errorf("inspect the retained install in %s: %w", workspace, err))
			continue
		}
		if !info.IsDir() {
			unresolved = append(unresolved, fmt.Errorf("the retained install in %s is not a directory, so recovery will not publish it", workspace))
			continue
		}
		claims = append(claims, claim{workspace: workspace, name: name, target: target, backup: backup})
		claimants[name]++
	}
	for _, c := range claims {
		if claimants[c.name] > 1 {
			unresolved = append(unresolved, fmt.Errorf("install %s is claimed by more than one interrupted transaction, including %s: resolve them by hand", c.name, c.workspace))
			continue
		}
		if err := recoverWorkspace(c.workspace, c.target, c.backup, c.name, reconcile); err != nil {
			unresolved = append(unresolved, err)
		}
	}
	return errors.Join(unresolved...)
}

func recoverWorkspace(workspace string, target string, backup string, name string, reconcile Reconciler) error {
	info, err := os.Lstat(target)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("inspect install %s: %w", name, err)
		}
		if err := os.Rename(backup, target); err != nil {
			return fmt.Errorf("restore interrupted install %s: %w", name, err)
		}
		cleanupWorkspace(workspace)
		return nil
	}
	if !info.IsDir() {
		return fmt.Errorf("install %s is not a directory, so recovery cannot tell what it is: resolve %s by hand", name, workspace)
	}
	phase := PhaseCommitted
	if reconcile != nil {
		classified, err := reconcile(name, target, backup)
		if err != nil {
			return fmt.Errorf("classify interrupted install %s: %w", name, err)
		}
		phase = classified
	}
	switch phase {
	case PhaseCommitted:
		if err := os.RemoveAll(backup); err != nil {
			return fmt.Errorf("retire superseded install %s: %w", name, err)
		}
		if err := os.RemoveAll(workspace); err != nil {
			return fmt.Errorf("retire superseded install %s: %w", name, err)
		}
		return nil
	case PhasePrePublish:
		return restoreOverTarget(workspace, target, backup, name)
	default:
		return fmt.Errorf("interrupted install %s matches neither the live target nor the retained backup: resolve %s by hand", name, workspace)
	}
}

func restoreOverTarget(workspace string, target string, backup string, name string) error {
	failed := filepath.Join(workspace, "failed")
	if err := os.RemoveAll(failed); err != nil {
		return fmt.Errorf("clear the superseded install set aside in %s: %w", workspace, err)
	}
	if err := os.Rename(target, failed); err != nil {
		return fmt.Errorf("set aside superseded install %s: %w", name, err)
	}
	if err := os.Rename(backup, target); err != nil {
		return fmt.Errorf("restore interrupted install %s: %w", name, err)
	}
	if err := os.RemoveAll(failed); err != nil {
		return fmt.Errorf("remove superseded install %s: %w", name, err)
	}
	cleanupWorkspace(workspace)
	return nil
}

func markerTarget(workspace string) (string, bool, error) {
	path := filepath.Join(workspace, markerFileName)
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, err
	}
	if !info.Mode().IsRegular() {
		return "", false, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false, err
	}
	magic, rest, ok := strings.Cut(string(data), "\n")
	if !ok || magic != markerMagic {
		return "", false, nil
	}
	line, _, ok := strings.Cut(rest, "\n")
	if !ok {
		return "", false, nil
	}
	name, ok := strings.CutPrefix(line, "target ")
	if !ok {
		return "", false, nil
	}
	return name, true, nil
}

func recoverableTarget(dir string, name string) (string, string, bool) {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || name != filepath.Base(name) {
		return "", "", false
	}
	if strings.HasPrefix(name, workspacePrefix) {
		return "", "", false
	}
	if strings.ContainsRune(name, 0) || len(name) > 255 {
		return "", "", false
	}
	return name, filepath.Join(dir, name), true
}

func rollback(target string, backup string, hadPrevious bool, cause error) error {
	if !hadPrevious {
		if err := os.RemoveAll(target); err != nil {
			return errors.Join(cause, fmt.Errorf("remove failed install: %w", err))
		}
		return cause
	}
	failed := filepath.Join(filepath.Dir(backup), "failed")
	if err := os.Rename(target, failed); err != nil {
		_ = os.Remove(filepath.Join(filepath.Dir(backup), markerFileName))
		return errors.Join(cause, fmt.Errorf("remove failed install: %w", err))
	}
	if err := os.Rename(backup, target); err != nil {
		return errors.Join(cause, fmt.Errorf("restore previous install: %w", err))
	}
	_ = os.RemoveAll(failed)
	return cause
}

func cleanupWorkspace(workspace string) {
	if _, err := os.Stat(filepath.Join(workspace, "previous")); err == nil {
		return
	}
	_ = os.RemoveAll(workspace)
}

func WriteFileAtomically(path string, data []byte, perm os.FileMode) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".qg-lockfile-")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer func() { _ = os.Remove(tempPath) }()
	if err := temp.Chmod(perm); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return replaceFile(tempPath, path)
}
