package tui

import (
	"strings"
	"sync"

	"charm.land/lipgloss/v2"
)

type brandFont struct {
	glyphs   map[rune][]string
	baseline int
	wordGap  int
}

var brandFontSmall = brandFont{baseline: 6, wordGap: brandLetterGap, glyphs: map[rune][]string{
	'q': {".....", ".....", ".####", "##.##", "##.##", "##.##", ".####", "...##", "...##"},
	'u': {".....", ".....", "##.##", "##.##", "##.##", "##.##", ".####", ".....", "....."},
	'e': {".....", ".....", ".###.", "##.##", "#####", "##...", ".####", ".....", "....."},
	'b': {"##...", "##...", "####.", "##.##", "##.##", "##.##", "####.", ".....", "....."},
	'r': {"....", "....", "##.#", "###.", "##..", "##..", "##..", "....", "...."},
	'a': {".....", ".....", "####.", "...##", ".####", "##.##", ".####", ".....", "....."},
	'g': {".....", ".....", ".####", "##.##", "##.##", "##.##", ".####", "...##", "####."},
	'l': {"##", "##", "##", "##", "##", "##", "##", "..", ".."},
	'h': {"##...", "##...", "####.", "##.##", "##.##", "##.##", "##.##", ".....", "....."},
	'o': {".....", ".....", ".###.", "##.##", "##.##", "##.##", ".###.", ".....", "....."},
}}

var brandWords = [2]string{"quebra", "galho"}

const brandLetterGap = 1

var brandMascotArt = [...]string{
	"..OO.OO.............",
	".OLLOLLO............",
	"OLLLOLgyO...........",
	"OLgLOLgyO...........",
	"OGgLOLgLOOO.........",
	".OLLLlLlLlLOOO......",
	".OGLLKKLLKKLlLOO....",
	".OGLKLLLLLLKLLlLOO..",
	".OGLLKWLLKWLLLLLlLO.",
	".OGLLKKLLKKLLLKKKyO.",
	".OGLLLLLLLLLLLKKSKyO",
	".OGLLLLLLLLLLLKKSKyO",
	".OGGLKLLLLLLLLKKKKyO",
	".OGLLKLLLLLLLLKKKKyO",
	".OGGLLKKLLLLLLLKKyO.",
	"..OGGLLLKKLGLyyyyO..",
	"...OOGgGgGgGOOOOO...",
	".....OOOOOOO........",
}

var brandMascotWidth = len(brandMascotArt[0])

const brandMascotCellRows = (len(brandMascotArt) + 1) / 2

type brandWordmark struct {
	pixels          [][]bool
	width, cellRows int
}

var brandWordmarkSmall = newBrandWordmark(brandFontSmall)

func newBrandWordmark(font brandFont) *brandWordmark {
	height := len(font.glyphs['q'])
	rows := make([][]bool, height)
	for _, word := range brandWords {
		for letterIndex, letter := range word {
			gap := brandLetterGap
			if letterIndex == 0 {
				gap = font.wordGap
			}
			for y, glyphRow := range font.glyphs[letter] {
				if len(rows[y]) > 0 {
					rows[y] = append(rows[y], make([]bool, gap)...)
				}
				for x := 0; x < len(glyphRow); x++ {
					rows[y] = append(rows[y], glyphRow[x] == '#')
				}
			}
		}
	}
	width := len(rows[0])
	pad := height % 2
	pixels := make([][]bool, pad, height+pad)
	if pad == 1 {
		pixels[0] = make([]bool, width)
	}
	pixels = append(pixels, rows...)
	return &brandWordmark{pixels: pixels, width: width, cellRows: len(pixels) / 2}
}

func halfBlock(upper, lower bool) string {
	switch {
	case upper && lower:
		return "█"
	case upper:
		return "▀"
	case lower:
		return "▄"
	default:
		return " "
	}
}

func (w *brandWordmark) rows() []string {
	rows := make([]string, 0, w.cellRows)
	for y := 0; y+1 < len(w.pixels); y += 2 {
		var row strings.Builder
		for x := range w.pixels[y] {
			row.WriteString(halfBlock(w.pixels[y][x], w.pixels[y+1][x]))
		}
		rows = append(rows, row.String())
	}
	return rows
}

var brandMascotLines = sync.OnceValue(func() []string {
	return renderBrandPixels(brandMascotArt[:])
})

func renderBrandPixels(art []string) []string {
	color := func(code byte) (string, bool) {
		hex, ok := brandMascotColors[code]
		return hex, ok
	}
	lines := make([]string, 0, (len(art)+1)/2)
	for y := 0; y < len(art); y += 2 {
		upperRow := art[y]
		lowerRow := strings.Repeat(".", len(upperRow))
		if y+1 < len(art) {
			lowerRow = art[y+1]
		}
		var line strings.Builder
		for x := 0; x < len(upperRow); x++ {
			upper, upperSet := color(upperRow[x])
			lower, lowerSet := color(lowerRow[x])
			style := lipgloss.NewStyle()
			glyph := halfBlock(upperSet, lowerSet)
			switch {
			case upperSet && lowerSet && upper != lower:
				style = style.Foreground(lipgloss.Color(upper)).Background(lipgloss.Color(lower))
				glyph = "▀"
			case upperSet:
				style = style.Foreground(lipgloss.Color(upper))
			case lowerSet:
				style = style.Foreground(lipgloss.Color(lower))
			default:
				line.WriteString(glyph)
				continue
			}
			line.WriteString(style.Render(glyph))
		}
		lines = append(lines, line.String())
	}
	return lines
}
