package skills

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/envstr"
)

type Skill struct {
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	Content      string   `json:"content,omitempty"`
	Path         string   `json:"path"`
	Environments []string `json:"environments,omitempty"`
}

const skillFileName = "SKILL.md"

var errNotDirectory = errors.New("not a directory")

func DefaultDir(env map[string]string) string {
	if override := strings.TrimSpace(envstr.Value(env, "QG_SKILLS_DIR")); override != "" {
		return override
	}
	dataHome := strings.TrimSpace(envstr.Value(env, "XDG_DATA_HOME"))
	home := strings.TrimSpace(envstr.Value(env, "HOME"))
	if home == "" {
		if userHome, err := os.UserHomeDir(); err == nil {
			home = userHome
		}
	}
	base := dataHome
	if base == "" {
		if home == "" {
			return ""
		}
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "qg", "skills")
}

func AgentsDir(env map[string]string) string {
	home := strings.TrimSpace(firstNonEmpty(
		envstr.Value(env, "HOME"),
		envstr.Value(env, "USERPROFILE"),
	))
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil || strings.TrimSpace(userHome) == "" {
			return ""
		}
		home = userHome
	}
	dir := filepath.Join(home, ".agents", "skills")
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return ""
	}
	return dir
}

func collectRoots(primary string, agents string, pluginRoots []string) []string {
	roots := make([]string, 0, 2+len(pluginRoots))
	if primary = strings.TrimSpace(primary); primary != "" {
		roots = append(roots, primary)
	}
	if agents = strings.TrimSpace(agents); agents != "" {
		roots = append(roots, agents)
	}
	for _, root := range pluginRoots {
		if root = strings.TrimSpace(root); root != "" {
			roots = append(roots, root)
		}
	}
	return roots
}

func GlobalRoots(primary string) []string {
	return collectRoots(primary, AgentsDir(nil), nil)
}

type DuplicateName struct {
	Name   string
	Winner string
	Loser  string
}

func Load(dir string) ([]Skill, error) {
	skills, _, err := load(dir)
	return skills, err
}

func LoadFromRoots(dirs []string) ([]Skill, []DuplicateName, error) {
	merged := make([]Skill, 0)
	duplicates := []DuplicateName{}
	byName := map[string]int{}
	primary := true

	for _, dir := range dirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		loaded, rootDups, err := load(dir)
		if err != nil {
			if primary {
				return nil, nil, err
			}
			continue
		}
		primary = false
		duplicates = append(duplicates, rootDups...)
		for _, skill := range loaded {
			if winnerIdx, clash := byName[skill.Name]; clash {
				duplicates = append(duplicates, DuplicateName{
					Name:   skill.Name,
					Winner: merged[winnerIdx].Path,
					Loser:  skill.Path,
				})
				continue
			}
			byName[skill.Name] = len(merged)
			merged = append(merged, skill)
		}
	}

	sort.Slice(merged, func(left int, right int) bool {
		return merged[left].Name < merged[right].Name
	})
	return merged, duplicates, nil
}

func ListFromRoots(dirs []string) ([]Skill, []DuplicateName, error) {
	loaded, dups, err := LoadFromRoots(dirs)
	if err != nil {
		return nil, dups, err
	}
	listed := make([]Skill, 0, len(loaded))
	for _, skill := range loaded {
		skill.Content = ""
		listed = append(listed, skill)
	}
	return listed, dups, nil
}

func confineSkillPath(rootReal string, manifestPath string) (string, bool) {
	real, err := filepath.EvalSymlinks(manifestPath)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(rootReal, real)
	if err != nil {
		return "", false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	info, err := os.Lstat(real)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	return real, true
}

func load(dir string) ([]Skill, []DuplicateName, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return []Skill{}, nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if info, statErr := os.Stat(dir); statErr == nil && !info.IsDir() {
				return nil, nil, &os.PathError{
					Op:   "readdir",
					Path: dir,
					Err:  errNotDirectory,
				}
			}
			return []Skill{}, nil, nil
		}
		return nil, nil, err
	}

	rootReal, rootErr := filepath.EvalSymlinks(dir)
	if rootErr != nil {
		if abs, absErr := filepath.Abs(dir); absErr == nil {
			rootReal = abs
		} else {
			rootReal = dir
		}
	}

	skills := make([]Skill, 0, len(entries))
	byName := make(map[string]int, len(entries))
	duplicates := []DuplicateName{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		manifestPath := filepath.Join(dir, entry.Name(), skillFileName)
		realPath, ok := confineSkillPath(rootReal, manifestPath)
		if !ok {
			continue
		}
		data, err := os.ReadFile(realPath)
		if err != nil {
			continue
		}
		absPath := manifestPath
		if resolved, absErr := filepath.Abs(manifestPath); absErr == nil {
			absPath = resolved
		}
		skill := parseSkill(entry.Name(), absPath, string(data))
		if winnerIdx, clash := byName[skill.Name]; clash {
			duplicates = append(duplicates, DuplicateName{
				Name:   skill.Name,
				Winner: skills[winnerIdx].Path,
				Loser:  skill.Path,
			})
			continue
		}
		byName[skill.Name] = len(skills)
		skills = append(skills, skill)
	}

	sort.Slice(skills, func(left int, right int) bool {
		return skills[left].Name < skills[right].Name
	})
	return skills, duplicates, nil
}

func parseSkill(dirName string, path string, raw string) Skill {
	body := raw
	name := dirName
	description := ""
	var environments []string

	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	if frontmatter, remainder, ok := splitFrontmatter(normalized); ok {
		body = remainder
		if parsedName := frontmatterValue(frontmatter, "name"); parsedName != "" {
			name = parsedName
		}
		description = frontmatterValue(frontmatter, "description")
		environments = parseEnvironmentList(frontmatterTopLevelValue(frontmatter, "environment"))
	}

	return Skill{
		Name:         name,
		Description:  description,
		Environments: environments,
		Content:      strings.TrimSpace(body),
		Path:         path,
	}
}

func splitFrontmatter(normalized string) (string, string, bool) {
	if !strings.HasPrefix(normalized, "---\n") && normalized != "---" {
		return "", "", false
	}
	lines := strings.Split(normalized, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return "", "", false
	}
	for index := 1; index < len(lines); index++ {
		if strings.TrimSpace(lines[index]) == "---" {
			frontmatter := strings.Join(lines[1:index], "\n")
			body := strings.Join(lines[index+1:], "\n")
			return frontmatter, body, true
		}
	}
	return "", "", false
}

func parseEnvironmentList(value string) []string {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "[")
	value = strings.TrimSuffix(value, "]")
	var out []string
	for _, part := range strings.Split(value, ",") {
		name := strings.Trim(strings.TrimSpace(part), `"'`)
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}

func frontmatterTopLevelValue(frontmatter string, key string) string {
	prefix := strings.ToLower(key) + ":"
	for line := range strings.SplitSeq(frontmatter, "\n") {
		if line == "" {
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(trimmed), prefix) {
			value := strings.TrimSpace(trimmed[len(prefix):])
			return strings.Trim(value, `"'`)
		}
	}
	return ""
}

func frontmatterValue(frontmatter string, key string) string {
	prefix := strings.ToLower(key) + ":"
	for line := range strings.SplitSeq(frontmatter, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(trimmed), prefix) {
			value := strings.TrimSpace(trimmed[len(prefix):])
			return strings.Trim(value, `"'`)
		}
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
