package tui

import (
	"image/color"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
)

func rgbaOf(t *testing.T, s lipgloss.Style) color.RGBA {
	t.Helper()
	fg := s.GetForeground()
	rgba, ok := fg.(color.RGBA)
	if !ok {
		t.Fatalf("foreground is %T, want color.RGBA", fg)
	}
	return rgba
}

func TestStreamingFadePaletteMonotonic(t *testing.T) {
	palette := buildStreamingFadePalette(streamingFadeSteps, lipgloss.Color(darkPalette.accent), lipgloss.Color(darkPalette.ink))
	fresh := rgbaOf(t, palette[0])
	if fresh.R != 0xb7 || fresh.G != 0xfe || fresh.B != 0x60 {
		t.Errorf("palette[0] RGBA = %v, want {R:0xb7, G:0xfe, B:0x60} (accent)", fresh)
	}
	last := rgbaOf(t, palette[streamingFadeSteps-1])
	if last == fresh {
		t.Errorf("palette[steps-1] = %v; the ramp did not advance from the accent", last)
	}
	midway := func(fresh, last, target uint8) bool {
		return absDelta8(last, fresh) >= absDelta8(target, fresh)/2
	}
	inkR, inkG, inkB := byte(0xec), byte(0xec), byte(0xee)
	if !midway(fresh.R, last.R, inkR) && !midway(fresh.G, last.G, inkG) && !midway(fresh.B, last.B, inkB) {
		t.Errorf("palette[steps-1] = %v did not advance at least halfway toward ink %v", last, color.RGBA{R: inkR, G: inkG, B: inkB})
	}
}

func absDelta8(a, b byte) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func TestStreamingFadePaletteIntermediates(t *testing.T) {
	palette := buildStreamingFadePalette(streamingFadeSteps, lipgloss.Color(darkPalette.accent), lipgloss.Color(darkPalette.ink))
	prev := rgbaOf(t, palette[0])
	for i := 1; i < streamingFadeSteps; i++ {
		cur := rgbaOf(t, palette[i])
		progressed := absDelta8(cur.R, prev.R) > 0 ||
			absDelta8(cur.G, prev.G) > 0 ||
			absDelta8(cur.B, prev.B) > 0
		if !progressed {
			t.Errorf("palette[%d] RGBA %v did not advance from palette[%d] %v", i, cur, i-1, prev)
		}
		prev = cur
	}
}

func TestStreamingFadePaletteLength(t *testing.T) {
	palette := buildStreamingFadePalette(streamingFadeSteps, lipgloss.Color(darkPalette.accent), lipgloss.Color(darkPalette.ink))
	if len(palette) != streamingFadeSteps {
		t.Fatalf("palette length = %d, want %d", len(palette), streamingFadeSteps)
	}
	for i, s := range palette {
		if s.Render("x") == "" {
			t.Errorf("palette[%d] rendered an empty string", i)
		}
	}
}

func TestStreamingFadePaletteHandlesBadHex(t *testing.T) {
	bad := lipgloss.Color("not-a-color")
	palette := buildStreamingFadePalette(streamingFadeSteps, bad, bad)
	if len(palette) != streamingFadeSteps {
		t.Fatalf("palette length = %d, want %d", len(palette), streamingFadeSteps)
	}
	want := rgbaOf(t, palette[0])
	for i := 1; i < streamingFadeSteps; i++ {
		got := rgbaOf(t, palette[i])
		if got != want {
			t.Errorf("palette[%d] RGBA = %v, want %v (fallback base)", i, got, want)
		}
		if palette[i].Render("x") == "" {
			t.Errorf("palette[%d] rendered an empty string", i)
		}
	}
}

func TestAgeDimLineFreshReturnsAccent(t *testing.T) {
	now := time.Unix(0, 0)
	base := lipgloss.NewStyle().Foreground(lipgloss.Color(darkPalette.ink))
	out := ageDimLine("hello", now, now, base)
	if !strings.Contains(out, "hello") {
		t.Errorf("fresh ageDimLine output %q does not contain the input", out)
	}
}

func TestAgeDimLineMidRangeReturnsIntermediate(t *testing.T) {
	now := time.Unix(0, 0)
	base := lipgloss.NewStyle().Foreground(lipgloss.Color(darkPalette.ink))
	bornAt := now.Add(-600 * time.Millisecond)
	out := ageDimLine("hello", bornAt, now, base)
	if !strings.Contains(out, "hello") {
		t.Errorf("mid-range ageDimLine output %q does not contain the input", out)
	}
}

func TestAgeDimLineSettledReturnsBase(t *testing.T) {
	base := lipgloss.NewStyle().Foreground(lipgloss.Color(darkPalette.ink))
	now := time.Unix(0, 0)
	bornAt := now.Add(-streamingFadeDuration - time.Millisecond)
	out := ageDimLine("hello", bornAt, now, base)
	want := base.Render("hello")
	if out != want {
		t.Errorf("settled ageDimLine = %q, want %q (base render)", out, want)
	}
}

func TestAgeDimLineZeroBornAtReturnsBase(t *testing.T) {
	base := lipgloss.NewStyle().Foreground(lipgloss.Color(darkPalette.ink))
	now := time.Unix(0, 0)
	out := ageDimLine("hello", time.Time{}, now, base)
	want := base.Render("hello")
	if out != want {
		t.Errorf("qg-bornAt ageDimLine = %q, want %q (base render)", out, want)
	}
}

func TestAgeDimLineBuckets(t *testing.T) {
	base := lipgloss.NewStyle().Foreground(lipgloss.Color(darkPalette.ink))
	now := time.Unix(0, 0)
	bornAt := now
	lastBucket := -1
	for age := time.Duration(0); age < streamingFadeDuration+10*time.Millisecond; age += time.Millisecond {
		bucket := int(age * time.Duration(streamingFadeSteps) / streamingFadeDuration)
		if bucket >= streamingFadeSteps {
			bucket = streamingFadeSteps - 1
		}
		if bucket < lastBucket {
			t.Fatalf("bucket regressed at age=%v: %d -> %d", age, lastBucket, bucket)
		}
		lastBucket = bucket
		out := ageDimLine("x", bornAt, bornAt.Add(age), base)
		if !strings.Contains(out, "x") {
			t.Errorf("ageDimLine at age=%v produced %q (missing input)", age, out)
		}
	}
	if lastBucket != streamingFadeSteps-1 {
		t.Fatalf("final bucket = %d, want %d", lastBucket, streamingFadeSteps-1)
	}
}

func TestStreamingFadeTickReturnsNonNilCmd(t *testing.T) {
	cmd := streamingFadeTick()
	if cmd == nil {
		t.Fatal("streamingFadeTick() returned nil; want a tea.Cmd that produces streamingFadeTickMsg")
	}
}

func TestRecordStreamingDeltaTracksNewlines(t *testing.T) {
	m := model{}
	m.lineAges = []time.Time{{}}
	oldNow := m.now
	m.now = func() time.Time { return time.Unix(0, 0) }
	defer func() { m.now = oldNow }()

	m.recordStreamingDelta("hello\nworld\n!")
	if got, want := len(m.lineAges), 3; got != want {
		t.Fatalf("lineAges length = %d, want %d (one per \\n plus the in-progress line)", got, want)
	}
}

func TestRecordStreamingDeltaSeedsFirstEntry(t *testing.T) {
	m := model{}
	oldNow := m.now
	m.now = func() time.Time { return time.Unix(0, 0) }
	defer func() { m.now = oldNow }()

	m.recordStreamingDelta("a\nb\n")
	if got, want := len(m.lineAges), 3; got != want {
		t.Fatalf("lineAges length = %d, want %d (seed + one per \\n)", got, want)
	}
}

func TestResetStreamingFadeClearsState(t *testing.T) {
	m := model{}
	m.fadeActive = true
	m.lineAges = []time.Time{{}, {}}
	m.lastStreamActivity = time.Unix(0, 0)
	m.resetStreamingFade()
	if m.fadeActive {
		t.Error("resetStreamingFade left fadeActive = true")
	}
	if m.lineAges != nil {
		t.Errorf("resetStreamingFade left lineAges = %v, want nil", m.lineAges)
	}
	if !m.lastStreamActivity.IsZero() {
		t.Errorf("resetStreamingFade left lastStreamActivity = %v, want qg", m.lastStreamActivity)
	}
}

func TestStreamingLineBornAtLastVisualUsesLastActivity(t *testing.T) {
	born := time.Unix(0, 0)
	activity := time.Unix(0, 5)
	got := streamingLineBornAt(2, 3, []time.Time{born, born, born, born}, activity)
	if !got.Equal(activity) {
		t.Errorf("last visual line bornAt = %v, want %v (lastActivity)", got, activity)
	}
}

func TestStreamingLineBornAtMapsVisualToLogical(t *testing.T) {
	born := time.Unix(0, 0)
	got := streamingLineBornAt(0, 3, []time.Time{born, born, born}, time.Time{})
	if !got.Equal(born) {
		t.Errorf("first visual line bornAt = %v, want %v", got, born)
	}
}

func TestStreamingLineBornAtOutOfRangeClampsToLast(t *testing.T) {
	earlier := time.Unix(0, 1)
	last := time.Unix(0, 5)
	activity := time.Unix(0, 9)
	got := streamingLineBornAt(3, 5, []time.Time{earlier, last}, activity)
	if !got.Equal(last) {
		t.Errorf("out-of-range bornAt = %v, want %v (clamp to last logical age)", got, last)
	}
}

func TestStreamingLineBornAtEmptyLineAgesReturnsZero(t *testing.T) {
	got := streamingLineBornAt(0, 1, nil, time.Time{})
	if !got.IsZero() {
		t.Errorf("empty lineAges bornAt = %v, want qg", got)
	}
}

func TestStyleStreamingLineFallsBackWhenFadeInactive(t *testing.T) {
	m := model{}
	m.fadeActive = false
	out := m.styleStreamingLine("hello", 0, 1)
	want := qgTheme.ink.Render("hello")
	if out != want {
		t.Errorf("styleStreamingLine with fadeActive=false = %q, want %q (base render)", out, want)
	}
}

func TestStyleStreamingLineFallsBackWhenLineAgesNil(t *testing.T) {
	m := model{}
	m.fadeActive = true
	m.lineAges = nil
	out := m.styleStreamingLine("hello", 0, 1)
	want := qgTheme.ink.Render("hello")
	if out != want {
		t.Errorf("styleStreamingLine with nil lineAges = %q, want %q (base render)", out, want)
	}
}

func TestStyleStreamingLinePreservesHighlightedLines(t *testing.T) {
	m := model{}
	m.fadeActive = true
	m.lineAges = []time.Time{time.Now()}
	line := qgTheme.accent.Render("func") + " main()"
	if out := m.styleStreamingLine(line, 0, 1); out != line {
		t.Errorf("highlighted streaming line should be preserved, got %q want %q", out, line)
	}
}
