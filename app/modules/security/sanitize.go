package security

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// MaxFileNameBytes is the longest file name, in UTF-8 bytes.
const MaxFileNameBytes = 255

// maxKeptExtensionBytes is the longest extension (after the last dot) that
// the truncation of a long name keeps.
const maxKeptExtensionBytes = 16

// fallbackFileName replaces a name that sanitizes to nothing.
const fallbackFileName = "file"

// removedRunes are the characters that SanitizeFileName drops besides the
// C0 and C1 controls and DEL: the bidirectional controls, the zero width
// space, the line and paragraph separators and the byte order mark. The
// zero width non-joiner and joiner (U+200C, U+200D) are kept.
var removedRunes = map[rune]bool{
	0x061C: true, 0x200E: true, 0x200F: true,
	0x202A: true, 0x202B: true, 0x202C: true, 0x202D: true, 0x202E: true,
	0x2066: true, 0x2067: true, 0x2068: true, 0x2069: true,
	0x200B: true, 0x2028: true, 0x2029: true, 0xFEFF: true,
}

// windowsReservedNames are the device names of Windows, in upper case.
var windowsReservedNames = func() map[string]bool {
	m := map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true}
	for _, d := range []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³"} {
		m["COM"+d], m["LPT"+d] = true, true
	}
	return m
}()

// SanitizeFileName returns name made safe to store and to offer for
// download, in this order: invalid UTF-8 becomes U+FFFD; control,
// bidirectional and invisible separator characters are dropped; "/" and
// "\" become "_"; the result is put in NFC; leading and trailing white
// space and trailing dots are removed; a Windows device name before the
// first dot gets a leading "_"; a name over MaxFileNameBytes is cut at a
// character boundary, keeping an extension of up to 16 bytes; an empty
// result becomes "file".
func SanitizeFileName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r <= 0x1F, r >= 0x7F && r <= 0x9F, removedRunes[r]:
			continue
		case r == '/', r == '\\':
			b.WriteByte('_')
		default:
			// An invalid byte arrives as utf8.RuneError and is written as
			// U+FFFD.
			b.WriteRune(r)
		}
	}
	s := norm.NFC.String(b.String())
	s = strings.TrimLeftFunc(s, isWhiteSpace)
	s = strings.TrimRightFunc(s, func(r rune) bool { return r == '.' || isWhiteSpace(r) })
	base, _, _ := strings.Cut(s, ".")
	if windowsReservedNames[strings.ToUpper(base)] {
		s = "_" + s
	}
	s = truncateName(s)
	if s == "" {
		return fallbackFileName
	}
	return s
}

// isWhiteSpace reports whether r has the Unicode White_Space property.
func isWhiteSpace(r rune) bool {
	return unicode.Is(unicode.White_Space, r)
}

// truncateName cuts s to MaxFileNameBytes at a character boundary. An
// extension (after the last dot) of 1 to maxKeptExtensionBytes bytes is kept
// and the part before it is cut.
func truncateName(s string) string {
	if len(s) <= MaxFileNameBytes {
		return s
	}
	ext := ""
	if i := strings.LastIndexByte(s, '.'); i > 0 && len(s)-i-1 >= 1 && len(s)-i-1 <= maxKeptExtensionBytes {
		ext = s[i:]
		s = s[:i]
	}
	return cutAtRune(s, MaxFileNameBytes-len(ext)) + ext
}

// cutAtRune returns the longest prefix of s of at most n bytes that ends at
// a character boundary.
func cutAtRune(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// ZipEntryName returns the name of a file inside a ZIP archive: the
// sanitized name with the characters that Windows does not accept in names
// (<>:"|?*) replaced by "_".
func ZipEntryName(name string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, SanitizeFileName(name))
}

// ContentDisposition returns the Content-Disposition value of kind
// (attachment or inline) for the file name: filename= with an ASCII
// fallback, where every character other than printable ASCII, '"', '\',
// '%' and ';' becomes "_", and filename*= with the name in UTF-8 encoded as
// RFC 8187 describes.
func ContentDisposition(kind, name string) string {
	var ascii, ext strings.Builder
	for _, r := range name {
		if r < 0x20 || r >= 0x7F || r == '"' || r == '\\' || r == '%' || r == ';' {
			ascii.WriteByte('_')
		} else {
			ascii.WriteRune(r)
		}
	}
	const hexDigits = "0123456789ABCDEF"
	for i := range len(name) {
		c := name[i]
		if isAttrChar(c) {
			ext.WriteByte(c)
			continue
		}
		ext.WriteByte('%')
		ext.WriteByte(hexDigits[c>>4])
		ext.WriteByte(hexDigits[c&0x0F])
	}
	return kind + `; filename="` + ascii.String() + `"; filename*=UTF-8''` + ext.String()
}

// isAttrChar reports whether c is an attr-char of RFC 8187.
func isAttrChar(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	return strings.IndexByte("!#$&+-.^_`|~", c) >= 0
}
