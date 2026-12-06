package sandbox

import (
	"net"
	"net/url"
	"path/filepath"
	"strings"
)

type ScopeKind string

const (
	ScopeToolWide ScopeKind = ""
	ScopeFile     ScopeKind = "file"
	ScopeDir      ScopeKind = "dir"
	ScopeHost     ScopeKind = "host"
)

var scopeArgKeys = []struct {
	key  string
	kind ScopeKind
}{
	{"path", ScopeFile},
	{"file", ScopeFile},
	{"directory", ScopeDir},
	{"dir", ScopeDir},
	{"cwd", ScopeDir},
	{"workdir", ScopeDir},
}

func DeriveScope(toolName string, args map[string]any) (string, ScopeKind) {
	if toolName == "browser_open" {
		if host, ok := deriveBrowserHostScope(args["url"]); ok {
			return host, ScopeHost
		}
	}
	if toolName == "web_fetch" {
		if host, ok := deriveHostScope(args["url"]); ok {
			return host, ScopeHost
		}
	}
	for _, candidate := range scopeArgKeys {
		value, ok := args[candidate.key].(string)
		if !ok {
			continue
		}
		trimmed := strings.TrimSpace(value)
		if trimmed == "" || filepath.Clean(trimmed) == "." {
			continue
		}
		return trimmed, candidate.kind
	}
	return "", ScopeToolWide
}

func deriveHostScope(value any) (string, bool) {
	raw, ok := value.(string)
	if !ok {
		return "", false
	}
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return "", false
	}
	host := normalizeHostScope(parsed.Hostname())
	return host, host != ""
}

func deriveBrowserHostScope(value any) (string, bool) {
	raw, ok := value.(string)
	if !ok {
		return "", false
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed != "" && !strings.Contains(trimmed, "://") {
		if !browserURLLooksLikeBareHost(trimmed) {
			return "", false
		}
		trimmed = "https://" + trimmed
	}
	return deriveHostScope(trimmed)
}

func browserURLLooksLikeBareHost(raw string) bool {
	if raw == "" || strings.HasPrefix(raw, "//") {
		return false
	}
	authority := raw
	if cut := strings.IndexAny(authority, "/?#"); cut >= 0 {
		authority = authority[:cut]
	}
	if authority == "" || strings.Contains(authority, "@") {
		return false
	}
	host := authority
	if strings.HasPrefix(authority, "[") {
		end := strings.Index(authority, "]")
		if end <= 1 {
			return false
		}
		host = authority[1:end]
		if rest := authority[end+1:]; rest != "" {
			if !strings.HasPrefix(rest, ":") || !isDecimalPort(rest[1:]) {
				return false
			}
		}
	} else if strings.Contains(authority, ":") {
		before, after, _ := strings.Cut(authority, ":")
		if before == "" || !isDecimalPort(after) {
			return false
		}
		host = before
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return false
	}
	return host == "localhost" || strings.Contains(host, ".") || net.ParseIP(host) != nil
}

func isDecimalPort(raw string) bool {
	if raw == "" {
		return false
	}
	for _, r := range raw {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func resolveScopeAbs(raw string, workspaceRoot string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if filepath.IsAbs(trimmed) {
		return filepath.Clean(trimmed)
	}
	if root := strings.TrimSpace(workspaceRoot); root != "" {
		return filepath.Clean(filepath.Join(root, trimmed))
	}
	if abs, err := filepath.Abs(trimmed); err == nil {
		return abs
	}
	return filepath.Clean(trimmed)
}

func resolveScopeForKind(raw string, kind ScopeKind, workspaceRoot string) string {
	scope, kind := reconcileScope(strings.TrimSpace(raw), kind)
	switch kind {
	case ScopeFile, ScopeDir:
		return resolveScopeAbs(scope, workspaceRoot)
	case ScopeHost:
		return normalizeHostScope(scope)
	default:
		return ""
	}
}

func normalizeHostScope(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if parsed, err := url.Parse(trimmed); err == nil && parsed.Host != "" {
		trimmed = parsed.Hostname()
	} else if host, _, err := net.SplitHostPort(trimmed); err == nil {
		trimmed = host
	}
	trimmed = strings.Trim(trimmed, "[]")
	trimmed = strings.TrimSuffix(trimmed, ".")
	return strings.ToLower(strings.TrimSpace(trimmed))
}

func grantCovers(grant Grant, reqScope string) bool {
	switch grant.ScopeKind {
	case ScopeToolWide:
		return true
	case ScopeFile:
		return reqScope != "" && scopePathEqual(grant.Scope, reqScope)
	case ScopeDir:
		if reqScope == "" || grant.Scope == "" {
			return false
		}
		return pathWithinRoot(grant.Scope, reqScope)
	case ScopeHost:
		return reqScope != "" && normalizeHostScope(reqScope) == normalizeHostScope(grant.Scope)
	default:
		return false
	}
}

func scopePathEqual(a, b string) bool {
	rel, err := filepath.Rel(a, b)
	return err == nil && rel == "."
}

func scopeSpecificity(kind ScopeKind) int {
	switch kind {
	case ScopeFile, ScopeHost:
		return 2
	case ScopeDir:
		return 1
	default:
		return 0
	}
}

func moreSpecific(a Grant, b Grant) bool {
	if sa, sb := scopeSpecificity(a.ScopeKind), scopeSpecificity(b.ScopeKind); sa != sb {
		return sa > sb
	}
	if len(a.Scope) != len(b.Scope) {
		return len(a.Scope) > len(b.Scope)
	}
	return a.ApprovedAt > b.ApprovedAt
}
