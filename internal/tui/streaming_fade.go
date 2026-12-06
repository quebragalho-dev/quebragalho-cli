package tui

import (
	"image/color"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/quebragalho-dev/quebragalho-cli/internal/envbool"
)

func defaultReducedMotion() bool {
	return reducedMotionEnabled(os.Getenv, colorprofile.Env(os.Environ()))
}

func reducedMotionEnabled(env func(string) string, profile colorprofile.Profile) bool {
	if envbool.Loose(env("QG_REDUCED_MOTION")) {
		return true
	}
	return profile == colorprofile.NoTTY
}

const (
	streamingFadeSteps = 12

	streamingFadeDuration = 1200 * time.Millisecond

	streamingFadeTickInterval = 150 * time.Millisecond
)

type streamingFadeTickMsg time.Time

var streamingFadePalette [streamingFadeSteps]lipgloss.Style

func init() {
	rebuildStreamingFadePalette()
}

func rebuildStreamingFadePalette() {
	streamingFadePalette = buildStreamingFadePalette(
		streamingFadeSteps,
		qgTheme.accentColor,
		qgTheme.inkColor,
	)
}

func buildStreamingFadePalette(steps int, fresh, base color.Color) [streamingFadeSteps]lipgloss.Style {
	var palette [streamingFadeSteps]lipgloss.Style
	if steps < 1 {
		steps = 1
	}
	if steps > streamingFadeSteps {
		steps = streamingFadeSteps
	}
	if fresh == nil || base == nil {
		for i := 0; i < steps; i++ {
			palette[i] = lipgloss.NewStyle().Foreground(base)
		}
		return palette
	}
	blend := lipgloss.Blend1D(steps, fresh, base)
	for i, c := range blend {
		r, g, b, a := c.RGBA()
		palette[i] = lipgloss.NewStyle().Foreground(color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: uint8(a >> 8)})
	}
	return palette
}

func streamingFadeTick() tea.Cmd {
	return tea.Tick(streamingFadeTickInterval, func(t time.Time) tea.Msg {
		return streamingFadeTickMsg(t)
	})
}

func ageDimLine(line string, bornAt, now time.Time, base lipgloss.Style) string {
	if bornAt.IsZero() {
		return base.Render(line)
	}
	age := now.Sub(bornAt)
	if age < 0 {
		age = 0
	}
	if age >= streamingFadeDuration {
		return base.Render(line)
	}
	bucket := int(age * time.Duration(streamingFadeSteps) / streamingFadeDuration)
	if bucket >= streamingFadeSteps {
		bucket = streamingFadeSteps - 1
	}
	return streamingFadePalette[bucket].Render(line)
}

func streamingLineBornAt(visualIndex, visualCount int, lineAges []time.Time, lastActivity time.Time) time.Time {
	if visualCount == 0 {
		return time.Time{}
	}
	if visualIndex == visualCount-1 {
		return lastActivity
	}
	if visualIndex < 0 {
		return time.Time{}
	}
	if visualIndex >= len(lineAges) {
		if len(lineAges) == 0 {
			return time.Time{}
		}
		return lineAges[len(lineAges)-1]
	}
	return lineAges[visualIndex]
}

func (m *model) recordStreamingDelta(delta string) {
	now := m.now()
	if m.lineAges == nil {
		m.lineAges = []time.Time{now}
	} else {
		m.lineAges[len(m.lineAges)-1] = now
	}
	for _, r := range delta {
		if r == '\n' {
			m.lineAges = append(m.lineAges, now)
		}
	}
	m.lastStreamActivity = now
}

func (m *model) resetStreamingFade() {
	m.fadeActive = false
	m.lineAges = nil
	m.lastStreamActivity = time.Time{}
}

func (m model) styleStreamingLine(line string, visualIndex, visualCount int) string {
	if hasMarkdownDisplayControls(line) {
		return streamMemoLine(true, line, func() string {
			return styleAssistantMarkdownLine(line, qgTheme.ink)
		})
	}
	if strings.Contains(line, "\x1b") {
		return line
	}
	if !m.fadeActive || m.lineAges == nil {
		return streamMemoLine(false, line, func() string {
			return qgTheme.ink.Render(line)
		})
	}
	bornAt := streamingLineBornAt(visualIndex, visualCount, m.lineAges, m.lastStreamActivity)
	now := m.now()
	if bornAt.IsZero() || now.Sub(bornAt) >= streamingFadeDuration {
		return streamMemoLine(false, line, func() string {
			return qgTheme.ink.Render(line)
		})
	}
	return ageDimLine(line, bornAt, now, qgTheme.ink)
}
