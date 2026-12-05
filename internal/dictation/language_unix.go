//go:build !windows

package dictation

import "os"

var localeEnv = os.Getenv

var osPreferredLanguage = func() string { return "" }

func SystemLanguage() string {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES"} {
		if lang := LanguageFromLocale(localeEnv(key)); lang != "" {
			return lang
		}
	}
	if lang := LanguageFromLocale(osPreferredLanguage()); lang != "" {
		return lang
	}
	return LanguageFromLocale(localeEnv("LANG"))
}
