package repoinfo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	bytesPerLine   = 50
	maxCommitsWalk = 10000
)

var ErrNotGitRepo = errors.New("not a git repository, or it has no commits yet")

type LangStat struct {
	Name        string `json:"name"`
	LOCEstimate int    `json:"locEstimate"`
	FileCount   int    `json:"fileCount"`
}

type Info struct {
	FileCount             int        `json:"fileCount"`
	DirectoryCount        int        `json:"directoryCount"`
	MaxDepth              int        `json:"maxDepth"`
	LOCEstimate           int        `json:"locEstimate"`
	Languages             []LangStat `json:"languages"`
	PrimaryLanguage       string     `json:"primaryLanguage,omitempty"`
	LanguageCount         int        `json:"languageCount"`
	WorkspaceType         string     `json:"workspaceType"`
	WorkspacePackageCount int        `json:"workspacePackageCount"`
	BuildTools            []string   `json:"buildTools"`
	TestTools             []string   `json:"testTools"`
	CICD                  []string   `json:"cicd"`
	HasGit                bool       `json:"hasGit"`
	Branch                string     `json:"branch,omitempty"`
	RemoteURL             string     `json:"remoteURL,omitempty"`
	AgeDays               *int       `json:"ageDays,omitempty"`
	Contributors90d       *int       `json:"contributors90d,omitempty"`
	CommitVelocity30d     *int       `json:"commitVelocity30d,omitempty"`
	BranchCount           *int       `json:"branchCount,omitempty"`
	CommitCount           *int       `json:"commitCount,omitempty"`
	TagCount              *int       `json:"tagCount,omitempty"`
}

type RunGit func(ctx context.Context, dir string, args ...string) (string, error)

type Options struct {
	Cwd    string
	Now    time.Time
	RunGit RunGit
}

func Collect(ctx context.Context, opts Options) (Info, error) {
	run := opts.RunGit
	if run == nil {
		run = defaultRunGit
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	dir := opts.Cwd

	tree, err := run(ctx, dir, "ls-tree", "-r", "-l", "-z", "HEAD")
	if err != nil {
		return Info{}, ErrNotGitRepo
	}

	info := Info{HasGit: true, WorkspaceType: "none", Languages: []LangStat{}}
	langBytes := map[string]int{}
	langFiles := map[string]int{}
	buildSet := map[string]bool{}
	testSet := map[string]bool{}
	cicdSet := map[string]bool{}
	pkgDirs := map[string]bool{}
	appDirs := map[string]bool{}
	dirSet := map[string]bool{}
	hasPackageJSON := false
	hasCargoToml := false

	for _, entry := range strings.Split(tree, "\x00") {
		if entry == "" {
			continue
		}
		tab := strings.IndexByte(entry, '\t')
		if tab < 0 {
			continue
		}
		fields := strings.Fields(entry[:tab])
		if len(fields) < 4 {
			continue
		}
		size, convErr := strconv.Atoi(fields[3])
		if convErr != nil {
			continue
		}
		filePath := entry[tab+1:]
		info.FileCount++

		if dirName := path.Dir(filePath); dirName != "." {
			for d := dirName; d != "." && !dirSet[d]; d = path.Dir(d) {
				dirSet[d] = true
			}
		}
		if depth := strings.Count(filePath, "/"); depth > info.MaxDepth {
			info.MaxDepth = depth
		}

		base := path.Base(filePath)
		if lang, ok := languageForPath(filePath); ok {
			langBytes[lang] += size
			langFiles[lang]++
		}
		if buildToolFiles[base] {
			buildSet[base] = true
		}
		if testToolFiles[base] {
			testSet[base] = true
		}
		if ci := cicdForPath(filePath); ci != "" {
			cicdSet[ci] = true
		}
		if ws, ok := workspaceMarkers[base]; ok && info.WorkspaceType == "none" {
			info.WorkspaceType = ws
		}
		if filePath == "package.json" {
			hasPackageJSON = true
		}
		if filePath == "Cargo.toml" {
			hasCargoToml = true
		}
		if sub, ok := topSubdir(filePath, "packages/"); ok {
			pkgDirs[sub] = true
		}
		if sub, ok := topSubdir(filePath, "apps/"); ok {
			appDirs[sub] = true
		}
	}

	info.DirectoryCount = len(dirSet)

	for name, b := range langBytes {
		loc := b / bytesPerLine
		info.Languages = append(info.Languages, LangStat{Name: name, LOCEstimate: loc, FileCount: langFiles[name]})
		info.LOCEstimate += loc
	}
	sort.Slice(info.Languages, func(i, j int) bool {
		if info.Languages[i].LOCEstimate != info.Languages[j].LOCEstimate {
			return info.Languages[i].LOCEstimate > info.Languages[j].LOCEstimate
		}
		return info.Languages[i].Name < info.Languages[j].Name
	})
	info.LanguageCount = len(info.Languages)
	if len(info.Languages) > 0 {
		info.PrimaryLanguage = info.Languages[0].Name
	}
	info.BuildTools = sortedUnique(buildSet)
	info.TestTools = sortedUnique(testSet)
	info.CICD = sortedUnique(cicdSet)
	info.WorkspacePackageCount = len(pkgDirs) + len(appDirs)

	if info.WorkspaceType == "none" && hasPackageJSON && hasNpmWorkspaces(dir) {
		info.WorkspaceType = "npm-workspaces"
	}
	if info.WorkspaceType == "none" && hasCargoToml && hasCargoWorkspace(dir) {
		info.WorkspaceType = "cargo-workspace"
	}

	if branch, err := run(ctx, dir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		info.Branch = strings.TrimSpace(branch)
	}
	if remote, err := run(ctx, dir, "remote", "get-url", "origin"); err == nil {
		info.RemoteURL = sanitizeRemoteURL(remote)
	}
	if roots, err := run(ctx, dir, "log", "--max-parents=0", "--format=%ct"); err == nil {
		oldest, found := int64(0), false
		for _, line := range strings.Split(roots, "\n") {
			if ts, perr := strconv.ParseInt(strings.TrimSpace(line), 10, 64); perr == nil {
				if !found || ts < oldest {
					oldest, found = ts, true
				}
			}
		}
		if found {
			days := int((now.Unix() - oldest) / 86400)
			if days < 0 {
				days = 0
			}
			info.AgeDays = &days
		}
	}
	if authors, err := run(ctx, dir, "log", "--since=90 days ago", "--max-count="+strconv.Itoa(maxCommitsWalk), "--format=%aN"); err == nil {
		info.Contributors90d = countUnique(authors)
	}
	if count, err := run(ctx, dir, "rev-list", "--count", "--since=30 days ago", "--max-count="+strconv.Itoa(maxCommitsWalk), "HEAD"); err == nil {
		if n, perr := strconv.Atoi(strings.TrimSpace(count)); perr == nil {
			info.CommitVelocity30d = &n
		}
	}
	if count, err := run(ctx, dir, "rev-list", "--count", "HEAD"); err == nil {
		if n, perr := strconv.Atoi(strings.TrimSpace(count)); perr == nil {
			info.CommitCount = &n
		}
	}
	if branches, err := run(ctx, dir, "branch", "-a"); err == nil {
		set := map[string]bool{}
		for _, line := range strings.Split(branches, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.Contains(line, "->") {
				continue
			}
			line = strings.TrimPrefix(line, "* ")
			line = strings.TrimPrefix(line, "+ ")
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "(") {
				continue
			}
			if strings.HasPrefix(line, "remotes/") {
				line = strings.TrimPrefix(line, "remotes/")
				if slashIdx := strings.Index(line, "/"); slashIdx != -1 {
					line = line[slashIdx+1:]
				}
			}
			set[line] = true
		}
		n := len(set)
		info.BranchCount = &n
	}
	if tags, err := run(ctx, dir, "tag"); err == nil {
		n := countNonEmptyLines(tags)
		info.TagCount = &n
	}

	return info, nil
}

func topSubdir(filePath, prefix string) (string, bool) {
	if !strings.HasPrefix(filePath, prefix) {
		return "", false
	}
	rest := filePath[len(prefix):]
	slash := strings.IndexByte(rest, '/')
	if slash <= 0 {
		return "", false
	}
	return rest[:slash], true
}

func sanitizeRemoteURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		u.User = nil
		return u.String()
	}
	if at := strings.IndexByte(raw, '@'); at >= 0 && !strings.Contains(raw, "://") {
		if rest := raw[at+1:]; strings.Contains(rest, ":") {
			return rest
		}
	}
	return raw
}

func countUnique(out string) *int {
	set := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			set[line] = true
		}
	}
	n := len(set)
	return &n
}

func hasNpmWorkspaces(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return false
	}
	var pkg struct {
		Workspaces any `json:"workspaces"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return false
	}
	switch ws := pkg.Workspaces.(type) {
	case []any:
		return len(ws) > 0
	case map[string]any:
		return len(ws) > 0
	}
	return false
}

func hasCargoWorkspace(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, "Cargo.toml"))
	if err != nil {
		return false
	}
	return strings.Contains(string(data), "[workspace]")
}

func defaultRunGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return stdout.String(), nil
}

func countNonEmptyLines(s string) int {
	count := 0
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) != "" {
			count++
		}
	}
	return count
}
