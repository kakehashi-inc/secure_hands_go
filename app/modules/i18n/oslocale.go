package i18n

import "os"

// localeEnvVars are the environment variables that name the OS locale, in
// the order they are read.
var localeEnvVars = []string{"LC_ALL", "LC_MESSAGES", "LANG"}

// DetectOSLanguage returns the language of Languages that the locale of the
// OS selects (see detectLanguage). ok is false when it selects none.
func DetectOSLanguage() (lang string, ok bool) {
	return detectLanguage(os.Getenv, osUILanguages)
}

// detectLanguage returns the language that the OS locale selects. The first
// non-empty value of LC_ALL, LC_MESSAGES and LANG read with getenv decides
// alone (see MatchLocale). When all three are empty, the language tags of
// uiLanguages are matched in order (see MatchTags); a nil uiLanguages reads
// none. ok is false when nothing matches.
func detectLanguage(getenv func(string) string, uiLanguages func() []string) (lang string, ok bool) {
	for _, name := range localeEnvVars {
		if v := getenv(name); v != "" {
			return MatchLocale(v)
		}
	}
	if uiLanguages == nil {
		return "", false
	}
	return MatchTags(uiLanguages())
}
