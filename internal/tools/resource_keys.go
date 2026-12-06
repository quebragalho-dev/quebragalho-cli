package tools

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	ResourceKeyFile       = "file:"
	ResourceKeyDirectory  = "directory:"
	ResourceKeyRepository = "repository:" // reserved
	ResourceKeyProcess    = "process:"
	ResourceKeyPTY        = "pty:"     // reserved
	ResourceKeyBrowser    = "browser:" // reserved
	ResourceKeyEndpoint   = "endpoint:"
	ResourceKeySession    = "session:"
	ResourceKeyWorkspace  = "workspace:"
)

func NormalizeResourcePath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if strings.Contains(path, "://") {
		return ""
	}
	cleaned := filepath.Clean(path)
	if cleaned == "." {
		return "."
	}
	normalized := filepath.ToSlash(cleaned)
	normalized = strings.TrimPrefix(normalized, "./")
	if runtime.GOOS == "windows" {
		normalized = strings.ToLower(normalized)
	}
	return normalized
}

func fileResourceKeys(args map[string]any) []string {
	path := firstStringArg(args, "path", "file", "file_path", "filepath", "filename", "target")
	normalized := NormalizeResourcePath(path)
	if normalized == "" {
		return nil
	}
	return []string{ResourceKeyFile + normalized}
}

func directoryResourceKeys(args map[string]any) []string {
	path := firstStringArg(args, "path", "directory", "dir", "cwd", "workdir")
	normalized := NormalizeResourcePath(path)
	if normalized == "" {
		return nil
	}
	return []string{ResourceKeyDirectory + normalized}
}

func endpointResourceKeys(args map[string]any) []string {
	raw := firstStringArg(args, "url", "endpoint", "uri")
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	host := resourceHost(raw)
	if host == "" {
		return nil
	}
	return []string{ResourceKeyEndpoint + host}
}

func sessionResourceKeys(args map[string]any) []string {
	return scopedIDResourceKeys(ResourceKeySession, args, "session", "session_id", "sessionId")
}

func processResourceKeys(args map[string]any) []string {
	return scopedIDResourceKeys(ResourceKeyProcess, args,
		"session", "session_id", "sessionId", "process_id", "pid", "id")
}

func scopedIDResourceKeys(prefix string, args map[string]any, keys ...string) []string {
	id := strings.TrimSpace(firstStringArg(args, keys...))
	if id == "" {
		return nil
	}
	if len(id) > 128 {
		id = id[:128]
	}
	return []string{prefix + id}
}

func workspaceResourceKeys(_ map[string]any) []string {
	return []string{ResourceKeyWorkspace + "root"}
}

func scopedScanResourceKeys(args map[string]any) []string {
	path := firstStringArg(args, "path", "cwd", "dir", "directory")
	normalized := NormalizeResourcePath(path)
	if normalized == "" || normalized == "." {
		return nil
	}
	return []string{ResourceKeyDirectory + normalized}
}

func multiFileResourceKeys(args map[string]any) []string {
	var keys []string
	keys = append(keys, fileResourceKeys(args)...)
	if raw, ok := args["paths"]; ok {
		switch typed := raw.(type) {
		case []string:
			for _, p := range typed {
				if n := NormalizeResourcePath(p); n != "" {
					keys = append(keys, ResourceKeyFile+n)
				}
			}
		case []any:
			for _, item := range typed {
				if s, ok := item.(string); ok {
					if n := NormalizeResourcePath(s); n != "" {
						keys = append(keys, ResourceKeyFile+n)
					}
				}
			}
		}
	}
	return uniqueKeys(keys)
}

func applyPatchResourceKeys(args map[string]any) []string {
	var keys []string
	keys = append(keys, directoryResourceKeys(args)...)
	keys = append(keys, multiFileResourceKeys(args)...)
	cwd := firstStringArg(args, "cwd", "workdir")
	patch := firstStringArg(args, "patch", "diff")
	for _, p := range pathsFromApplyPatch(patch) {
		joined := joinUnderResourceCwd(cwd, p)
		if n := NormalizeResourcePath(joined); n != "" {
			keys = append(keys, ResourceKeyFile+n)
		}
	}
	keys = uniqueKeys(keys)
	if len(keys) == 0 {
		return workspaceResourceKeys(args)
	}
	return keys
}

func pathsFromApplyPatch(patch string) []string {
	if !isStructuredPatch(patch) {
		return pathsFromUnifiedDiff(patch)
	}
	operations, err := parseStructuredPatch(patch)
	if err != nil {
		return nil
	}
	return structuredPatchOperationPaths(operations)
}

func joinUnderResourceCwd(cwd, rel string) string {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return ""
	}
	if filepath.IsAbs(rel) {
		return rel
	}
	cwd = strings.TrimSpace(cwd)
	if cwd == "" || cwd == "." {
		return rel
	}
	return filepath.ToSlash(filepath.Join(cwd, rel))
}

func pathsFromUnifiedDiff(patch string) []string {
	if strings.TrimSpace(patch) == "" {
		return nil
	}
	var out []string
	for _, line := range strings.Split(patch, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "+++ ") || strings.HasPrefix(line, "--- "):
			rest := strings.TrimSpace(line[4:])
			if i := strings.IndexByte(rest, '\t'); i >= 0 {
				rest = rest[:i]
			}
			if rest == "/dev/null" || rest == "" {
				continue
			}
			if len(rest) > 2 && (rest[0] == 'a' || rest[0] == 'b') && rest[1] == '/' {
				rest = rest[2:]
			}
			out = append(out, rest)
		}
	}
	return out
}

func firstStringArg(args map[string]any, keys ...string) string {
	if args == nil {
		return ""
	}
	for _, key := range keys {
		value, ok := args[key]
		if !ok || value == nil {
			continue
		}
		switch typed := value.(type) {
		case string:
			return typed
		case float64:
			if typed == float64(int64(typed)) {
				return fmt.Sprintf("%d", int64(typed))
			}
			return fmt.Sprintf("%v", typed)
		case float32:
			return fmt.Sprintf("%v", typed)
		case int:
			return fmt.Sprintf("%d", typed)
		case int64:
			return fmt.Sprintf("%d", typed)
		case int32:
			return fmt.Sprintf("%d", typed)
		case jsonNumber:
			return typed.String()
		}
	}
	return ""
}

type jsonNumber interface {
	String() string
}

func resourceHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if idx := strings.Index(raw, "://"); idx >= 0 {
		raw = raw[idx+3:]
	}
	if slash := strings.IndexAny(raw, "/?#"); slash >= 0 {
		raw = raw[:slash]
	}
	if at := strings.LastIndex(raw, "@"); at >= 0 {
		raw = raw[at+1:]
	}
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.Contains(raw, "@") {
		return ""
	}
	return strings.ToLower(raw)
}

func uniqueKeys(keys []string) []string {
	if len(keys) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(keys))
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		if k == "" {
			continue
		}
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	return out
}
