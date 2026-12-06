package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
)

type UpdateChoice int

const (
	UpdateInstall UpdateChoice = iota + 1
	UpdateSkip
	UpdateQuit
	UpdateInstallFailed
)

func (choice UpdateChoice) String() string {
	switch choice {
	case UpdateInstall:
		return "install"
	case UpdateSkip:
		return "skip"
	case UpdateQuit:
		return "quit"
	case UpdateInstallFailed:
		return "install-failed"
	default:
		return "unknown"
	}
}

var updatePromptOptions = []string{
	"Instalar e iniciar",
	"Não instalar e iniciar",
	"Ler changelog",
	"Sair",
}

func RunUpdatePrompt(ctx context.Context, current, latest, changelogURL string, openURL func(string) error, install func(ctx context.Context) error) (UpdateChoice, error) {
	programOpts := []tea.ProgramOption{tea.WithContext(ctx)}
	if noColorRequested(os.Getenv) {
		programOpts = append(programOpts, tea.WithColorProfile(colorprofile.Ascii))
	}
	program := tea.NewProgram(newUpdatePromptModel(current, latest, changelogURL, openURL, install, ctx), programOpts...)
	final, err := program.Run()
	if err != nil {
		return 0, err
	}
	model, ok := final.(updatePromptModel)
	if !ok {
		return 0, fmt.Errorf("update prompt ended with %T, want updatePromptModel", final)
	}
	if !model.done {
		return UpdateQuit, nil
	}
	return model.choice, nil
}

var updatePromptThemeMode themeMode

type updatePromptModel struct {
	ctx           context.Context
	current       string
	latest        string
	changelogURL  string
	openURL       func(string) error
	install       func(ctx context.Context) error
	themeMode     themeMode
	focus         int
	width         int
	height        int
	ascii         bool
	browserSent   bool
	browserFail   bool
	installing    bool
	spinner       int
	failed        bool
	failureReason string
	done          bool
	choice        UpdateChoice
}

func newUpdatePromptModel(current, latest, changelogURL string, openURL func(string) error, install func(ctx context.Context) error, ctx context.Context) updatePromptModel {
	if ctx == nil {
		ctx = context.Background()
	}
	return updatePromptModel{
		ctx:          ctx,
		current:      current,
		latest:       latest,
		changelogURL: changelogURL,
		openURL:      openURL,
		install:      install,
		themeMode:    updatePromptThemeMode,
		ascii:        updatePromptASCII(),
	}
}

func updatePromptASCII() bool {
	for _, key := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			lowered := strings.ToLower(value)
			return !strings.Contains(lowered, "utf-8") && !strings.Contains(lowered, "utf8")
		}
	}
	return false
}

func (m updatePromptModel) Init() tea.Cmd {
	return tea.RequestBackgroundColor
}

type updatePromptInstallDoneMsg struct {
	err error
}

type updatePromptSpinnerMsg struct{}

type updatePromptFailureDoneMsg struct{}

func updateInstallSpinnerFrames(ascii bool) []string {
	if ascii {
		return []string{"-", "\\", "|", "/"}
	}
	return []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
}

const (
	updatePromptSpinnerInterval = 100 * time.Millisecond
	updatePromptFailureDelay    = 1500 * time.Millisecond
)

func (m updatePromptModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		applyTheme(m.themeMode, msg.IsDark())
		return m, nil
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = msg.Width
		}
		if msg.Height > 0 {
			m.height = msg.Height
		}
		return m, nil
	case updatePromptInstallDoneMsg:
		if !m.installing {
			return m, nil
		}
		m.installing = false
		if msg.err != nil {
			m.failed = true
			m.browserSent = false
			m.browserFail = false
			m.failureReason = msg.err.Error()
			return m, tea.Tick(updatePromptFailureDelay, func(time.Time) tea.Msg {
				return updatePromptFailureDoneMsg{}
			})
		}
		m.chooseUpdateOption(UpdateInstall)
		return m, tea.Quit
	case updatePromptSpinnerMsg:
		if !m.installing {
			return m, nil
		}
		m.spinner++
		return m, updatePromptSpinnerTick()
	case updatePromptFailureDoneMsg:
		if !m.failed {
			return m, nil
		}
		m.chooseUpdateOption(UpdateInstallFailed)
		return m, tea.Quit
	case tea.KeyPressMsg:
		return m.handleUpdatePromptKey(msg)
	}
	return m, nil
}

func updatePromptSpinnerTick() tea.Cmd {
	return tea.Tick(updatePromptSpinnerInterval, func(time.Time) tea.Msg {
		return updatePromptSpinnerMsg{}
	})
}

func updatePromptInstallCmd(ctx context.Context, install func(ctx context.Context) error) tea.Cmd {
	return func() tea.Msg {
		if install == nil {
			return updatePromptInstallDoneMsg{err: errors.New("instalação indisponível")}
		}
		return updatePromptInstallDoneMsg{err: install(ctx)}
	}
}

func sanitizeUpdateReason(reason string) string {
	reason = strings.Join(strings.Fields(reason), " ")
	if runes := []rune(reason); len(runes) > 120 {
		reason = string(runes[:120]) + "…"
	}
	return reason
}

func updateInstallFailureLines(inner int, reason string) []string {
	reason = sanitizeUpdateReason(reason)
	if reason != "" {
		if single := "Não foi possível atualizar: " + reason + ". Iniciando a versão atual."; lipgloss.Width(single) <= inner {
			return []string{single}
		}
	}
	return []string{"Não foi possível atualizar.", "Iniciando a versão atual."}
}

func (m updatePromptModel) handleUpdatePromptKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.done || m.installing || m.failed {
		return m, nil
	}
	switch {
	case keyIs(msg, tea.KeyUp):
		m.focus = (m.focus + len(updatePromptOptions) - 1) % len(updatePromptOptions)
		return m, nil
	case keyIs(msg, tea.KeyDown):
		m.focus = (m.focus + 1) % len(updatePromptOptions)
		return m, nil
	case keyIs(msg, tea.KeyEnter):
		return m.activateUpdateOption(m.focus)
	case keyIs(msg, tea.KeyEsc) || keyCtrl(msg, 'c'):
		m.chooseUpdateOption(UpdateQuit)
		return m, tea.Quit
	case keyText(msg) != "" && !keyAlt(msg) && !keyHasMod(msg, tea.ModCtrl):
		switch keyText(msg) {
		case "1", "2", "3", "4":
			return m.activateUpdateOption(int(keyText(msg)[0] - '1'))
		}
	}
	return m, nil
}

func (m updatePromptModel) activateUpdateOption(index int) (tea.Model, tea.Cmd) {
	m.focus = index
	switch index {
	case 0:
		m.installing = true
		m.spinner = 0
		m.browserSent = false
		m.browserFail = false
		return m, tea.Batch(updatePromptSpinnerTick(), updatePromptInstallCmd(m.ctx, m.install))
	case 1:
		m.chooseUpdateOption(UpdateSkip)
		return m, tea.Quit
	case 2:
		if m.openURL == nil {
			m.browserFail = true
			m.browserSent = false
			return m, nil
		}
		if err := m.openURL(m.changelogURL); err != nil {
			m.browserFail = true
			m.browserSent = false
			return m, nil
		}
		m.browserFail = false
		m.browserSent = true
		return m, nil
	default:
		m.chooseUpdateOption(UpdateQuit)
		return m, tea.Quit
	}
}

func (m *updatePromptModel) chooseUpdateOption(choice UpdateChoice) {
	m.choice = choice
	m.done = true
}

type updateBoxRunes struct {
	topLeft     string
	topRight    string
	bottomLeft  string
	bottomRight string
	horizontal  string
	vertical    string
	cursor      string
	arrow       string
}

func updatePromptRunes(ascii bool) updateBoxRunes {
	if ascii {
		return updateBoxRunes{topLeft: "+", topRight: "+", bottomLeft: "+", bottomRight: "+", horizontal: "-", vertical: "|", cursor: ">", arrow: "->"}
	}
	return updateBoxRunes{topLeft: "╭", topRight: "╮", bottomLeft: "╰", bottomRight: "╯", horizontal: "─", vertical: "│", cursor: "❯", arrow: "→"}
}

func (m updatePromptModel) View() tea.View {
	return tea.NewView(m.renderUpdatePrompt())
}

func (m updatePromptModel) renderUpdatePrompt() string {
	runes := updatePromptRunes(m.ascii)
	width := m.width
	if width <= 0 {
		width = 80
	}
	cardWidth := minInt(84, width-4)
	if cardWidth < 4 {
		cardWidth = 4
	}
	var lines []string
	if cardWidth >= 60 {
		lines = m.borderedUpdateCard(runes, cardWidth)
		margin := strings.Repeat(" ", maxInt(0, (width-cardWidth)/2))
		for index, line := range lines {
			lines[index] = margin + line
		}
	} else {
		lines = m.plainUpdateCard(runes, width-4)
		margin := "  "
		for index, line := range lines {
			lines[index] = margin + line
		}
	}
	if m.browserFail {
		lines = append(lines, "", m.changelogURL)
	}
	if m.height > len(lines) {
		top := (m.height - len(lines)) / 2
		pad := make([]string, 0, top+(m.height-len(lines)-top))
		for range top {
			pad = append(pad, "")
		}
		lines = append(pad, lines...)
		for len(lines) < m.height {
			lines = append(lines, "")
		}
	}
	return strings.Join(lines, "\n")
}

func (m updatePromptModel) borderedUpdateCard(runes updateBoxRunes, cardWidth int) []string {
	inner := cardWidth - 4
	bar := strings.Repeat(runes.horizontal, inner)
	title := " " + brandWordmarkText() + " · " + qgTheme.amber.Bold(true).Render("ATUALIZAÇÃO") + " "
	top := qgTheme.lineStrong.Render(runes.topLeft+strings.Repeat(runes.horizontal, 2)) + title + qgTheme.lineStrong.Render(strings.Repeat(runes.horizontal, maxInt(0, inner-lipgloss.Width(title)))+runes.topRight)
	bottom := qgTheme.lineStrong.Render(runes.bottomLeft + strings.Repeat(runes.horizontal, cardWidth-2) + runes.bottomRight)
	line := func(content string) string {
		fitted := fitStyledLine(content, inner)
		gap := qgTheme.ink.Render(strings.Repeat(" ", maxInt(0, inner-lipgloss.Width(fitted))))
		return qgTheme.lineStrong.Render(runes.vertical+" ") + fitted + gap + qgTheme.lineStrong.Render(" "+runes.vertical)
	}
	blank := line("")
	lines := []string{
		top,
		blank,
		line(qgTheme.ink.Bold(true).Render("Nova versão disponível")),
		line(qgTheme.muted.Render(m.current) + " " + qgTheme.lineStrong.Render(runes.arrow) + " " + qgTheme.accent.Render(m.latest)),
		blank,
		line(m.explainerLine(runes)),
		blank,
	}
	focused := qgTheme.onSel
	for index, label := range updatePromptOptions {
		number := qgTheme.faint.Bold(true).Render(fmt.Sprintf("%d", index+1))
		text := qgTheme.ink.Bold(true).Render(label)
		row := "  " + number + "  " + text
		if index == m.focus {
			number = focused(qgTheme.ink.Bold(true)).Render(fmt.Sprintf("%d", index+1))
			text = focused(qgTheme.ink.Bold(true)).Render(label)
			row = focused(qgTheme.accent).Render(runes.cursor) + focused(qgTheme.ink).Render(" ") + number + focused(qgTheme.ink).Render("  ") + text
			row += focused(qgTheme.ink).Render(strings.Repeat(" ", maxInt(0, inner-lipgloss.Width(row))))
		}
		lines = append(lines, line(row))
	}
	lines = append(lines, blank)
	if m.browserSent {
		lines = append(lines, line(qgTheme.muted.Render("Changelog enviado ao navegador.")))
	}
	if m.browserFail {
		lines = append(lines, line(qgTheme.amber.Render("Não foi possível abrir o navegador.")))
		lines = append(lines, line(qgTheme.muted.Render("Copie o link abaixo.")))
		lines = append(lines, blank)
	}
	if m.failed {
		for _, failureLine := range m.failureLines(inner) {
			lines = append(lines, line(failureLine))
		}
		lines = append(lines, blank)
	}
	lines = append(lines, line(qgTheme.line.Render(bar)))
	lines = append(lines, line(updatePromptHelp(m.ascii, inner)))
	lines = append(lines, bottom)
	return lines
}

func (m updatePromptModel) plainUpdateCard(runes updateBoxRunes, contentWidth int) []string {
	bar := strings.Repeat(runes.horizontal, contentWidth)
	title := brandWordmarkText() + " · " + qgTheme.amber.Bold(true).Render("ATUALIZAÇÃO")
	rule := qgTheme.lineStrong.Render(bar)
	lines := []string{
		title,
		rule,
		"",
		qgTheme.ink.Bold(true).Render("Nova versão disponível"),
		qgTheme.muted.Render(m.current) + " " + qgTheme.lineStrong.Render(runes.arrow) + " " + qgTheme.accent.Render(m.latest),
		"",
		m.explainerLine(runes),
		"",
	}
	focused := qgTheme.onSel
	for index, label := range updatePromptOptions {
		number := qgTheme.faint.Bold(true).Render(fmt.Sprintf("%d", index+1))
		text := qgTheme.ink.Bold(true).Render(label)
		row := "  " + number + "  " + text
		if index == m.focus {
			number = focused(qgTheme.ink.Bold(true)).Render(fmt.Sprintf("%d", index+1))
			text = focused(qgTheme.ink.Bold(true)).Render(label)
			row = focused(qgTheme.accent).Render(runes.cursor) + focused(qgTheme.ink).Render(" ") + number + focused(qgTheme.ink).Render("  ") + text
		}
		lines = append(lines, row)
	}
	lines = append(lines, "")
	if m.browserSent {
		lines = append(lines, qgTheme.muted.Render("Changelog enviado ao navegador."))
	}
	if m.browserFail {
		lines = append(lines, qgTheme.amber.Render("Não foi possível abrir o navegador."))
		lines = append(lines, qgTheme.muted.Render("Copie o link abaixo."))
		lines = append(lines, "")
	}
	if m.failed {
		lines = append(lines, m.failureLines(contentWidth)...)
		lines = append(lines, "")
	}
	lines = append(lines, rule)
	lines = append(lines, updatePromptNarrowHelp(m.ascii)...)
	return lines
}

func (m updatePromptModel) explainerLine(runes updateBoxRunes) string {
	if m.installing {
		frames := updateInstallSpinnerFrames(m.ascii)
		return qgTheme.accent.Render("Instalando a versão "+m.latest+"…") + " " + qgTheme.accent.Render(frames[m.spinner%len(frames)])
	}
	return qgTheme.muted.Render("Atualize agora ou continue com a versão atual.")
}

func (m updatePromptModel) failureLines(inner int) []string {
	out := make([]string, 0, len(updateInstallFailureLines(inner, m.failureReason)))
	for _, failureLine := range updateInstallFailureLines(inner, m.failureReason) {
		out = append(out, qgTheme.amber.Render(failureLine))
	}
	return out
}
func updatePromptHelp(ascii bool, inner int) string {
	key := qgTheme.ink.Render
	verb := qgTheme.faint.Render
	upDown, listSep, rangeDash := "↑/↓", "·", "–"
	if ascii {
		upDown, listSep, rangeDash = "Up/Down", "-", "-"
	}
	sep := verb(" " + listSep + " ")
	if inner >= 80 {
		sep = "   "
	}
	return key(upDown) + verb(" mover") + sep + key("Enter") + verb(" confirmar") + sep + key("1"+rangeDash+"4") + verb(" escolher") + sep + key("Esc") + verb(" sair")
}

func updatePromptNarrowHelp(ascii bool) []string {
	key := qgTheme.ink.Render
	verb := qgTheme.faint.Render
	upDown, listSep, rangeDash := "↑/↓", "·", "–"
	if ascii {
		upDown, listSep, rangeDash = "Up/Down", "-", "-"
	}
	sep := verb(" " + listSep + " ")
	return []string{
		key(upDown) + verb(" mover") + sep + key("Enter") + verb(" confirmar"),
		key("1"+rangeDash+"4") + verb(" escolher") + sep + key("Esc") + verb(" sair"),
	}
}
