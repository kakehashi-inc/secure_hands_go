package security

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// Fingerprints of the public keys of end-to-end encryption.
const (
	// fingerprintDigits is how many hexadecimal digits of the SHA-256 a
	// fingerprint shows.
	fingerprintDigits = 20
	// fingerprintGroup is how many digits each space-separated group of a
	// fingerprint has.
	fingerprintGroup = 4
)

// KeyFingerprint returns the fingerprint of a raw public key: the first 20
// lower-case hexadecimal digits of its SHA-256, in groups of 4 separated by
// single spaces ("1a2b 3c4d 5e6f 7a8b 9c0d").
func KeyFingerprint(publicKey []byte) string {
	sum := sha256.Sum256(publicKey)
	digits := hex.EncodeToString(sum[:])[:fingerprintDigits]
	var b strings.Builder
	for i := 0; i < len(digits); i += fingerprintGroup {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(digits[i : i+fingerprintGroup])
	}
	return b.String()
}
