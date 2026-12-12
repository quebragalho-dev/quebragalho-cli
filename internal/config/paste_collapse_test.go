package config

import "testing"

func TestPasteCollapseLimitsDefaultAndClamp(t *testing.T) {
	if lines, chars := (PasteCollapse{}).Limits(); lines != DefaultPasteCollapseLines || chars != DefaultPasteCollapseChars {
		t.Fatalf("zero limits = (%d, %d), want defaults (%d, %d)", lines, chars, DefaultPasteCollapseLines, DefaultPasteCollapseChars)
	}
	if lines, chars := (PasteCollapse{Lines: -3, Chars: 0}).Limits(); lines != DefaultPasteCollapseLines || chars != DefaultPasteCollapseChars {
		t.Fatalf("non-positive limits = (%d, %d), want defaults", lines, chars)
	}
	if lines, chars := (PasteCollapse{Lines: MaxPasteCollapseLines + 1, Chars: MaxPasteCollapseChars + 1}).Limits(); lines != MaxPasteCollapseLines || chars != MaxPasteCollapseChars {
		t.Fatalf("huge limits = (%d, %d), want clamped", lines, chars)
	}
}

func TestPasteCollapseEnvOverridesFileConfig(t *testing.T) {
	cfg := &FileConfig{}
	mergeConfig(cfg, FileConfig{Preferences: PreferencesConfig{PasteCollapse: PasteCollapse{Lines: 25, Chars: 4000}}})
	applyEnv(cfg, map[string]string{PasteCollapseLinesEnv: "40", PasteCollapseCharsEnv: "garbage"})

	if got := cfg.Preferences.PasteCollapse; got.Lines != 40 || got.Chars != 4000 {
		t.Fatalf("paste collapse = %+v, want env lines 40 and file chars 4000", got)
	}

	applyEnv(cfg, map[string]string{PasteCollapseLinesEnv: "0", PasteCollapseCharsEnv: "-5"})
	if got := cfg.Preferences.PasteCollapse; got.Lines != 40 || got.Chars != 4000 {
		t.Fatalf("non-positive env clobbered paste collapse to %+v", got)
	}
}

func TestPasteCollapseLaterConfigKeepsUnsetFields(t *testing.T) {
	cfg := &FileConfig{}
	mergeConfig(cfg, FileConfig{Preferences: PreferencesConfig{PasteCollapse: PasteCollapse{Lines: 25, Chars: 4000}}})
	mergeConfig(cfg, FileConfig{Preferences: PreferencesConfig{PasteCollapse: PasteCollapse{Chars: 800}}})

	if got := cfg.Preferences.PasteCollapse; got.Lines != 25 || got.Chars != 800 {
		t.Fatalf("paste collapse = %+v, want lines 25 kept and chars 800", got)
	}
}
