package tui

import (
	"math"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
)

func formatContextTokens(n int) string {
	if n < 0 {
		n = 0
	}
	if n < 1000 {
		return strconv.Itoa(n)
	}
	if n < 1_000_000 {
		if tenths := (n*10 + 500) / 1000; tenths >= 10000 {
			return "1m"
		} else {
			return formatContextTenths(tenths, "k")
		}
	}
	return formatContextTenths((n*10+500000)/1_000_000, "m")
}

func formatContextTenths(tenths int, suffix string) string {
	if tenths%10 == 0 {
		return strconv.Itoa(tenths/10) + suffix
	}
	return strconv.Itoa(tenths/10) + "." + strconv.Itoa(tenths%10) + suffix
}

type contextLevel int

const (
	contextLevelLow contextLevel = iota
	contextLevelMid
	contextLevelHigh
)

func contextFillLevel(pct int) contextLevel {
	switch {
	case pct >= 85:
		return contextLevelHigh
	case pct >= 60:
		return contextLevelMid
	default:
		return contextLevelLow
	}
}

func (level contextLevel) style() lipgloss.Style {
	switch level {
	case contextLevelHigh:
		return qgTheme.red
	case contextLevelMid:
		return qgTheme.amber
	default:
		return qgTheme.accent
	}
}

func (m model) contextMeterUse() (int, bool) {
	if m.meterLive && m.lastUsageSeen && m.lastUsage.InputTokens > 0 {
		return m.lastUsage.InputTokens, true
	}
	return 0, false
}

func contextMeterFill(used, window int) int {
	if used >= window {
		return 100
	}
	pct := int(math.Round(float64(used) / float64(window) * 100))
	if pct > 99 {
		return 99
	}
	if pct < 1 {
		return 1
	}
	return pct
}

func (m model) composerMeterLine(width int) string {
	inner := maxInt(1, width-2)
	used, ok := m.contextMeterUse()
	window := m.apiContextWindow()
	if !ok || window <= 0 {
		return qgTheme.lineStrong.Render("╰" + strings.Repeat("─", inner) + "╯")
	}
	pct := contextMeterFill(used, window)
	level := contextFillLevel(pct).style()
	full := pct == 100
	k := int(math.Round(float64(pct) * float64(inner) / 100))
	if k < 1 {
		k = 1
	}
	if k > inner {
		k = inner
	}
	cornerL := level.Render("╰")
	cornerR := qgTheme.lineStrong.Render("╯")
	if full {
		cornerR = level.Render("╯")
	}
	return cornerL + level.Render(strings.Repeat("━", k)) + qgTheme.lineStrong.Render(strings.Repeat("─", inner-k)) + cornerR
}

func (m model) contextStatusText(width int) string {
	return m.contextStatusTextFull(width < 58)
}

func (m model) contextStatusFull() string {
	return m.contextStatusTextFull(false)
}

func (m model) contextStatusTextFull(short bool) string {
	used, ok := m.contextMeterUse()
	window := m.apiContextWindow()
	if ok && window > 0 {
		pct := contextMeterFill(used, window)
		styled := contextFillLevel(pct).style().Bold(true)
		if short {
			return styled.Render(strconv.Itoa(pct) + "%")
		}
		label := strconv.Itoa(pct) + "% · " + formatContextTokens(used) + "/" + formatContextTokens(window)
		at := strings.Index(label, " · ")
		return styled.Render(label[:at]) + qgTheme.faint.Render(label[at:])
	}
	if ok {
		return qgTheme.faint.Render(formatContextTokens(used))
	}
	if window > 0 {
		return qgTheme.faint.Render("janela " + formatContextTokens(window))
	}
	return ""
}
