package tui

import (
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
)

type themeMode string

const (
	themeSystem themeMode = "system"
	themeAuto   themeMode = "auto"
	themeDark   themeMode = "dark"
	themeLight  themeMode = "light"
)

var themeModes = append([]string{string(themeSystem)}, selectableThemeNames()...)

func selectableThemeNames() []string {
	names := make([]string, 0, len(themeRegistry))
	for _, entry := range themeRegistry {
		if entry.Name == string(themeDark) || entry.Name == string(themeLight) {
			continue
		}
		names = append(names, entry.Name)
	}
	return names
}

func resolveThemeMode(candidates ...string) themeMode {
	for _, v := range candidates {
		s := strings.ToLower(strings.TrimSpace(v))
		if s == "" {
			continue
		}
		if s == string(themeSystem) || s == string(themeAuto) || s == string(themeDark) || s == string(themeLight) {
			return themeSystem
		}
		if _, ok := lookupTheme(s); ok {
			return themeMode(s)
		}
	}
	return themeSystem
}

func validThemeMode(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == string(themeSystem) || s == string(themeAuto) {
		return true
	}
	if s == string(themeDark) || s == string(themeLight) {
		return false
	}
	_, ok := lookupTheme(s)
	return ok
}

func ValidThemeArg(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == string(themeDark) || s == string(themeLight) {
		return true
	}
	return validThemeMode(s)
}

func ApplyUpdatePromptTheme(flagTheme, savedTheme, qgThemeEnv string) themeMode {
	mode := resolveThemeMode(flagTheme, strings.TrimSpace(qgThemeEnv), savedTheme)
	applyTheme(mode, true)
	updatePromptThemeMode = mode
	return mode
}

func applyTheme(mode themeMode, terminalDark bool) themeMode {
	resolved, theme := themeForMode(mode, terminalDark)
	qgTheme = theme
	themeRevision++
	rebuildStreamingFadePalette()
	clearWorkingLabelCache()
	if defaultRenderCache != nil {
		defaultRenderCache.clear()
	} else {
		resetStreamingMarkdownCache()
	}
	return resolved
}

func themeForMode(mode themeMode, terminalDark bool) (themeMode, tuiTheme) {
	if mode == themeSystem || mode == themeAuto || mode == "" {
		return themeSystem, buildSystemThemeForTerminal(terminalDark)
	}
	if entry, ok := lookupTheme(string(mode)); ok {
		theme := buildTheme(paletteForTerminal(entry.Palette, entry.IsDark, terminalDark))
		if entry.IsDark == terminalDark {
			theme.codeTheme = codeThemeForMode(themeMode(entry.Name))
		}
		return themeMode(entry.Name), theme
	}
	return themeSystem, buildSystemThemeForTerminal(terminalDark)
}

func (m model) handleThemeCommand(args string) (model, string) {
	arg := strings.ToLower(strings.TrimSpace(args))
	if arg == "" || arg == "list" {
		return m, m.themeStateText()
	}
	if !validThemeMode(arg) {
		return m, "Tema\nTema desconhecido: " + arg + " (use /theme sem argumento para escolher na lista)"
	}
	m.themeMode = resolveThemeMode(arg)
	active := string(applyTheme(m.themeMode, m.hasDarkBg))
	lines := []string{
		"Tema",
		"tema ativo: " + active,
		"A rolagem já impressa mantém as cores anteriores; a saída nova usa o novo tema.",
	}
	if note := m.persistThemePreference(); note != "" {
		lines = append(lines, note)
	}
	return m, strings.Join(lines, "\n")
}

func (m model) themeAppliedNotice() string {
	if m.themeMode == themeSystem {
		return "Tema: Sistema"
	}
	if entry, ok := lookupTheme(string(m.themeMode)); ok {
		return "Tema: " + entry.Label
	}
	return "Tema: " + string(m.themeMode)
}

func (m model) persistThemePreference() string {
	if strings.TrimSpace(m.userConfigPath) == "" {
		return ""
	}
	if _, err := config.SetTheme(m.userConfigPath, string(m.themeMode)); err != nil {
		return "nota: não foi possível salvar a preferência de tema (" + err.Error() + ")"
	}
	return ""
}

func (m model) themeStateText() string {
	return renderCommandOutput(commandOutput{
		Title:  "Tema",
		Status: commandStatusOK,
		Sections: []commandSection{{
			Title: "Estado",
			Lines: []string{
				"tema ativo: " + m.themeDisplayLabel(),
				"disponíveis: " + strings.Join(themeModes, ", "),
			},
		}},
		Hints: []string{"use /theme sem argumento para abrir o seletor, ou /theme <nome> para trocar direto"},
	})
}

func (m model) themeDisplayLabel() string {
	if m.themeMode == themeSystem {
		return "Sistema"
	}
	if entry, ok := lookupTheme(string(m.themeMode)); ok {
		return entry.Label
	}
	return string(m.themeMode)
}
