package i18n

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestResolveLanguage(t *testing.T) {
	cases := []struct {
		name       string
		configured string
		env        map[string]string
		osPref     string
		want       Lang
	}{
		{name: "config pt beats QG_LANG and LC_ALL", configured: "pt", env: map[string]string{"QG_LANG": "en", "LC_ALL": "en_US.UTF-8"}, want: PTBR},
		{name: "config en beats QG_LANG", configured: "en", env: map[string]string{"QG_LANG": "pt", "LC_ALL": "pt_BR.UTF-8"}, want: EN},
		{name: "config ja beats QG_LANG", configured: "ja", env: map[string]string{"QG_LANG": "en", "LC_ALL": "en_US.UTF-8"}, want: JA},
		{name: "config ko beats QG_LANG", configured: "ko", env: map[string]string{"QG_LANG": "en", "LC_ALL": "en_US.UTF-8"}, want: KO},
		{name: "config zh-CN beats QG_LANG", configured: "zh-CN", env: map[string]string{"QG_LANG": "en", "LC_ALL": "en_US.UTF-8"}, want: ZHCN},
		{name: "LANG ja_JP resolves to ja", env: map[string]string{"LANG": "ja_JP.UTF-8"}, want: JA},
		{name: "LANG ko_KR resolves to ko", env: map[string]string{"LANG": "ko_KR.UTF-8"}, want: KO},
		{name: "LANG zh_CN resolves to zh-CN", env: map[string]string{"LANG": "zh_CN.UTF-8"}, want: ZHCN},
		{name: "OS preference zh-Hans resolves to zh-CN", osPref: "zh-Hans-CN", want: ZHCN},
		{name: "config auto follows QG_LANG", configured: "auto", env: map[string]string{"QG_LANG": "en-US", "LC_ALL": "pt_BR.UTF-8"}, want: EN},
		{name: "config empty follows QG_LANG", env: map[string]string{"QG_LANG": "pt-BR", "LC_ALL": "en_US.UTF-8"}, want: PTBR},
		{name: "QG_LANG beats LC_ALL", env: map[string]string{"QG_LANG": "pt", "LC_ALL": "en_US.UTF-8", "LANG": "en_US.UTF-8"}, want: PTBR},
		{name: "LC_ALL beats LC_MESSAGES OS and LANG", env: map[string]string{"LC_ALL": "pt_BR.UTF-8", "LC_MESSAGES": "en_US.UTF-8", "LANG": "fr_FR.UTF-8"}, osPref: "en-US", want: PTBR},
		{name: "LC_MESSAGES beats OS and LANG", env: map[string]string{"LC_MESSAGES": "en_US.UTF-8", "LANG": "pt_BR.UTF-8"}, osPref: "pt-BR", want: EN},
		{name: "OS preference beats LANG", env: map[string]string{"LANG": "en_US.UTF-8"}, osPref: "pt-BR", want: PTBR},
		{name: "LANG is the last system source", env: map[string]string{"LANG": "en_US.UTF-8"}, want: EN},
		{name: "unknown LANG falls back to en", env: map[string]string{"LANG": "es_ES.UTF-8"}, want: EN},
		{name: "unknown LC_ALL falls back to en", env: map[string]string{"LC_ALL": "es_ES.UTF-8", "LANG": "pt_BR.UTF-8"}, want: EN},
		{name: "C in LC_ALL falls through to LANG", env: map[string]string{"LC_ALL": "C", "LANG": "en_US.UTF-8"}, want: EN},
		{name: "nothing detected is pt-BR", want: PTBR},
		{name: "C is pt-BR", env: map[string]string{"LANG": "C"}, want: PTBR},
		{name: "POSIX is pt-BR", env: map[string]string{"LC_ALL": "POSIX", "LANG": "POSIX"}, want: PTBR},
	}
	old := osPreferredLanguage
	defer func() { osPreferredLanguage = old }()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			osPreferredLanguage = func() string { return tc.osPref }
			getenv := func(key string) string { return tc.env[key] }
			if got := Resolve(tc.configured, getenv); got != tc.want {
				t.Errorf("Resolve(%q, %v) = %q, want %q", tc.configured, tc.env, got, tc.want)
			}
		})
	}
}

func TestCatalogsComplete(t *testing.T) {
	allLangs := []Lang{PTBR, EN, JA, KO, ZHCN}
	keys := map[Key]bool{}
	for _, lang := range allLangs {
		for key := range catalogs[lang] {
			keys[key] = true
		}
	}
	for key := range keys {
		ptText, ptOK := catalogs[PTBR][key]
		if !ptOK {
			t.Errorf("key %q missing in pt-BR", key)
			continue
		}
		if strings.TrimSpace(ptText) == "" {
			t.Errorf("key %q has empty pt-BR text", key)
		}
		ptVerbs := formatVerbs(ptText)
		for _, lang := range allLangs[1:] {
			text, ok := catalogs[lang][key]
			if !ok {
				t.Errorf("key %q missing in %s", key, lang)
				continue
			}
			if strings.TrimSpace(text) == "" {
				t.Errorf("key %q has empty %s text", key, lang)
			}
			if verbs := formatVerbs(text); !slices.Equal(ptVerbs, verbs) {
				t.Errorf("key %q format verbs differ: pt-BR %q has %v, %s %q has %v", key, ptText, ptVerbs, lang, text, verbs)
			}
		}
	}
}

func formatVerbs(text string) []string {
	type argVerb struct {
		pos  int
		verb byte
	}
	var pairs []argVerb
	nextArg := 1
	for i := 0; i < len(text); i++ {
		if text[i] != '%' {
			continue
		}
		if i+1 < len(text) && text[i+1] == '%' {
			i++
			continue
		}
		j := i + 1
		for j < len(text) && strings.ContainsRune("#0+- ", rune(text[j])) {
			j++
		}
		pos := 0
		if j < len(text) && text[j] == '[' {
			if end := strings.IndexByte(text[j:], ']'); end >= 0 {
				if n, err := strconv.Atoi(text[j+1 : j+end]); err == nil && n > 0 {
					pos = n
				}
				j += end + 1
			}
		}
		for j < len(text) && (text[j] == '*' || (text[j] >= '0' && text[j] <= '9')) {
			j++
		}
		if j < len(text) && text[j] == '.' {
			j++
			for j < len(text) && (text[j] == '*' || (text[j] >= '0' && text[j] <= '9')) {
				j++
			}
		}
		if pos == 0 && j < len(text) && text[j] == '[' {
			if end := strings.IndexByte(text[j:], ']'); end >= 0 {
				if n, err := strconv.Atoi(text[j+1 : j+end]); err == nil && n > 0 {
					pos = n
				}
				j += end + 1
			}
		}
		if j >= len(text) {
			break
		}
		b := text[j]
		if (b < 'a' || b > 'z') && (b < 'A' || b > 'Z') {
			continue
		}
		if pos == 0 {
			pos = nextArg
		}
		nextArg = pos + 1
		pairs = append(pairs, argVerb{pos: pos, verb: b})
		i = j
	}
	slices.SortFunc(pairs, func(a, b argVerb) int {
		if a.pos != b.pos {
			return a.pos - b.pos
		}
		return int(a.verb) - int(b.verb)
	})
	verbs := make([]string, len(pairs))
	for i, p := range pairs {
		verbs[i] = strconv.Itoa(p.pos) + ":" + string(p.verb)
	}
	return verbs
}

func TestTFallback(t *testing.T) {
	previous := Language()
	defer SetLanguage(previous)

	onlyPT := Key("test.only_pt")
	both := Key("test.both")
	catalogs[PTBR][onlyPT] = "olá %s"
	catalogs[PTBR][both] = "olá %s"
	catalogs[EN][both] = "hello %s"
	defer func() {
		delete(catalogs[PTBR], onlyPT)
		delete(catalogs[PTBR], both)
		delete(catalogs[EN], both)
	}()

	SetLanguage(EN)
	if got := T(onlyPT, "mundo"); got != "olá mundo" {
		t.Errorf("T(%q) in en without en text = %q, want pt-BR fallback %q", onlyPT, got, "olá mundo")
	}
	if got := T(both, "world"); got != "hello world" {
		t.Errorf("T(%q) in en = %q, want %q", both, got, "hello world")
	}
	if got := T(Key("test.missing_everywhere")); got != "test.missing_everywhere" {
		t.Errorf("T(missing) = %q, want the key itself", got)
	}

	SetLanguage(JA)
	if got := T(onlyPT, "mundo"); got != "olá mundo" {
		t.Errorf("T(%q) in ja without ja text = %q, want pt-BR fallback %q", onlyPT, got, "olá mundo")
	}

	SetLanguage(PTBR)
	if got := T(both, "mundo"); got != "olá mundo" {
		t.Errorf("T(%q) in pt-BR = %q, want %q", both, got, "olá mundo")
	}
}

func TestFormatIntByLocale(t *testing.T) {
	previous := Language()
	defer SetLanguage(previous)

	SetLanguage(PTBR)
	if got := FormatInt(12635); got != "12.635" {
		t.Errorf("FormatInt(12635) in pt-BR = %q, want 12.635", got)
	}
	if got := FormatInt(-1000000); got != "-1.000.000" {
		t.Errorf("FormatInt(-1000000) in pt-BR = %q, want -1.000.000", got)
	}
	if got := DecimalSep(); got != "," {
		t.Errorf("DecimalSep() in pt-BR = %q, want ,", got)
	}

	for _, lang := range []Lang{EN, JA, KO, ZHCN} {
		SetLanguage(lang)
		if got := FormatInt(12635); got != "12,635" {
			t.Errorf("FormatInt(12635) in %s = %q, want 12,635", lang, got)
		}
		if got := FormatInt(-1000000); got != "-1,000,000" {
			t.Errorf("FormatInt(-1000000) in %s = %q, want -1,000,000", lang, got)
		}
		if got := DecimalSep(); got != "." {
			t.Errorf("DecimalSep() in %s = %q, want .", lang, got)
		}
	}
}
