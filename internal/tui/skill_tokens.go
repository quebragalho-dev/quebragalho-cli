package tui

import (
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/skills"
)

type skillTokenSpan struct {
	name  string
	start int
	end   int
}

func scanSkillTokens(text string, installed []skills.Skill) []skillTokenSpan {
	out := []skillTokenSpan{}
	runes := []rune(text)
	i := 0
	for i < len(runes) {
		if runes[i] != '/' || (i > 0 && !isTokenBoundary(runes[i-1])) {
			i++
			continue
		}
		j := i + 1
		for j < len(runes) && !isTokenBoundary(runes[j]) {
			j++
		}
		name := strings.ToLower(string(runes[i+1 : j]))
		if name != "" && skillSlashName(name) == name && skillRegistered(installed, name) {
			out = append(out, skillTokenSpan{name: name, start: i, end: j})
		}
		i = j
	}
	return out
}

func skillRegistered(installed []skills.Skill, name string) bool {
	for _, skill := range installed {
		if skillSlashName(skill.Name) == name {
			return true
		}
	}
	return false
}

func isTokenBoundary(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r'
}

func containsSkillToken(text string, installed []skills.Skill) bool {
	return len(scanSkillTokens(text, installed)) > 0
}

func expandSkillTokensParts(text string, installed []skills.Skill) (bodies string, rest string, ok bool) {
	spans := scanSkillTokens(text, installed)
	if len(spans) == 0 {
		return "", text, false
	}
	seen := map[string]bool{}
	var bodyParts []string
	for _, span := range spans {
		if seen[span.name] {
			continue
		}
		seen[span.name] = true
		for _, skill := range installed {
			if skillSlashName(skill.Name) == span.name {
				bodyParts = append(bodyParts, strings.TrimSpace(skill.Content))
				break
			}
		}
	}
	runes := []rune(text)
	var kept []rune
	cursor := 0
	for _, span := range spans {
		kept = append(kept, runes[cursor:span.start]...)
		cursor = span.end
	}
	kept = append(kept, runes[cursor:]...)
	body := strings.TrimSpace(strings.Join(bodyParts, "\n\n"))
	return body, strings.TrimSpace(string(kept)), true
}

func composeSkillPrompt(bodies, rest string) string {
	switch {
	case bodies == "" && rest == "":
		return bareSkillInvocationNote
	case bodies == "":
		return rest + "\n\n" + bareSkillInvocationNote
	case rest == "":
		return bodies + "\n\n" + bareSkillInvocationNote
	default:
		return bodies + "\n\n" + rest
	}
}
