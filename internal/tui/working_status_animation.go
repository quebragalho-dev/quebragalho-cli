package tui

import (
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
)

const (
	workingStatusText        = "Trabalhando"
	workingDriveGridWidth    = 3
	workingDriveGridHeight   = 3
	workingDriveStep         = 90 * time.Millisecond
	workingDriveCycle        = 1200 * time.Millisecond
	workingDriveBrightWindow = 80 * time.Millisecond
	workingDriveSoftWindow   = 200 * time.Millisecond
	workingDriveDimWindow    = 430 * time.Millisecond
)

var workingStatusWords = []string{
	"Trabalhando",
	"Quebrando o Galho",
	"Lapidando",
	"Cozinhando 🔥",
	"Pensando",
	"Dando um jeito",
	"No capricho",
	"Fuçando",
	"Caprichando",
}

const workingWordSwapInterval = 3 * time.Second

const (
	workingFireWord      = "Cozinhando 🔥"
	workingFireWordAscii = "Cozinhando"
)

func workingWordStartIndex(startedAt time.Time, runID int) int {
	n := len(workingStatusWords)
	if n == 0 {
		return 0
	}
	if startedAt.IsZero() {
		return 0
	}
	seed := startedAt.UnixNano() + int64(runID)
	index := int(seed % int64(n))
	if index < 0 {
		index += n
	}
	return index
}

func (m model) workingStatusWord() string {
	if m.reducedMotion {
		return workingStatusText
	}
	n := len(workingStatusWords)
	if n == 0 {
		return workingStatusText
	}
	seed := m.workingWordSeed
	if seed < 0 || seed >= n {
		seed = 0
	}
	slot := 0
	if !m.turnStartedAt.IsZero() && m.now != nil {
		elapsed := m.activeTurnElapsed(m.turnStartedAt)
		if elapsed < 0 {
			elapsed = 0
		}
		slot = int(elapsed / workingWordSwapInterval)
	}
	word := workingStatusWords[(seed+slot)%n]
	if m.workingWordAscii() && word == workingFireWord {
		return workingFireWordAscii
	}
	return word
}

func (m model) workingWordAscii() bool {
	return m.noColor || lipgloss.Writer.Profile == colorprofile.Ascii
}

type workingLabelCacheKey struct {
	phase   int
	word    string
	profile colorprofile.Profile
}

var workingLabelCache = map[workingLabelCacheKey]string{}

func clearWorkingLabelCache() {
	workingLabelCache = map[workingLabelCacheKey]string{}
}

func workingLabelCachePhases() int {
	n := int(workingDriveCycle / activeAnimationFrameInterval)
	if n < 1 {
		return 1
	}
	return n
}

var workingDriveDelays = [...]time.Duration{
	workingDriveStep, 2 * workingDriveStep, 3 * workingDriveStep,
	0, workingDriveStep, 2 * workingDriveStep,
	workingDriveStep, 2 * workingDriveStep, 3 * workingDriveStep,
}

type workingDriveLevel uint8

const (
	workingDriveIdle workingDriveLevel = iota
	workingDriveDim
	workingDriveSoft
	workingDriveBright
)

func (m model) workingStatusIndicator() string {
	if m.reducedMotion {
		return ""
	}

	levels := workingDriveLevels(m.spinnerPhase)
	var out strings.Builder
	out.Grow(32)
	for group := 0; group < 2; group++ {
		bits := 0
		level := workingDriveIdle
		for row := 0; row < workingDriveGridHeight; row++ {
			for localColumn := 0; localColumn < 2; localColumn++ {
				column := group*2 + localColumn
				if column >= workingDriveGridWidth {
					continue
				}
				cell := levels[row*workingDriveGridWidth+column]
				if cell == workingDriveIdle {
					continue
				}
				bits |= workingDriveBrailleBit(localColumn, row)
				if cell > level {
					level = cell
				}
			}
		}
		out.WriteString(workingDriveStyle(level).Render(string(rune(0x2800 + bits))))
	}
	return out.String()
}

func (m model) workingStatusLabel() string {
	if m.reducedMotion {
		return qgTheme.ink.Render(workingStatusText)
	}

	word := m.workingStatusWord()
	phase := m.spinnerPhase
	if phase < 0 {
		phase = 0
	}
	key := workingLabelCacheKey{phase: phase % workingLabelCachePhases(), word: word, profile: lipgloss.Writer.Profile}
	if cached, ok := workingLabelCache[key]; ok {
		return cached
	}

	var out strings.Builder
	out.Grow(len(word) * 12)
	start := 4 * workingDriveStep
	for index, char := range []rune(word) {
		if char == '🔥' {
			out.WriteString(string(char))
			continue
		}
		delay := start + time.Duration(index)*workingDriveStep
		out.WriteString(workingDriveStyle(workingDriveLevelAt(m.spinnerPhase, delay)).Render(string(char)))
	}
	rendered := out.String()
	workingLabelCache[key] = rendered
	return rendered
}

func workingDriveLevels(phase int) [workingDriveGridWidth * workingDriveGridHeight]workingDriveLevel {
	var levels [workingDriveGridWidth * workingDriveGridHeight]workingDriveLevel
	for index, delay := range workingDriveDelays {
		levels[index] = workingDriveLevelAt(phase, delay)
	}
	return levels
}

func workingDriveBrailleBit(column, row int) int {
	if column == 0 {
		switch row {
		case 0:
			return 1
		case 1:
			return 2
		default:
			return 4
		}
	}
	switch row {
	case 0:
		return 8
	case 1:
		return 16
	default:
		return 32
	}
}

func workingDriveLevelAt(phase int, delay time.Duration) workingDriveLevel {
	if phase < 0 {
		phase = 0
	}
	age := time.Duration(phase)*activeAnimationFrameInterval - delay
	age %= workingDriveCycle
	if age < 0 {
		age += workingDriveCycle
	}
	switch {
	case age < workingDriveBrightWindow:
		return workingDriveBright
	case age < workingDriveSoftWindow:
		return workingDriveSoft
	case age < workingDriveDimWindow:
		return workingDriveDim
	default:
		return workingDriveIdle
	}
}

func workingDriveStyle(level workingDriveLevel) lipgloss.Style {
	switch level {
	case workingDriveBright:
		return qgTheme.accent
	case workingDriveSoft:
		return qgTheme.ink
	case workingDriveDim:
		return qgTheme.muted
	default:
		return qgTheme.faint
	}
}
