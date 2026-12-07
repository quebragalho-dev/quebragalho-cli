package cli

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func TestDocsCommandsAndFlagsDrift(t *testing.T) {
	tree := docCommandTree()
	files := docMarkdownFiles(t)
	var failures []string
	for _, file := range files {
		for _, inv := range extractDocInvocations(t, file, tree) {
			if _, ok := tree[inv.path]; !ok {
				failures = append(failures, fmt.Sprintf("%s: unknown command %q", file, "qg "+inv.path))
				continue
			}
			allowed := docFlagsFor(tree, inv.path)
			for _, flag := range inv.flags {
				if !allowed[flag] && docExceptionFlags[inv.path+" "+flag] == "" {
					failures = append(failures, fmt.Sprintf("%s: unknown flag %q for `qg %s`", file, flag, inv.path))
				}
			}
		}
	}
	if len(failures) != 0 {
		sort.Strings(failures)
		t.Fatalf("docs drift from the command tree:\n%s", strings.Join(failures, "\n"))
	}
}

func TestDocsEnvironmentVariablesDrift(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "docs", "ENVIRONMENT.md"))
	if err != nil {
		t.Fatalf("read docs/ENVIRONMENT.md: %v", err)
	}
	found := map[string]bool{}
	for _, match := range docEnvVar.FindAllString(string(content), -1) {
		found[match] = true
	}
	if len(found) == 0 {
		t.Fatal("no QG_* variables found in docs/ENVIRONMENT.md")
	}
	sources := docGoSources(t)
	var missing []string
	for name := range found {
		if docExceptionEnv[name] != "" {
			continue
		}
		seen := false
		for _, src := range sources {
			if strings.Contains(src, name) {
				seen = true
				break
			}
		}
		if !seen {
			missing = append(missing, name)
		}
	}
	if len(missing) != 0 {
		sort.Strings(missing)
		t.Fatalf("documented in docs/ENVIRONMENT.md but absent from Go sources: %v", missing)
	}
}

var docEnvVar = regexp.MustCompile(`QG_[A-Z0-9_]+`)

func docGoSources(t *testing.T) []string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("repo root: %v", err)
	}
	self, err := filepath.Abs("docs_drift_test.go")
	if err != nil {
		t.Fatalf("self path: %v", err)
	}
	var sources []string
	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := entry.Name()
		if entry.IsDir() {
			switch name {
			case ".git", "node_modules", "dist", ".cache":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || path == self {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		sources = append(sources, string(content))
		return nil
	})
	if walkErr != nil {
		t.Fatalf("walk repo: %v", walkErr)
	}
	if len(sources) == 0 {
		t.Fatal("no Go sources found")
	}
	return sources
}

var docExceptionEnv = map[string]string{}

var docExceptionFlags = map[string]string{
	"exec --api-key": "real; parser internal/cli/exec_parse.go, ausente no completionRoot",
	"update --apply": "real; ausente no completionRoot", "update --check": "real; ausente no completionRoot",
	"update --json": "real; ausente no completionRoot", "update --repo": "real; ausente no completionRoot",
	"update --target":      "real; ausente no completionRoot",
	"upgrade --json":       "real (mesmo parser do update); ausente no completionRoot",
	"eval --agent-command": "real; ausente no completionRoot", "eval --cwd": "real; ausente no completionRoot",
	"eval --json": "real; ausente no completionRoot", "eval --keep-workspaces": "real; ausente no completionRoot",
	"eval --model": "real; ausente no completionRoot", "eval --report-dir": "real; ausente no completionRoot",
	"eval --suite": "real; ausente no completionRoot", "eval --task": "real; ausente no completionRoot",
	"eval --timeout": "real; ausente no completionRoot", "eval --work-root": "real; ausente no completionRoot",
	"eval --workspace": "real; ausente no completionRoot",
	"eval run --json":  "real; ausente no completionRoot", "eval run --report-dir": "real; ausente no completionRoot",
	"eval run --suite": "real; ausente no completionRoot", "eval run --task": "real; ausente no completionRoot",
	"eval run --workspace":       "real; ausente no completionRoot",
	"eval bench --agent-command": "real; ausente no completionRoot", "eval bench --cwd": "real; ausente no completionRoot",
	"eval bench --json": "real; ausente no completionRoot", "eval bench --keep-workspaces": "real; ausente no completionRoot",
	"eval bench --model": "real; ausente no completionRoot", "eval bench --report-dir": "real; ausente no completionRoot",
	"eval bench --suite": "real; ausente no completionRoot", "eval bench --task": "real; ausente no completionRoot",
	"eval bench --timeout": "real; ausente no completionRoot", "eval bench --work-root": "real; ausente no completionRoot",
	"eval bench --repo": "real; ausente no completionRoot", "eval bench --repeat": "real; ausente no completionRoot",
	"eval bench --max-cost":      "real; ausente no completionRoot",
	"eval bench --output-format": "argumento do agente depois de --agent-command",
	"eval bench --workspace":     "real; ausente no completionRoot",
	"serve --mcp":                "real; ausente no completionRoot",
	"mcp add --header":           "real; ausente no completionRoot", "mcp add --type": "real; ausente no completionRoot",
	"mcp add --url":                   "real; ausente no completionRoot",
	"specialist create --description": "real; ausente no completionRoot",
	"specialist create --project":     "real; ausente no completionRoot",
	"specialist create --tools":       "real; ausente no completionRoot",
	"specialist edit --project":       "real; ausente no completionRoot",
	"specialist delete --project":     "real; ausente no completionRoot",
}

func docCommandTree() map[string]map[string]bool {
	tree := map[string]map[string]bool{}
	var visit func(node completionNode, paths []string)
	visit = func(node completionNode, paths []string) {
		for _, path := range paths {
			set := tree[path]
			if set == nil {
				set = map[string]bool{}
				tree[path] = set
			}
			for _, flag := range node.flags {
				set[flag] = true
			}
		}
		for _, child := range node.children {
			var next []string
			for _, path := range paths {
				for _, name := range child.names {
					next = append(next, strings.TrimSpace(path+" "+name))
				}
			}
			visit(child, next)
		}
	}
	visit(completionRoot, []string{""})
	return tree
}

func docFlagsFor(tree map[string]map[string]bool, path string) map[string]bool {
	merged := map[string]bool{}
	for flag := range tree[""] {
		merged[flag] = true
	}
	for flag := range tree[path] {
		merged[flag] = true
	}
	return merged
}

type docInvocation struct {
	path  string
	flags []string
}

func docMarkdownFiles(t *testing.T) []string {
	t.Helper()
	files := []string{filepath.Join("..", "..", "README.md")}
	matches, err := filepath.Glob(filepath.Join("..", "..", "docs", "*.md"))
	if err != nil {
		t.Fatalf("glob docs: %v", err)
	}
	files = append(files, matches...)
	return files
}

var docBacktickSpan = regexp.MustCompile("`([^`]*)`")

func extractDocInvocations(t *testing.T, file string, tree map[string]map[string]bool) []docInvocation {
	t.Helper()
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read %s: %v", file, err)
	}
	var units []string
	for _, span := range docBacktickSpan.FindAllStringSubmatch(string(content), -1) {
		units = append(units, span[1])
	}
	inFence := false
	var pending string
	flush := func() {
		if strings.TrimSpace(pending) != "" {
			units = append(units, strings.TrimSpace(pending))
		}
		pending = ""
	}
	for _, line := range strings.Split(string(content), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			flush()
			inFence = !inFence
			continue
		}
		if !inFence {
			continue
		}
		if strings.HasSuffix(trimmed, "\\") {
			pending += strings.TrimSpace(strings.TrimSuffix(trimmed, "\\")) + " "
			continue
		}
		pending += trimmed
		flush()
	}
	flush()
	var invocations []docInvocation
	for _, unit := range units {
		if inv, ok := parseDocInvocation(unit, tree); ok {
			invocations = append(invocations, inv)
		}
	}
	return invocations
}

func parseDocInvocation(unit string, tree map[string]map[string]bool) (docInvocation, bool) {
	fields := strings.Fields(unit)
	if len(fields) == 0 {
		return docInvocation{}, false
	}
	index := 0
	if fields[0] == "go" {
		if len(fields) < 4 || fields[1] != "run" || fields[2] != "./cmd/qg" {
			return docInvocation{}, false
		}
		index = 3
	} else {
		name := strings.TrimPrefix(fields[0], "./")
		if name != "qg" {
			return docInvocation{}, false
		}
		index = 1
	}
	var flags []string
	current := ""
	for _, raw := range fields[index:] {
		token := strings.Trim(raw, "\"'(),;:.!?")
		if token == "--" {
			break
		}
		if token == "" || token == "..." || strings.HasPrefix(token, "<") {
			continue
		}
		if strings.HasPrefix(token, "--") {
			for _, part := range strings.Split(strings.TrimPrefix(token, "--"), "/") {
				name := part
				if cut, _, _ := strings.Cut(name, "="); cut != "" {
					name = cut
				}
				name = "--" + strings.Trim(name, "\"'(),;:.!?")
				if docFlagToken.MatchString(name) {
					flags = append(flags, name)
				}
			}
			continue
		}
		if strings.HasPrefix(token, "-") || strings.ContainsAny(token, "/.$") {
			continue
		}
		candidate := strings.TrimSpace(current + " " + token)
		if _, ok := tree[candidate]; ok {
			current = candidate
			continue
		}
		if current == "" {
			return docInvocation{}, false
		}
	}
	if current == "" && len(flags) == 0 {
		return docInvocation{}, false
	}
	return docInvocation{path: current, flags: flags}, true
}

var docFlagToken = regexp.MustCompile(`^--[A-Za-z][A-Za-z0-9-]*$`)
