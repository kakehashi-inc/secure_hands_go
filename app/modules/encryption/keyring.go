// Package encryption holds the server-side key material and the encryption
// formats built on it.
package encryption

import (
	"bytes"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/security"
)

const (
	keyringFormat  = "secure_hands.keyring"
	keyringVersion = 1
	// KeySize is the size in bytes of a generation key and of every derived
	// key.
	KeySize = 32
	// KeyringIDSize is the size in bytes of the keyring identifier.
	KeyringIDSize = 16
	// MaxGeneration is the largest generation number a keyring may hold.
	MaxGeneration = 2147483647
	// maxKeyFileBytes caps the size of secret.key that Load accepts.
	maxKeyFileBytes = 1 << 20
	// hkdfSalt is the HKDF salt of every derived key.
	hkdfSalt = "secure_hands/keyring/v1"
)

// Purposes (HKDF labels) of the keys derived from a generation. A key is
// derived as HKDF-SHA256(ikm = generation key, salt = "secure_hands/keyring/v1",
// info = "secure_hands/<purpose>/v1", L = 32).
const (
	// PurposeKEK wraps the data keys of blobs and upload sessions, and
	// encrypts the key canary.
	PurposeKEK = "kek"
	// PurposeAPIKey computes api_keys.key_mac and encrypts api_keys.key_enc.
	PurposeAPIKey = "api-key"
	// PurposeTOTP encrypts the TOTP secrets of users.
	PurposeTOTP = "totp"
	// PurposeSettings encrypts secret settings and storage backend secrets.
	PurposeSettings = "settings"
	// PurposeCSRF signs CSRF tokens.
	PurposeCSRF = "csrf"
	// PurposeUnlock signs the unlock tokens and cookies of download passwords.
	PurposeUnlock = "unlock"
	// PurposeResume signs the permission to resume a download after its
	// count was consumed.
	PurposeResume = "resume"
	// PurposeRequest signs the acceptance tokens of file request links.
	PurposeRequest = "request"
	// PurposeControlToken derives the bearer token of the control channel.
	PurposeControlToken = "control-token"
	// PurposeEmailCode computes the MAC of email change confirmation codes.
	PurposeEmailCode = "email-code"
)

// Purposes lists every purpose, in the order of the specification table.
var Purposes = []string{
	PurposeKEK, PurposeAPIKey, PurposeTOTP, PurposeSettings, PurposeCSRF,
	PurposeUnlock, PurposeResume, PurposeRequest, PurposeControlToken, PurposeEmailCode,
}

// Keyring is the content of secret.key: an identifier and one or more
// numbered key generations, one of which is current. It is safe for
// concurrent use. A keyring read from a data directory takes the content of
// secret.key again when the database or a value shows a generation that it
// does not know (Sync, Open), which happens after key rotate ran in another
// process; every other keyring keeps the content it was created with.
type Keyring struct {
	// dir is the data directory whose secret.key the keyring was read
	// from; "" for a keyring that was not read from a file.
	dir string
	// mu serializes the reads of secret.key.
	mu sync.Mutex
	st atomic.Pointer[keyState]
}

// keyState is the content of a keyring at one time.
type keyState struct {
	id          []byte
	current     uint32
	generations map[uint32]generation
}

// newKeyring returns a keyring holding st.
func newKeyring(st *keyState) *Keyring {
	k := &Keyring{}
	k.st.Store(st)
	return k
}

// state returns the content of k.
func (k *Keyring) state() *keyState {
	return k.st.Load()
}

// generation is one key generation of a keyring with the keys derived from
// it for every purpose.
type generation struct {
	key       []byte
	createdAt time.Time
	derived   map[string][]byte
}

// keyFile is the JSON form of secret.key. Byte strings are base64url without
// padding.
type keyFile struct {
	Format    string     `json:"format"`
	Version   int        `json:"version"`
	KeyringID string     `json:"keyring_id"`
	Current   int64      `json:"current"`
	Keys      []keyEntry `json:"keys"`
}

// keyEntry is the JSON form of one generation. CreatedAt is UTC RFC 3339.
type keyEntry struct {
	Generation int64        `json:"generation"`
	CreatedAt  i18n.UTCTime `json:"created_at"`
	Key        string       `json:"key"`
}

// KeyPath returns the path of secret.key in dataDir.
func KeyPath(dataDir string) string {
	return filepath.Join(dataDir, modules.SecretKeyFileName)
}

// Generate returns a new keyring with a random identifier and one random
// generation (number 1) created at now.
func Generate(now time.Time) (*Keyring, error) {
	id := make([]byte, KeyringIDSize)
	key := make([]byte, KeySize)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	gen, err := newGeneration(key, now)
	if err != nil {
		return nil, err
	}
	return newKeyring(&keyState{id: id, current: 1, generations: map[uint32]generation{1: gen}}), nil
}

// newGeneration returns the generation of key created at createdAt, with the
// key of every purpose derived.
func newGeneration(key []byte, createdAt time.Time) (generation, error) {
	derived := make(map[string][]byte, len(Purposes))
	for _, p := range Purposes {
		d, err := DeriveKey(key, p)
		if err != nil {
			return generation{}, err
		}
		derived[p] = d
	}
	return generation{key: key, createdAt: createdAt.UTC().Truncate(time.Second), derived: derived}, nil
}

// Load reads and validates secret.key in dataDir. The file must be a regular
// file that only the current user can access. Failures are ExitErrors: a
// read I/O error is ExitFileIO, and a missing file, loose permissions or an
// invalid content are ExitConfig. A missing key is never created here.
func Load(dataDir string) (*Keyring, error) {
	path := KeyPath(dataDir)
	if err := security.CheckPrivateFile(path); err != nil {
		var insecure *security.InsecurePermissionsError
		switch {
		case errors.As(err, &insecure):
			return nil, modules.NewExitError(modules.ExitConfig, insecure.Error())
		case errors.Is(err, fs.ErrNotExist):
			return nil, modules.NewExitErrorf(modules.ExitConfig,
				"secret.key is missing: %s; restore it from your backup", path)
		default:
			return nil, modules.NewExitErrorf(modules.ExitFileIO, "cannot read secret.key: %v", err)
		}
	}
	data, err := readLimited(path, maxKeyFileBytes)
	if err != nil {
		return nil, modules.NewExitErrorf(modules.ExitFileIO, "cannot read secret.key: %v", err)
	}
	k, err := Parse(data)
	if err != nil {
		return nil, modules.NewExitErrorf(modules.ExitConfig,
			"secret.key is invalid: %v; restore it from your backup", err)
	}
	k.dir = dataDir
	return k, nil
}

// readLimited reads the file at path, failing when it is larger than limit.
func readLimited(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("the file is larger than %d bytes", limit)
	}
	return data, nil
}

// Parse decodes and validates the JSON content of secret.key: no unknown
// members, the expected format and version, a 16-byte identifier,
// generations from 1 to MaxGeneration without duplicates, 32-byte keys, and a
// current generation that is present.
func Parse(data []byte) (*Keyring, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var f keyFile
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("malformed JSON: %v", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected data after the JSON object")
	}
	if f.Format != keyringFormat {
		return nil, fmt.Errorf("format is %q, expected %q", f.Format, keyringFormat)
	}
	if f.Version != keyringVersion {
		return nil, fmt.Errorf("version is %d, expected %d", f.Version, keyringVersion)
	}
	id, err := decodeBytes(f.KeyringID, KeyringIDSize)
	if err != nil {
		return nil, fmt.Errorf("keyring_id: %v", err)
	}
	k := &keyState{id: id, generations: make(map[uint32]generation, len(f.Keys))}
	for i, e := range f.Keys {
		if e.Generation < 1 || e.Generation > MaxGeneration {
			return nil, fmt.Errorf("keys[%d]: generation %d is outside 1 to %d", i, e.Generation, MaxGeneration)
		}
		num := uint32(e.Generation)
		if _, dup := k.generations[num]; dup {
			return nil, fmt.Errorf("keys[%d]: generation %d appears more than once", i, num)
		}
		if e.CreatedAt.Time().IsZero() {
			return nil, fmt.Errorf("keys[%d]: created_at is missing", i)
		}
		key, err := decodeBytes(e.Key, KeySize)
		if err != nil {
			return nil, fmt.Errorf("keys[%d]: key: %v", i, err)
		}
		gen, err := newGeneration(key, e.CreatedAt.Time())
		if err != nil {
			return nil, fmt.Errorf("keys[%d]: %v", i, err)
		}
		k.generations[num] = gen
	}
	if f.Current < 1 || f.Current > MaxGeneration {
		return nil, fmt.Errorf("current generation %d is not in keys", f.Current)
	}
	k.current = uint32(f.Current)
	if _, ok := k.generations[k.current]; !ok {
		return nil, fmt.Errorf("current generation %d is not in keys", f.Current)
	}
	return newKeyring(k), nil
}

// decodeBytes decodes s as base64url without padding, without line breaks,
// and checks its length.
func decodeBytes(s string, size int) ([]byte, error) {
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil || strings.ContainsAny(s, "\r\n") {
		return nil, errors.New("not base64url without padding")
	}
	if len(b) != size {
		return nil, fmt.Errorf("decodes to %d bytes, expected %d", len(b), size)
	}
	return b, nil
}

// Marshal returns the JSON content of secret.key for k, generations in
// ascending order.
func (k *Keyring) Marshal() ([]byte, error) {
	st := k.state()
	f := keyFile{
		Format:    keyringFormat,
		Version:   keyringVersion,
		KeyringID: base64.RawURLEncoding.EncodeToString(st.id),
		Current:   int64(st.current),
	}
	for _, num := range st.numbers() {
		f.Keys = append(f.Keys, keyEntry{
			Generation: int64(num),
			CreatedAt:  i18n.NewUTCTime(st.generations[num].createdAt),
			Key:        base64.RawURLEncoding.EncodeToString(st.generations[num].key),
		})
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Save writes k to secret.key in dataDir, replacing the file atomically: the
// content goes to secret.key.tmp (created exclusively with mode 0600), is
// synced, renamed over secret.key, and the directory is synced. An existing
// secret.key is replaced without any check.
func (k *Keyring) Save(dataDir string) error {
	data, err := k.Marshal()
	if err != nil {
		return err
	}
	path := KeyPath(dataDir)
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		// A leftover from an interrupted write. Removing it (a symbolic link
		// is removed itself, not its target) and creating it exclusively
		// again keeps the write from following anything planted there.
		if err := os.Remove(tmp); err != nil {
			return err
		}
		f, err = os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	}
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return security.SyncDir(dataDir)
}

// ID returns a copy of the keyring identifier.
func (k *Keyring) ID() []byte {
	return bytes.Clone(k.state().id)
}

// IDHex returns the keyring identifier as the 32 lowercase hexadecimal
// characters stored in system_state.keyring_id.
func (k *Keyring) IDHex() string {
	return hex.EncodeToString(k.state().id)
}

// Current returns the number of the current generation.
func (k *Keyring) Current() uint32 {
	return k.state().current
}

// Generations returns the generation numbers of k in ascending order.
func (k *Keyring) Generations() []uint32 {
	return k.state().numbers()
}

// numbers returns the generation numbers of st in ascending order.
func (st *keyState) numbers() []uint32 {
	nums := make([]uint32, 0, len(st.generations))
	for num := range st.generations {
		nums = append(nums, num)
	}
	slices.Sort(nums)
	return nums
}

// HasGeneration reports whether k holds generation num.
func (k *Keyring) HasGeneration(num uint32) bool {
	_, ok := k.state().generations[num]
	return ok
}

// Derive returns a copy of the key for purpose derived from the current
// generation.
func (k *Keyring) Derive(purpose string) ([]byte, error) {
	return k.DeriveGeneration(k.Current(), purpose)
}

// DeriveGeneration returns a copy of the key for purpose derived from
// generation num. An unknown generation is an *UnknownGenerationError and an
// unknown purpose an error.
func (k *Keyring) DeriveGeneration(num uint32, purpose string) ([]byte, error) {
	key, err := k.purposeKey(num, purpose)
	if err != nil {
		return nil, err
	}
	return bytes.Clone(key), nil
}

// purposeKey returns the key for purpose of generation num without copying
// it. A keyring read from a data directory that lacks num reads secret.key
// again once, since another process may have added the generation.
func (k *Keyring) purposeKey(num uint32, purpose string) ([]byte, error) {
	gen, ok := k.state().generations[num]
	if !ok && k.dir != "" {
		if err := k.reload(func(st *keyState) bool { _, ok := st.generations[num]; return !ok }); err != nil {
			return nil, err
		}
		gen, ok = k.state().generations[num]
	}
	if !ok {
		return nil, &UnknownGenerationError{Generation: num}
	}
	key, ok := gen.derived[purpose]
	if !ok {
		return nil, fmt.Errorf("unknown key purpose %q", purpose)
	}
	return key, nil
}

// reload reads secret.key again from the data directory of k and takes its
// content when stale, called with the content held under the lock, still
// reports true. The file must pass the same permission check as in Load
// and keep the keyring identifier.
func (k *Keyring) reload(stale func(*keyState) bool) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !stale(k.state()) {
		return nil
	}
	path := KeyPath(k.dir)
	if err := security.CheckPrivateFile(path); err != nil {
		return fmt.Errorf("cannot read secret.key: %w", err)
	}
	data, err := readLimited(path, maxKeyFileBytes)
	if err != nil {
		return fmt.Errorf("cannot read secret.key: %w", err)
	}
	next, err := Parse(data)
	if err != nil {
		return fmt.Errorf("secret.key is invalid: %w", err)
	}
	if !bytes.Equal(next.state().id, k.state().id) {
		return errors.New(mismatchMessage)
	}
	k.st.Store(next.state())
	return nil
}

// WithNewGeneration returns a keyring with the generations of k and a new
// random generation, numbered one above the highest, which is current and
// created at now.
func (k *Keyring) WithNewGeneration(now time.Time) (*Keyring, error) {
	st := k.state()
	nums := st.numbers()
	last := nums[len(nums)-1]
	if last >= MaxGeneration {
		return nil, fmt.Errorf("generation %d is the highest a keyring may hold", last)
	}
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	gen, err := newGeneration(key, now)
	if err != nil {
		return nil, err
	}
	next := &keyState{id: st.id, current: last + 1, generations: maps.Clone(st.generations)}
	next.generations[next.current] = gen
	return newKeyring(next), nil
}

// WithOnlyCurrent returns a keyring with the identifier and the current
// generation of k only.
func (k *Keyring) WithOnlyCurrent() *Keyring {
	st := k.state()
	return newKeyring(&keyState{id: st.id, current: st.current,
		generations: map[uint32]generation{st.current: st.generations[st.current]}})
}

// DeriveKey derives the 32-byte key for purpose from the generation key ikm
// with HKDF-SHA256 (salt "secure_hands/keyring/v1", info
// "secure_hands/<purpose>/v1").
func DeriveKey(ikm []byte, purpose string) ([]byte, error) {
	return hkdf.Key(sha256.New, ikm, []byte(hkdfSalt), "secure_hands/"+purpose+"/v1", KeySize)
}

// UnknownGenerationError reports a key generation that the keyring does not
// hold.
type UnknownGenerationError struct {
	Generation uint32
}

func (e *UnknownGenerationError) Error() string {
	return fmt.Sprintf("key generation %d is not in secret.key", e.Generation)
}
