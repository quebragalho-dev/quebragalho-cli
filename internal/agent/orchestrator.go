package agent

import (
	"os"
	"runtime"
	"strings"
)

type DetectedOrchestrator struct {
	Name   string
	Signal string
}

var orchestratorEnvSuffixes = []string{
	"SOCKET",
	"SESSION",
	"SESSION_ID",
	"TERMINAL_ID",
	"WORKSPACE",
	"WORKSPACE_ID",
	"CLI",
}

func normalizeOrchestratorName(name string) string {
	return strings.ReplaceAll(strings.ToUpper(strings.TrimSpace(name)), "-", "_")
}

func DetectOrchestrators(skills []SkillInfo, env map[string]string) []DetectedOrchestrator {
	if env == nil {
		env = snapshotEnv()
	}
	foldCase := foldCaseForOS(runtime.GOOS)
	env = canonicalEnvKeys(env, foldCase)
	var out []DetectedOrchestrator
	for _, skill := range skills {
		name := strings.TrimSpace(skill.Name)
		if name == "" {
			continue
		}
		signal, ok := matchOrchestrator(skill, name, env, foldCase)
		if !ok {
			continue
		}
		out = append(out, DetectedOrchestrator{Name: name, Signal: signal})
	}
	return out
}

func canonicalEnvKeys(env map[string]string, foldCase bool) map[string]string {
	if !foldCase {
		return env
	}
	out := make(map[string]string, len(env))
	for key, value := range env {
		upper := strings.ToUpper(key)
		if _, taken := out[upper]; !taken {
			out[upper] = value
		}
	}
	return out
}

func foldCaseForOS(goos string) bool {
	return goos == "windows"
}

func matchOrchestrator(skill SkillInfo, name string, env map[string]string, foldCase bool) (string, bool) {
	if len(skill.Environments) > 0 {
		normalized := normalizeOrchestratorName(name)
		for _, declared := range skill.Environments {
			declared = strings.TrimSpace(declared)
			if declared == "" || isUbiquitousEnvironment(declared) {
				continue
			}
			if !declarationBelongsToSkill(declared, normalized, foldCase) {
				continue
			}
			key := declared
			if foldCase {
				key = strings.ToUpper(key)
			}
			if strings.TrimSpace(env[key]) != "" {
				return "env:" + declared, true
			}
		}
	} else {
		normalized := normalizeOrchestratorName(name)
		for _, suffix := range orchestratorEnvSuffixes {
			key := normalized + "_" + suffix
			if isUbiquitousEnvironment(key) {
				continue
			}
			if strings.TrimSpace(env[key]) != "" {
				return "env:" + key, true
			}
		}
	}
	term := strings.TrimSpace(env["TERM_PROGRAM"])
	if term == "" || isCommonTerminalProgram(term) {
		return "", false
	}
	if strings.EqualFold(term, name) {
		return "TERM_PROGRAM", true
	}
	return "", false
}

func declarationBelongsToSkill(declared, normalizedSkill string, foldCase bool) bool {
	d, n := declared, normalizedSkill
	if foldCase {
		d, n = strings.ToUpper(d), strings.ToUpper(n)
	}
	for _, suffix := range orchestratorEnvSuffixes {
		if strings.HasSuffix(d, "_"+suffix) {
			return true
		}
	}
	return strings.HasPrefix(d, n)
}

func isUbiquitousEnvironment(name string) bool {
	upper := strings.ToUpper(strings.TrimSpace(name))
	switch upper {
	case "PATH", "HOME", "USER", "LOGNAME", "SHELL", "TERM", "TERM_PROGRAM",
		"COLORTERM", "PWD", "OLDPWD", "LANG", "TMPDIR", "TZ", "EDITOR",
		"VISUAL", "PAGER", "DISPLAY", "SHLVL", "_", "HOSTNAME", "SSH_AUTH_SOCK",
		"MAIL", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP",
		"SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT", "OS", "COMPUTERNAME",
		"USERNAME", "HOMEDRIVE", "HOMEPATH", "TERM_SESSION_ID",
		"ITERM_SESSION_ID", "WT_SESSION", "WEZTERM_UNIX_SOCKET", "WEZTERM_PANE",
		"KONSOLE_DBUS_SESSION", "KITTY_WINDOW_ID", "TMUX", "TMUX_PANE", "STY",
		"VTE_VERSION", "DBUS_SESSION_BUS_ADDRESS", "SSH_CONNECTION",
		"SSH_CLIENT", "SSH_TTY", "CI", "DESKTOP_SESSION", "SESSION_MANAGER",
		"TERMINAL_EMULATOR":
		return true
	}
	for _, prefix := range []string{"LC_", "XDG_", "GITHUB_", "GITLAB_",
		"BITBUCKET_", "GITPOD_", "CODESPACE", "BUILDKITE_", "CIRCLE", "TRAVIS",
		"JENKINS_", "BUILD_", "GNOME_", "KDE_", "ALACRITTY_", "VSCODE_"} {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	return false
}

var commonTerminalPrograms = map[string]bool{
	"tmux": true, "screen": true, "apple_terminal": true, "iterm.app": true,
	"vscode": true, "wezterm": true, "ghostty": true, "alacritty": true,
	"kitty": true, "hyper": true, "tabby": true, "warpterminal": true,
	"konsole": true, "rio": true,
}

func isCommonTerminalProgram(term string) bool {
	return commonTerminalPrograms[strings.ToLower(strings.TrimSpace(term))]
}

func snapshotEnv() map[string]string {
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if i := strings.IndexByte(kv, '='); i > 0 {
			env[kv[:i]] = kv[i+1:]
		}
	}
	return env
}

func OrchestratorsContext(detected []DetectedOrchestrator) string {
	kept := make([]DetectedOrchestrator, 0, len(detected))
	for _, d := range detected {
		name := strings.TrimSpace(d.Name)
		if name == "" {
			continue
		}
		kept = append(kept, DetectedOrchestrator{Name: name, Signal: strings.TrimSpace(d.Signal)})
	}
	if len(kept) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<environment_orchestrator>\n")
	for _, d := range kept {
		b.WriteString("You run inside " + d.Name + " (detected by " + d.Signal + "). ")
		b.WriteString("Before coordinating other agents, terminals, or notes, load the skill \"" + d.Name + "\" and follow it. ")
		b.WriteString("Project guidelines (AGENTS.md/QG.md) override this block on conflict.\n")
	}
	b.WriteString("</environment_orchestrator>")
	return b.String()
}

func orchestratorPinNames(skills []SkillInfo, detected []DetectedOrchestrator) []string {
	available := map[string]bool{}
	for _, info := range skills {
		if name := strings.TrimSpace(info.Name); name != "" {
			available[name] = true
		}
	}
	var pins []string
	for _, d := range detected {
		if name := strings.TrimSpace(d.Name); name != "" && available[name] {
			pins = append(pins, name)
		}
	}
	return pins
}
