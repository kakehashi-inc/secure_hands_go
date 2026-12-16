package encryption

import (
	"bytes"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Sizes and limits of the end-to-end encryption envelopes. Every envelope
// starts with the version byte E2EVersion.
const (
	// E2EVersion is the first byte of every envelope.
	E2EVersion byte = 1
	// E2EFileKeySize is the size of a file key (the key of the end-to-end
	// layer of one file, the #k= part of its link).
	E2EFileKeySize = 32
	// E2EMetaSize is the padded plaintext of a metadata envelope.
	E2EMetaSize = 1024
	// E2EMetaEnvelopeSize is the size of a metadata envelope (files.e2e_meta):
	// version, salt, nonce, the padded plaintext and the tag.
	E2EMetaEnvelopeSize = 1 + e2eSaltSize + NonceSize + E2EMetaSize + TagSize
	// E2ECommentSize is the padded plaintext of a comment envelope.
	E2ECommentSize = 4096
	// E2ECommentEnvelopeSize is the size of a comment envelope
	// (files.e2e_comment).
	E2ECommentEnvelopeSize = 1 + e2eSaltSize + NonceSize + E2ECommentSize + TagSize
	// E2EWrapSize is the size of an envelope of a 32-byte key wrapped with a
	// symmetric key (the UMK, the passphrase or the recovery key).
	E2EWrapSize = 1 + NonceSize + KeySize + TagSize
	// E2EPublicKeySize is the size of an uncompressed P-256 public key.
	E2EPublicKeySize = 65
	// E2EPrivateKeySize is the size of a P-256 private scalar.
	E2EPrivateKeySize = 32
	// E2EECDHWrapSize is the size of an envelope of a 32-byte key wrapped
	// for a P-256 public key: version, ephemeral public key, nonce,
	// ciphertext and tag.
	E2EECDHWrapSize = 1 + E2EPublicKeySize + NonceSize + KeySize + TagSize
	// E2EMaxNameBytes and E2EMaxTypeBytes limit the name and the MIME type
	// in a metadata envelope, in UTF-8 bytes.
	E2EMaxNameBytes = 255
	E2EMaxTypeBytes = 255
	// E2EMaxCommentLength limits a comment envelope, in code points.
	E2EMaxCommentLength = 1000
	// E2EMaxSize is the largest plaintext size a metadata envelope holds
	// (the largest integer that a JSON number keeps exactly in every client).
	E2EMaxSize = 1<<53 - 1

	e2eLabelPrefix = "secure_hands/e2e/v1/"
	e2eSaltSize    = 16
	e2eLabelMeta   = "meta"
	e2eLabelNote   = "comment"
	e2eLinkKeyLen  = 43
)

// E2EError is a failure kind of end-to-end encryption; its value is the
// name used in testdata/e2e_vectors.json and by the web client.
type E2EError string

// Failure kinds of end-to-end encryption.
const (
	// ErrE2EUnsupportedFormat: an envelope of the wrong size or version, a
	// header that is not 64 bytes, or key derivation parameters that are
	// not the supported ones.
	ErrE2EUnsupportedFormat E2EError = "unsupported_format"
	// ErrE2EOpenFailed: an envelope that does not open (a wrong key, an
	// envelope for another purpose, or a changed envelope).
	ErrE2EOpenFailed E2EError = "open_failed"
	// ErrE2EInvalidContent: an envelope that opens to content that is not
	// allowed, or content to seal that is not allowed.
	ErrE2EInvalidContent E2EError = "invalid_content"
	// ErrE2ETooLong: content to seal that exceeds its limit.
	ErrE2ETooLong E2EError = "too_long"
	// ErrE2EInvalidPublicKey: a public key that is not an uncompressed
	// P-256 point.
	ErrE2EInvalidPublicKey E2EError = "invalid_public_key"
	// ErrE2EKeyMismatch: a private scalar that is not valid or does not
	// belong to the public key it is given with.
	ErrE2EKeyMismatch E2EError = "key_mismatch"
	// ErrE2EInvalidPassphrase: a passphrase that is not 12 to 256 code
	// points after NFKC.
	ErrE2EInvalidPassphrase E2EError = "invalid_passphrase"
	// ErrE2EInvalidRecoveryKey: a recovery key whose form or check bytes
	// are wrong.
	ErrE2EInvalidRecoveryKey E2EError = "invalid_recovery_key"
	// ErrE2EInvalidLinkKey: a #k= value that is not 43 characters of
	// base64url for 32 bytes.
	ErrE2EInvalidLinkKey E2EError = "invalid_link_key"
)

func (e E2EError) Error() string {
	return "end-to-end encryption: " + string(e)
}

// E2EWrapKind is what a 61-byte envelope holds; the value is the HKDF
// purpose of its key, after "secure_hands/e2e/v1/".
type E2EWrapKind string

// Kinds of 61-byte envelopes.
const (
	// E2EWrapFileKey: a file key wrapped with the UMK (files.e2e_wrapped_key
	// with e2e_user_key_id).
	E2EWrapFileKey E2EWrapKind = "umk-file-key"
	// E2EWrapECDHPrivate: the ECDH private scalar of a user wrapped with the
	// UMK (user_e2e_keys.ecdh_private_wrapped).
	E2EWrapECDHPrivate E2EWrapKind = "umk-ecdh-private"
	// E2EWrapUMKPassphrase: the UMK wrapped with the passphrase
	// (user_e2e_keys.umk_by_passphrase).
	E2EWrapUMKPassphrase E2EWrapKind = "umk-passphrase"
	// E2EWrapUMKRecovery: the UMK wrapped with the recovery key
	// (user_e2e_keys.umk_by_recovery).
	E2EWrapUMKRecovery E2EWrapKind = "umk-recovery"
)

// aad returns the AAD of the envelopes of kind.
func (k E2EWrapKind) aad() []byte {
	switch k {
	case E2EWrapFileKey:
		return []byte(e2eLabelPrefix + "file-key")
	case E2EWrapECDHPrivate:
		return []byte(e2eLabelPrefix + "ecdh-private")
	}
	return []byte(e2eLabelPrefix + string(k))
}

// E2EPurpose is what a 126-byte envelope holds; prefixed with
// "secure_hands/e2e/v1/", it is both the HKDF info and the AAD.
type E2EPurpose string

// Purposes of 126-byte envelopes.
const (
	// E2EPurposeRequestFileKey: a file key wrapped for the key of a file
	// request link.
	E2EPurposeRequestFileKey E2EPurpose = "request-file-key"
	// E2EPurposeRequestKeyShare: the private key of a link wrapped for a
	// user.
	E2EPurposeRequestKeyShare E2EPurpose = "request-key-share"
	// E2EPurposeRequestKeyGroupShare: the private key of a link wrapped for
	// a group key.
	E2EPurposeRequestKeyGroupShare E2EPurpose = "request-key-group-share"
	// E2EPurposeGroupFileKey: a file key wrapped for a group key.
	E2EPurposeGroupFileKey E2EPurpose = "group-file-key"
	// E2EPurposeGroupKeyShare: the private key of a group key generation
	// wrapped for a member.
	E2EPurposeGroupKeyShare E2EPurpose = "group-key-share"
	// E2EPurposeGroupKeyChain: the private key of the previous generation
	// of a group key wrapped for the next generation.
	E2EPurposeGroupKeyChain E2EPurpose = "group-key-chain"
)

// label returns "secure_hands/e2e/v1/<purpose>".
func (p E2EPurpose) label() string {
	return e2eLabelPrefix + string(p)
}

// NewE2EFileKey returns a random file key.
func NewE2EFileKey() ([]byte, error) {
	key := make([]byte, E2EFileKeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}

// EncodeLinkKey returns the #k= value of fileKey: base64url without
// padding, 43 characters.
func EncodeLinkKey(fileKey []byte) string {
	return base64.RawURLEncoding.EncodeToString(fileKey)
}

// ParseLinkKey returns the file key of a #k= value, which must be the 43
// characters that EncodeLinkKey writes for 32 bytes (ErrE2EInvalidLinkKey).
func ParseLinkKey(s string) ([]byte, error) {
	if len(s) != e2eLinkKeyLen {
		return nil, ErrE2EInvalidLinkKey
	}
	key, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil || len(key) != E2EFileKeySize {
		return nil, ErrE2EInvalidLinkKey
	}
	return key, nil
}

// VerifyE2EFileKey reports whether fileKey is the key of the end-to-end
// layer header: an SHC1 header of the end-to-end layer
// (ErrUnsupportedFormat) whose key commitment is the one of fileKey
// (ErrWrongKey).
func VerifyE2EFileKey(header, fileKey []byte) error {
	c, err := NewSHC1Cipher(header, fileKey)
	if err != nil {
		return err
	}
	if c.Header().Layer() != LayerE2E {
		return ErrUnsupportedFormat
	}
	return nil
}

// e2eRandom returns n random bytes.
func e2eRandom(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

// --- 61-byte envelopes

// e2eUMKKey returns the key of kind derived from the UMK:
// HKDF-SHA256(umk, no salt, "secure_hands/e2e/v1/<kind>", 32).
func e2eUMKKey(umk []byte, kind E2EWrapKind) ([]byte, error) {
	if len(umk) != KeySize {
		return nil, ErrE2EOpenFailed
	}
	return hkdf.Key(sha256.New, umk, nil, e2eLabelPrefix+string(kind), KeySize)
}

// sealE2EWrap returns the 61-byte envelope of the 32-byte secret sealed with
// key under the AAD of kind and nonce: version || nonce || ciphertext || tag.
func sealE2EWrap(key []byte, kind E2EWrapKind, nonce, secret []byte) ([]byte, error) {
	if len(secret) != KeySize || len(nonce) != NonceSize {
		return nil, ErrE2EInvalidContent
	}
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 1+NonceSize, E2EWrapSize)
	out[0] = E2EVersion
	copy(out[1:], nonce)
	return aead.Seal(out, nonce, secret, kind.aad()), nil
}

// newE2EWrap is sealE2EWrap with a random nonce.
func newE2EWrap(key []byte, kind E2EWrapKind, secret []byte) ([]byte, error) {
	nonce, err := e2eRandom(NonceSize)
	if err != nil {
		return nil, err
	}
	return sealE2EWrap(key, kind, nonce, secret)
}

// openE2EWrap returns the 32-byte secret of a 61-byte envelope of kind
// sealed with key.
func openE2EWrap(key []byte, kind E2EWrapKind, envelope []byte) ([]byte, error) {
	if len(envelope) != E2EWrapSize || envelope[0] != E2EVersion {
		return nil, ErrE2EUnsupportedFormat
	}
	aead, err := newGCM(key)
	if err != nil {
		return nil, ErrE2EOpenFailed
	}
	secret, err := aead.Open(nil, envelope[1:1+NonceSize], envelope[1+NonceSize:], kind.aad())
	if err != nil {
		return nil, ErrE2EOpenFailed
	}
	return secret, nil
}

// WrapE2EFileKey returns the owner envelope of fileKey for the user whose
// UMK is umk (61 bytes, files.e2e_wrapped_key with e2e_user_key_id).
func WrapE2EFileKey(umk, fileKey []byte) ([]byte, error) {
	key, err := e2eUMKKey(umk, E2EWrapFileKey)
	if err != nil {
		return nil, err
	}
	return newE2EWrap(key, E2EWrapFileKey, fileKey)
}

// UnwrapE2EFileKey returns the file key of an owner envelope wrapped with
// the UMK umk.
func UnwrapE2EFileKey(umk, envelope []byte) ([]byte, error) {
	key, err := e2eUMKKey(umk, E2EWrapFileKey)
	if err != nil {
		return nil, err
	}
	return openE2EWrap(key, E2EWrapFileKey, envelope)
}

// --- 126-byte envelopes

// ParseE2EPublicKey returns the P-256 public key of an uncompressed point
// (65 bytes starting with 0x04); anything else is ErrE2EInvalidPublicKey.
func ParseE2EPublicKey(b []byte) (*ecdh.PublicKey, error) {
	if len(b) != E2EPublicKeySize || b[0] != 0x04 {
		return nil, ErrE2EInvalidPublicKey
	}
	pub, err := ecdh.P256().NewPublicKey(b)
	if err != nil {
		return nil, ErrE2EInvalidPublicKey
	}
	return pub, nil
}

// e2eECDHKey returns the key of a 126-byte envelope of purpose:
// HKDF-SHA256(shared x-coordinate, ephemeral public key || recipient public
// key, "secure_hands/e2e/v1/<purpose>", 32).
func e2eECDHKey(purpose E2EPurpose, shared, ephemeral, recipient []byte) ([]byte, error) {
	salt := make([]byte, 0, 2*E2EPublicKeySize)
	salt = append(append(salt, ephemeral...), recipient...)
	return hkdf.Key(sha256.New, shared, salt, purpose.label(), KeySize)
}

// SealE2EForPublicKey returns the 126-byte envelope of the 32-byte secret
// (a file key or a private scalar) for the holder of the P-256 public key
// recipient, with a new ephemeral key pair and nonce.
func SealE2EForPublicKey(purpose E2EPurpose, recipient, secret []byte) ([]byte, error) {
	ephemeral, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	nonce, err := e2eRandom(NonceSize)
	if err != nil {
		return nil, err
	}
	return sealE2EForPublicKey(purpose, recipient, ephemeral, nonce, secret)
}

// sealE2EForPublicKey returns the 126-byte envelope of secret for recipient
// with the ephemeral key pair and nonce: version || ephemeral public key ||
// nonce || ciphertext || tag, the AAD being the purpose label.
func sealE2EForPublicKey(purpose E2EPurpose, recipient []byte, ephemeral *ecdh.PrivateKey, nonce, secret []byte) ([]byte, error) {
	if len(secret) != KeySize || len(nonce) != NonceSize {
		return nil, ErrE2EInvalidContent
	}
	pub, err := ParseE2EPublicKey(recipient)
	if err != nil {
		return nil, err
	}
	shared, err := ephemeral.ECDH(pub)
	if err != nil {
		return nil, ErrE2EInvalidPublicKey
	}
	ephemeralPub := ephemeral.PublicKey().Bytes()
	key, err := e2eECDHKey(purpose, shared, ephemeralPub, recipient)
	if err != nil {
		return nil, err
	}
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, E2EECDHWrapSize)
	out = append(out, E2EVersion)
	out = append(out, ephemeralPub...)
	out = append(out, nonce...)
	return aead.Seal(out, nonce, secret, []byte(purpose.label())), nil
}

// --- metadata and comment envelopes

// E2EFileMeta is the content of a metadata envelope: the file name, its
// MIME type and the plaintext size. The name is the one the uploader gave;
// it is sanitized like any file name before it is shown or saved.
type E2EFileMeta struct {
	Name string
	Type string
	Size int64
}

// appendJSONString appends s as a JSON string with only the escapes that
// JSON requires: quotation mark, reverse solidus and the control characters
// below U+0020 (\b, \t, \n, \f and \r by their short forms, the others as
// \u00xx in lower case). Every client writes the same bytes for a valid
// string this way.
func appendJSONString(b []byte, s string) []byte {
	const hexDigits = "0123456789abcdef"
	b = append(b, '"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\\':
			b = append(b, '\\', c)
		case c == '\b':
			b = append(b, '\\', 'b')
		case c == '\t':
			b = append(b, '\\', 't')
		case c == '\n':
			b = append(b, '\\', 'n')
		case c == '\f':
			b = append(b, '\\', 'f')
		case c == '\r':
			b = append(b, '\\', 'r')
		case c < 0x20:
			b = append(b, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&0xf])
		default:
			b = append(b, c)
		}
	}
	return append(b, '"')
}

// e2eMetaJSON returns the JSON of m: {"v":1,"name":...,"type":...,"size":...}.
func e2eMetaJSON(m E2EFileMeta) ([]byte, error) {
	if !utf8.ValidString(m.Name) || !utf8.ValidString(m.Type) || m.Size < 0 || m.Size > E2EMaxSize {
		return nil, ErrE2EInvalidContent
	}
	if len(m.Name) > E2EMaxNameBytes || len(m.Type) > E2EMaxTypeBytes {
		return nil, ErrE2ETooLong
	}
	b := []byte(`{"v":1,"name":`)
	b = appendJSONString(b, m.Name)
	b = append(b, `,"type":`...)
	b = appendJSONString(b, m.Type)
	b = append(b, `,"size":`...)
	b = strconv.AppendInt(b, m.Size, 10)
	b = append(b, '}')
	if len(b) > E2EMetaSize {
		return nil, ErrE2ETooLong
	}
	return b, nil
}

// sealE2EPadded returns the envelope of content padded with 0x00 to size
// bytes: version || salt || nonce || ciphertext || tag, with the key
// HKDF-SHA256(fileKey, salt, "secure_hands/e2e/v1/<label>", 32) and the AAD
// "secure_hands/e2e/v1/<label>" || header.
func sealE2EPadded(label string, size int, fileKey, header, salt, nonce, content []byte) ([]byte, error) {
	if len(fileKey) != E2EFileKeySize || len(header) != SHC1HeaderSize ||
		len(salt) != e2eSaltSize || len(nonce) != NonceSize {
		return nil, ErrE2EUnsupportedFormat
	}
	if len(content) > size {
		return nil, ErrE2ETooLong
	}
	key, err := hkdf.Key(sha256.New, fileKey, salt, e2eLabelPrefix+label, KeySize)
	if err != nil {
		return nil, err
	}
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	plain := make([]byte, size)
	copy(plain, content)
	out := make([]byte, 0, 1+e2eSaltSize+NonceSize+size+TagSize)
	out = append(out, E2EVersion)
	out = append(out, salt...)
	out = append(out, nonce...)
	return aead.Seal(out, nonce, plain, append([]byte(e2eLabelPrefix+label), header...)), nil
}

// newE2EPadded is sealE2EPadded with a random salt and nonce.
func newE2EPadded(label string, size int, fileKey, header, content []byte) ([]byte, error) {
	salt, err := e2eRandom(e2eSaltSize)
	if err != nil {
		return nil, err
	}
	nonce, err := e2eRandom(NonceSize)
	if err != nil {
		return nil, err
	}
	return sealE2EPadded(label, size, fileKey, header, salt, nonce, content)
}

// openE2EPadded returns the content of an envelope of label: the plaintext
// up to its first 0x00, every byte after which must be 0x00
// (ErrE2EInvalidContent), as valid UTF-8 (ErrE2EInvalidContent).
func openE2EPadded(label string, size int, fileKey, header, envelope []byte) ([]byte, error) {
	if len(envelope) != 1+e2eSaltSize+NonceSize+size+TagSize || envelope[0] != E2EVersion ||
		len(header) != SHC1HeaderSize {
		return nil, ErrE2EUnsupportedFormat
	}
	if len(fileKey) != E2EFileKeySize {
		return nil, ErrE2EOpenFailed
	}
	salt := envelope[1 : 1+e2eSaltSize]
	nonce := envelope[1+e2eSaltSize : 1+e2eSaltSize+NonceSize]
	key, err := hkdf.Key(sha256.New, fileKey, salt, e2eLabelPrefix+label, KeySize)
	if err != nil {
		return nil, err
	}
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, nonce, envelope[1+e2eSaltSize+NonceSize:], append([]byte(e2eLabelPrefix+label), header...))
	if err != nil {
		return nil, ErrE2EOpenFailed
	}
	end := bytes.IndexByte(plain, 0)
	if end < 0 {
		end = len(plain)
	}
	for _, c := range plain[end:] {
		if c != 0 {
			return nil, ErrE2EInvalidContent
		}
	}
	if !utf8.Valid(plain[:end]) {
		return nil, ErrE2EInvalidContent
	}
	return plain[:end], nil
}

// SealE2EFileMeta returns the metadata envelope (1,069 bytes) of m for the
// file key and the end-to-end layer header of its content, with a new salt
// and nonce. A name or type that is not valid UTF-8, or a size outside 0 to
// E2EMaxSize, is ErrE2EInvalidContent; a name or type over 255 bytes, or a
// JSON form over 1,024 bytes, is ErrE2ETooLong.
func SealE2EFileMeta(fileKey, header []byte, m E2EFileMeta) ([]byte, error) {
	content, err := e2eMetaJSON(m)
	if err != nil {
		return nil, err
	}
	return newE2EPadded(e2eLabelMeta, E2EMetaSize, fileKey, header, content)
}

// OpenE2EFileMeta returns the content of a metadata envelope sealed for the
// file key and header. The JSON must be an object of exactly the members v
// (1), name and type (strings of at most 255 bytes) and size (an integer
// from 0 to E2EMaxSize); anything else is ErrE2EInvalidContent.
func OpenE2EFileMeta(fileKey, header, envelope []byte) (E2EFileMeta, error) {
	content, err := openE2EPadded(e2eLabelMeta, E2EMetaSize, fileKey, header, envelope)
	if err != nil {
		return E2EFileMeta{}, err
	}
	var obj map[string]any
	if err := json.Unmarshal(content, &obj); err != nil || len(obj) != 4 {
		return E2EFileMeta{}, ErrE2EInvalidContent
	}
	v, okV := obj["v"].(float64)
	name, okName := obj["name"].(string)
	typ, okType := obj["type"].(string)
	size, okSize := obj["size"].(float64)
	if !okV || !okName || !okType || !okSize || v != 1 ||
		size != math.Trunc(size) || size < 0 || size > E2EMaxSize ||
		len(name) > E2EMaxNameBytes || len(typ) > E2EMaxTypeBytes {
		return E2EFileMeta{}, ErrE2EInvalidContent
	}
	return E2EFileMeta{Name: name, Type: typ, Size: int64(size)}, nil
}

// e2eCommentContent checks a comment to seal: valid UTF-8 without U+0000
// (ErrE2EInvalidContent) and at most E2EMaxCommentLength code points
// (ErrE2ETooLong).
func e2eCommentContent(comment string) ([]byte, error) {
	if !utf8.ValidString(comment) || strings.IndexByte(comment, 0) >= 0 {
		return nil, ErrE2EInvalidContent
	}
	if utf8.RuneCountInString(comment) > E2EMaxCommentLength {
		return nil, ErrE2ETooLong
	}
	return []byte(comment), nil
}

// SealE2EComment returns the comment envelope (4,141 bytes) of comment, in
// the stored form of a comment, for the file key and header, with a new
// salt and nonce. An empty comment has an envelope of the same size.
func SealE2EComment(fileKey, header []byte, comment string) ([]byte, error) {
	content, err := e2eCommentContent(comment)
	if err != nil {
		return nil, err
	}
	return newE2EPadded(e2eLabelNote, E2ECommentSize, fileKey, header, content)
}

// OpenE2EComment returns the comment of a comment envelope sealed for the
// file key and header; more than E2EMaxCommentLength code points is
// ErrE2EInvalidContent. The comment is normalized again like any comment
// before it is used.
func OpenE2EComment(fileKey, header, envelope []byte) (string, error) {
	content, err := openE2EPadded(e2eLabelNote, E2ECommentSize, fileKey, header, envelope)
	if err != nil {
		return "", err
	}
	if utf8.RuneCount(content) > E2EMaxCommentLength {
		return "", ErrE2EInvalidContent
	}
	return string(content), nil
}
