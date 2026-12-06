package secrets

import (
	"regexp"
	"sort"
	"strings"
)

type Finding struct {
	Type  string
	Match string
}

type pattern struct {
	typ    string
	re     *regexp.Regexp
	marker []string
}

var patterns = []pattern{
	{"aws_access_key_id", regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}`), []string{"AKIA", "ASIA"}},
	{"github_token", regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}`), []string{"gh"}},
	{"github_pat", regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{22,}`), []string{"github_pat_"}},
	{"gitlab_token", regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{12,}`), []string{"glpat-"}},
	{"slack_token", regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}`), []string{"xox"}},
	{"google_api_key", regexp.MustCompile(`\bAIza[0-9A-Za-z\-_]{35,}`), []string{"AIza"}},
	{"anthropic_key", regexp.MustCompile(`\bsk-ant-(?:api\d{2}-)?[A-Za-z0-9_-]{20,}`), []string{"sk-ant-"}},
	{"openai_key", regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`), []string{"sk-"}},
	{"private_key_block", regexp.MustCompile(`(?s)-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----.*?-----END (?:[A-Z0-9]+ )*PRIVATE KEY-----`), []string{"-----BEGIN"}},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}(?:\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,})?`), []string{"eyJ"}},
}

func containsAnyMarker(text string, markers []string) bool {
	for _, marker := range markers {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func Scan(text string) []Finding {
	if text == "" {
		return nil
	}
	seen := map[string]Finding{}
	for _, p := range patterns {
		if !containsAnyMarker(text, p.marker) {
			continue
		}
		for _, m := range p.re.FindAllString(text, -1) {
			if p.typ == "openai_key" && !knownOpenAIKeyPrefix(m) && !containsDigit(m) &&
				strings.Contains(strings.TrimPrefix(m, "sk-"), "-") {
				continue
			}
			if _, ok := seen[m]; !ok {
				seen[m] = Finding{Type: p.typ, Match: m}
			}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]Finding, 0, len(seen))
	for _, f := range seen {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type < out[j].Type
		}
		return out[i].Match < out[j].Match
	})
	return out
}

func containsDigit(s string) bool {
	for _, r := range s {
		if r >= '0' && r <= '9' {
			return true
		}
	}
	return false
}

func knownOpenAIKeyPrefix(match string) bool {
	return strings.HasPrefix(match, "sk-proj-") ||
		strings.HasPrefix(match, "sk-svcacct-") ||
		strings.HasPrefix(match, "sk-admin-")
}

func Redact(text string) (string, []Finding) {
	findings := Scan(text)
	if len(findings) == 0 {
		return text, nil
	}
	order := make([]Finding, len(findings))
	copy(order, findings)
	sort.SliceStable(order, func(i, j int) bool {
		return len(order[i].Match) > len(order[j].Match)
	})
	redacted := text
	for _, f := range order {
		redacted = strings.ReplaceAll(redacted, f.Match, "[REDACTED:"+f.Type+"]")
	}
	return redacted, findings
}
