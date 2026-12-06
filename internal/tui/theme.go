package tui

import (
	"fmt"
	"image/color"
	"strconv"

	"charm.land/lipgloss/v2"
)

type tuiTheme struct {
	codeTheme *codeSyntaxTheme

	ink        lipgloss.Style
	muted      lipgloss.Style
	faint      lipgloss.Style
	faintest   lipgloss.Style
	accent     lipgloss.Style
	green      lipgloss.Style
	red        lipgloss.Style
	amber      lipgloss.Style
	blue       lipgloss.Style
	gitAdd     lipgloss.Style
	gitDel     lipgloss.Style
	line       lipgloss.Style
	lineStrong lipgloss.Style
	selection  lipgloss.Style
	hover      lipgloss.Style

	badge lipgloss.Style

	userPrompt lipgloss.Style
	sayText    lipgloss.Style

	toolName   lipgloss.Style
	toolTarget lipgloss.Style
	toolArg    lipgloss.Style
	cardRun    lipgloss.Style
	cardErr    lipgloss.Style
	bashPrompt lipgloss.Style
	grepLoc    lipgloss.Style

	diffAdd     lipgloss.Style
	diffDel     lipgloss.Style
	diffMeta    lipgloss.Style
	addLine     lipgloss.Style
	delLine     lipgloss.Style
	addLineWord lipgloss.Style
	delLineWord lipgloss.Style
	addLineNum  lipgloss.Style
	delLineNum  lipgloss.Style
	addSign     lipgloss.Style
	delSign     lipgloss.Style
	delText     lipgloss.Style

	permBadge  lipgloss.Style
	permBg     lipgloss.Style
	permBorder lipgloss.Style

	panel           lipgloss.Style
	userPromptPanel lipgloss.Style

	modeAuto   lipgloss.Style
	modeAsk    lipgloss.Style
	modeUnsafe lipgloss.Style
	modePlan   lipgloss.Style

	accentColor color.Color
	inkColor    color.Color
	bgPanel     color.Color
	bgPrompt    color.Color
	bgSel       color.Color
	bgPerm      color.Color
}

type palette struct {
	panel     string
	promptBg  string
	line      string
	line2     string
	ink       string
	muted     string
	faint     string
	faintest  string
	accent    string
	green     string
	red       string
	amber     string
	blue      string
	gitAdd    string
	gitDel    string
	addBg     string
	delBg     string
	addBgWord string
	delBgWord string
	permBg    string
	selBg     string
	addInk    string
	delInk    string
	onAccent  string
	cardRun   string
	cardErr   string
	cardPerm  string
}

func buildTheme(p palette) tuiTheme {
	col := func(s string) color.Color { return lipgloss.Color(s) }
	fg := func(s string) lipgloss.Style { return lipgloss.NewStyle().Foreground(col(s)) }
	return tuiTheme{
		ink:        fg(p.ink),
		muted:      fg(p.muted),
		faint:      fg(p.faint),
		faintest:   fg(p.faintest),
		accent:     fg(p.accent).Bold(true),
		green:      fg(p.green),
		red:        fg(p.red),
		amber:      fg(p.amber),
		blue:       fg(p.blue),
		gitAdd:     fg(p.gitAdd),
		gitDel:     fg(p.gitDel),
		line:       fg(p.line),
		lineStrong: fg(p.line2),
		selection:  lipgloss.NewStyle().Background(col(p.accent)).Foreground(col(p.onAccent)),
		hover:      fg(p.amber),

		badge: lipgloss.NewStyle().Background(col(p.accent)).Foreground(col(p.onAccent)).Bold(true),

		userPrompt: fg(p.accent).Bold(true),
		sayText:    fg(p.muted),
		toolName:   fg(p.ink).Bold(true),
		toolTarget: fg(p.ink),
		toolArg:    fg(p.faintest),
		cardRun:    fg(p.cardRun),
		cardErr:    fg(p.cardErr),
		bashPrompt: fg(p.accent).Bold(true),
		grepLoc:    fg(p.blue),

		diffAdd:     fg(p.green),
		diffDel:     fg(p.red),
		diffMeta:    fg(p.faintest),
		addLineWord: lipgloss.NewStyle().Foreground(col(p.addInk)).Background(col(p.addBgWord)),
		delLineWord: lipgloss.NewStyle().Foreground(col(p.delInk)).Background(col(p.delBgWord)),
		addLine:     lipgloss.NewStyle().Foreground(col(p.addInk)).Background(col(p.addBg)),
		delLine:     lipgloss.NewStyle().Foreground(col(p.delInk)).Background(col(p.delBg)),
		addLineNum:  lipgloss.NewStyle().Foreground(col(p.faintest)).Background(col(p.addBg)),
		delLineNum:  lipgloss.NewStyle().Foreground(col(p.faintest)).Background(col(p.delBg)),
		addSign:     lipgloss.NewStyle().Foreground(col(p.green)).Background(col(p.addBg)),
		delSign:     lipgloss.NewStyle().Foreground(col(p.red)).Background(col(p.delBg)),
		delText:     fg(p.delInk),

		permBadge:  lipgloss.NewStyle().Background(col(p.amber)).Foreground(col(p.onAccent)).Bold(true),
		permBg:     lipgloss.NewStyle().Background(col(p.permBg)),
		permBorder: fg(p.cardPerm),

		panel:           lipgloss.NewStyle().Background(col(p.panel)),
		userPromptPanel: lipgloss.NewStyle().Background(col(p.promptBg)),

		modeAuto:   fg(p.green).Bold(true),
		modeAsk:    fg(p.amber),
		modeUnsafe: fg(p.red).Bold(true),
		modePlan:   fg(p.blue).Bold(true),

		accentColor: col(p.accent),
		inkColor:    col(p.ink),
		bgPanel:     col(p.panel),
		bgPrompt:    col(p.promptBg),
		bgSel:       col(p.selBg),
		bgPerm:      col(p.permBg),
	}
}

func paletteForTerminal(p palette, paletteDark, terminalDark bool) palette {
	if paletteDark == terminalDark {
		return p
	}
	return invertedPalette(p)
}

func invertedPalette(p palette) palette {
	p.ink = invertPaletteColor(p.ink)
	p.muted = invertPaletteColor(p.muted)
	p.faint = invertPaletteColor(p.faint)
	p.faintest = invertPaletteColor(p.faintest)
	p.accent = invertPaletteColor(p.accent)
	p.green = invertPaletteColor(p.green)
	p.red = invertPaletteColor(p.red)
	p.amber = invertPaletteColor(p.amber)
	p.blue = invertPaletteColor(p.blue)
	p.gitAdd = invertPaletteColor(p.gitAdd)
	p.gitDel = invertPaletteColor(p.gitDel)
	p.line = invertPaletteColor(p.line)
	p.line2 = invertPaletteColor(p.line2)
	p.panel = invertPaletteColor(p.panel)
	p.promptBg = invertPaletteColor(p.promptBg)
	p.permBg = invertPaletteColor(p.permBg)
	p.addBg = invertPaletteColor(p.addBg)
	p.delBg = invertPaletteColor(p.delBg)
	p.addBgWord = invertPaletteColor(p.addBgWord)
	p.delBgWord = invertPaletteColor(p.delBgWord)
	p.selBg = invertPaletteColor(p.selBg)
	p.addInk = invertPaletteColor(p.addInk)
	p.delInk = invertPaletteColor(p.delInk)
	p.onAccent = invertPaletteColor(p.onAccent)
	p.cardRun = invertPaletteColor(p.cardRun)
	p.cardErr = invertPaletteColor(p.cardErr)
	p.cardPerm = invertPaletteColor(p.cardPerm)
	return p
}

func invertPaletteColor(value string) string {
	if len(value) != 7 || value[0] != '#' {
		return value
	}
	rgb, err := strconv.ParseUint(value[1:], 16, 32)
	if err != nil {
		return value
	}
	r := float64((rgb>>16)&0xff) / 255
	g := float64((rgb>>8)&0xff) / 255
	b := float64(rgb&0xff) / 255
	h, s, l := rgbToHSL(r, g, b)
	r, g, b = hslToRGB(h, s, 1-l)
	return fmt.Sprintf("#%02x%02x%02x", colorChannel(r), colorChannel(g), colorChannel(b))
}

func rgbToHSL(r, g, b float64) (h, s, l float64) {
	max, min := r, r
	for _, component := range []float64{g, b} {
		if component > max {
			max = component
		}
		if component < min {
			min = component
		}
	}
	l = (max + min) / 2
	delta := max - min
	if delta == 0 {
		return 0, 0, l
	}
	if l > 0.5 {
		s = delta / (2 - max - min)
	} else {
		s = delta / (max + min)
	}
	switch max {
	case r:
		h = (g - b) / delta
		if g < b {
			h += 6
		}
	case g:
		h = (b-r)/delta + 2
	default:
		h = (r-g)/delta + 4
	}
	return h / 6, s, l
}

func hslToRGB(h, s, l float64) (r, g, b float64) {
	if s == 0 {
		return l, l, l
	}
	q := l * (1 + s)
	if l >= 0.5 {
		q = l + s - l*s
	}
	p := 2*l - q
	return hueToRGB(p, q, h+1.0/3), hueToRGB(p, q, h), hueToRGB(p, q, h-1.0/3)
}

func hueToRGB(p, q, t float64) float64 {
	if t < 0 {
		t++
	}
	if t > 1 {
		t--
	}
	switch {
	case t < 1.0/6:
		return p + (q-p)*6*t
	case t < 0.5:
		return q
	case t < 2.0/3:
		return p + (q-p)*(2.0/3-t)*6
	default:
		return p
	}
}

func colorChannel(value float64) int {
	if value <= 0 {
		return 0
	}
	if value >= 1 {
		return 255
	}
	return int(value*255 + 0.5)
}

func buildSystemThemeForTerminal(terminalDark bool) tuiTheme {
	base := lipgloss.NewStyle()
	accentColor := lipgloss.Color(darkPalette.accent)
	if !terminalDark {
		accentColor = lipgloss.Color(lightPalette.accent)
	}
	greenColor := lipgloss.Color("2")
	redColor := lipgloss.Color("1")
	amberColor := lipgloss.Color("3")
	blueColor := lipgloss.Color("4")
	surfaces := darkSystemSurfaces
	if !terminalDark {
		surfaces = lightSystemSurfaces
	}
	selectionBg := lipgloss.Color(surfaces.selection)
	addBg := lipgloss.Color(surfaces.add)
	delBg := lipgloss.Color(surfaces.del)
	addBgWord := lipgloss.Color(surfaces.addWord)
	delBgWord := lipgloss.Color(surfaces.delWord)
	noColor := lipgloss.NoColor{}
	accent := lipgloss.NewStyle().Foreground(accentColor).Bold(true)
	green := lipgloss.NewStyle().Foreground(greenColor)
	red := lipgloss.NewStyle().Foreground(redColor)
	amber := lipgloss.NewStyle().Foreground(amberColor)
	blue := lipgloss.NewStyle().Foreground(blueColor)
	return tuiTheme{
		ink:        base,
		muted:      base.Faint(true),
		faint:      base.Faint(true),
		faintest:   base.Faint(true),
		accent:     accent,
		green:      green,
		red:        red,
		amber:      amber,
		blue:       blue,
		gitAdd:     green,
		gitDel:     red,
		line:       base.Faint(true),
		lineStrong: base.Faint(true),
		selection:  base.Background(selectionBg),
		hover:      base.Underline(true),

		badge: base.Foreground(accentColor).Bold(true),

		userPrompt: base.Foreground(accentColor).Bold(true),
		sayText:    base.Faint(true),
		toolName:   base.Bold(true),
		toolTarget: base,
		toolArg:    base.Faint(true),
		cardRun:    accent,
		cardErr:    red,
		bashPrompt: accent,
		grepLoc:    blue,

		diffAdd:     green,
		diffDel:     red,
		diffMeta:    base.Faint(true),
		addLineWord: green.Bold(true).Underline(true).Background(addBgWord),
		delLineWord: red.Bold(true).Underline(true).Background(delBgWord),
		addLine:     base.Background(addBg),
		delLine:     base.Background(delBg),
		addLineNum:  base.Faint(true).Background(addBg),
		delLineNum:  base.Faint(true).Background(delBg),
		addSign:     green.Background(addBg),
		delSign:     red.Background(delBg),
		delText:     red,

		permBadge:  amber.Bold(true),
		permBg:     base,
		permBorder: amber,

		panel:           base,
		userPromptPanel: base,

		modeAuto:   green.Bold(true),
		modeAsk:    amber,
		modeUnsafe: red.Bold(true),
		modePlan:   blue.Bold(true),

		accentColor: accentColor,
		inkColor:    noColor,
		bgPanel:     noColor,
		bgPrompt:    noColor,
		bgSel:       selectionBg,
		bgPerm:      noColor,
	}
}

var qgTheme = buildTheme(darkPalette)
var themeRevision int

func (t tuiTheme) onPanel(style lipgloss.Style) lipgloss.Style {
	return style.Background(t.bgPanel)
}

func (t tuiTheme) onSel(style lipgloss.Style) lipgloss.Style {
	return style.Background(t.bgSel)
}
