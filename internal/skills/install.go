package skills

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/installtxn"
)

const LockFileName = "skills.lock"

var ErrNameClash = errors.New("a different skill with that name is already installed")

type GitRunner func(ctx context.Context, destination string, source string) error

type InstallOptions struct {
	Source    string
	Dir       string
	Force     bool
	GitRunner GitRunner
}

type InstallResult struct {
	Name         string `json:"name"`
	Path         string `json:"path"`
	Hash         string `json:"hash"`
	Source       string `json:"source"`
	Updated      bool   `json:"updated"`
	PreviousHash string `json:"previousHash,omitempty"`
}

type LockEntry struct {
	Source string `json:"source"`
	Hash   string `json:"hash"`
}

type SkillInfo struct {
	Skill     Skill  `json:"skill"`
	Source    string `json:"source,omitempty"`
	Hash      string `json:"hash,omitempty"`
	HashDrift bool   `json:"hashDrift"`
}

func Install(ctx context.Context, options InstallOptions) (InstallResult, error) {
	source := strings.TrimSpace(options.Source)
	if source == "" {
		return InstallResult{}, errors.New("a skill source (git URL or path) is required")
	}
	dir := strings.TrimSpace(options.Dir)
	if dir == "" {
		return InstallResult{}, errors.New("a skills directory is required")
	}
	source = canonicalSource(source)

	fetchDir, cleanup, err := fetchSource(ctx, source, options.GitRunner)
	if err != nil {
		return InstallResult{}, err
	}
	defer cleanup()

	skillDir, err := locateSkillDir(fetchDir)
	if err != nil {
		return InstallResult{}, err
	}

	manifestPath := filepath.Join(skillDir, skillFileName)
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return InstallResult{}, fmt.Errorf("read SKILL.md: %w", err)
	}
	parsed := parseSkill(filepath.Base(skillDir), manifestPath, string(data))
	name := strings.TrimSpace(parsed.Name)
	if name == "" || !validSkillName(name) {
		return InstallResult{}, fmt.Errorf("skill has no usable name (set a frontmatter `name:` or use a directory name of letters, numbers, dots, dashes, or underscores)")
	}

	hash := hashContent(data)

	staged, cleanupStage, err := installtxn.StageDir(dir)
	if err != nil {
		return InstallResult{}, err
	}
	defer cleanupStage()
	if err := os.MkdirAll(staged, 0o755); err != nil {
		return InstallResult{}, fmt.Errorf("create staged skill dir: %w", err)
	}
	stagedManifest := filepath.Join(staged, skillFileName)
	if err := os.WriteFile(stagedManifest, data, 0o644); err != nil {
		return InstallResult{}, fmt.Errorf("stage SKILL.md: %w", err)
	}
	stagedData, err := os.ReadFile(stagedManifest)
	if err != nil || hashContent(stagedData) != hash {
		if err != nil {
			return InstallResult{}, fmt.Errorf("validate staged SKILL.md: %w", err)
		}
		return InstallResult{}, errors.New("validate staged SKILL.md: copied content hash differs from source")
	}

	unlock, err := installtxn.Lock(dir)
	if err != nil {
		return InstallResult{}, err
	}
	defer unlock()
	if err := installtxn.Recover(dir, lockReconciler(dir)); err != nil {
		return InstallResult{}, err
	}

	lock, err := ReadLock(dir)
	if err != nil {
		return InstallResult{}, err
	}
	previous, existed := lock[name]
	if existed && previous.Source != source && !options.Force {
		return InstallResult{}, fmt.Errorf("%w: %q is installed from %s (use --force to overwrite)", ErrNameClash, name, previous.Source)
	}

	target := filepath.Join(dir, name)
	lock[name] = LockEntry{Source: source, Hash: hash}
	if err := installtxn.CommitDir(target, staged, func() error {
		return writeLock(dir, lock)
	}); err != nil {
		return InstallResult{}, err
	}

	result := InstallResult{
		Name:   name,
		Path:   filepath.Join(target, skillFileName),
		Hash:   hash,
		Source: source,
	}
	if existed {
		result.Updated = previous.Hash != hash
		result.PreviousHash = previous.Hash
	}
	return result, nil
}

func lockReconciler(dir string) installtxn.Reconciler {
	return func(name string, target string, backup string) (installtxn.Phase, error) {
		lock, err := ReadLock(dir)
		if err != nil {
			return installtxn.PhaseUnknown, err
		}
		entry, locked := lock[name]
		if !locked {
			return installtxn.PhaseUnknown, nil
		}
		if entry.Hash == "" {
			return installtxn.PhaseUnknown, nil
		}
		targetHash, err := manifestHash(target)
		if err != nil {
			return installtxn.PhaseUnknown, err
		}
		if targetHash == entry.Hash {
			return installtxn.PhaseCommitted, nil
		}
		backupHash, err := manifestHash(backup)
		if err != nil {
			return installtxn.PhaseUnknown, err
		}
		if backupHash == entry.Hash {
			return installtxn.PhasePrePublish, nil
		}
		return installtxn.PhaseUnknown, nil
	}
}

func manifestHash(path string) (string, error) {
	data, err := os.ReadFile(filepath.Join(path, skillFileName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("read %s: %w", skillFileName, err)
	}
	return hashContent(data), nil
}

func Remove(dir string, name string) error {
	dir = strings.TrimSpace(dir)
	name = strings.TrimSpace(name)
	if dir == "" || name == "" {
		return errors.New("a skills directory and skill name are required")
	}
	if !validSkillName(name) {
		return fmt.Errorf("invalid skill name %q", name)
	}

	unlock, err := installtxn.Lock(dir)
	if err != nil {
		return err
	}
	defer unlock()
	if err := installtxn.Recover(dir, lockReconciler(dir)); err != nil {
		return err
	}

	lock, err := ReadLock(dir)
	if err != nil {
		return err
	}
	_, locked := lock[name]
	target := filepath.Join(dir, name)
	_, statErr := os.Stat(target)
	present := statErr == nil
	if !locked && !present {
		return fmt.Errorf("skill %q is not installed", name)
	}

	if present {
		if err := installtxn.RemoveDir(target, func() error {
			if !locked {
				return nil
			}
			delete(lock, name)
			return writeLock(dir, lock)
		}); err != nil {
			return fmt.Errorf("remove skill dir: %w", err)
		}
	} else if locked {
		delete(lock, name)
		if err := writeLock(dir, lock); err != nil {
			return err
		}
	}
	return nil
}

func InfoFromRoots(primaryDir string, roots []string, name string) (SkillInfo, bool) {
	loaded, _, err := LoadFromRoots(roots)
	if err != nil {
		return SkillInfo{}, false
	}
	target := strings.TrimSpace(name)
	var skill Skill
	found := false
	for _, candidate := range loaded {
		if candidate.Name == target {
			skill = candidate
			found = true
			break
		}
	}
	if !found {
		return SkillInfo{}, false
	}
	info := SkillInfo{Skill: skill}
	primaryDir = strings.TrimSpace(primaryDir)
	if primaryDir == "" {
		return info, true
	}
	skillPath := filepath.Clean(skill.Path)
	primaryRoot := filepath.Clean(primaryDir)
	rel, err := filepath.Rel(primaryRoot, skillPath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return info, true
	}
	if lock, err := ReadLock(primaryDir); err == nil {
		if entry, found := lock[skill.Name]; found {
			info.Source = entry.Source
			info.Hash = entry.Hash
		}
	}
	info.HashDrift = skillHashDrift(skill, info.Hash)
	return info, true
}

func ReadLock(dir string) (map[string]LockEntry, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return map[string]LockEntry{}, nil
	}
	data, err := os.ReadFile(filepath.Join(dir, LockFileName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]LockEntry{}, nil
		}
		return nil, fmt.Errorf("read %s: %w", LockFileName, err)
	}
	entries := map[string]LockEntry{}
	if len(strings.TrimSpace(string(data))) == 0 {
		return entries, nil
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("parse %s: %w", LockFileName, err)
	}
	return entries, nil
}

func writeLock(dir string, entries map[string]LockEntry) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create skills dir: %w", err)
	}
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", LockFileName, err)
	}
	if err := installtxn.WriteFileAtomically(filepath.Join(dir, LockFileName), append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", LockFileName, err)
	}
	return nil
}

func fetchSource(ctx context.Context, source string, runner GitRunner) (string, func(), error) {
	if isLocalPath(source) {
		info, err := os.Stat(source)
		if err != nil {
			return "", func() {}, fmt.Errorf("read source: %w", err)
		}
		if !info.IsDir() {
			return "", func() {}, fmt.Errorf("source must be a directory: %s", source)
		}
		abs, err := filepath.Abs(source)
		if err != nil {
			return "", func() {}, err
		}
		return abs, func() {}, nil
	}

	if runner == nil {
		runner = defaultGitRunner
	}
	temp, err := os.MkdirTemp("", "qg-skill-fetch-")
	if err != nil {
		return "", func() {}, fmt.Errorf("create temp dir: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(temp) }
	if err := runner(ctx, temp, source); err != nil {
		cleanup()
		return "", func() {}, fmt.Errorf("fetch %s: %w", source, err)
	}
	return temp, cleanup, nil
}

func defaultGitRunner(ctx context.Context, destination string, source string) error {
	command := exec.CommandContext(ctx, "git", "clone", "--depth", "1", "--", source, destination)
	command.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("git clone failed: %v: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func locateSkillDir(root string) (string, error) {
	if fileExists(filepath.Join(root, skillFileName)) {
		return root, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", fmt.Errorf("scan source: %w", err)
	}
	matches := []string{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		candidate := filepath.Join(root, entry.Name())
		if fileExists(filepath.Join(candidate, skillFileName)) {
			matches = append(matches, candidate)
		}
	}
	sort.Strings(matches)
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("no %s found in source", skillFileName)
	case 1:
		return matches[0], nil
	default:
		return "", fmt.Errorf("source contains multiple skills (%d); install one at a time", len(matches))
	}
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func canonicalSource(source string) string {
	if !isLocalPath(source) {
		return source
	}
	abs, err := filepath.Abs(source)
	if err != nil {
		return source
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return abs
}

func isLocalPath(source string) bool {
	if source == "" {
		return false
	}
	if strings.HasPrefix(source, ".") || strings.HasPrefix(source, "/") || strings.HasPrefix(source, "~") {
		return true
	}
	if filepath.IsAbs(source) {
		return true
	}
	if hasURLScheme(source) {
		return false
	}
	if idx := strings.Index(source, ":"); idx > 0 {
		host := source[:idx]
		if strings.Contains(host, "@") {
			return false
		}
		if len(host) == 1 {
			return true
		}
		if strings.Contains(host, ".") {
			return false
		}
	}
	return true
}

func hasURLScheme(source string) bool {
	for _, scheme := range []string{"http://", "https://", "git://", "ssh://", "git+ssh://", "ftp://", "ftps://", "file://"} {
		if strings.HasPrefix(strings.ToLower(source), scheme) {
			return true
		}
	}
	return false
}

func validSkillName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return false
	}
	return name == filepath.Base(name)
}

func hashContent(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func skillHashDrift(skill Skill, lockHash string) bool {
	lockHash = strings.TrimSpace(lockHash)
	if lockHash == "" {
		return false
	}
	data, err := os.ReadFile(skill.Path)
	if err != nil {
		return true
	}
	return hashContent(data) != lockHash
}
