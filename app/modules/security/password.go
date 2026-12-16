package security

import (
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/scrypt"
	"golang.org/x/text/unicode/norm"
)

// Password length limits. Lengths count code points of the NFKC form.
const (
	// MaxPasswordInputBytes caps a password as received: a longer value is
	// rejected before it is normalized.
	MaxPasswordInputBytes = 1024
	// MaxPasswordLength is the longest password of every kind.
	MaxPasswordLength = 256
	// PublicPasswordMinLength is the shortest download or access password.
	PublicPasswordMinLength = 8
	// minLocalPartInPassword is the shortest local part of the email
	// address that a user password may not contain.
	minLocalPartInPassword = 4
)

// Rules of a password that fails its checks; they are the rule names of a
// validation failure of the API.
const (
	PasswordTooShort      = "too_short"
	PasswordTooLong       = "too_long"
	PasswordInvalidFormat = "invalid_format"
	PasswordNotAllowed    = "not_allowed"
)

// PasswordRuleError is a password that fails one rule. Limit is the length
// bound of too_short and too_long, and 0 otherwise.
type PasswordRuleError struct {
	Rule  string
	Limit int
}

func (e *PasswordRuleError) Error() string {
	switch e.Rule {
	case PasswordTooShort:
		return fmt.Sprintf("the password must be at least %d characters", e.Limit)
	case PasswordTooLong:
		return fmt.Sprintf("the password must be at most %d characters", e.Limit)
	case PasswordInvalidFormat:
		return "the password must not contain control characters"
	}
	return "the password is not allowed"
}

// NormalizePassword returns the NFKC form of a password, which every check,
// hash and key derivation uses. Leading and trailing spaces are kept. A
// value longer than MaxPasswordInputBytes fails with too_long before it is
// normalized; invalid UTF-8 and control characters (U+0000 to U+001F and
// U+007F to U+009F) fail with invalid_format.
func NormalizePassword(s string) (string, error) {
	if len(s) > MaxPasswordInputBytes {
		return "", &PasswordRuleError{Rule: PasswordTooLong, Limit: MaxPasswordLength}
	}
	if !utf8.ValidString(s) {
		return "", &PasswordRuleError{Rule: PasswordInvalidFormat}
	}
	n := norm.NFKC.String(s)
	for _, r := range n {
		if r <= 0x1f || (r >= 0x7f && r <= 0x9f) {
			return "", &PasswordRuleError{Rule: PasswordInvalidFormat}
		}
	}
	return n, nil
}

// CheckUserPassword checks a normalized new user password: minLength to
// MaxPasswordLength characters, not only one character repeated, and, when
// the local part of email has at least four characters, not containing it
// (both compared in lower case). The rules apply only when a password is
// set.
func CheckUserPassword(password string, minLength int, email string) error {
	if err := checkLength(password, minLength); err != nil {
		return err
	}
	if repeatsOneRune(password) {
		return &PasswordRuleError{Rule: PasswordNotAllowed}
	}
	if at := strings.LastIndexByte(email, '@'); at > 0 {
		local := strings.ToLower(email[:at])
		if utf8.RuneCountInString(local) >= minLocalPartInPassword && strings.Contains(strings.ToLower(password), local) {
			return &PasswordRuleError{Rule: PasswordNotAllowed}
		}
	}
	return nil
}

// CheckPublicPassword checks a normalized new download or access password:
// PublicPasswordMinLength to MaxPasswordLength characters.
func CheckPublicPassword(password string) error {
	return checkLength(password, PublicPasswordMinLength)
}

// checkLength checks that password has minLength to MaxPasswordLength code
// points.
func checkLength(password string, minLength int) error {
	n := utf8.RuneCountInString(password)
	if n < minLength {
		return &PasswordRuleError{Rule: PasswordTooShort, Limit: minLength}
	}
	if n > MaxPasswordLength {
		return &PasswordRuleError{Rule: PasswordTooLong, Limit: MaxPasswordLength}
	}
	return nil
}

// repeatsOneRune reports whether s is one code point repeated.
func repeatsOneRune(s string) bool {
	first, size := utf8.DecodeRuneInString(s)
	for _, r := range s[size:] {
		if r != first {
			return false
		}
	}
	return true
}

// Generated passwords.
const (
	// GeneratedPasswordLength is the length of a generated password.
	GeneratedPasswordLength = 16
	// generatedPasswordAlphabet holds the 57 letters and digits left after
	// removing the look-alikes I, O, l, 0 and 1.
	generatedPasswordAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
)

// GeneratePassword returns a random password of length characters from the
// 57 letters and digits of generatedPasswordAlphabet, chosen by rejection
// sampling of random bytes.
func GeneratePassword(length int) (string, error) {
	return randomString(rand.Reader, generatedPasswordAlphabet, length)
}

// Argon2Params are the cost parameters of an Argon2id hash.
type Argon2Params struct {
	Memory  uint32 // KiB
	Time    uint32
	Threads uint8
}

// Argon2id parameters and the bounds of the parameters a stored hash may
// have.
var (
	// UserArgon2 hashes user passwords.
	UserArgon2 = Argon2Params{Memory: 64 * 1024, Time: 3, Threads: 4}
	// PublicArgon2 hashes download and access passwords.
	PublicArgon2 = Argon2Params{Memory: 19 * 1024, Time: 2, Threads: 1}
)

const (
	argon2SaltBytes = 16
	argon2KeyBytes  = 32
	// argon2Prefix starts every stored Argon2id hash.
	argon2Prefix = "$argon2id$"
	// Bounds of a stored hash; a hash outside them never matches.
	minArgon2Memory  = 8
	maxArgon2Memory  = 1 << 20
	maxArgon2Time    = 10
	maxArgon2Threads = 16
	minArgon2Salt    = 8
	maxArgon2Salt    = 64
	minArgon2Key     = 16
	maxArgon2Key     = 64
)

// argon2Hash is a parsed PHC string of Argon2id.
type argon2Hash struct {
	params Argon2Params
	salt   []byte
	key    []byte
}

// encode returns the PHC string
// $argon2id$v=19$m=<m>,t=<t>,p=<p>$<salt>$<hash> with standard base64
// without padding.
func (h argon2Hash) encode() string {
	enc := base64.RawStdEncoding
	return fmt.Sprintf("%sv=%d$m=%d,t=%d,p=%d$%s$%s", argon2Prefix, argon2.Version,
		h.params.Memory, h.params.Time, h.params.Threads, enc.EncodeToString(h.salt), enc.EncodeToString(h.key))
}

// parseArgon2Hash parses a PHC string of Argon2id version 19 whose
// parameters, salt and hash length are within the bounds.
func parseArgon2Hash(s string) (argon2Hash, error) {
	invalid := errors.New("not an Argon2id hash")
	rest, ok := strings.CutPrefix(s, argon2Prefix)
	if !ok {
		return argon2Hash{}, invalid
	}
	parts := strings.Split(rest, "$")
	if len(parts) != 4 || parts[0] != "v="+strconv.Itoa(argon2.Version) {
		return argon2Hash{}, invalid
	}
	params := strings.Split(parts[1], ",")
	if len(params) != 3 {
		return argon2Hash{}, invalid
	}
	m, okM := phcUint(params[0], "m=", minArgon2Memory, maxArgon2Memory)
	t, okT := phcUint(params[1], "t=", 1, maxArgon2Time)
	p, okP := phcUint(params[2], "p=", 1, maxArgon2Threads)
	if !okM || !okT || !okP || m < 8*p {
		return argon2Hash{}, invalid
	}
	salt, err := decodeHashBase64(parts[2])
	if err != nil || len(salt) < minArgon2Salt || len(salt) > maxArgon2Salt {
		return argon2Hash{}, invalid
	}
	key, err := decodeHashBase64(parts[3])
	if err != nil || len(key) < minArgon2Key || len(key) > maxArgon2Key {
		return argon2Hash{}, invalid
	}
	return argon2Hash{params: Argon2Params{Memory: uint32(m), Time: uint32(t), Threads: uint8(p)}, salt: salt, key: key}, nil
}

// decodeHashBase64 decodes a salt or hash of a stored password hash: strict
// standard base64 without padding or line breaks.
func decodeHashBase64(s string) ([]byte, error) {
	if strings.ContainsAny(s, "\r\n") {
		return nil, errors.New("line break in base64")
	}
	return base64.RawStdEncoding.Strict().DecodeString(s)
}

// phcUint reads "<name><decimal>" with a value from lo to hi and no leading
// zero.
func phcUint(s, name string, lo, hi uint64) (uint64, bool) {
	digits, ok := strings.CutPrefix(s, name)
	if !ok || digits == "" || (len(digits) > 1 && digits[0] == '0') {
		return 0, false
	}
	v, err := strconv.ParseUint(digits, 10, 32)
	return v, err == nil && v >= lo && v <= hi
}

// derive computes the Argon2id key of password with the parameters and salt
// of h and the length of its key.
func (h argon2Hash) derive(password string) []byte {
	return argon2.IDKey([]byte(password), h.salt, h.params.Time, h.params.Memory, h.params.Threads, uint32(len(h.key)))
}

// Slots of concurrent Argon2id computations.
const (
	// UserPasswordSlots bounds the concurrent hashes of user passwords.
	UserPasswordSlots = 2
	// PublicPasswordSlots bounds the concurrent hashes of download and
	// access passwords, legacy hashes included.
	PublicPasswordSlots = 4
	// PasswordSlotWait is the longest wait for a free slot.
	PasswordSlotWait = 3 * time.Second
	// PasswordBusyRetryAfter is the Retry-After, in seconds, of a request
	// that found no free slot.
	PasswordBusyRetryAfter = 5
)

// ErrPasswordBusy is returned when no hashing slot became free in time.
var ErrPasswordBusy = errors.New("all password hashing slots are busy")

// PasswordPool hashes and verifies passwords of one kind with its Argon2id
// parameters, at most a fixed number at a time.
type PasswordPool struct {
	params Argon2Params
	slots  chan struct{}
	// maxWaiting is how many requests may wait for a slot; more fail at
	// once.
	maxWaiting int
	wait       time.Duration

	mu      sync.Mutex
	waiting int

	dummyOnce sync.Once
	dummy     argon2Hash
}

// The pools of the process.
var (
	// UserPasswords hashes user passwords: login, re-authentication,
	// password changes, user creation, reissued passwords and the dummy
	// verification of logins without a password to check.
	UserPasswords = NewPasswordPool(UserArgon2, UserPasswordSlots, PasswordSlotWait)
	// PublicPasswords hashes download and access passwords and checks
	// legacy hashes.
	PublicPasswords = NewPasswordPool(PublicArgon2, PublicPasswordSlots, PasswordSlotWait)
)

// NewPasswordPool returns a pool that hashes with params, runs at most slots
// computations at a time, lets up to twice that many requests wait for a
// slot, and gives up waiting after wait.
func NewPasswordPool(params Argon2Params, slots int, wait time.Duration) *PasswordPool {
	return &PasswordPool{params: params, slots: make(chan struct{}, slots), maxWaiting: 2 * slots, wait: wait}
}

// Params returns the Argon2id parameters of new hashes of the pool.
func (p *PasswordPool) Params() Argon2Params {
	return p.params
}

// PasswordLease is one slot of a pool. Release it when the work is done;
// work that belongs together (checking the current password and hashing the
// new one) runs under one lease.
type PasswordLease struct {
	pool *PasswordPool
	once sync.Once
}

// Acquire takes a slot of the pool. It waits for a free slot for the wait of
// the pool at most, and fails at once with ErrPasswordBusy when too many
// requests are already waiting; it returns ctx.Err() when ctx ends first.
func (p *PasswordPool) Acquire(ctx context.Context) (*PasswordLease, error) {
	select {
	case p.slots <- struct{}{}:
		return p.lease(), nil
	default:
	}
	p.mu.Lock()
	if p.waiting >= p.maxWaiting {
		p.mu.Unlock()
		return nil, ErrPasswordBusy
	}
	p.waiting++
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.waiting--
		p.mu.Unlock()
	}()
	timer := time.NewTimer(p.wait)
	defer timer.Stop()
	select {
	case p.slots <- struct{}{}:
		return p.lease(), nil
	case <-timer.C:
		return nil, ErrPasswordBusy
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// lease records a taken slot.
func (p *PasswordPool) lease() *PasswordLease {
	activeLeases.add(1)
	return &PasswordLease{pool: p}
}

// Release frees the slot; later calls do nothing. When no slot of any pool
// is in use any more, the memory of the computations is returned to the OS.
func (l *PasswordLease) Release() {
	l.once.Do(func() {
		<-l.pool.slots
		if activeLeases.add(-1) == 0 {
			releaseHashMemory()
		}
	})
}

// Hash returns the PHC string of password with the parameters of the pool,
// a random 16-byte salt and a 32-byte hash.
func (l *PasswordLease) Hash(password string) (string, error) {
	salt := make([]byte, argon2SaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	h := argon2Hash{params: l.pool.params, salt: salt, key: make([]byte, argon2KeyBytes)}
	h.key = h.derive(password)
	return h.encode(), nil
}

// Verify reports whether password matches the PHC string encoded, computed
// with the parameters written in it. rehash reports a match whose hash does
// not use the parameters, salt length or hash length of the pool. A string
// that is not a valid Argon2id hash never matches.
func (l *PasswordLease) Verify(password, encoded string) (ok, rehash bool) {
	h, err := parseArgon2Hash(encoded)
	if err != nil {
		return false, false
	}
	if subtle.ConstantTimeCompare(h.derive(password), h.key) != 1 {
		return false, false
	}
	current := h.params == l.pool.params && len(h.salt) == argon2SaltBytes && len(h.key) == argon2KeyBytes
	return true, !current
}

// VerifyDummy computes a verification of password against a hash that
// nothing matches, made once per pool with the pool's parameters, so that a
// login without a password to check takes the time of a real one.
func (l *PasswordLease) VerifyDummy(password string) {
	p := l.pool
	p.dummyOnce.Do(func() {
		salt, key := make([]byte, argon2SaltBytes), make([]byte, argon2KeyBytes)
		_, _ = rand.Read(salt)
		_, _ = rand.Read(key)
		p.dummy = argon2Hash{params: p.params, salt: salt, key: key}
	})
	_ = subtle.ConstantTimeCompare(p.dummy.derive(password), p.dummy.key)
}

// Legacy password hashes: a salted SHA-1 digest registered by the migration,
// wrapped in scrypt. The stored form is
// $sh-legacy-sha1-scrypt$v=1$ln=15,r=8,p=3$<salt>$<hash> with standard base64
// without padding, a 16-byte salt and a 32-byte hash. The legacy salt that
// the digest was made with is not part of it.
const (
	// LegacyHashPrefix starts every stored legacy password hash.
	LegacyHashPrefix = "$sh-legacy-sha1-scrypt$"
	// LegacySaltMissing is the ERROR logged once per process when a legacy
	// hash is checked without a legacy salt.
	LegacySaltMissing = "legacy password salt is missing"
	// legacyHashHead is the only version and parameters a legacy hash may
	// have.
	legacyHashHead  = LegacyHashPrefix + "v=1$ln=15,r=8,p=3$"
	legacyScryptN   = 1 << 15
	legacyScryptR   = 8
	legacyScryptP   = 3
	legacySaltBytes = 16
	legacyKeyBytes  = 32
)

// IsLegacyHash reports whether encoded is stored in the legacy form, which
// starts with LegacyHashPrefix; it may still be malformed.
func IsLegacyHash(encoded string) bool {
	return strings.HasPrefix(encoded, LegacyHashPrefix)
}

// legacyHash is a parsed legacy password hash.
type legacyHash struct {
	salt []byte
	key  []byte
}

// parseLegacyHash parses a legacy hash with exactly the version and
// parameters of legacyHashHead, a 16-byte salt and a 32-byte hash
// (decodeHashBase64).
func parseLegacyHash(s string) (legacyHash, error) {
	invalid := errors.New("not a legacy password hash")
	rest, ok := strings.CutPrefix(s, legacyHashHead)
	if !ok {
		return legacyHash{}, invalid
	}
	saltText, keyText, ok := strings.Cut(rest, "$")
	if !ok {
		return legacyHash{}, invalid
	}
	salt, err := decodeHashBase64(saltText)
	if err != nil || len(salt) != legacySaltBytes {
		return legacyHash{}, invalid
	}
	key, err := decodeHashBase64(keyText)
	if err != nil || len(key) != legacyKeyBytes {
		return legacyHash{}, invalid
	}
	return legacyHash{salt: salt, key: key}, nil
}

// derive computes the key of h for password, used as received, and
// legacySalt: scrypt of the lower-case hexadecimal SHA-1 of password
// followed by legacySalt. An scrypt failure, which the constant parameters
// never cause, returns nil, which matches no key.
func (h legacyHash) derive(password string, legacySalt []byte) []byte {
	d := sha1.New()
	d.Write([]byte(password))
	d.Write(legacySalt)
	inner := hex.AppendEncode(nil, d.Sum(nil))
	key, err := scrypt.Key(inner, h.salt, legacyScryptN, legacyScryptR, legacyScryptP, legacyKeyBytes)
	if err != nil {
		return nil
	}
	return key
}

// legacySaltReported records that LegacySaltMissing was logged.
var legacySaltReported atomic.Bool

// legacyCandidate parses encoded for a check of password with legacySalt.
// It reports false, without computing, for a password longer than
// MaxPasswordInputBytes, a hash that parseLegacyHash rejects and an empty
// legacySalt; the last logs LegacySaltMissing once per process.
func legacyCandidate(password, encoded string, legacySalt []byte) (legacyHash, bool) {
	if len(password) > MaxPasswordInputBytes {
		return legacyHash{}, false
	}
	h, err := parseLegacyHash(encoded)
	if err != nil {
		return legacyHash{}, false
	}
	if len(legacySalt) == 0 {
		if legacySaltReported.CompareAndSwap(false, true) {
			slog.Error(LegacySaltMissing)
		}
		return legacyHash{}, false
	}
	return h, true
}

// VerifyLegacy reports whether password, used as received without
// normalization, matches the legacy hash encoded made with legacySalt. On a
// match it also returns newHash, the Argon2id hash of the NFKC form of
// password with the parameters of the pool, which is to replace the legacy
// hash; newHash is "" when password fails NormalizePassword, and the legacy
// hash then stays. The inputs that legacyCandidate rejects never match.
func (l *PasswordLease) VerifyLegacy(password, encoded string, legacySalt []byte) (ok bool, newHash string) {
	h, ok := legacyCandidate(password, encoded, legacySalt)
	if !ok {
		return false, ""
	}
	return l.verifyLegacy(h, password, legacySalt)
}

// verifyLegacy checks password against the parsed legacy hash h and, on a
// match, hashes the NFKC form of password with the parameters of the pool
// (see VerifyLegacy).
func (l *PasswordLease) verifyLegacy(h legacyHash, password string, legacySalt []byte) (bool, string) {
	if subtle.ConstantTimeCompare(h.derive(password, legacySalt), h.key) != 1 {
		return false, ""
	}
	normalized, err := NormalizePassword(password)
	if err != nil {
		return true, ""
	}
	newHash, err := l.Hash(normalized)
	if err != nil {
		return true, ""
	}
	return true, newHash
}

// VerifyLegacy checks a legacy hash under a slot of the pool (see
// PasswordLease.VerifyLegacy). The inputs that never match return at once
// without taking a slot.
func (p *PasswordPool) VerifyLegacy(ctx context.Context, password, encoded string, legacySalt []byte) (ok bool, newHash string, err error) {
	h, ok := legacyCandidate(password, encoded, legacySalt)
	if !ok {
		return false, "", nil
	}
	l, err := p.Acquire(ctx)
	if err != nil {
		return false, "", err
	}
	defer l.Release()
	ok, newHash = l.verifyLegacy(h, password, legacySalt)
	return ok, newHash, nil
}

// Hash hashes password under a slot of the pool (see PasswordLease.Hash).
func (p *PasswordPool) Hash(ctx context.Context, password string) (string, error) {
	l, err := p.Acquire(ctx)
	if err != nil {
		return "", err
	}
	defer l.Release()
	return l.Hash(password)
}

// Verify checks password under a slot of the pool (see
// PasswordLease.Verify).
func (p *PasswordPool) Verify(ctx context.Context, password, encoded string) (ok, rehash bool, err error) {
	l, err := p.Acquire(ctx)
	if err != nil {
		return false, false, err
	}
	defer l.Release()
	ok, rehash = l.Verify(password, encoded)
	return ok, rehash, nil
}

// VerifyDummy runs the dummy verification under a slot of the pool (see
// PasswordLease.VerifyDummy).
func (p *PasswordPool) VerifyDummy(ctx context.Context, password string) error {
	l, err := p.Acquire(ctx)
	if err != nil {
		return err
	}
	defer l.Release()
	l.VerifyDummy(password)
	return nil
}

// leaseCounter counts the slots in use across the pools.
type leaseCounter struct {
	mu sync.Mutex
	n  int
}

// add changes the count by d and returns the new count.
func (c *leaseCounter) add(d int) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n += d
	return c.n
}

var activeLeases leaseCounter

// hashMemory coalesces the returns of hashing memory to the OS: one
// goroutine runs at a time, and a request made while it runs makes it run
// once more.
var hashMemory struct {
	mu      sync.Mutex
	running bool
	again   bool
}

// releaseHashMemory returns the memory of finished Argon2id computations to
// the OS in a short-lived goroutine. An idle server then holds no garbage
// whose gradual return would wake it up.
func releaseHashMemory() {
	m := &hashMemory
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running {
		m.again = true
		return
	}
	m.running = true
	go func() {
		for {
			debug.FreeOSMemory()
			m.mu.Lock()
			if !m.again {
				m.running = false
				m.mu.Unlock()
				return
			}
			m.again = false
			m.mu.Unlock()
		}
	}()
}
