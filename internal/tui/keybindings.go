package tui

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
)

type parsedBinding struct {
	ctrl  bool
	alt   bool
	shift bool
	cmd   bool   // ⌘ Command (macOS) / ⊞ Win → ModSuper
	code  rune   // tea.KeyCode or 0 for text-based matching
	text  string // for text-based matching (e.g. "?")
}

func (p parsedBinding) isZero() bool {
	return p.code == 0 && p.text == ""
}

var (
	defaultToggleMouseChord   = parseBinding("ctrl+e")
	defaultToggleSidebarChord = parseBinding("ctrl+b")
)

func requiresEmptyComposer(b parsedBinding, conflicting parsedBinding) bool {
	return b.isZero() || b == conflicting
}

func canFireComposerGatedToggle(b parsedBinding, conflicting parsedBinding, composerEmpty bool) bool {
	return !requiresEmptyComposer(b, conflicting) || composerEmpty
}

func (p parsedBinding) Label() string {
	if p.isZero() {
		return ""
	}
	var b strings.Builder
	if p.ctrl {
		b.WriteString("Ctrl+")
	}
	if p.alt {
		b.WriteString("Alt+")
	}
	if p.shift {
		b.WriteString("Shift+")
	}
	if p.cmd {
		b.WriteString("Cmd+")
	}
	if p.text != "" {
		b.WriteString(p.text)
	} else if p.code != 0 {
		switch p.code {
		case tea.KeyEnter:
			b.WriteString("Enter")
		case tea.KeyTab:
			b.WriteString("Tab")
		case tea.KeyEsc:
			b.WriteString("Esc")
		case tea.KeySpace:
			b.WriteString("Space")
		case tea.KeyBackspace:
			b.WriteString("Backspace")
		case tea.KeyDelete:
			b.WriteString("Delete")
		case tea.KeyUp:
			b.WriteString("↑")
		case tea.KeyDown:
			b.WriteString("↓")
		case tea.KeyLeft:
			b.WriteString("←")
		case tea.KeyRight:
			b.WriteString("→")
		case tea.KeyHome:
			b.WriteString("Home")
		case tea.KeyEnd:
			b.WriteString("End")
		case tea.KeyPgUp:
			b.WriteString("PgUp")
		case tea.KeyPgDown:
			b.WriteString("PgDn")
		case tea.KeyF1, tea.KeyF2, tea.KeyF3, tea.KeyF4, tea.KeyF5, tea.KeyF6,
			tea.KeyF7, tea.KeyF8, tea.KeyF9, tea.KeyF10, tea.KeyF11, tea.KeyF12:
			b.WriteString(fKeyLabel(p.code))
		default:
			if p.code >= 'a' && p.code <= 'z' {
				b.WriteRune(p.code - 32)
			} else {
				b.WriteRune(p.code)
			}
		}
	}
	return b.String()
}

func (p parsedBinding) Matcher() func(tea.KeyMsg) bool {
	if p.isZero() {
		return func(tea.KeyMsg) bool { return false }
	}

	var mod tea.KeyMod
	if p.ctrl {
		mod |= tea.ModCtrl
	}
	if p.alt {
		mod |= tea.ModAlt
	}
	if p.shift {
		mod |= tea.ModShift
	}
	if p.cmd {
		mod |= tea.ModSuper // ⌘ Command on macOS, ⊞ Win on Windows
	}

	if mod == tea.ModCtrl && p.code >= 'a' && p.code <= 'z' {
		return func(msg tea.KeyMsg) bool {
			return msg.Key().Code == p.code && msg.Key().Mod == mod
		}
	}

	if p.text != "" {
		return func(msg tea.KeyMsg) bool {
			return msg.Key().Text == p.text && msg.Key().Mod == mod
		}
	}

	return func(msg tea.KeyMsg) bool {
		return msg.Key().Code == p.code && msg.Key().Mod == mod
	}
}

func parseBinding(s string) parsedBinding {
	s = strings.TrimSpace(s)
	if s == "" {
		return parsedBinding{}
	}

	parts := strings.Split(strings.ToLower(s), "+")
	var p parsedBinding
	var keyPart string
	for _, part := range parts {
		part = strings.TrimSpace(part)
		switch part {
		case "ctrl", "control":
			p.ctrl = true
		case "alt", "option":
			p.alt = true
		case "shift":
			p.shift = true
		case "cmd", "command":
			p.cmd = true
		case "super":
			p.cmd = true
		default:
			keyPart = part
		}
	}

	if p.ctrl && len(keyPart) == 1 && keyPart[0] >= 'a' && keyPart[0] <= 'z' {
		p.code = []rune(keyPart)[0]
		p.text = ""
		return p
	}

	switch keyPart {
	case "enter", "return":
		p.code = tea.KeyEnter
	case "tab":
		p.code = tea.KeyTab
	case "esc", "escape":
		p.code = tea.KeyEsc
	case "space":
		p.code = tea.KeySpace
	case "backspace":
		p.code = tea.KeyBackspace
	case "delete":
		p.code = tea.KeyDelete
	case "up":
		p.code = tea.KeyUp
	case "down":
		p.code = tea.KeyDown
	case "left":
		p.code = tea.KeyLeft
	case "right":
		p.code = tea.KeyRight
	case "home":
		p.code = tea.KeyHome
	case "end":
		p.code = tea.KeyEnd
	case "pgup", "pageup":
		p.code = tea.KeyPgUp
	case "pgdown", "pagedown":
		p.code = tea.KeyPgDown
	case "f1":
		p.code = tea.KeyF1
	case "f2":
		p.code = tea.KeyF2
	case "f3":
		p.code = tea.KeyF3
	case "f4":
		p.code = tea.KeyF4
	case "f5":
		p.code = tea.KeyF5
	case "f6":
		p.code = tea.KeyF6
	case "f7":
		p.code = tea.KeyF7
	case "f8":
		p.code = tea.KeyF8
	case "f9":
		p.code = tea.KeyF9
	case "f10":
		p.code = tea.KeyF10
	case "f11":
		p.code = tea.KeyF11
	case "f12":
		p.code = tea.KeyF12
	case "?":
		p.text = "?"
		p.code = 0
	default:
		if utf8.RuneCountInString(keyPart) == 1 {
			p.code = []rune(keyPart)[0]
		}
	}

	return p
}

func labelOr(b parsedBinding, defaultLabel string) string {
	if !b.isZero() {
		return b.Label()
	}
	return defaultLabel
}

type keyBindings struct {
	toggleDetailed parsedBinding
	toggleMouse    parsedBinding
	cycleReasoning parsedBinding
	togglePlan     parsedBinding
	toggleSidebar  parsedBinding
}

func fKeyLabel(code rune) string {
	n := int(code-tea.KeyF1) + 1
	return "F" + strconv.Itoa(n)
}

func resolveKeyBindings(cfg config.KeyBindingsConfig) keyBindings {
	return keyBindings{
		toggleDetailed: parseBinding(string(cfg.ToggleDetailed)),
		toggleMouse:    parseBinding(string(cfg.ToggleMouse)),
		cycleReasoning: parseBinding(string(cfg.CycleReasoning)),
		togglePlan:     parseBinding(string(cfg.TogglePlan)),
		toggleSidebar:  parseBinding(string(cfg.ToggleSidebar)),
	}
}

func (m model) keyMatch(b parsedBinding, msg tea.KeyMsg, defaultFn func(tea.KeyMsg) bool) bool {
	if !b.isZero() {
		return b.Matcher()(msg)
	}
	return defaultFn(msg)
}

var reservedBindings = []struct {
	binding     parsedBinding
	description string
}{
	{parseBinding("ctrl+c"), "cancel / exit"},
	{parseBinding("esc"), "cancel / close"},
	{parseBinding("enter"), "submit"},
	{parseBinding("shift+tab"), "cycle permission mode"},
	{parseBinding("tab"), "navigation / completion"},
	{parseBinding("backspace"), "composer edit / attachment removal"},
	{parseBinding("up"), "history/navigation"},
	{parseBinding("down"), "history/navigation"},
	{parseBinding("pgup"), "transcript scroll"},
	{parseBinding("pgdown"), "transcript scroll"},
	{parseBinding("ctrl+f"), "favorite model (in the /model picker)"},
	{parseBinding("?"), "help overlay"},
}

func sanitizeKeyBindings(b keyBindings) (keyBindings, []string) {
	entries := []struct {
		name           string
		binding        *parsedBinding
		defaultBinding parsedBinding
	}{
		{"toggleDetailed", &b.toggleDetailed, parseBinding("ctrl+o")},
		{"toggleMouse", &b.toggleMouse, parseBinding("ctrl+e")},
		{"cycleReasoning", &b.cycleReasoning, parseBinding("ctrl+t")},
		{"togglePlan", &b.togglePlan, parseBinding("ctrl+p")},
		{"toggleSidebar", &b.toggleSidebar, parseBinding("ctrl+b")},
	}

	var warnings []string
	for _, e := range entries {
		if e.binding.isZero() {
			continue
		}
		for _, other := range entries {
			if other.name == e.name || !other.binding.isZero() {
				continue
			}
			if *e.binding == other.defaultBinding {
				warnings = append(warnings, fmt.Sprintf(
					"keybindings.%s (%s) conflicts with keybindings.%s default (%s); using the default instead.",
					e.name, e.binding.Label(), other.name, other.defaultBinding.Label()))
				*e.binding = parsedBinding{}
				break
			}
		}
	}

	for _, e := range entries {
		if e.binding.isZero() {
			continue
		}
		for _, reserved := range reservedBindings {
			if *e.binding == reserved.binding {
				warnings = append(warnings, fmt.Sprintf(
					"keybindings.%s (%s) conflicts with the built-in %s shortcut; using the default instead.",
					e.name, e.binding.Label(), reserved.description))
				*e.binding = parsedBinding{}
				break
			}
		}
	}

	claimedBy := map[parsedBinding]string{}
	for _, e := range entries {
		if e.binding.isZero() {
			continue
		}
		if other, ok := claimedBy[*e.binding]; ok {
			warnings = append(warnings, fmt.Sprintf(
				"keybindings.%s (%s) conflicts with keybindings.%s; using the default instead.",
				e.name, e.binding.Label(), other))
			*e.binding = parsedBinding{}
			continue
		}
		claimedBy[*e.binding] = e.name
	}

	return b, warnings
}
