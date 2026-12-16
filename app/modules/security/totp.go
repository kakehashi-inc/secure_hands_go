package security

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Time-based one-time passwords (RFC 6238 with HMAC-SHA1 and T0 = 0).
const (
	// TOTPDigits is the number of digits of a code.
	TOTPDigits = 6
	// TOTPPeriod is the length of one time step.
	TOTPPeriod = 30 * time.Second
	// TOTPSkew is how many steps before and after the current one a code
	// may come from.
	TOTPSkew = 1
	// TOTPSecretBytes is the size of a secret: 160 bits, the size of the
	// HMAC-SHA1 output.
	TOTPSecretBytes = 20
	// maxCodeInput caps the characters of an entered code or recovery
	// code before it is normalized.
	maxCodeInput = 64
)

// totpBase32 is the text form of secrets: RFC 4648 base32 in upper case
// without padding (32 characters for TOTPSecretBytes).
var totpBase32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret returns a random secret of TOTPSecretBytes.
func NewTOTPSecret() ([]byte, error) {
	b := make([]byte, TOTPSecretBytes)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

// TOTPSecretText returns the base32 text of secret that authenticator apps
// accept.
func TOTPSecretText(secret []byte) string {
	return totpBase32.EncodeToString(secret)
}

// TOTPStep returns the number of the time step of t.
func TOTPStep(t time.Time) int64 {
	return t.Unix() / int64(TOTPPeriod/time.Second)
}

// TOTPCode returns the code of secret for the time step step.
func TOTPCode(secret []byte, step int64) string {
	return hotp(secret, uint64(step), TOTPDigits)
}

// hotp returns the one-time password of secret for counter with digits
// digits (RFC 4226: HMAC-SHA1 of the counter in 8 big-endian bytes, dynamic
// truncation to 31 bits, the remainder modulo 10^digits with leading
// zeros).
func hotp(secret []byte, counter uint64, digits int) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	m := hmac.New(sha1.New, secret)
	m.Write(msg[:])
	sum := m.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	mod := uint32(1)
	for range digits {
		mod *= 10
	}
	text := strconv.FormatUint(uint64(value%mod), 10)
	return strings.Repeat("0", digits-len(text)) + text
}

// NormalizeTOTPCode returns an entered code after NFKC normalization
// without white space, and whether it is TOTPDigits ASCII digits.
func NormalizeTOTPCode(input string) (string, bool) {
	code := stripCodeInput(input, false)
	if len(code) != TOTPDigits {
		return "", false
	}
	for i := 0; i < len(code); i++ {
		if code[i] < '0' || code[i] > '9' {
			return "", false
		}
	}
	return code, true
}

// MatchTOTP reports whether code (the form NormalizeTOTPCode returns) is the
// code of secret for a time step from TOTPSkew before to TOTPSkew after the
// step of now, and returns that step. Every step is compared in constant
// time; the earliest matching step is returned.
func MatchTOTP(secret []byte, code string, now time.Time) (int64, bool) {
	current := TOTPStep(now)
	var matched int64
	found := false
	for step := current + TOTPSkew; step >= current-TOTPSkew; step-- {
		if subtle.ConstantTimeCompare([]byte(TOTPCode(secret, step)), []byte(code)) == 1 {
			matched, found = step, true
		}
	}
	return matched, found
}

// OTPAuthURI returns the key URI of a secret for authenticator apps:
// otpauth://totp/<issuer>:<account>?secret=<secretText>&issuer=<issuer>
// with the algorithm, digits and period of the codes. The label parts and
// the issuer value are percent-encoded like encodeURIComponent of
// JavaScript.
func OTPAuthURI(issuer, account, secretText string) string {
	return "otpauth://totp/" + encodeURIComponent(issuer) + ":" + encodeURIComponent(account) +
		"?secret=" + secretText + "&issuer=" + encodeURIComponent(issuer) +
		"&algorithm=SHA1&digits=" + strconv.Itoa(TOTPDigits) +
		"&period=" + strconv.Itoa(int(TOTPPeriod/time.Second))
}

// encodeURIComponent percent-encodes every byte of the UTF-8 of s except
// the ASCII letters and digits and - _ . ! ~ * ' ( ), with upper-case hex
// digits.
func encodeURIComponent(s string) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9',
			strings.IndexByte("-_.!~*'()", c) >= 0:
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0x0f])
		}
	}
	return b.String()
}

// Recovery codes of two-factor authentication: link tokens (26 characters
// of [a-z2-7], 130 bits) shown in groups of five with a last group of six.
const (
	// RecoveryCodeLength is the number of characters of a recovery code.
	RecoveryCodeLength = LinkTokenLength
	// recoveryCodeGroup is the size of the groups of the shown form.
	recoveryCodeGroup = 5
)

// NewRecoveryCode returns a random recovery code in its normalized form.
func NewRecoveryCode() (string, error) {
	return NewLinkToken()
}

// FormatRecoveryCode returns the shown form of a normalized recovery code:
// xxxxx-xxxxx-xxxxx-xxxxx-xxxxxx.
func FormatRecoveryCode(code string) string {
	var b strings.Builder
	for i := 0; i < len(code); i += recoveryCodeGroup {
		end := i + recoveryCodeGroup
		if len(code)-end < recoveryCodeGroup {
			end = len(code)
		}
		if i > 0 {
			b.WriteByte('-')
		}
		b.WriteString(code[i:end])
		if end == len(code) {
			break
		}
	}
	return b.String()
}

// NormalizeRecoveryCode returns an entered recovery code after NFKC
// normalization in lower case without white space and hyphens, and
// whether it is RecoveryCodeLength characters of [a-z2-7].
func NormalizeRecoveryCode(input string) (string, bool) {
	return ParseLinkToken(stripCodeInput(input, true))
}

// RecoveryCodeHash returns the stored form of a normalized recovery code:
// its SHA-256 in lower-case hex.
func RecoveryCodeHash(code string) string {
	return TokenHash(code)
}

// stripCodeInput returns input after NFKC normalization without white
// space and, when hyphens is set, without hyphens; "" for input longer than
// maxCodeInput characters.
func stripCodeInput(input string, hyphens bool) string {
	if utf8.RuneCountInString(input) > maxCodeInput {
		return ""
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || (hyphens && r == '-') {
			return -1
		}
		return r
	}, norm.NFKC.String(input))
}
