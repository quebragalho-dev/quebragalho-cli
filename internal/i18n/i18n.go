package i18n

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
)

type Lang string

const (
	PTBR Lang = "pt-BR"
	EN   Lang = "en"
	JA   Lang = "ja"
	KO   Lang = "ko"
	ZHCN Lang = "zh-CN"
)

type Key string

var current atomic.Value

func init() {
	current.Store(PTBR)
}

var catalogs = map[Lang]map[Key]string{
	PTBR: {},
	EN:   {},
	JA:   {},
	KO:   {},
	ZHCN: {},
}

func Language() Lang {
	if lang, ok := current.Load().(Lang); ok && lang != "" {
		return lang
	}
	return PTBR
}

func SetLanguage(lang Lang) {
	current.Store(normalizeLang(lang))
}

func normalizeLang(lang Lang) Lang {
	if mapped, ok := langFromValue(string(lang)); ok {
		return mapped
	}
	return PTBR
}

func langFromValue(value string) (Lang, bool) {
	code := LanguageFromLocale(value)
	if code == "" {
		return "", false
	}
	return langFromCode(code), true
}

func langFromCode(code string) Lang {
	switch code {
	case "", "pt":
		return PTBR
	case "ja":
		return JA
	case "ko":
		return KO
	case "zh":
		return ZHCN
	default:
		return EN
	}
}

func T(key Key, args ...any) string {
	text, ok := catalogs[Language()][key]
	if !ok {
		text, ok = catalogs[PTBR][key]
	}
	if !ok {
		return string(key)
	}
	if len(args) > 0 {
		return fmt.Sprintf(text, args...)
	}
	return text
}

func Resolve(configured string, getenv func(string) string) Lang {
	if getenv == nil {
		getenv = os.Getenv
	}
	for _, value := range []string{configured, getenv("QG_LANG")} {
		trimmed := strings.TrimSpace(strings.ToLower(value))
		if trimmed == "" || trimmed == "auto" {
			continue
		}
		if lang, ok := langFromValue(trimmed); ok {
			return lang
		}
	}
	if code := SystemLanguageFrom(getenv, osPreferredLanguage); code != "" {
		return langFromCode(code)
	}
	return PTBR
}

func ThousandsSep() string {
	if Language() == PTBR {
		return "."
	}
	return ","
}

func DecimalSep() string {
	if Language() == PTBR {
		return ","
	}
	return "."
}

func GroupThousands(digits string) string {
	if len(digits) <= 3 {
		return digits
	}
	sep := ThousandsSep()
	var out strings.Builder
	out.Grow(len(digits) + (len(digits)-1)/3)
	for i := range len(digits) {
		if i > 0 && (len(digits)-i)%3 == 0 {
			out.WriteString(sep)
		}
		out.WriteByte(digits[i])
	}
	return out.String()
}

func FormatInt(value int64) string {
	digits := strconv.FormatInt(value, 10)
	if strings.HasPrefix(digits, "-") {
		return "-" + GroupThousands(digits[1:])
	}
	return GroupThousands(digits)
}
