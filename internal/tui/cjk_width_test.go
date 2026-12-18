package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/i18n"
)

func TestCJKWidthAlignmentAndTruncation(t *testing.T) {
	prev := i18n.Language()
	defer i18n.SetLanguage(prev)

	for _, lang := range []i18n.Lang{i18n.JA, i18n.KO, i18n.ZHCN} {
		t.Run(string(lang), func(t *testing.T) {
			i18n.SetLanguage(lang)

			for _, width := range []int{24, 40, 80} {
				box := subchatReadonlyBox(width)
				lines := strings.Split(box, "\n")
				if len(lines) != 3 {
					t.Fatalf("subchatReadonlyBox(%d) produced %d lines, want 3", width, len(lines))
				}
				borderWidth := lipgloss.Width(lines[0])
				bodyWidth := lipgloss.Width(lines[1])
				// lipgloss pads every line of a multi-line Render to the longest
				// one, so the border and body always measure the same width.
				if borderWidth != bodyWidth {
					t.Errorf("subchatReadonlyBox(%d) border width %d != body width %d: %q", width, borderWidth, bodyWidth, lines[1])
				}
				if bodyWidth > width {
					t.Errorf("subchatReadonlyBox(%d) overflowed width: got %d cells", width, bodyWidth)
				}
			}

			m := configPanelTestModel()
			m.cwd = "/workspace/日本語プロジェクト/中文目录"
			m.gitBranch = "feat/한국어-브랜치"
			for _, width := range []int{40, 60, 80, 120} {
				status := plainRender(t, m.statusLine(width))
				if w := lipgloss.Width(status); w > width {
					t.Errorf("statusLine(%d) in %s overflowed: %d cells (%q)", width, lang, w, status)
				}
				border := plainRender(t, m.composerTopBorder(width))
				if w := lipgloss.Width(border); w > width {
					t.Errorf("composerTopBorder(%d) in %s overflowed: %d cells (%q)", width, lang, w, border)
				}
			}

			helpLines := m.renderKeybindingHelpLines(60)
			for _, line := range helpLines {
				if w := lipgloss.Width(line); w > 60 {
					t.Errorf("keybinding help line in %s overflowed 60 cells (%d): %q", lang, w, line)
				}
			}

			planItem := planUpdateItem{
				status:  "in_progress",
				content: "日本語と한국어と简体中文を含む長い計画ステップのテキスト表示テスト",
				notes:   "メモ：文字幅が正しく折り返されることを確認する",
			}
			for _, line := range renderPlanUpdateItem(planItem, "  └ ", 44) {
				if w := lipgloss.Width(line); w > 44 {
					t.Errorf("plan update line in %s overflowed 44 cells (%d): %q", lang, w, line)
				}
			}

			paletteItems := []selectableListItem{
				{Label: "/model", Description: "モデルを表示または切り替えます。長い説明文のテスト"},
				{Label: "/resume", Description: "最近のセッションを一覧表示または再開方法を表示"},
				{Label: "/compact", Description: "履歴を今すぐ圧縮するか状態を表示します（/compact status）"},
			}
			for _, width := range []int{40, 60, 80} {
				palette := renderSuggestionPalette(paletteItems, 0, listScroll{}, width, "", "", "", false)
				for _, line := range strings.Split(palette, "\n") {
					if w := lipgloss.Width(line); w > width {
						t.Errorf("picker palette line in %s overflowed %d cells (%d): %q", lang, width, w, line)
					}
				}
			}

			if got := formatUsageTokens(12635); got != "12,635" {
				t.Errorf("formatUsageTokens(12635) in %s = %q, want 12,635", lang, got)
			}
		})
	}
}
