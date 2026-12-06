package sandbox

import (
	"os"
	"path/filepath"
	"strings"
)

func resolvePolicyPath(entry string) (string, bool) {
	trimmed := strings.TrimSpace(entry)
	if trimmed == "" {
		return "", false
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, "~"+string(filepath.Separator)) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false
		}
		trimmed = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(trimmed[1:], "/"), string(filepath.Separator)))
	}
	absolute, err := filepath.Abs(trimmed)
	if err != nil {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", false
	}
	return resolved, true
}

func resolvePolicyPaths(entries []string) []string {
	if len(entries) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(entries))
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		resolved, ok := resolvePolicyPath(entry)
		if !ok {
			continue
		}
		if _, dup := seen[resolved]; dup {
			continue
		}
		seen[resolved] = struct{}{}
		out = append(out, resolved)
	}
	return out
}

func resolveWriteRootPaths(entries []string) []string {
	resolved := resolvePolicyPaths(entries)
	if len(resolved) == 0 {
		return nil
	}
	out := make([]string, 0, len(resolved))
	for _, path := range resolved {
		info, err := os.Stat(path)
		if err != nil || !info.IsDir() {
			continue
		}
		if filepath.Dir(path) == path {
			continue
		}
		out = append(out, path)
	}
	return out
}

func pathUnderPolicyRoot(requestedPath, root, workspaceRoot string) bool {
	if root == "" {
		return false
	}
	abs := requestedPath
	if !filepath.IsAbs(abs) {
		if workspaceRoot == "" {
			return false
		}
		abs = filepath.Join(workspaceRoot, abs)
	}
	normalized := NormalizePrefixForRoot(abs, root)
	return pathWithinRoot(root, normalized)
}

func readDenied(policy Policy, workspaceRoot, path string) bool {
	return readDeniedResolved(workspaceRoot, resolvePolicyPaths(policy.DenyRead), resolvePolicyPaths(policy.AllowRead), path)
}

func readDeniedResolved(workspaceRoot string, denyRoots, allowRoots []string, path string) bool {
	if len(denyRoots) == 0 {
		return false
	}
	for _, deny := range denyRoots {
		if !pathUnderPolicyRoot(path, deny, workspaceRoot) {
			continue
		}
		reincluded := false
		for _, allow := range allowRoots {
			if pathWithinRoot(deny, allow) && pathUnderPolicyRoot(path, allow, workspaceRoot) {
				reincluded = true
				break
			}
		}
		if !reincluded {
			return true
		}
	}
	return false
}

type ReadExclusions struct {
	workspaceRoot string
	denyRoots     []string
	allowRoots    []string
}

func (rx *ReadExclusions) Active() bool {
	return rx != nil && len(rx.denyRoots) > 0
}

func (rx *ReadExclusions) PathExcluded(path string) bool {
	if !rx.Active() {
		return false
	}
	return readDeniedResolved(rx.workspaceRoot, rx.denyRoots, rx.allowRoots, path)
}

func (rx *ReadExclusions) DirExcluded(path string) bool {
	if !rx.Active() {
		return false
	}
	if !readDeniedResolved(rx.workspaceRoot, rx.denyRoots, rx.allowRoots, path) {
		return false
	}
	abs := path
	if !filepath.IsAbs(abs) && rx.workspaceRoot != "" {
		abs = filepath.Join(rx.workspaceRoot, path)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	return !hasNestedAllowReadResolved(rx.allowRoots, abs)
}

func allowWriteScope(policy Policy) *Scope {
	roots := resolveWriteRootPaths(policy.AllowWrite)
	if len(roots) == 0 {
		return nil
	}
	return &Scope{workspaceRoot: roots[0], extraRoots: roots[1:]}
}

func validateWritePath(scope *Scope, policy Policy, enforceWorkspace bool, workspaceRoot, path string) *pathBlock {
	for _, deny := range resolvePolicyPaths(policy.DenyWrite) {
		if pathUnderPolicyRoot(path, deny, workspaceRoot) {
			return &pathBlock{
				Code:   BlockDenied,
				Path:   path,
				Reason: path + " is excluded by the sandbox DenyWrite policy",
			}
		}
	}
	if !enforceWorkspace {
		return nil
	}
	base := scope.validate(path)
	if base == nil {
		return nil
	}
	if filepath.IsAbs(path) {
		if allow := allowWriteScope(policy); allow != nil && allow.validate(path) == nil {
			return nil
		}
	}
	return base
}

func validatePathWithPolicy(scope *Scope, policy Policy, sideEffect SideEffect, enforceWorkspace bool, workspaceRoot, path string) *pathBlock {
	if workspaceRoot == "" && !filepath.IsAbs(path) {
		if enforceWorkspace || policyHasPathLists(policy) {
			return &pathBlock{
				Code:   BlockOutsideWorkspace,
				Path:   path,
				Reason: path + " cannot be validated without a workspace root",
			}
		}
		return nil
	}
	switch sideEffect {
	case SideEffectRead:
		if readDenied(policy, workspaceRoot, path) {
			return &pathBlock{
				Code:   BlockDenied,
				Path:   path,
				Reason: path + " is excluded by the sandbox DenyRead policy",
			}
		}
		if enforceWorkspace {
			return scope.validateRead(path)
		}
		return nil
	case SideEffectWrite, SideEffectOutOfWorkspace:
		return validateWritePath(scope, policy, enforceWorkspace, workspaceRoot, path)
	default:
		if enforceWorkspace {
			return scope.validate(path)
		}
		return nil
	}
}

func hasNestedAllowReadResolved(allowRoots []string, dir string) bool {
	for _, allow := range allowRoots {
		if allow != dir && pathWithinRoot(dir, allow) {
			return true
		}
	}
	return false
}

func workspaceRelGlob(workspaceRoot, target string) (string, bool) {
	rel, err := filepath.Rel(workspaceRoot, target)
	if err != nil {
		return "", false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func ReadExclusionGlobs(policy Policy, scope *Scope) []string {
	denyRoots := resolvePolicyPaths(policy.DenyRead)
	if len(denyRoots) == 0 || scope == nil {
		return nil
	}
	workspaceRoot := scope.WorkspaceRoot()
	if workspaceRoot == "" {
		return nil
	}
	var globs []string
	for _, deny := range denyRoots {
		rel, ok := workspaceRelGlob(workspaceRoot, deny)
		if !ok {
			continue
		}
		globs = append(globs, "--glob", "!"+rel, "--glob", "!"+rel+"/**")
	}
	return globs
}

func policyHasPathLists(policy Policy) bool {
	return len(resolvePolicyPaths(policy.DenyRead)) > 0 ||
		len(resolvePolicyPaths(policy.AllowRead)) > 0 ||
		len(resolvePolicyPaths(policy.DenyWrite)) > 0 ||
		len(resolveWriteRootPaths(policy.AllowWrite)) > 0
}

func dedupeStrings(xs []string) []string {
	if len(xs) <= 1 {
		return xs
	}
	seen := make(map[string]struct{}, len(xs))
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		if _, dup := seen[x]; dup {
			continue
		}
		seen[x] = struct{}{}
		out = append(out, x)
	}
	return out
}
