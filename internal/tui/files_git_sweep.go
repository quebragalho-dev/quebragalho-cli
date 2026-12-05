package tui

import (
	"context"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

const gitSweepTimeout = 3 * time.Second

type gitSweepFile struct {
	path    string
	created bool
	adds    int
	dels    int
}

type gitSweepMsg struct {
	baseline bool
	ok       bool
	files    []gitSweepFile
}

func gitSweepCmd(parent context.Context, cwd string, baseline bool) tea.Cmd {
	return func() tea.Msg {
		if parent == nil {
			parent = context.Background()
		}
		ctx, cancel := context.WithTimeout(parent, gitSweepTimeout)
		defer cancel()
		status, err := defaultPRCommandRunner(ctx, cwd, "git", "status", "--porcelain", "--untracked-files=all")
		if err != nil {
			return gitSweepMsg{baseline: baseline, ok: false}
		}
		files := parseGitPorcelain(status)
		if numstat, err := defaultPRCommandRunner(ctx, cwd, "git", "diff", "HEAD", "--numstat", "-z"); err == nil {
			stats := parseGitNumstat(numstat)
			for i := range files {
				if counts, ok := stats[files[i].path]; ok {
					files[i].adds, files[i].dels = counts[0], counts[1]
				}
			}
		}
		return gitSweepMsg{baseline: baseline, ok: true, files: files}
	}
}

func parseGitPorcelain(out string) []gitSweepFile {
	var files []gitSweepFile
	for _, line := range strings.Split(out, "\n") {
		if len(line) < 4 {
			continue
		}
		code, path := line[:2], strings.TrimSpace(line[3:])
		if to, _, found := cutRename(path); found {
			path = to
		}
		path = unquoteGitPath(path)
		if path == "" {
			continue
		}
		files = append(files, gitSweepFile{
			path:    path,
			created: code == "??" || strings.Contains(code, "A"),
		})
	}
	return files
}

func cutRename(path string) (string, string, bool) {
	if idx := strings.Index(path, " -> "); idx >= 0 {
		return path[idx+4:], path[:idx], true
	}
	return "", "", false
}

func unquoteGitPath(path string) string {
	if len(path) >= 2 && strings.HasPrefix(path, `"`) && strings.HasSuffix(path, `"`) {
		return path[1 : len(path)-1]
	}
	return path
}

func parseGitNumstat(out string) map[string][2]int {
	stats := map[string][2]int{}
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		parts := strings.SplitN(fields[i], "\t", 3)
		if len(parts) != 3 {
			continue
		}
		adds, errA := strconv.Atoi(parts[0])
		dels, errD := strconv.Atoi(parts[1])
		if errA != nil || errD != nil {
			continue
		}
		path := parts[2]
		if path == "" {
			if i+2 >= len(fields) {
				break // truncated output — drop the partial record
			}
			path = fields[i+2]
			i += 2
		}
		if path != "" {
			stats[path] = [2]int{adds, dels}
		}
	}
	return stats
}

func (m model) handleGitSweepMsg(msg gitSweepMsg) model {
	m.gitSweepInFlight = false
	if !msg.ok {
		m.gitSweepUnavailable = true
		if m.gitFileBaseline == nil {
			m.gitFileBaseline = map[string]bool{}
		}
		return m
	}
	if msg.baseline {
		baseline := make(map[string]bool, len(msg.files))
		for _, f := range msg.files {
			baseline[f.path] = true
		}
		m.gitFileBaseline = baseline
		return m
	}
	for _, f := range msg.files {
		if m.gitFileBaseline[f.path] {
			continue
		}
		found := false
		for i := range m.gitTouched {
			if m.gitTouched[i].path == f.path {
				m.gitTouched[i] = f
				found = true
				break
			}
		}
		if !found {
			m.gitTouched = append(append([]gitSweepFile(nil), m.gitTouched...), f)
		}
	}
	return m
}

func (m model) maybeGitSweep() (model, tea.Cmd) {
	if m.gitSweepInFlight || m.gitSweepUnavailable || m.gitFileBaseline == nil || strings.TrimSpace(m.cwd) == "" {
		return m, nil
	}
	m.gitSweepInFlight = true
	return m, gitSweepCmd(m.ctx, m.cwd, false)
}

func (m model) gitTouchedFiles() []touchedFile {
	if len(m.gitTouched) == 0 {
		return nil
	}
	files := make([]touchedFile, 0, len(m.gitTouched))
	for i := len(m.gitTouched) - 1; i >= 0; i-- {
		f := m.gitTouched[i]
		files = append(files, touchedFile{
			path:         f.path,
			created:      f.created,
			adds:         f.adds,
			dels:         f.dels,
			lastRowIndex: -1,
		})
	}
	return files
}
