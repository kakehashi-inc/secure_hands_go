//go:build windows

package i18n

import "golang.org/x/sys/windows"

// osUILanguages returns the preferred user interface languages of the user
// as language tags (GetUserPreferredUILanguages with MUI_LANGUAGE_NAME), or
// nil when they cannot be read.
func osUILanguages() []string {
	langs, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil {
		return nil
	}
	return langs
}
