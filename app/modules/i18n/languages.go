package i18n

import "slices"

// Languages are the codes of the languages of the web interface, in the
// order of the language choices.
var Languages = []string{
	"ja", "en", "zh-Hans", "zh-Hant", "ko", "vi", "fil", "ne", "id", "my",
	"pt-BR", "es", "th", "de", "fr",
}

// IsLanguage reports whether code is exactly one of Languages.
func IsLanguage(code string) bool {
	return slices.Contains(Languages, code)
}

// reviewedLanguages are the languages whose texts were written and reviewed
// by people; the texts of the others are machine translations.
var reviewedLanguages = []string{"ja", "en"}

// MachineTranslated reports whether the texts of the language code are a
// machine translation: every language of Languages except ja and en.
func MachineTranslated(code string) bool {
	return IsLanguage(code) && !slices.Contains(reviewedLanguages, code)
}
