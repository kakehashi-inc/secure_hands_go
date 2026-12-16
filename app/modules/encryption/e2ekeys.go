package encryption

import (
	"bytes"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Parameters of the user key (UMK) of end-to-end encryption.
const (
	// E2EUMKSize is the size of a UMK.
	E2EUMKSize = 32
	// E2EPassphraseIterations is the PBKDF2-HMAC-SHA256 iteration count of
	// a passphrase; it is the only count that passphrase_kdf may hold.
	E2EPassphraseIterations = 600000
	// E2EPassphraseMin and E2EPassphraseMax limit a passphrase, in code
	// points after NFKC.
	E2EPassphraseMin = 12
	E2EPassphraseMax = 256
	// E2ERecoveryEntropySize is the random part of a recovery key.
	E2ERecoveryEntropySize = 16
	// RecoveryKeyPrefix starts a recovery key.
	RecoveryKeyPrefix = "shr_"

	e2ePassphraseAlg      = "pbkdf2-hmac-sha256"
	e2eRecoveryCheckSize  = 4
	e2eRecoveryBodyLength = 32
	e2eRecoveryGroup      = 4
)

// recoveryEncoding is RFC 4648 base32 in lower case without padding.
var recoveryEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// E2EKeyPair is a P-256 key pair of end-to-end encryption: of a user, of a
// file request link or of a generation of a group key.
type E2EKeyPair struct {
	private *ecdh.PrivateKey
}

// NewE2EKeyPair returns a new random key pair.
func NewE2EKeyPair() (*E2EKeyPair, error) {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return &E2EKeyPair{private: k}, nil
}

// E2EKeyPairOf returns the key pair of the private scalar and the public
// key it must belong to. A public key that is not an uncompressed P-256
// point is ErrE2EInvalidPublicKey; a scalar outside 1 to n-1 or of another
// public key is ErrE2EKeyMismatch.
func E2EKeyPairOf(scalar, publicKey []byte) (*E2EKeyPair, error) {
	if _, err := ParseE2EPublicKey(publicKey); err != nil {
		return nil, err
	}
	k, err := ecdh.P256().NewPrivateKey(scalar)
	if err != nil {
		return nil, ErrE2EKeyMismatch
	}
	if subtle.ConstantTimeCompare(k.PublicKey().Bytes(), publicKey) != 1 {
		return nil, ErrE2EKeyMismatch
	}
	return &E2EKeyPair{private: k}, nil
}

// PublicKey returns the uncompressed public key (65 bytes).
func (k *E2EKeyPair) PublicKey() []byte {
	return k.private.PublicKey().Bytes()
}

// PrivateScalar returns the private scalar (32 bytes).
func (k *E2EKeyPair) PrivateScalar() []byte {
	return k.private.Bytes()
}

// Open returns the 32-byte secret of a 126-byte envelope of purpose sealed
// for the public key of k. A wrong size or version is
// ErrE2EUnsupportedFormat; anything that does not open (an ephemeral key
// that is not a point, another key, another purpose, a changed byte) is
// ErrE2EOpenFailed.
func (k *E2EKeyPair) Open(purpose E2EPurpose, envelope []byte) ([]byte, error) {
	if len(envelope) != E2EECDHWrapSize || envelope[0] != E2EVersion {
		return nil, ErrE2EUnsupportedFormat
	}
	ephemeralPub := envelope[1 : 1+E2EPublicKeySize]
	nonce := envelope[1+E2EPublicKeySize : 1+E2EPublicKeySize+NonceSize]
	pub, err := ParseE2EPublicKey(ephemeralPub)
	if err != nil {
		return nil, ErrE2EOpenFailed
	}
	shared, err := k.private.ECDH(pub)
	if err != nil {
		return nil, ErrE2EOpenFailed
	}
	key, err := e2eECDHKey(purpose, shared, ephemeralPub, k.PublicKey())
	if err != nil {
		return nil, err
	}
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	secret, err := aead.Open(nil, nonce, envelope[1+E2EPublicKeySize+NonceSize:], []byte(purpose.label()))
	if err != nil {
		return nil, ErrE2EOpenFailed
	}
	return secret, nil
}

// OpenKeyPair opens a 126-byte envelope of purpose that holds a private
// scalar and returns the key pair of that scalar, which must belong to
// publicKey (E2EKeyPairOf).
func (k *E2EKeyPair) OpenKeyPair(purpose E2EPurpose, envelope, publicKey []byte) (*E2EKeyPair, error) {
	scalar, err := k.Open(purpose, envelope)
	if err != nil {
		return nil, err
	}
	return E2EKeyPairOf(scalar, publicKey)
}

// SealFor returns the 126-byte envelope of purpose of the private scalar of
// k for the public key recipient.
func (k *E2EKeyPair) SealFor(purpose E2EPurpose, recipient []byte) ([]byte, error) {
	return SealE2EForPublicKey(purpose, recipient, k.PrivateScalar())
}

// --- user keys

// E2EUserKeyRecord is the stored form of a user key, the values a client
// writes to user_e2e_keys: the passphrase parameters (JSON), the UMK
// wrapped with the passphrase and with the recovery key, the ECDH private
// scalar wrapped with the UMK, and the ECDH public key.
type E2EUserKeyRecord struct {
	PassphraseKDF      string
	UMKByPassphrase    []byte
	UMKByRecovery      []byte
	ECDHPrivateWrapped []byte
	ECDHPublicKey      []byte
}

// E2EUserKey is an unlocked user key: the UMK and the ECDH key pair.
type E2EUserKey struct {
	UMK     []byte
	KeyPair *E2EKeyPair
}

// e2ePassphraseKDF is the JSON of passphrase_kdf.
type e2ePassphraseKDF struct {
	Alg        string `json:"alg"`
	Iterations int    `json:"iterations"`
	Salt       string `json:"salt"`
}

// NormalizeE2EPassphrase returns passphrase in NFKC, which must be valid
// UTF-8 of 12 to 256 code points (ErrE2EInvalidPassphrase).
func NormalizeE2EPassphrase(passphrase string) (string, error) {
	if !utf8.ValidString(passphrase) {
		return "", ErrE2EInvalidPassphrase
	}
	s := norm.NFKC.String(passphrase)
	if n := utf8.RuneCountInString(s); n < E2EPassphraseMin || n > E2EPassphraseMax {
		return "", ErrE2EInvalidPassphrase
	}
	return s, nil
}

// marshalPassphraseKDF returns the passphrase_kdf JSON of salt:
// {"alg":"pbkdf2-hmac-sha256","iterations":600000,"salt":"<base64url>"}.
func marshalPassphraseKDF(salt []byte) string {
	b, _ := json.Marshal(e2ePassphraseKDF{
		Alg:        e2ePassphraseAlg,
		Iterations: E2EPassphraseIterations,
		Salt:       base64.RawURLEncoding.EncodeToString(salt),
	})
	return string(b)
}

// CheckPassphraseKDF reports whether s is a passphrase_kdf JSON of the
// accepted form (ErrE2EUnsupportedFormat otherwise).
func CheckPassphraseKDF(s string) error {
	_, err := parsePassphraseKDF(s)
	return err
}

// parsePassphraseKDF returns the salt of a passphrase_kdf JSON, which must
// hold exactly alg pbkdf2-hmac-sha256, iterations 600,000 and a 16-byte
// salt (ErrE2EUnsupportedFormat).
func parsePassphraseKDF(s string) ([]byte, error) {
	var obj map[string]any
	if err := json.Unmarshal([]byte(s), &obj); err != nil || len(obj) != 3 {
		return nil, ErrE2EUnsupportedFormat
	}
	alg, okAlg := obj["alg"].(string)
	iterations, okIter := obj["iterations"].(float64)
	salt64, okSalt := obj["salt"].(string)
	if !okAlg || !okIter || !okSalt || alg != e2ePassphraseAlg || iterations != E2EPassphraseIterations {
		return nil, ErrE2EUnsupportedFormat
	}
	salt, err := base64.RawURLEncoding.Strict().DecodeString(salt64)
	if err != nil || len(salt) != e2eSaltSize {
		return nil, ErrE2EUnsupportedFormat
	}
	return salt, nil
}

// e2ePassphraseKey returns PBKDF2-HMAC-SHA256(passphrase in NFKC, salt,
// 600,000, 32).
func e2ePassphraseKey(passphrase string, salt []byte) ([]byte, error) {
	normalized, err := NormalizeE2EPassphrase(passphrase)
	if err != nil {
		return nil, err
	}
	return pbkdf2.Key(sha256.New, normalized, salt, E2EPassphraseIterations, KeySize)
}

// e2eRecoveryKey returns the key of the random part of a recovery key:
// HKDF-SHA256(entropy, no salt, "secure_hands/e2e/v1/umk-recovery", 32).
func e2eRecoveryKey(entropy []byte) ([]byte, error) {
	return hkdf.Key(sha256.New, entropy, nil, e2eLabelPrefix+string(E2EWrapUMKRecovery), KeySize)
}

// FormatRecoveryKey returns the recovery key of the 16 random bytes:
// "shr_" and the lower-case base32 of the bytes followed by the first 4
// bytes of their SHA-256 (32 characters).
func FormatRecoveryKey(entropy []byte) string {
	sum := sha256.Sum256(entropy)
	raw := append(bytes.Clone(entropy), sum[:e2eRecoveryCheckSize]...)
	return RecoveryKeyPrefix + recoveryEncoding.EncodeToString(raw)
}

// DisplayRecoveryKey returns the recovery key in groups of 4 characters
// joined with hyphens ("shr_xxxx-xxxx-...").
func DisplayRecoveryKey(key string) string {
	body := strings.TrimPrefix(key, RecoveryKeyPrefix)
	var b strings.Builder
	b.WriteString(RecoveryKeyPrefix)
	for i := 0; i < len(body); i += e2eRecoveryGroup {
		if i > 0 {
			b.WriteByte('-')
		}
		b.WriteString(body[i:min(i+e2eRecoveryGroup, len(body))])
	}
	return b.String()
}

// ParseRecoveryKey returns the 16 random bytes of a recovery key as a person
// types it: NFKC, without ASCII white space and hyphens, in any case, with
// or without the leading "shr_". The rest must be 32 base32 characters
// whose last 4 bytes are the check bytes; anything else is
// ErrE2EInvalidRecoveryKey.
func ParseRecoveryKey(input string) ([]byte, error) {
	if !utf8.ValidString(input) {
		return nil, ErrE2EInvalidRecoveryKey
	}
	s := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\n', '\r', '\f', '\v', '-':
			return -1
		}
		return r
	}, norm.NFKC.String(input))
	s = strings.TrimPrefix(strings.ToLower(s), RecoveryKeyPrefix)
	if len(s) != e2eRecoveryBodyLength {
		return nil, ErrE2EInvalidRecoveryKey
	}
	raw, err := recoveryEncoding.DecodeString(s)
	if err != nil || len(raw) != E2ERecoveryEntropySize+e2eRecoveryCheckSize {
		return nil, ErrE2EInvalidRecoveryKey
	}
	sum := sha256.Sum256(raw[:E2ERecoveryEntropySize])
	if subtle.ConstantTimeCompare(sum[:e2eRecoveryCheckSize], raw[E2ERecoveryEntropySize:]) != 1 {
		return nil, ErrE2EInvalidRecoveryKey
	}
	return raw[:E2ERecoveryEntropySize], nil
}

// NewE2EUserKey returns a new user key for passphrase: a random UMK and
// ECDH key pair, the stored form wrapped with the passphrase and a new
// recovery key, and that recovery key.
func NewE2EUserKey(passphrase string) (*E2EUserKey, *E2EUserKeyRecord, string, error) {
	if _, err := NormalizeE2EPassphrase(passphrase); err != nil {
		return nil, nil, "", err
	}
	umk, err := e2eRandom(E2EUMKSize)
	if err != nil {
		return nil, nil, "", err
	}
	pair, err := NewE2EKeyPair()
	if err != nil {
		return nil, nil, "", err
	}
	u := &E2EUserKey{UMK: umk, KeyPair: pair}
	rec := &E2EUserKeyRecord{ECDHPublicKey: pair.PublicKey()}
	if rec.PassphraseKDF, rec.UMKByPassphrase, err = u.WrapPassphrase(passphrase); err != nil {
		return nil, nil, "", err
	}
	recovery, byRecovery, err := u.NewRecoveryKey()
	if err != nil {
		return nil, nil, "", err
	}
	rec.UMKByRecovery = byRecovery
	key, err := e2eUMKKey(umk, E2EWrapECDHPrivate)
	if err != nil {
		return nil, nil, "", err
	}
	if rec.ECDHPrivateWrapped, err = newE2EWrap(key, E2EWrapECDHPrivate, pair.PrivateScalar()); err != nil {
		return nil, nil, "", err
	}
	return u, rec, recovery, nil
}

// WrapPassphrase returns a new passphrase_kdf (with a new salt) and the UMK
// wrapped with passphrase under it (umk_by_passphrase).
func (u *E2EUserKey) WrapPassphrase(passphrase string) (string, []byte, error) {
	salt, err := e2eRandom(e2eSaltSize)
	if err != nil {
		return "", nil, err
	}
	key, err := e2ePassphraseKey(passphrase, salt)
	if err != nil {
		return "", nil, err
	}
	wrapped, err := newE2EWrap(key, E2EWrapUMKPassphrase, u.UMK)
	if err != nil {
		return "", nil, err
	}
	return marshalPassphraseKDF(salt), wrapped, nil
}

// NewRecoveryKey returns a new recovery key and the UMK wrapped with it
// (umk_by_recovery).
func (u *E2EUserKey) NewRecoveryKey() (string, []byte, error) {
	entropy, err := e2eRandom(E2ERecoveryEntropySize)
	if err != nil {
		return "", nil, err
	}
	key, err := e2eRecoveryKey(entropy)
	if err != nil {
		return "", nil, err
	}
	wrapped, err := newE2EWrap(key, E2EWrapUMKRecovery, u.UMK)
	if err != nil {
		return "", nil, err
	}
	return FormatRecoveryKey(entropy), wrapped, nil
}

// WrapFileKey returns the owner envelope of fileKey for this user.
func (u *E2EUserKey) WrapFileKey(fileKey []byte) ([]byte, error) {
	return WrapE2EFileKey(u.UMK, fileKey)
}

// UnwrapFileKey returns the file key of an owner envelope of this user.
func (u *E2EUserKey) UnwrapFileKey(envelope []byte) ([]byte, error) {
	return UnwrapE2EFileKey(u.UMK, envelope)
}

// unlockE2EUserKey returns the user key of rec whose UMK is umk: the ECDH
// private scalar opened with the UMK, which must belong to the stored
// public key (ErrE2EKeyMismatch).
func unlockE2EUserKey(rec *E2EUserKeyRecord, umk []byte) (*E2EUserKey, error) {
	key, err := e2eUMKKey(umk, E2EWrapECDHPrivate)
	if err != nil {
		return nil, err
	}
	scalar, err := openE2EWrap(key, E2EWrapECDHPrivate, rec.ECDHPrivateWrapped)
	if err != nil {
		return nil, err
	}
	pair, err := E2EKeyPairOf(scalar, rec.ECDHPublicKey)
	if err != nil {
		return nil, err
	}
	return &E2EUserKey{UMK: umk, KeyPair: pair}, nil
}

// UnlockE2EWithPassphrase returns the user key of rec unlocked with
// passphrase. A passphrase that is not 12 to 256 code points is
// ErrE2EInvalidPassphrase, unknown passphrase_kdf parameters are
// ErrE2EUnsupportedFormat, and a passphrase that does not open the UMK is
// ErrE2EOpenFailed.
func UnlockE2EWithPassphrase(rec *E2EUserKeyRecord, passphrase string) (*E2EUserKey, error) {
	if _, err := NormalizeE2EPassphrase(passphrase); err != nil {
		return nil, err
	}
	salt, err := parsePassphraseKDF(rec.PassphraseKDF)
	if err != nil {
		return nil, err
	}
	key, err := e2ePassphraseKey(passphrase, salt)
	if err != nil {
		return nil, err
	}
	umk, err := openE2EWrap(key, E2EWrapUMKPassphrase, rec.UMKByPassphrase)
	if err != nil {
		return nil, err
	}
	return unlockE2EUserKey(rec, umk)
}

// UnlockE2EWithRecoveryKey returns the user key of rec unlocked with a
// recovery key as typed. A key whose form or check bytes are wrong is
// ErrE2EInvalidRecoveryKey; a valid key that does not open the UMK is
// ErrE2EOpenFailed.
func UnlockE2EWithRecoveryKey(rec *E2EUserKeyRecord, recoveryKey string) (*E2EUserKey, error) {
	entropy, err := ParseRecoveryKey(recoveryKey)
	if err != nil {
		return nil, err
	}
	key, err := e2eRecoveryKey(entropy)
	if err != nil {
		return nil, err
	}
	umk, err := openE2EWrap(key, E2EWrapUMKRecovery, rec.UMKByRecovery)
	if err != nil {
		return nil, err
	}
	return unlockE2EUserKey(rec, umk)
}

// --- group keys

// E2EGroupGeneration is a generation of a group key as the server lists it:
// its ID, its public key, and the previous generation (PrevID, 0 for none)
// with its private scalar wrapped for this generation.
type E2EGroupGeneration struct {
	ID                 int64
	PublicKey          []byte
	PrevID             int64
	PrevPrivateWrapped []byte
}

// NewE2EGroupGeneration returns the key pair of a new generation of a group
// key and, when prev is the key pair of the current generation, the private
// scalar of prev wrapped for the new public key (prev_private_wrapped); with
// a nil prev the wrapped scalar is nil.
func NewE2EGroupGeneration(prev *E2EKeyPair) (*E2EKeyPair, []byte, error) {
	next, err := NewE2EKeyPair()
	if err != nil {
		return nil, nil, err
	}
	if prev == nil {
		return next, nil, nil
	}
	wrapped, err := prev.SealFor(E2EPurposeGroupKeyChain, next.PublicKey())
	if err != nil {
		return nil, nil, err
	}
	return next, wrapped, nil
}

// UnwrapE2EGroupGenerations returns the key pairs of the generations that
// key, the key pair of the generation id, opens: that generation and every
// earlier one reached through PrevID and PrevPrivateWrapped, keyed by ID.
// The key pair must belong to the public key of the generation id
// (ErrE2EKeyMismatch). The walk stops at a generation without a previous
// one or whose previous one is not listed; a link that does not open
// returns the key pairs opened so far with the error.
func UnwrapE2EGroupGenerations(generations []E2EGroupGeneration, id int64, key *E2EKeyPair) (map[int64]*E2EKeyPair, error) {
	byID := make(map[int64]E2EGroupGeneration, len(generations))
	for _, g := range generations {
		byID[g.ID] = g
	}
	g, ok := byID[id]
	if !ok || subtle.ConstantTimeCompare(g.PublicKey, key.PublicKey()) != 1 {
		return nil, ErrE2EKeyMismatch
	}
	out := map[int64]*E2EKeyPair{id: key}
	for g.PrevID != 0 && g.PrevPrivateWrapped != nil {
		prev, ok := byID[g.PrevID]
		if !ok || out[prev.ID] != nil {
			break
		}
		pair, err := out[g.ID].OpenKeyPair(E2EPurposeGroupKeyChain, g.PrevPrivateWrapped, prev.PublicKey)
		if err != nil {
			return out, err
		}
		out[prev.ID] = pair
		g = prev
	}
	return out, nil
}
