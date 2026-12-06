package usercommands

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type Command struct {
	Name        string
	Description string
	Model       string
	Agent       string
	Template    string
	Path        string
	Project     bool
}

type Paths struct {
	ProjectDir string
	UserDir    string
}

func DefaultPaths(workspaceRoot, userConfigDir string) Paths {
	p := Paths{}
	if strings.TrimSpace(workspaceRoot) != "" {
		p.ProjectDir = filepath.Join(workspaceRoot, ".qg", "commands")
	}
	if strings.TrimSpace(userConfigDir) != "" {
		p.UserDir = filepath.Join(userConfigDir, "qg", "commands")
	}
	return p
}

func Load(paths Paths) []Command {
	byName := map[string]Command{}
	for _, dir := range []string{paths.UserDir, paths.ProjectDir} {
		project := dir == paths.ProjectDir && dir != ""
		for _, cmd := range loadDir(dir, project) {
			byName[cmd.Name] = cmd
		}
	}
	out := make([]Command, 0, len(byName))
	for _, cmd := range byName {
		out = append(out, cmd)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func loadDir(dir string, project bool) []Command {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var cmds []Command
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".md") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		name := strings.ToLower(strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())))
		if !validCommandName(name) {
			continue
		}
		cmds = append(cmds, parseCommand(name, path, project, string(raw)))
	}
	return cmds
}

func validCommandName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

func parseCommand(name, path string, project bool, raw string) Command {
	cmd := Command{Name: name, Path: path, Project: project}
	body := strings.ReplaceAll(raw, "\r\n", "\n")
	if fm, remainder, ok := splitFrontmatter(body); ok {
		body = remainder
		cmd.Description = frontmatterValue(fm, "description")
		cmd.Model = frontmatterValue(fm, "model")
		cmd.Agent = frontmatterValue(fm, "agent")
		if cmd.Agent == "" {
			cmd.Agent = frontmatterValue(fm, "mode")
		}
	}
	cmd.Template = strings.TrimSpace(body)
	if cmd.Description == "" {
		cmd.Description = "User command: /" + name
	}
	return cmd
}

func Expand(template, args string) string {
	args = strings.TrimSpace(args)
	positional := strings.Fields(args)

	if !strings.Contains(template, "$") {
		if args == "" {
			return template
		}
		return template + "\n\n" + args
	}

	var b strings.Builder
	runes := []rune(template)
	for i := 0; i < len(runes); i++ {
		if runes[i] != '$' || i == len(runes)-1 {
			b.WriteRune(runes[i])
			continue
		}
		next := runes[i+1]
		switch {
		case next == '$':
			b.WriteByte('$')
			i++
		case next >= '1' && next <= '9':
			idx := int(next - '1')
			if idx < len(positional) {
				b.WriteString(positional[idx])
			}
			i++
		case strings.HasPrefix(string(runes[i+1:]), "ARGUMENTS"):
			b.WriteString(args)
			i += len("ARGUMENTS")
		default:
			b.WriteRune('$')
		}
	}
	return b.String()
}

func splitFrontmatter(normalized string) (string, string, bool) {
	if !strings.HasPrefix(normalized, "---\n") {
		return "", "", false
	}
	lines := strings.Split(normalized, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return "", "", false
	}
	for index := 1; index < len(lines); index++ {
		if strings.TrimSpace(lines[index]) == "---" {
			return strings.Join(lines[1:index], "\n"), strings.Join(lines[index+1:], "\n"), true
		}
	}
	return "", "", false
}

func frontmatterValue(frontmatter, key string) string {
	prefix := strings.ToLower(key) + ":"
	for _, line := range strings.Split(frontmatter, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(trimmed), prefix) {
			return strings.Trim(strings.TrimSpace(trimmed[len(prefix):]), `"'`)
		}
	}
	return ""
}
