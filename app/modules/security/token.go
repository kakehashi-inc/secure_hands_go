package security

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"hash/crc32"
	"io"
	"strings"
)

// Link tokens: share, hotlink and request link tokens and the public IDs of
// upload sessions.
const (
	// LinkTokenLength is the length of a link token: 26 characters of
	// linkTokenAlphabet, 130 bits.
	LinkTokenLength = 26
	// linkTokenAlphabet is the lower-case base32 alphabet of RFC 4648.
	linkTokenAlphabet = "abcdefghijklmnopqrstuvwxyz234567"
)

// NewLinkToken returns a random link token: 26 random bytes, each mapped by
// its low 5 bits to a character of linkTokenAlphabet.
func NewLinkToken() (string, error) {
	b := make([]byte, LinkTokenLength)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return linkTokenFrom(b), nil
}

// linkTokenFrom maps each byte of b by its low 5 bits to a character of
// linkTokenAlphabet.
func linkTokenFrom(b []byte) string {
	out := make([]byte, len(b))
	for i, c := range b {
		out[i] = linkTokenAlphabet[c&31]
	}
	return string(out)
}

// ParseLinkToken returns the link token of s with ASCII letters in lower
// case; ok is false when it is not 26 characters of [a-z2-7].
func ParseLinkToken(s string) (token string, ok bool) {
	if len(s) != LinkTokenLength {
		return "", false
	}
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
			b[i] = c
		}
		if (c < 'a' || c > 'z') && (c < '2' || c > '7') {
			return "", false
		}
	}
	return string(b), true
}

// Prefixed tokens: a prefix and 32 random bytes in base64url without
// padding (43 characters). The database keeps only TokenHash of the whole
// token.
const (
	// SessionTokenPrefix starts session tokens (the session cookie).
	SessionTokenPrefix = "shs_"
	// UploadTokenPrefix starts the write tokens of upload sessions.
	UploadTokenPrefix = "shw_"
	// UploaderTokenPrefix starts the tokens that identify who uploaded
	// through a file request link.
	UploaderTokenPrefix = "shu_"
	// PasswordResetTokenPrefix starts password reset tokens.
	PasswordResetTokenPrefix = "shp_"

	prefixedTokenRandomBytes = 32
	// PrefixedTokenLength is the length of a prefixed token: 4 characters of
	// prefix and 43 of base64url.
	PrefixedTokenLength = 4 + 43
)

// NewPrefixedToken returns a random token with prefix and its TokenHash.
func NewPrefixedToken(prefix string) (token, hash string, err error) {
	b := make([]byte, prefixedTokenRandomBytes)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	token = prefixedTokenFrom(prefix, b)
	return token, TokenHash(token), nil
}

// prefixedTokenFrom returns prefix followed by b in base64url without
// padding.
func prefixedTokenFrom(prefix string, b []byte) string {
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

// ValidPrefixedToken reports whether s is a token with prefix: the prefix
// and the canonical base64url form, without padding, of 32 bytes. A token
// that fails this check is rejected without computing its hash.
func ValidPrefixedToken(prefix, s string) bool {
	rest, ok := strings.CutPrefix(s, prefix)
	if !ok || len(s) != PrefixedTokenLength {
		return false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(rest)
	return err == nil && len(b) == prefixedTokenRandomBytes
}

// TokenHash returns the SHA-256 of token in lower-case hexadecimal (64
// characters), the form the database keeps.
func TokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// API keys: "shk_", 40 random characters of base62 and a checksum of 6.
const (
	// APIKeyPrefix starts every API key.
	APIKeyPrefix = "shk_"
	// APIKeyLength is the length of an API key (50).
	APIKeyLength = len(APIKeyPrefix) + apiKeyRandomChars + apiKeyChecksumChars
	// APIKeyShownLength is the length of the part of a key that is shown
	// after its creation: the prefix and the first 8 random characters.
	APIKeyShownLength = len(APIKeyPrefix) + 8
	// APIKeyPattern is the pattern of API keys for secret scanners.
	APIKeyPattern = `shk_[0-9A-Za-z]{46}`

	apiKeyRandomChars   = 40
	apiKeyChecksumChars = 6
	base62Alphabet      = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

// NewAPIKey returns a random API key.
func NewAPIKey() (string, error) {
	return apiKeyFrom(rand.Reader)
}

// apiKeyFrom builds an API key from the bytes of r: 40 characters of
// base62Alphabet chosen by rejection sampling (bytes of 248 or more are
// skipped; the others select the character at their value modulo 62) and
// the checksum of those 40 characters.
func apiKeyFrom(r io.Reader) (string, error) {
	random, err := randomString(r, base62Alphabet, apiKeyRandomChars)
	if err != nil {
		return "", err
	}
	return APIKeyPrefix + random + apiKeyChecksum(random), nil
}

// apiKeyChecksum returns the CRC-32 (IEEE) of the ASCII characters of
// random as 6 digits of base62Alphabet, most significant first, padded with
// "0" on the left.
func apiKeyChecksum(random string) string {
	v := crc32.ChecksumIEEE([]byte(random))
	out := make([]byte, apiKeyChecksumChars)
	for i := apiKeyChecksumChars - 1; i >= 0; i-- {
		out[i] = base62Alphabet[v%62]
		v /= 62
	}
	return string(out)
}

// ValidAPIKey reports whether s has the form of an API key, "shk_" and 46
// characters of base62, and a matching checksum. Only a key that passes is
// looked up.
func ValidAPIKey(s string) bool {
	rest, ok := strings.CutPrefix(s, APIKeyPrefix)
	if !ok || len(s) != APIKeyLength {
		return false
	}
	for i := 0; i < len(rest); i++ {
		if strings.IndexByte(base62Alphabet, rest[i]) < 0 {
			return false
		}
	}
	return apiKeyChecksum(rest[:apiKeyRandomChars]) == rest[apiKeyRandomChars:]
}

// ShownAPIKey returns the part of a valid API key that may be shown after
// its creation (its first APIKeyShownLength characters).
func ShownAPIKey(key string) string {
	if len(key) < APIKeyShownLength {
		return key
	}
	return key[:APIKeyShownLength]
}

// randomString returns n characters of alphabet chosen from the bytes of r
// by rejection sampling: a byte at or above the largest multiple of the
// alphabet size that fits in a byte is skipped, and the others select the
// character at their value modulo the size. The bytes are consumed in order
// and none is read after the last character is chosen.
func randomString(r io.Reader, alphabet string, n int) (string, error) {
	size := len(alphabet)
	limit := 256 - 256%size
	out := make([]byte, 0, n)
	buf := make([]byte, n)
	for len(out) < n {
		chunk := buf[:n-len(out)]
		if _, err := io.ReadFull(r, chunk); err != nil {
			return "", err
		}
		for _, b := range chunk {
			if int(b) < limit {
				out = append(out, alphabet[int(b)%size])
			}
		}
	}
	return string(out), nil
}
