package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/i18n"
	"github.com/quebragalho-dev/quebragalho-cli/internal/localcontrol"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func configPanelTestModel() model {
	m := newModel(context.Background(), Options{
		ProviderName:  "qg",
		ModelName:     "muse-spark-1.3-contributor",
		RecapsEnabled: true,
		AgentOptions:  agent.Options{MaxTurns: 80},
	})
	m.responseStyle = defaultedResponseStyle("")
	return m
}

func openConfigPanel(t *testing.T, m model) model {
	t.Helper()
	updated, cmd := m.dispatchCommand(parseCommand("/config"))
	if cmd != nil {
		t.Fatal("expected /config to open without a background command")
	}
	next := updated.(model)
	if next.picker == nil || next.picker.kind != pickerConfig {
		t.Fatalf("expected /config to open the settings panel, got %+v", next.picker)
	}
	return next
}

func findConfigRow(t *testing.T, m model, value string) pickerItem {
	t.Helper()
	for _, item := range m.picker.items {
		if item.Value == value {
			return item
		}
	}
	t.Fatalf("config panel missing row %q", value)
	return pickerItem{}
}

func TestConfigPanelOpensWithRealValues(t *testing.T) {
	m := openConfigPanel(t, configPanelTestModel())

	if title := strings.TrimSpace(m.picker.title); title != "Configurações" {
		t.Fatalf("panel title wrong: %q", title)
	}
	if len(m.picker.items) != 19 {
		t.Fatalf("expected 19 config rows, got %d", len(m.picker.items))
	}
	wantGroups := []string{"MODELO", "EXECUÇÃO", "VOZ", "APARÊNCIA", "CONEXÕES"}
	seen := map[string]bool{}
	var order []string
	for _, item := range m.picker.items {
		if !seen[item.Group] {
			seen[item.Group] = true
			order = append(order, item.Group)
		}
		if strings.TrimSpace(item.Label) == "" || strings.TrimSpace(item.Meta) == "" {
			t.Fatalf("row %q has empty label or value", item.Value)
		}
	}
	if strings.Join(order, ",") != strings.Join(wantGroups, ",") {
		t.Fatalf("section order wrong: %v", order)
	}
	wantMeta := map[string]string{
		configRowProvider:    "qg",
		configRowModel:       "muse-spark-1.3-contributor",
		configRowEffort:      "automático",
		configRowAutoCompact: "automático",
		configRowPermission:  "automático",
		configRowJudge:       "desligado",
		configRowDesktop:     "ligado",
		configRowBrowser:     "ligado",
		configRowVoice:       "desligado",
		configRowTheme:       "Sistema",
		configRowStatusline:  "padrão",
		configRowStyle:       "conciso",
		configRowRecaps:      "ligado",
		configRowMCP:         "nenhum",
		configRowAPIKey:      "não definida",
	}
	for value, want := range wantMeta {
		if got := findConfigRow(t, m, value).Meta; got != want {
			t.Errorf("row %q value = %q, want %q", value, got, want)
		}
	}
	if got := findConfigRow(t, m, configRowPermission).Detail; !strings.Contains(got, "Shift+Tab") {
		t.Errorf("permission row should hint Shift+Tab, got %q", got)
	}
}

func TestConfigPanelSearchFiltersByNameAndValue(t *testing.T) {
	m := openConfigPanel(t, configPanelTestModel())

	m.picker.query = "voz"
	m.picker.applyQuery()
	if len(m.picker.items) != 2 {
		t.Fatalf("search \"voz\" should match 2 rows, got %d: %v", len(m.picker.items), m.picker.items)
	}
	for _, item := range m.picker.items {
		if item.Value != configRowVoice && item.Value != configRowSTT {
			t.Fatalf("search \"voz\" matched unexpected row %q", item.Value)
		}
	}

	m.picker.query = "automático"
	m.picker.applyQuery()
	matched := map[string]bool{}
	for _, item := range m.picker.items {
		matched[item.Value] = true
	}
	if !matched[configRowEffort] || !matched[configRowAutoCompact] {
		t.Fatalf("search by value should match effort and autocompact rows, got %v", matched)
	}

	m.picker.query = "zzz-sem-igual"
	m.picker.applyQuery()
	if len(m.picker.items) != 0 {
		t.Fatalf("unmatched query should empty the panel, got %d rows", len(m.picker.items))
	}
}

func TestConfigPanelToggleRecapsPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	m := configPanelTestModel()
	m.userConfigPath = path
	m = openConfigPanel(t, m)

	updated, cmd := m.chooseConfigRow(findConfigRow(t, m, configRowRecaps))
	if cmd != nil {
		t.Fatal("expected recaps toggle without a background command")
	}
	next := updated.(model)
	if next.recapsEnabled {
		t.Fatal("recaps should be off after Enter on the row")
	}
	if next.picker == nil || next.picker.kind != pickerConfig {
		t.Fatal("recaps toggle should keep the panel open")
	}
	if got := findConfigRow(t, next, configRowRecaps).Meta; got != "desligado" {
		t.Fatalf("recaps row value = %q, want desligado", got)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Preferences map[string]any `json:"preferences"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Preferences["recaps"] != false {
		t.Fatalf("config file should persist recaps:false, got %s", raw)
	}
}

func TestConfigPanelCyclesPermissionJudgeAndPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	m := configPanelTestModel()
	m.userConfigPath = path
	calls := []string{}
	m.newPermissionJudge = func(model string) agent.PermissionJudge {
		calls = append(calls, model)
		return nil
	}
	m = openConfigPanel(t, m)

	updated, cmd := m.chooseConfigRow(findConfigRow(t, m, configRowJudge))
	if cmd != nil {
		t.Fatal("expected judge change without a background command")
	}
	next := updated.(model)
	if next.permissionJudgeModel != "jev-1.14" {
		t.Fatalf("judge model = %q", next.permissionJudgeModel)
	}
	if got := findConfigRow(t, next, configRowJudge).Meta; got != "jev-1.14" {
		t.Fatalf("judge row = %q", got)
	}
	if len(calls) != 1 || calls[0] != "jev-1.14" {
		t.Fatalf("factory calls = %v", calls)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Sandbox map[string]any `json:"sandbox"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Sandbox["decisionModel"] != "jev-1.14" {
		t.Fatalf("config file should persist sandbox.decisionModel, got %s", raw)
	}
}

func TestConfigPanelToggleDesktopControlPersistsAndUpdatesRegistry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cwd := t.TempDir()
	reg := tools.NewRegistry()
	desktopOpts := localcontrol.DesktopOptions{Enabled: true}
	for _, tool := range tools.NewLocalDesktopTools(desktopOpts) {
		reg.Register(tool)
	}
	for _, tool := range tools.NewLocalControlArtifactTools(tools.LocalControlArtifactOptions{
		Browser:      localcontrol.BrowserOptions{Enabled: true},
		Desktop:      desktopOpts,
		Terminal:     localcontrol.TerminalOptions{Enabled: true},
		ArtifactsDir: filepath.Join(cwd, ".qg", "artifacts"),
	}) {
		reg.Register(tool)
	}
	m := configPanelTestModel()
	m.cwd = cwd
	m.userConfigPath = path
	m.registry = reg
	m = openConfigPanel(t, m)

	if got := findConfigRow(t, m, configRowDesktop).Meta; got != "ligado" {
		t.Fatalf("initial desktop row = %q, want ligado", got)
	}

	updated, cmd := m.chooseConfigRow(findConfigRow(t, m, configRowDesktop))
	if cmd != nil {
		t.Fatal("expected desktop toggle without a background command")
	}
	next := updated.(model)
	if next.desktopControlEnabled {
		t.Fatal("desktopControlEnabled should be false after toggle")
	}
	if got := findConfigRow(t, next, configRowDesktop).Meta; got != "desligado" {
		t.Fatalf("desktop row after toggle = %q, want desligado", got)
	}
	for _, name := range []string{"desktop_snapshot", "desktop_action"} {
		tool, ok := reg.Get(name)
		if !ok {
			t.Fatalf("%s missing from registry", name)
		}
		if tool.Safety().Permission != tools.PermissionDeny {
			t.Fatalf("%s permission = %s, want deny when desktop control disabled", name, tool.Safety().Permission)
		}
	}
	for _, action := range []string{"desktop_screenshot", "desktop_window_state"} {
		res := reg.Run(context.Background(), "capture_artifact", map[string]any{"action": action})
		if res.Status != tools.StatusError || !strings.Contains(res.Output, "disabled") {
			t.Fatalf("capture_artifact action=%s should refuse when desktop disabled, got status=%s output=%q", action, res.Status, res.Output)
		}
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		LocalControl struct {
			Desktop struct {
				Enabled *bool `json:"enabled"`
			} `json:"desktop"`
		} `json:"localControl"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.LocalControl.Desktop.Enabled == nil || *decoded.LocalControl.Desktop.Enabled {
		t.Fatalf("config file should persist localControl.desktop.enabled=false, got %s", raw)
	}

	updated2, _ := next.chooseConfigRow(findConfigRow(t, next, configRowDesktop))
	reEnabled := updated2.(model)
	if !reEnabled.desktopControlEnabled {
		t.Fatal("desktopControlEnabled should be true after second toggle")
	}
	if got := findConfigRow(t, reEnabled, configRowDesktop).Meta; got != "ligado" {
		t.Fatalf("desktop row after re-enable = %q, want ligado", got)
	}
	for _, name := range []string{"desktop_snapshot", "desktop_action"} {
		tool, ok := reg.Get(name)
		if !ok {
			t.Fatalf("%s missing from registry", name)
		}
		if tool.Safety().Permission != tools.PermissionPrompt {
			t.Fatalf("%s permission = %s, want prompt when desktop control re-enabled", name, tool.Safety().Permission)
		}
	}
}

func TestConfigPanelToggleBrowserControlPersistsAndUpdatesRegistry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cwd := t.TempDir()
	reg := tools.NewRegistry()
	browserOpts := localcontrol.BrowserOptions{Enabled: true}
	for _, tool := range tools.NewLocalBrowserTools(browserOpts) {
		reg.Register(tool)
	}
	for _, tool := range tools.NewLocalControlArtifactTools(tools.LocalControlArtifactOptions{
		Browser:      browserOpts,
		Desktop:      localcontrol.DesktopOptions{Enabled: true},
		Terminal:     localcontrol.TerminalOptions{Enabled: true},
		ArtifactsDir: filepath.Join(cwd, ".qg", "artifacts"),
	}) {
		reg.Register(tool)
	}
	m := configPanelTestModel()
	m.cwd = cwd
	m.userConfigPath = path
	m.registry = reg
	m = openConfigPanel(t, m)

	row := findConfigRow(t, m, configRowBrowser)
	if row.Meta != "ligado" {
		t.Fatalf("initial browser row meta = %q, want ligado", row.Meta)
	}

	updated, _ := m.chooseConfigRow(row)
	next := updated.(model)
	if next.browserControlEnabled {
		t.Fatal("browserControlEnabled should be false after toggle")
	}
	if got := findConfigRow(t, next, configRowBrowser).Meta; got != "desligado" {
		t.Fatalf("browser row after toggle = %q, want desligado", got)
	}
	browserToolNames := []string{
		"browser_install",
		"browser_launch",
		"browser_connect",
		"browser_open",
		"browser_snapshot",
		"browser_click",
		"browser_type",
		"browser_press",
		"browser_action",
	}
	for _, name := range browserToolNames {
		tool, ok := reg.Get(name)
		if !ok {
			t.Fatalf("%s missing from registry", name)
		}
		if tool.Safety().Permission != tools.PermissionDeny {
			t.Fatalf("%s permission = %s, want deny when browser control disabled", name, tool.Safety().Permission)
		}
	}
	for _, action := range []string{"browser_screenshot", "browser_pdf"} {
		res := reg.Run(context.Background(), "capture_artifact", map[string]any{"action": action})
		if res.Status != tools.StatusError || !strings.Contains(res.Output, "disabled") {
			t.Fatalf("capture_artifact action=%s should refuse when browser disabled, got status=%s output=%q", action, res.Status, res.Output)
		}
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		LocalControl struct {
			Browser struct {
				Enabled *bool `json:"enabled"`
			} `json:"browser"`
		} `json:"localControl"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.LocalControl.Browser.Enabled == nil || *decoded.LocalControl.Browser.Enabled {
		t.Fatalf("config file should persist localControl.browser.enabled=false, got %s", raw)
	}

	updated2, _ := next.chooseConfigRow(findConfigRow(t, next, configRowBrowser))
	reEnabled := updated2.(model)
	if !reEnabled.browserControlEnabled {
		t.Fatal("browserControlEnabled should be true after second toggle")
	}
	if got := findConfigRow(t, reEnabled, configRowBrowser).Meta; got != "ligado" {
		t.Fatalf("browser row after re-enable = %q, want ligado", got)
	}
	for _, name := range browserToolNames {
		tool, ok := reg.Get(name)
		if !ok {
			t.Fatalf("%s missing from registry", name)
		}
		if tool.Safety().Permission != tools.PermissionPrompt {
			t.Fatalf("%s permission = %s, want prompt when browser control re-enabled", name, tool.Safety().Permission)
		}
	}
}

func TestConfigPanelProviderRowsDelegate(t *testing.T) {
	m := openConfigPanel(t, configPanelTestModel())

	updated, _ := m.chooseConfigRow(findConfigRow(t, m, configRowProvider))
	next := updated.(model)
	if next.picker == nil || next.picker.kind != pickerModel {
		t.Fatalf("expected the model picker, got %+v", next.picker)
	}

	m = openConfigPanel(t, configPanelTestModel())
	updated, _ = m.chooseConfigRow(findConfigRow(t, m, configRowAPIKey))
	next = updated.(model)
	if next.picker != nil {
		t.Fatal("API key row should close the panel")
	}
	got := transcriptText(next.transcript)
	if !strings.Contains(got, "qg login") {
		t.Fatalf("API key row should show the provider guide, got:\n%s", got)
	}
	if strings.Contains(got, "sk-") {
		t.Fatalf("API key row must never leak a key:\n%s", got)
	}
}

func TestConfigPanelThemeRowOpensThemePicker(t *testing.T) {
	m := openConfigPanel(t, configPanelTestModel())

	updated, _ := m.chooseConfigRow(findConfigRow(t, m, configRowTheme))
	next := updated.(model)
	if next.picker == nil || next.picker.kind != pickerTheme {
		t.Fatalf("expected the theme picker, got %+v", next.picker)
	}
}

func TestConfigPanelPermissionRowShowsCard(t *testing.T) {
	m := openConfigPanel(t, configPanelTestModel())

	updated, _ := m.chooseConfigRow(findConfigRow(t, m, configRowPermission))
	next := updated.(model)
	if next.picker != nil {
		t.Fatal("permission row should close the panel")
	}
	if got := transcriptText(next.transcript); !strings.Contains(got, "Permissões") {
		t.Fatalf("permission row should show the permissions card, got:\n%s", got)
	}
}

func TestConfigPanelRenderWidths(t *testing.T) {
	for _, width := range []int{80, 120} {
		m := configPanelTestModel()
		m.width = width
		m.height = 30
		m.picker = m.newConfigPicker()
		got := plainRender(t, m.pickerOverlay(width))
		for _, want := range []string{"Configurações", "buscar >", "❯ ", "↑/↓", "Enter alterar", "Esc fechar"} {
			if !strings.Contains(got, want) {
				t.Fatalf("width %d missing %q:\n%s", width, want, got)
			}
		}
		for _, line := range strings.Split(got, "\n") {
			if lipgloss.Width(line) > width {
				t.Fatalf("width %d overflow (%d cells): %q", width, lipgloss.Width(line), line)
			}
		}
	}
}

func TestConfigUnknownArgSuggestsPanel(t *testing.T) {
	m := configPanelTestModel()
	_, text := m.handleConfigCommand("bogus")
	if !strings.Contains(text, commandCardTranscriptPrefix) {
		t.Fatalf("unknown arg should render as a card, got %q", text)
	}
	for _, want := range []string{"Ajuste desconhecido", "uso: recaps on|off", "/config"} {
		if !strings.Contains(text, want) {
			t.Fatalf("unknown arg card missing %q:\n%s", want, text)
		}
	}
}

func TestConfigLanguageOptionsCJK(t *testing.T) {
	cur := "auto"
	wantCycle := []string{"pt", "en", "ja", "ko", "zh-CN", "auto"}
	for _, want := range wantCycle {
		cur = nextLanguageSetting(cur)
		if cur != want {
			t.Fatalf("nextLanguageSetting cycle got %q, want %q", cur, want)
		}
	}

	m := configPanelTestModel()
	cases := []struct {
		setting  string
		detected i18n.Lang
		want     string
	}{
		{setting: "ja", want: "日本語"},
		{setting: "ko", want: "한국어"},
		{setting: "zh-CN", want: "简体中文"},
		{setting: "zh_CN.UTF-8", want: "简体中文"},
		{setting: "auto", detected: i18n.JA, want: "Automático (日本語)"},
		{setting: "auto", detected: i18n.KO, want: "Automático (한국어)"},
		{setting: "auto", detected: i18n.ZHCN, want: "Automático (简体中文)"},
	}
	for _, tc := range cases {
		m.language = tc.setting
		m.detectedLanguage = tc.detected
		if got := m.configLanguageValue(); got != tc.want {
			t.Errorf("configLanguageValue(setting=%q, detected=%q) = %q, want %q", tc.setting, tc.detected, got, tc.want)
		}
	}

	prev := i18n.Language()
	defer i18n.SetLanguage(prev)
	for _, lang := range []i18n.Lang{i18n.JA, i18n.KO, i18n.ZHCN} {
		i18n.SetLanguage(lang)
		if got := cacheDecimalSep(); got != "." {
			t.Errorf("cacheDecimalSep() in %s = %q, want %q", lang, got, ".")
		}
		if got := panelDecimalSep(); got != "." {
			t.Errorf("panelDecimalSep() in %s = %q, want %q", lang, got, ".")
		}
	}
}
