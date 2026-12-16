package encryption

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strconv"
	"strings"
)

// Layout of an encrypted value (columns, settings and data keys alike, all
// AES-256-GCM): generation (u32, big-endian) || nonce (12 random bytes) ||
// ciphertext and tag (16 bytes).
const (
	// GenerationSize is the size of the generation number at the start of
	// an encrypted value.
	GenerationSize = 4
	// NonceSize is the size of the AES-GCM nonce.
	NonceSize = 12
	// TagSize is the size of the AES-GCM authentication tag.
	TagSize = 16
	// SealedOverhead is how many bytes an encrypted value adds to its
	// plaintext.
	SealedOverhead = GenerationSize + NonceSize + TagSize
	// TextPrefix starts the text form of an encrypted value (settings), which
	// continues with the value in base64url without padding.
	TextPrefix = "enc:v1:"
)

// The key canary is the constant CanaryPlaintext encrypted with the current
// generation for PurposeKEK and the AAD canaryAAD, kept in
// system_state.key_canary.
const (
	CanaryPlaintext = "secure_hands"
	canaryAAD       = "system_state/key_canary/1"
)

var (
	// ErrMalformed reports an encrypted value that is too short or not in
	// the text form.
	ErrMalformed = errors.New("malformed encrypted value")
	// ErrDecrypt reports an encrypted value whose authentication failed: a
	// wrong key, a wrong AAD or altered bytes.
	ErrDecrypt = errors.New("encrypted value cannot be decrypted")
)

// ColumnAAD returns the AAD of an encrypted column: "<table>/<column>/<id>".
func ColumnAAD(table, column string, id int64) []byte {
	return []byte(table + "/" + column + "/" + strconv.FormatInt(id, 10))
}

// SettingAAD returns the AAD of an encrypted setting value:
// "settings/value/<key>".
func SettingAAD(key string) []byte {
	return []byte("settings/value/" + key)
}

// Seal encrypts plaintext with the key for purpose of the current generation,
// a random nonce and aad, and returns the encrypted value.
func (k *Keyring) Seal(purpose string, aad, plaintext []byte) ([]byte, error) {
	nonce := make([]byte, NonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return k.sealWithNonce(k.Current(), purpose, nonce, aad, plaintext)
}

// sealWithNonce encrypts plaintext with the key for purpose of generation
// num and the given nonce.
func (k *Keyring) sealWithNonce(num uint32, purpose string, nonce, aad, plaintext []byte) ([]byte, error) {
	key, err := k.purposeKey(num, purpose)
	if err != nil {
		return nil, err
	}
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, GenerationSize, SealedOverhead+len(plaintext))
	binary.BigEndian.PutUint32(out, num)
	out = append(out, nonce...)
	return aead.Seal(out, nonce, plaintext, aad), nil
}

// Open decrypts the encrypted value sealed for purpose and aad with the
// generation recorded in it. A generation that k does not hold is an
// *UnknownGenerationError, a value that is too short ErrMalformed, and a
// failed authentication ErrDecrypt.
func (k *Keyring) Open(purpose string, aad, sealed []byte) ([]byte, error) {
	num, err := SealedGeneration(sealed)
	if err != nil {
		return nil, err
	}
	if len(sealed) < SealedOverhead {
		return nil, ErrMalformed
	}
	key, err := k.purposeKey(num, purpose)
	if err != nil {
		return nil, err
	}
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := sealed[GenerationSize : GenerationSize+NonceSize]
	plaintext, err := aead.Open(nil, nonce, sealed[GenerationSize+NonceSize:], aad)
	if err != nil {
		return nil, ErrDecrypt
	}
	return plaintext, nil
}

// Reseal returns the encrypted value sealed for purpose and aad again with
// the current generation, and whether it changed: a value already of the
// current generation is returned as it is.
func (k *Keyring) Reseal(purpose string, aad, sealed []byte) ([]byte, bool, error) {
	num, err := SealedGeneration(sealed)
	if err != nil {
		return nil, false, err
	}
	if num == k.Current() {
		return sealed, false, nil
	}
	plaintext, err := k.Open(purpose, aad, sealed)
	if err != nil {
		return nil, false, err
	}
	out, err := k.Seal(purpose, aad, plaintext)
	return out, err == nil, err
}

// SealedGeneration returns the generation recorded in an encrypted value.
func SealedGeneration(sealed []byte) (uint32, error) {
	if len(sealed) < GenerationSize {
		return 0, ErrMalformed
	}
	return binary.BigEndian.Uint32(sealed), nil
}

// SealText is Seal returning the text form: TextPrefix followed by the
// encrypted value in base64url without padding.
func (k *Keyring) SealText(purpose string, aad, plaintext []byte) (string, error) {
	sealed, err := k.Seal(purpose, aad, plaintext)
	if err != nil {
		return "", err
	}
	return EncodeText(sealed), nil
}

// OpenText is Open for the text form.
func (k *Keyring) OpenText(purpose string, aad []byte, text string) ([]byte, error) {
	sealed, err := DecodeText(text)
	if err != nil {
		return nil, err
	}
	return k.Open(purpose, aad, sealed)
}

// EncodeText returns the text form of an encrypted value.
func EncodeText(sealed []byte) string {
	return TextPrefix + base64.RawURLEncoding.EncodeToString(sealed)
}

// DecodeText returns the encrypted value of a text form. A text without
// TextPrefix, with characters outside base64url without padding (line breaks
// included), or shorter than SealedOverhead bytes is ErrMalformed.
func DecodeText(text string) ([]byte, error) {
	rest, ok := strings.CutPrefix(text, TextPrefix)
	if !ok || strings.ContainsAny(rest, "\r\n") {
		return nil, ErrMalformed
	}
	sealed, err := base64.RawURLEncoding.Strict().DecodeString(rest)
	if err != nil || len(sealed) < SealedOverhead {
		return nil, ErrMalformed
	}
	return sealed, nil
}

// SealSetting encrypts the value of the secret setting key in the text form,
// for PurposeSettings and the AAD SettingAAD(key).
func (k *Keyring) SealSetting(key string, plaintext []byte) (string, error) {
	return k.SealText(PurposeSettings, SettingAAD(key), plaintext)
}

// OpenSetting decrypts the text form of the secret setting key.
func (k *Keyring) OpenSetting(key, text string) ([]byte, error) {
	return k.OpenText(PurposeSettings, SettingAAD(key), text)
}

// NewCanary returns a new key canary for system_state.key_canary.
func (k *Keyring) NewCanary() ([]byte, error) {
	return k.Seal(PurposeKEK, []byte(canaryAAD), []byte(CanaryPlaintext))
}

// canaryMatches reports whether canary decrypts to CanaryPlaintext with k.
func (k *Keyring) canaryMatches(canary []byte) bool {
	plaintext, err := k.Open(PurposeKEK, []byte(canaryAAD), canary)
	return err == nil && string(plaintext) == CanaryPlaintext
}

// newGCM returns AES-256-GCM with the standard nonce and tag sizes for key.
func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
