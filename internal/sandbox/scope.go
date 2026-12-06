package sandbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

type Scope struct {
	mu            sync.RWMutex
	workspaceRoot string
	readRoots     []string
	extraRoots    []string
	tempReads     map[string]int
	tempWrites    map[string]int
}

func NewScope(workspaceRoot string, extras []string) (*Scope, error) {
	scope := &Scope{workspaceRoot: normalizeWorkspaceRootBestEffort(workspaceRoot)}
	for _, extra := range extras {
		if _, err := scope.Add(extra); err != nil {
			return nil, fmt.Errorf("write root %q: %w", extra, err)
		}
	}
	if scope.workspaceRoot != "" {
		for _, root := range defaultTempWriteRootCandidates() {
			_, _ = scope.Add(root)
		}
	}
	return scope, nil
}

func (s *Scope) WorkspaceRoot() string {
	return s.workspaceRoot
}

func (s *Scope) Roots() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	roots := make([]string, 0, 1+len(s.extraRoots))
	roots = append(roots, s.workspaceRoot)
	roots = append(roots, s.extraRoots...)
	return roots
}

func (s *Scope) ReadRoots() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	roots := make([]string, 0, 1+len(s.extraRoots)+len(s.readRoots))
	roots = append(roots, s.workspaceRoot)
	roots = append(roots, s.extraRoots...)
	roots = append(roots, s.readRoots...)
	return dedupeScopeRoots(roots)
}

func (s *Scope) Add(path string) (string, error) {
	root, err := normalizeScopeRoot(path)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.permanentWriteRootCoversLocked(root) {
		return root, nil
	}
	for _, existing := range s.extraRoots {
		if existing == root && s.temporaryWriteLocked(existing) {
			delete(s.tempWrites, root)
			return root, nil
		}
	}
	s.extraRoots = append(s.extraRoots, root)
	return root, nil
}

func (s *Scope) temporaryWriteLocked(root string) bool {
	_, temporary := s.tempWrites[root]
	return temporary
}

func (s *Scope) permanentReadRootCoversLocked(root string) bool {
	if s.permanentWriteRootCoversLocked(root) {
		return true
	}
	for _, existing := range s.readRoots {
		if pathWithinRoot(existing, root) && !s.temporaryReadLocked(existing) {
			return true
		}
	}
	return false
}

func (s *Scope) permanentWriteRootCoversLocked(root string) bool {
	for _, existing := range append([]string{s.workspaceRoot}, s.extraRoots...) {
		if pathWithinRoot(existing, root) && !s.temporaryWriteLocked(existing) {
			return true
		}
	}
	return false
}

func (s *Scope) temporaryReadLocked(root string) bool {
	_, temporary := s.tempReads[root]
	return temporary
}

func (s *Scope) AddRead(path string) (string, error) {
	root, err := normalizeScopeRoot(path)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.permanentWriteRootCoversLocked(root) {
		return root, nil
	}
	if s.permanentReadRootCoversLocked(root) {
		return root, nil
	}
	for _, existing := range s.readRoots {
		if existing == root && s.temporaryReadLocked(existing) {
			delete(s.tempReads, root)
			return root, nil
		}
	}
	s.readRoots = append(s.readRoots, root)
	return root, nil
}

func (s *Scope) AddTemporaryRead(path string) (string, func(), error) {
	root, err := normalizeScopeRoot(path)
	if err != nil {
		return "", nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.permanentWriteRootCoversLocked(root) {
		return root, func() {}, nil
	}
	if s.permanentReadRootCoversLocked(root) {
		return root, func() {}, nil
	}
	if s.tempReads == nil {
		s.tempReads = map[string]int{}
	}
	if _, held := s.tempReads[root]; held {
		s.tempReads[root]++
		return root, oncePerHolder(func() { s.releaseTemporaryRead(root) }), nil
	}
	s.readRoots = append(s.readRoots, root)
	if s.tempReads == nil {
		s.tempReads = map[string]int{}
	}
	s.tempReads[root] = 1
	return root, oncePerHolder(func() { s.releaseTemporaryRead(root) }), nil
}

func (s *Scope) AddTemporaryWrite(path string) (string, func(), error) {
	root, err := normalizeScopeRoot(path)
	if err != nil {
		return "", nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.permanentWriteRootCoversLocked(root) {
		return root, func() {}, nil
	}
	if s.tempWrites == nil {
		s.tempWrites = map[string]int{}
	}
	if _, held := s.tempWrites[root]; held {
		s.tempWrites[root]++
		return root, oncePerHolder(func() { s.releaseTemporaryWrite(root) }), nil
	}
	s.extraRoots = append(s.extraRoots, root)
	s.tempWrites[root] = 1
	return root, oncePerHolder(func() { s.releaseTemporaryWrite(root) }), nil
}

func (s *Scope) releaseTemporaryRead(root string) {
	s.mu.Lock()
	remaining, tracked := s.tempReads[root]
	if !tracked {
		s.mu.Unlock()
		return
	}
	remaining--
	if remaining > 0 {
		s.tempReads[root] = remaining
		s.mu.Unlock()
		return
	}
	delete(s.tempReads, root)
	s.readRoots = removeScopeRoot(s.readRoots, root)
	s.mu.Unlock()
}

func (s *Scope) releaseTemporaryWrite(root string) {
	s.mu.Lock()
	remaining, tracked := s.tempWrites[root]
	if !tracked {
		s.mu.Unlock()
		return
	}
	remaining--
	if remaining > 0 {
		s.tempWrites[root] = remaining
		s.mu.Unlock()
		return
	}
	delete(s.tempWrites, root)
	s.extraRoots = removeScopeRoot(s.extraRoots, root)
	s.mu.Unlock()
}

func oncePerHolder(release func()) func() {
	var once sync.Once
	return func() { once.Do(release) }
}

func removeScopeRoot(roots []string, root string) []string {
	next := roots[:0]
	for _, existing := range roots {
		if existing != root {
			next = append(next, existing)
		}
	}
	return next
}

func dedupeScopeRoots(roots []string) []string {
	seen := map[string]struct{}{}
	out := roots[:0]
	for _, root := range roots {
		if root == "" {
			continue
		}
		if _, ok := seen[root]; ok {
			continue
		}
		seen[root] = struct{}{}
		out = append(out, root)
	}
	return out
}

func (s *Scope) validate(requestedPath string) *pathBlock {
	return withOutsideWorkspaceAccessReason(s.validateAgainstRoots(requestedPath, s.Roots()), requestedPath, SideEffectWrite)
}

func (s *Scope) validateRead(requestedPath string) *pathBlock {
	return withOutsideWorkspaceAccessReason(s.validateAgainstRoots(requestedPath, s.ReadRoots()), requestedPath, SideEffectRead)
}

func withOutsideWorkspaceAccessReason(block *pathBlock, requestedPath string, sideEffect SideEffect) *pathBlock {
	if block == nil || block.Code != BlockOutsideWorkspace || !strings.Contains(block.Reason, " is outside the workspace") {
		return block
	}
	switch sideEffect {
	case SideEffectRead:
		block.Reason = fmt.Sprintf("Reading %s requires access outside the workspace.", requestedPath)
	case SideEffectWrite, SideEffectOutOfWorkspace:
		block.Reason = fmt.Sprintf("Writing to %s requires access outside the workspace. Use /add-dir or --add-dir to allow writes there.", requestedPath)
	}
	return block
}

func (s *Scope) validateAgainstRoots(requestedPath string, roots []string) *pathBlock {
	if len(roots) == 0 {
		return &pathBlock{
			Code:   BlockOutsideWorkspace,
			Path:   requestedPath,
			Reason: fmt.Sprintf("%s is outside the workspace", requestedPath),
		}
	}
	if !filepath.IsAbs(requestedPath) {
		return validateWorkspacePath(roots[0], requestedPath)
	}
	var outsideBlock *pathBlock
	var traversalBlock *pathBlock
	for _, root := range roots {
		normalized := NormalizePrefixForRoot(requestedPath, root)
		block := validateWorkspacePath(root, normalized)
		if block == nil {
			return nil
		}
		switch block.Code {
		case BlockSymlinkTraversal:
			if traversalBlock == nil {
				traversalBlock = block
			}
		default:
			if outsideBlock == nil {
				outsideBlock = block
			}
		}
	}
	if traversalBlock != nil {
		return &pathBlock{
			Code:   BlockSymlinkTraversal,
			Path:   requestedPath,
			Reason: traversalBlock.Reason,
		}
	}
	return &pathBlock{
		Code:   BlockOutsideWorkspace,
		Path:   requestedPath,
		Reason: fmt.Sprintf("%s is outside the workspace (use /add-dir or --add-dir to allow writes there)", requestedPath),
	}
}

func NormalizePrefixForRoot(absPath, resolvedRoot string) string {
	volume := filepath.VolumeName(absPath)
	volumeRoot := volume + string(filepath.Separator)
	tail := strings.TrimPrefix(filepath.Clean(absPath), volume)
	parts := strings.Split(strings.TrimPrefix(tail, string(filepath.Separator)), string(filepath.Separator))
	current := volumeRoot
	for i, part := range parts {
		if part == "" {
			continue
		}
		if current == resolvedRoot {
			return filepath.Join(append([]string{current}, parts[i:]...)...)
		}
		next := filepath.Join(current, part)
		info, lerr := os.Lstat(next)
		if lerr != nil {
			return filepath.Join(append([]string{current}, parts[i:]...)...)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if pathWithinRoot(resolvedRoot, current) {
				return filepath.Join(append([]string{current}, parts[i:]...)...)
			}
			resolved, err := filepath.EvalSymlinks(next)
			if err != nil {
				return filepath.Join(append([]string{current}, parts[i:]...)...)
			}
			current = resolved
			continue
		}
		resolved, err := filepath.EvalSymlinks(next)
		if err != nil {
			current = next
		} else {
			current = resolved
		}
	}
	return current
}

func normalizeWorkspaceRootBestEffort(workspaceRoot string) string {
	trimmed := strings.TrimSpace(workspaceRoot)
	if trimmed == "" {
		return ""
	}
	absolute, err := filepath.Abs(trimmed)
	if err != nil {
		return filepath.Clean(trimmed)
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		return resolved
	}
	return filepath.Clean(absolute)
}

func normalizeScopeRoot(path string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", errors.New("write root path is empty")
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, "~"+string(filepath.Separator)) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("expand ~: %w", err)
		}
		trimmed = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(trimmed[1:], "/"), string(filepath.Separator)))
	}
	absolute, err := filepath.Abs(trimmed)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", fmt.Errorf("write root must exist: %w", err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("write root %s is not a directory", resolved)
	}
	if filepath.Dir(resolved) == resolved {
		return "", fmt.Errorf("refusing filesystem root %s as a write root", resolved)
	}
	return resolved, nil
}

func defaultTempWriteRootCandidates() []string {
	return defaultTempWriteRootCandidatesForGOOS(runtime.GOOS, os.Getenv)
}

func defaultTempWriteRootCandidatesForGOOS(goos string, getenv func(string) string) []string {
	var roots []string
	if goos == "windows" {
		for _, key := range []string{"TEMP", "TMP"} {
			if root := strings.TrimSpace(getenv(key)); root != "" {
				roots = append(roots, root)
			}
		}
		return roots
	}
	if goos != "windows" {
		roots = append(roots, "/tmp")
	}
	if tmpdir := strings.TrimSpace(getenv("TMPDIR")); tmpdir != "" {
		roots = append(roots, tmpdir)
	}
	return roots
}

func defaultTempWriteRoots() []string {
	return normalizeProfileDirs(defaultTempWriteRootCandidates())
}

func pathWithinRoot(root string, candidate string) bool {
	if root == "" {
		return false
	}
	relative, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative))
}
