package services

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// FoldName returns the form of a name that names are compared and sorted
// by (the *_fold columns): NFKC, then lower case.
func FoldName(name string) string {
	return strings.ToLower(norm.NFKC.String(name))
}

// cleanText returns s as NFC without invalid UTF-8, without the control
// characters other than those keep allows and without surrounding white
// space.
func cleanText(s string, keep func(rune) bool) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && (keep == nil || !keep(r)) {
			return -1
		}
		return r
	}, norm.NFC.String(strings.ToValidUTF8(s, "")))
	return strings.TrimSpace(s)
}
