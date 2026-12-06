package skills

import "strings"

func Info(dir string, name string) (SkillInfo, bool) {
	skill, ok := Get(dir, name)
	if !ok {
		return SkillInfo{}, false
	}
	info := SkillInfo{Skill: skill}
	if lock, err := ReadLock(dir); err == nil {
		if entry, found := lock[skill.Name]; found {
			info.Source = entry.Source
			info.Hash = entry.Hash
		}
	}
	info.HashDrift = skillHashDrift(skill, info.Hash)
	return info, true
}

func DiscoveryRoots(env map[string]string, pluginRoots []string) []string {
	return collectRoots(DefaultDir(env), AgentsDir(env), pluginRoots)
}

func Duplicates(dir string) ([]DuplicateName, error) {
	_, dups, err := load(dir)
	return dups, err
}

func Get(dir string, name string) (Skill, bool) {
	loaded, err := Load(dir)
	if err != nil {
		return Skill{}, false
	}
	target := strings.TrimSpace(name)
	for _, skill := range loaded {
		if skill.Name == target {
			return skill, true
		}
	}
	return Skill{}, false
}

func List(dir string) ([]Skill, error) {
	loaded, err := Load(dir)
	if err != nil {
		return nil, err
	}
	listed := make([]Skill, 0, len(loaded))
	for _, skill := range loaded {
		skill.Content = ""
		listed = append(listed, skill)
	}
	return listed, nil
}
