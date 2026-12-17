package services

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
	"secure_hands/app/modules/storage"
)

// Limits and lifetimes of the public downloads.
const (
	// UnlockTokenSeconds is the lifetime of an unlock token.
	UnlockTokenSeconds = 15 * 60
	// ResumeTokenSeconds is the lifetime of a resume permit.
	ResumeTokenSeconds = 6 * 3600
	// tokenSkew is the tolerance on the lifetime of a token.
	tokenSkew = 60
	// MaxAnonymousDownloads is the most simultaneous downloads of /dl and
	// /i from one IP.
	MaxAnonymousDownloads = 8
	// downloadsKind is params.kind of concurrency_limited for them.
	downloadsKind = "downloads"
	// HotlinkMaxAge is the longest cache lifetime of an unlimited hotlink.
	HotlinkMaxAge = 300
	// Cookie name prefixes of the unlock tokens and the resume permits.
	UnlockCookiePrefix = "sh_unlock_"
	ResumeCookiePrefix = "sh_resume_"
	// tokenKindUnlock and tokenKindResume are the kinds in the MAC input.
	tokenKindUnlock = "unlock"
	tokenKindResume = "resume"
)

// The rate limits of the public routes.
var (
	// tokenMissRule: more than 30 unknown tokens from one IP within a
	// minute block the public routes for that IP for 5 minutes.
	tokenMissRule = security.WindowRule{Max: 31, Window: time.Minute, Block: 5 * time.Minute}
	// unlockTargetRule: 100 failed unlocks of one file within 24 hours
	// suspend its unlocking for 15 minutes.
	unlockTargetRule = security.WindowRule{Max: 100, Window: 24 * time.Hour, Block: 15 * time.Minute}
	// unlockIPRule: 30 failed unlocks from one IP within an hour block it
	// until the hour ends.
	unlockIPRule = security.WindowRule{Max: 30, Window: time.Hour}
)

// Backoff of the failed unlocks of one IP on one file: after
// unlockPairFailures failures it waits unlockPairBlock, doubled on each
// further failure up to unlockPairMaxBlock; a success clears it.
const (
	unlockPairFailures = 5
	unlockPairBlock    = 30 * time.Second
	unlockPairMaxBlock = 15 * time.Minute
)

// Errors of the public routes.
var (
	ErrPasswordRequired  = NewError(CodePasswordRequired, "the file needs its password")
	ErrPasswordIncorrect = NewError(CodePasswordIncorrect, "the password is not correct")
	// ErrShareRedirect asks a browser to open the download page instead.
	ErrShareRedirect = errors.New("open the download page")
	errStorage       = NewError(CodeStorageUnavailable, "the storage is not available")
	// errIntegrity answers a content that fails its integrity check before
	// anything was sent; it says nothing about the cause.
	errIntegrity = NewError(CodeInternalError, "internal error")
	errNoRange   = NewError(CodeRangeNotSatisfiable, "the range is outside the file")
)

// downloadLimits are the counters of the public routes, in memory.
type downloadLimits struct {
	misses  *security.WindowLimiter
	targets *security.WindowLimiter
	ips     *security.WindowLimiter

	mu     sync.Mutex
	active map[string]int
	pairs  map[string]*unlockPair
}

// unlockPair is the backoff of one IP on one file.
type unlockPair struct {
	failures     int
	blockedUntil time.Time
}

func newDownloadLimits() *downloadLimits {
	return &downloadLimits{
		misses:  security.NewWindowLimiter(security.RateLimitRecords),
		targets: security.NewWindowLimiter(security.RateLimitRecords),
		ips:     security.NewWindowLimiter(security.RateLimitRecords),
		active:  map[string]int{}, pairs: map[string]*unlockPair{},
	}
}

// acquire takes one download slot of the IP key, or returns
// concurrency_limited.
func (l *downloadLimits) acquire(key string) (func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active[key] >= MaxAnonymousDownloads {
		return nil, ConcurrencyLimited(MaxAnonymousDownloads, downloadsKind)
	}
	l.active[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.active[key]--; l.active[key] <= 0 {
				delete(l.active, key)
			}
		})
	}, nil
}

// pairWait returns how long the IP waits before it may try the file again.
func (l *downloadLimits) pairWait(key string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if p := l.pairs[key]; p != nil && now.Before(p.blockedUntil) {
		return p.blockedUntil.Sub(now)
	}
	return 0
}

// pairFailed counts a failure of the pair key at now.
func (l *downloadLimits) pairFailed(key string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.pairs) >= security.RateLimitRecords {
		for k, p := range l.pairs {
			if !now.Before(p.blockedUntil.Add(unlockPairMaxBlock)) {
				delete(l.pairs, k)
			}
		}
	}
	p := l.pairs[key]
	if p == nil {
		if len(l.pairs) >= security.RateLimitRecords {
			return
		}
		p = &unlockPair{}
		l.pairs[key] = p
	}
	p.failures++
	if n := p.failures - unlockPairFailures; n >= 0 {
		block := unlockPairBlock << min(n, 10)
		p.blockedUntil = now.Add(min(block, unlockPairMaxBlock))
	}
}

// pairSucceeded clears the pair key.
func (l *downloadLimits) pairSucceeded(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.pairs, key)
}

// checkMisses returns rate_limited while the IP is blocked for unknown
// tokens.
func (s *Files) checkMisses(ip netip.Addr) error {
	if wait := s.limits.misses.Blocked(security.IPKey(ip), s.now(), tokenMissRule); wait > 0 {
		return RateLimited(security.RetryAfterSeconds(wait))
	}
	return nil
}

// missed counts an unknown token from the IP.
func (s *Files) missed(ip netip.Addr) {
	if s.limits.misses.Add(security.IPKey(ip), s.now(), tokenMissRule) && s.AuthLog != nil {
		s.AuthLog.RateLimited(ip, AuthKindToken)
	}
}

// cookieID returns the 16 hexadecimal characters that name the cookies of
// the file or file request link with id, or "" without a keyring.
func (s *Files) cookieID(id int64) string {
	if s.keyring == nil {
		return ""
	}
	key, err := s.keyring.Derive(encryption.PurposeUnlock)
	if err != nil {
		return ""
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte("cookie-name|" + strconv.FormatInt(id, 10)))
	return hex.EncodeToString(m.Sum(nil)[:8])
}

// CookieName returns the name of the cookie of prefix for the file or
// file request link with id.
func (s *Files) CookieName(prefix string, id int64) string {
	return prefix + s.cookieID(id)
}

// tokenMAC returns the MAC of a token of kind for the target id at
// version.
func tokenMAC(key []byte, kind string, id, version int64, extra, iat, exp, nonce string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("secure_hands/v1/" + kind + "|" + strconv.FormatInt(id, 10) + "|" +
		strconv.FormatInt(version, 10) + "|" + extra + "|" + iat + "|" + exp + "|" + nonce))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// signedToken returns the token v1.<iat>.<exp>.<nonce>.<mac> of kind for
// the target id at version, with a random nonce.
func signedToken(key []byte, kind string, id, version int64, extra string, iat, exp int64) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	nonce := base64.RawURLEncoding.EncodeToString(b[:])
	at, until := strconv.FormatInt(iat, 10), strconv.FormatInt(exp, 10)
	return "v1." + at + "." + until + "." + nonce + "." + tokenMAC(key, kind, id, version, extra, at, until, nonce), nil
}

// parseSignedToken checks that value is a token of kind for the target id
// at version (signedToken) that has not expired at now, and returns its
// issue and expiry times.
func parseSignedToken(key []byte, kind string, id, version int64, extra, value string, now int64) (iat, exp int64, ok bool) {
	if value == "" || len(value) > 128 {
		return 0, 0, false
	}
	parts := strings.Split(value, ".")
	if len(parts) != 5 || parts[0] != "v1" || len(parts[3]) != 22 || len(parts[4]) != 43 {
		return 0, 0, false
	}
	iat, err1 := strconv.ParseInt(parts[1], 10, 64)
	exp, err2 := strconv.ParseInt(parts[2], 10, 64)
	if err1 != nil || err2 != nil || exp <= now || exp < iat {
		return 0, 0, false
	}
	want := tokenMAC(key, kind, id, version, extra, parts[1], parts[2], parts[3])
	if !hmac.Equal([]byte(want), []byte(parts[4])) {
		return 0, 0, false
	}
	return iat, exp, true
}

// signToken returns a token of kind for f, valid for life seconds from
// now (signedToken).
func (s *Files) signToken(purpose, kind string, f *models.File, extra string, now, life int64) (string, int64, error) {
	key, err := s.keyring.Derive(purpose)
	if err != nil {
		return "", 0, err
	}
	token, err := signedToken(key, kind, f.ID, f.PasswordVersion, extra, now, now+life)
	return token, now + life, err
}

// checkToken reports whether value is a valid token of kind for f at now
// with the lifetime life.
func (s *Files) checkToken(purpose, kind, value string, f *models.File, extra string, now, life int64) bool {
	if s.keyring == nil {
		return false
	}
	key, err := s.keyring.Derive(purpose)
	if err != nil {
		return false
	}
	iat, exp, ok := parseSignedToken(key, kind, f.ID, f.PasswordVersion, extra, value, now)
	return ok && exp <= iat+life+tokenSkew
}

// PublicRequest is a request of a public route: who sent it and the
// tokens it carries (the header value, else the cookie).
type PublicRequest struct {
	Token     string
	IP        netip.Addr
	UserAgent string
	Unlock    string
	Resume    string
	// Acceptance is the acceptance token of a file request link in the
	// X-SH-Acceptance-Token header; without it, the token is the
	// acceptance cookie of the link (Cookie).
	Acceptance string
	// Uploader is the uploader token of a file request link: the
	// X-SH-Uploader header, else the uploader cookie of the link.
	Uploader string
	// Browser is set for a navigation of a browser (Accept with
	// text/html).
	Browser bool
	// Head is set for HEAD.
	Head bool
	// Range and IfRange are the headers of the request.
	Range, IfRange string
	// Cookie returns the value of the cookie with a name, used when the
	// headers carry no unlock token, resume permit or acceptance token.
	Cookie func(name string) string
	// Outcome, when set, receives the file and the event of the request
	// for the access log.
	Outcome *PublicOutcome
}

// PublicOutcome is what a public request did: the file and the file
// request link it reached, its event of the access log, and the acceptance
// token of that link: a renewed one valid until AcceptanceExpires (UNIX
// seconds) for the X-SH-Acceptance-Token response header and the
// acceptance cookie, or AcceptanceStale when the acceptance cookie of the
// request holds a token that is not valid.
type PublicOutcome struct {
	FileID            int64
	FileRequestID     int64
	Event             string
	Acceptance        string
	AcceptanceExpires int64
	AcceptanceStale   bool
}

// note records the file and the event of req.
func (req *PublicRequest) note(f *models.File, event string) {
	if req.Outcome != nil {
		req.Outcome.FileID, req.Outcome.Event = f.ID, event
	}
}

// token returns the value of the header, else of the cookie of prefix of
// the file with id.
func (s *Files) token(req *PublicRequest, header, prefix string, id int64) string {
	if header != "" || req.Cookie == nil {
		return header
	}
	return req.Cookie(s.CookieName(prefix, id))
}

// shareRow returns the file of the share token in any state, rate_limited
// while the IP is blocked, and not_found for a token that is malformed or
// names no file, which counts against the IP.
func (s *Files) shareRow(ctx context.Context, req *PublicRequest) (models.File, error) {
	if err := s.checkMisses(req.IP); err != nil {
		return models.File{}, err
	}
	token, ok := security.ParseLinkToken(req.Token)
	var f models.File
	var err error
	if ok {
		f, err = models.GetFileByShareToken(ctx, s.db, token)
	}
	if !ok || errors.Is(err, sql.ErrNoRows) {
		s.missed(req.IP)
		return f, ErrNotFound
	}
	return f, err
}

// shareFile returns the usable file of the share token (shareRow); a file
// that is not usable is not_found without counting against the IP.
func (s *Files) shareFile(ctx context.Context, req *PublicRequest) (models.File, error) {
	f, err := s.shareRow(ctx, req)
	if err == nil && !models.FileUsable(&f, s.now().Unix()) {
		return f, ErrNotFound
	}
	return f, err
}

// unlocked reports whether req may read f: f has no password, or req
// carries a valid unlock token.
func (s *Files) unlocked(f *models.File, req *PublicRequest) bool {
	return f.PasswordHash == nil || s.checkToken(encryption.PurposeUnlock, tokenKindUnlock,
		s.token(req, req.Unlock, UnlockCookiePrefix, f.ID), f, "", s.now().Unix(), UnlockTokenSeconds)
}

// SharePage reports whether the download page of the token shows a usable
// file; rate_limited while the IP is blocked.
func (s *Files) SharePage(ctx context.Context, req PublicRequest) (bool, error) {
	_, err := s.shareFile(ctx, &req)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// PublicShare is the answer of GET /public/shares/{token} for a file
// without a password or unlocked; PasswordRequired is always false.
// E2EBlobMaxBytes is the largest end-to-end file that a browser saving
// through a Blob may download.
type PublicShare struct {
	PasswordRequired   bool          `json:"password_required"`
	Name               string        `json:"name"`
	Size               int64         `json:"size"`
	ContentType        string        `json:"content_type"`
	ExpiresAt          *i18n.UTCTime `json:"expires_at"`
	DownloadsRemaining *int64        `json:"downloads_remaining"`
	E2E                bool          `json:"e2e"`
	E2EHeader          *string       `json:"e2e_header"`
	E2EMeta            *string       `json:"e2e_meta"`
	DownloadURL        string        `json:"download_url"`
	E2EBlobMaxBytes    int64         `json:"e2e_blob_max_bytes"`
}

// PublicShareLocked is the answer for a file whose password is needed.
type PublicShareLocked struct {
	PasswordRequired bool `json:"password_required"`
}

// GetPublicShare returns the public view of the share token: only
// password_required while it is locked.
func (s *Files) GetPublicShare(ctx context.Context, req PublicRequest) (any, error) {
	f, err := s.shareFile(ctx, &req)
	if err != nil {
		return nil, err
	}
	if !s.unlocked(&f, &req) {
		return PublicShareLocked{PasswordRequired: true}, nil
	}
	out := PublicShare{
		Name: f.Name, Size: f.SizeBytes, ContentType: f.ContentType,
		ExpiresAt: optionalUTCTime(f.ExpiresAt), DownloadsRemaining: f.DownloadsRemaining, E2E: f.E2EMeta != nil,
		E2EMeta: base64Of(f.E2EMeta), DownloadURL: s.publicURL(ctx) + "/dl/" + *f.ShareToken,
		E2EBlobMaxBytes: s.snapshot(ctx).Int(settings.E2EBlobFallbackMaxBytes),
	}
	if f.E2EMeta != nil {
		blob, err := models.GetBlob(ctx, s.db, f.BlobID)
		if err != nil {
			return nil, err
		}
		out.E2EHeader = base64Of(blob.E2EHeader)
	}
	return out, nil
}

// base64Of returns b in base64url without padding, or nil for nil.
func base64Of(b []byte) *string {
	if b == nil {
		return nil
	}
	v := base64.RawURLEncoding.EncodeToString(b)
	return &v
}

// ShareUnlocked is the answer of POST /public/shares/{token}/unlock.
type ShareUnlocked struct {
	UnlockToken string       `json:"unlock_token"`
	ExpiresAt   i18n.UTCTime `json:"expires_at"`
	// FileID names the cookie of the token.
	FileID int64 `json:"-"`
}

// UnlockShare checks the download password of the share token and returns
// an unlock token. Failures are limited per IP and file (backoff), per
// file (suspension, audited) and per IP.
func (s *Files) UnlockShare(ctx context.Context, req PublicRequest, password string) (ShareUnlocked, error) {
	f, err := s.shareFile(ctx, &req)
	if err != nil {
		return ShareUnlocked{}, err
	}
	if f.PasswordHash == nil {
		token, exp, err := s.signToken(encryption.PurposeUnlock, tokenKindUnlock, &f, "", s.now().Unix(), UnlockTokenSeconds)
		return ShareUnlocked{UnlockToken: token, ExpiresAt: utcTime(exp), FileID: f.ID}, err
	}
	now := s.now()
	ipKey := security.IPKey(req.IP)
	pairKey := ipKey + " " + strconv.FormatInt(f.ID, 10)
	target := strconv.FormatInt(f.ID, 10)
	wait := max(s.limits.pairWait(pairKey, now), s.limits.targets.Blocked(target, now, unlockTargetRule),
		s.limits.ips.Blocked(ipKey, now, unlockIPRule))
	if wait > 0 {
		return ShareUnlocked{}, RateLimited(security.RetryAfterSeconds(wait))
	}
	ok := false
	if security.IsLegacyHash(*f.PasswordHash) {
		if ok, err = s.verifyLegacyPassword(ctx, &f, password); err != nil {
			return ShareUnlocked{}, passwordPoolError(err)
		}
	} else if p, err := security.NormalizePassword(password); err == nil {
		ok, _, err = s.passwords.Verify(ctx, p, *f.PasswordHash)
		if err != nil {
			return ShareUnlocked{}, passwordPoolError(err)
		}
	}
	if !ok {
		s.unlockFailed(ctx, &f, &req, pairKey, target, ipKey, now)
		return ShareUnlocked{}, ErrPasswordIncorrect
	}
	s.limits.pairSucceeded(pairKey)
	token, exp, err := s.signToken(encryption.PurposeUnlock, tokenKindUnlock, &f, "", now.Unix(), UnlockTokenSeconds)
	return ShareUnlocked{UnlockToken: token, ExpiresAt: utcTime(exp), FileID: f.ID}, err
}

// verifyLegacyPassword checks password, as received, against the legacy
// hash of f with the legacy salt of the settings (compat.legacy_password_salt;
// none when it is not set or does not open, which fails the check). On a
// match the hash is replaced by the Argon2id hash of the NFKC form of
// password, keeping the password version, so that the unlock tokens already
// issued stay valid; a failed replacement is logged, the check still
// succeeds, and the next match tries again.
func (s *Files) verifyLegacyPassword(ctx context.Context, f *models.File, password string) (bool, error) {
	var salt []byte
	if s.keyring != nil {
		if opened, err := s.snapshot(ctx).OpenSecret(settings.CompatLegacyPasswordSalt, s.keyring); err == nil {
			salt = opened
		}
	}
	ok, newHash, err := s.passwords.VerifyLegacy(ctx, password, *f.PasswordHash, salt)
	if err != nil || !ok || newHash == "" {
		return ok, err
	}
	if _, err := models.ReplaceFilePasswordHash(context.WithoutCancel(ctx), s.db, f.ID, *f.PasswordHash, newHash); err != nil {
		slog.Warn("failed to replace a legacy password hash", "file_id", f.ID, "error", err)
	}
	return true, nil
}

// unlockFailed records a wrong password for f from req.
func (s *Files) unlockFailed(ctx context.Context, f *models.File, req *PublicRequest, pairKey, target, ipKey string, now time.Time) {
	s.limits.pairFailed(pairKey, now)
	if s.AuthLog != nil {
		s.AuthLog.Failure(req.IP, AuthKindUnlock)
	}
	if s.limits.ips.Add(ipKey, now, unlockIPRule) && s.AuthLog != nil {
		s.AuthLog.RateLimited(req.IP, AuthKindUnlock)
	}
	s.logAccess(ctx, models.EventFileUnlockFailed, f, req)
	req.note(f, models.EventFileUnlockFailed)
	if s.limits.targets.Add(target, now, unlockTargetRule) {
		slog.Warn("unlocking of a file suspended after repeated failures", "file_id", f.ID)
		err := s.audit.inTx(context.WithoutCancel(ctx), s.db, func(tx *sql.Tx, b *auditBatch) error {
			return b.add(ctx, tx, nil, AuditEvent{Action: ActionFileUnlockSuspended, TargetType: TargetFile, TargetID: f.ID})
		})
		if err != nil {
			slog.Warn("failed to audit a suspended unlock", "file_id", f.ID, "error", err)
		}
	}
}

// logAccess writes the access_logs row of event on f from req.
func (s *Files) logAccess(ctx context.Context, event string, f *models.File, req *PublicRequest) {
	mode := s.snapshot(ctx).String(settings.LogsIPMode)
	row := models.AccessLog{
		OccurredAt: s.now().Unix(), Event: event, FileID: &f.ID, IP: RecordedIP(req.IP, mode),
		UserAgent: RecordedUserAgent(req.UserAgent, mode, auditUserAgentRunes),
	}
	if f.E2EMeta == nil {
		row.FileName = &f.Name
	}
	if err := models.InsertAccessLog(context.WithoutCancel(ctx), s.db, &row); err != nil {
		slog.Warn("failed to write an access log row", "event", event, "error", err)
	}
}

// ByteRange is the part of a file a response sends.
type ByteRange struct {
	Start, End int64 // inclusive
	Partial    bool
}

// rangeKind is the result of reading a Range header.
type rangeKind int

const (
	rangeNone rangeKind = iota
	rangeSingle
	rangeMulti
	rangeUnsatisfiable
)

// parseRange reads the Range header h of a file of size bytes. A header
// that is not a byte range is ignored; several ranges are rangeMulti; a
// range that starts at or after the end is rangeUnsatisfiable.
func parseRange(h string, size int64) (ByteRange, rangeKind) {
	full := ByteRange{Start: 0, End: size - 1}
	spec, ok := strings.CutPrefix(strings.TrimSpace(h), "bytes=")
	if h == "" || !ok {
		return full, rangeNone
	}
	if strings.Contains(spec, ",") {
		return full, rangeMulti
	}
	first, last, ok := strings.Cut(strings.TrimSpace(spec), "-")
	if !ok {
		return full, rangeNone
	}
	if first == "" {
		n, err := strconv.ParseInt(last, 10, 64)
		if err != nil || n < 0 {
			return full, rangeNone
		}
		if n == 0 || size == 0 {
			return full, rangeUnsatisfiable
		}
		return ByteRange{Start: max(0, size-n), End: size - 1, Partial: true}, rangeSingle
	}
	start, err := strconv.ParseInt(first, 10, 64)
	if err != nil || start < 0 {
		return full, rangeNone
	}
	end := size - 1
	if last != "" {
		if end, err = strconv.ParseInt(last, 10, 64); err != nil || end < start {
			return full, rangeNone
		}
		end = min(end, size-1)
	}
	if start >= size {
		return full, rangeUnsatisfiable
	}
	return ByteRange{Start: start, End: end, Partial: true}, rangeSingle
}

// countsDownload reports whether a GET of a share with the range r (and
// the kind of its Range header) consumes a download: no range, several
// ranges, a range from 0, or a later range without a valid resume permit.
func countsDownload(r ByteRange, kind rangeKind, resumed bool) bool {
	return kind != rangeSingle || r.Start == 0 || !resumed
}

// fileETag returns the ETag of the content of f: its id and its blob id.
func fileETag(f *models.File) string {
	return `"` + strconv.FormatInt(f.ID, 10) + "-" + strconv.FormatInt(f.BlobID, 10) + `"`
}

// Delivery is a file content ready to be sent: the opened object, the
// part to send and the headers it needs. Close it once sent.
type Delivery struct {
	File        models.File
	Object      storage.Object
	ContentType string
	Range       ByteRange
	ETag        string
	// Resume is a new resume permit (sent as a cookie and X-SH-Resume).
	Resume string
	// MaxAge is the cache lifetime of an unlimited hotlink; 0 is no-store.
	MaxAge int64
	// Redirect, when set, is the presigned URL of the stored object to
	// send the client to (302) instead of the content; Object is nil.
	Redirect string
	// done records the transfer: the bytes sent and whether all of them
	// were.
	done    func(sent int64, complete bool)
	release func()
}

// Finish records the end of the transfer of sent bytes.
func (d *Delivery) Finish(sent int64, complete bool) {
	if d.done != nil {
		d.done(sent, complete)
		d.done = nil
	}
}

// Close closes the object and frees the download slot.
func (d *Delivery) Close() {
	if d.Object != nil {
		_ = d.Object.Close()
	}
	if d.release != nil {
		d.release()
	}
}

// RangeError is the answer to a range that starts after the end: the size
// for Content-Range.
type RangeError struct {
	Answer *Error
	Size   int64
}

// Error returns the message of the answer.
func (e *RangeError) Error() string {
	return e.Answer.Message
}

// Unwrap returns the answer, range_not_satisfiable.
func (e *RangeError) Unwrap() error {
	return e.Answer
}

// openContent opens the content of f: the stored object, or, for a blob
// encrypted on the server, a reader of its plaintext (decryptedObject). The
// storage failing is storage_unavailable. An encrypted blob whose data key,
// key commitment or stored size does not match is an integrity failure
// (integrityFailure) answered with internal_error.
func (s *Files) openContent(ctx context.Context, f *models.File) (storage.Object, error) {
	blob, err := models.GetBlob(ctx, s.db, f.BlobID)
	if err != nil {
		return nil, err
	}
	backend, err := s.backends.Get(ctx, blob.StorageBackendID)
	if err != nil {
		slog.Error("failed to open the storage of a file", "file_id", f.ID, "backend", blob.StorageBackendID, "error", err)
		return nil, errStorage
	}
	obj, err := backend.Open(ctx, blob.ObjectKey)
	if err != nil {
		slog.Error("failed to open a stored object", "file_id", f.ID, "error", err)
		return nil, errStorage
	}
	if blob.ServerHeader == nil {
		return obj, nil
	}
	d, err := s.decrypting(ctx, &blob, f.ID, obj)
	if err != nil {
		_ = obj.Close()
		return nil, err
	}
	return d, nil
}

// decryptedObject is the plaintext of a stored object encrypted on the
// server; Size is the plaintext size and Close closes the object.
type decryptedObject struct {
	*encryption.SHC1Reader
	obj storage.Object
}

func (o *decryptedObject) Close() error {
	return o.obj.Close()
}

// decrypting returns the plaintext reader of obj, the object of blob, which
// is encrypted on the server, delivered as the file fileID. The data key is
// unwrapped for the blob, the key commitment and the stored size are
// checked first; a chunk that fails later is reported once through
// integrityFailure.
func (s *Files) decrypting(ctx context.Context, blob *models.Blob, fileID int64, obj storage.Object) (storage.Object, error) {
	if s.keyring == nil {
		return nil, errors.New("server-side encryption needs secret.key")
	}
	dek, err := s.keyring.UnwrapDataKey(encryption.DataKeyTableBlobs, blob.ID, blob.WrappedDEK)
	if errors.Is(err, encryption.ErrDataKey) {
		return nil, s.integrityFailure(ctx, blob.ID, fileID, -1, err)
	}
	if err != nil {
		return nil, err
	}
	c, err := encryption.NewSHC1Cipher(blob.ServerHeader, dek)
	if err != nil {
		return nil, s.integrityFailure(ctx, blob.ID, fileID, -1, err)
	}
	if obj.Size() != blob.StoredSize {
		return nil, s.integrityFailure(ctx, blob.ID, fileID, -1, encryption.ErrSizeMismatch)
	}
	r, err := encryption.NewSHC1Reader(c, obj, blob.StoredSize, blob.ContentSize)
	if err != nil {
		return nil, s.integrityFailure(ctx, blob.ID, fileID, -1, err)
	}
	r.OnFailure = func(chunk int64, err error) {
		_ = s.integrityFailure(ctx, blob.ID, fileID, chunk, err)
	}
	return &decryptedObject{SHC1Reader: r, obj: obj}, nil
}

// integrityFailure records that the blob blobID, delivered as the file
// fileID, failed its integrity check with cause at chunk (-1 for the checks
// before the first chunk): an ERROR log line and the audit event
// blob.integrity_failure. It returns errIntegrity.
func (s *Files) integrityFailure(ctx context.Context, blobID, fileID, chunk int64, cause error) error {
	details := map[string]any{"file_id": fileID, "reason": failureKind(cause)}
	if chunk >= 0 {
		details["chunk"] = chunk
	}
	slog.Error("stored content failed its integrity check", "blob", blobID, "chunk", chunk,
		"file_id", fileID, "error", cause)
	err := s.audit.Record(context.WithoutCancel(ctx), s.db, nil, AuditEvent{
		Action: ActionBlobIntegrityFailure, TargetType: TargetBlob, TargetID: blobID, Failure: true, Details: details,
	})
	if err != nil {
		slog.Error("failed to record an integrity failure", "blob", blobID, "error", err)
	}
	return errIntegrity
}

// failureKind returns the name of the failure kind of an integrity failure:
// the SHC1 kind, or data_key for a wrapped data key that does not open.
func failureKind(err error) string {
	var se encryption.StreamError
	if errors.As(err, &se) {
		return string(se)
	}
	return "data_key"
}

// checkFirstChunk opens, for content encrypted on the server, the chunk
// that holds the offset start, so that a failure is answered before the
// response headers: an integrity failure is internal_error, and failing to
// read the object storage_unavailable.
func checkFirstChunk(obj storage.Object, start int64) error {
	d, ok := obj.(*decryptedObject)
	if !ok {
		return nil
	}
	err := d.Check(start)
	var se encryption.StreamError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &se):
		return errIntegrity
	}
	slog.Error("failed to read a stored object", "error", err)
	return errStorage
}

// resolveRange applies the Range and If-Range of req to f: a range that
// cannot be met is a *RangeError.
func resolveRange(req *PublicRequest, f *models.File) (ByteRange, rangeKind, error) {
	h := req.Range
	if req.IfRange != "" && req.IfRange != fileETag(f) {
		h = ""
	}
	r, kind := parseRange(h, f.SizeBytes)
	if kind == rangeUnsatisfiable {
		return r, kind, &RangeError{Answer: errNoRange, Size: f.SizeBytes}
	}
	if kind == rangeMulti {
		r = ByteRange{End: f.SizeBytes - 1}
	}
	return r, kind, nil
}

// DownloadShare prepares GET or HEAD /dl/{token}. A browser is sent to the
// download page (ErrShareRedirect, and ErrNotFound or ErrPasswordRequired
// for the reason) for a file that is locked, unusable or end-to-end
// encrypted. A GET that counts (countsDownload) consumes one download once
// the object opened, and returns a new resume permit. A file that expired
// or has no downloads left, but is neither deleted nor received, still
// sends the rest of a download to a request that resumes it (resumes);
// such a request counts nothing.
func (s *Files) DownloadShare(ctx context.Context, req PublicRequest) (*Delivery, error) {
	f, err := s.shareRow(ctx, &req)
	if err != nil {
		return nil, err
	}
	if !models.FileUsable(&f, s.now().Unix()) && (f.DeletedAt != nil || f.Received || !s.resumes(&req, &f)) {
		return nil, ErrNotFound
	}
	if !s.unlocked(&f, &req) {
		if req.Browser {
			s.logAccess(ctx, models.EventFileDownloadRedirected, &f, &req)
			req.note(&f, models.EventFileDownloadRedirected)
		}
		return nil, ErrPasswordRequired
	}
	if req.Browser && f.E2EMeta != nil {
		s.logAccess(ctx, models.EventFileDownloadRedirected, &f, &req)
		req.note(&f, models.EventFileDownloadRedirected)
		return nil, ErrShareRedirect
	}
	release, err := s.limits.acquire(security.IPKey(req.IP))
	if err != nil {
		return nil, err
	}
	d, err := s.deliverShare(ctx, &req, f, release)
	if err != nil {
		release()
	}
	return d, err
}

// resumePermitted reports whether req carries a valid resume permit of f
// (the header, else the cookie): one issued for its blob and password
// version within ResumeTokenSeconds.
func (s *Files) resumePermitted(req *PublicRequest, f *models.File) bool {
	return s.checkToken(encryption.PurposeResume, tokenKindResume, s.token(req, req.Resume, ResumeCookiePrefix, f.ID), f,
		strconv.FormatInt(f.BlobID, 10), s.now().Unix(), ResumeTokenSeconds)
}

// resumes reports whether req asks for the rest of a download of f: one
// range that starts after 0 (after If-Range) and a valid resume permit.
func (s *Files) resumes(req *PublicRequest, f *models.File) bool {
	r, kind, err := resolveRange(req, f)
	return err == nil && kind == rangeSingle && r.Start > 0 && s.resumePermitted(req, f)
}

// deliverShare opens f for req and consumes a download when it counts. A
// GET of a file that redirectURL can send is answered with its presigned
// URL instead (redirectShare).
func (s *Files) deliverShare(ctx context.Context, req *PublicRequest, f models.File, release func()) (*Delivery, error) {
	r, kind, err := resolveRange(req, &f)
	if err != nil {
		return nil, err
	}
	resumed := s.resumePermitted(req, &f)
	if !req.Head {
		url, err := s.redirectURL(ctx, &f)
		if err != nil {
			return nil, err
		}
		if url != "" {
			return s.redirectShare(ctx, req, f, countsDownload(r, kind, resumed), url, release)
		}
	}
	obj, err := s.openContent(ctx, &f)
	if err != nil {
		return nil, err
	}
	d := &Delivery{File: f, Object: obj, ContentType: servedType(&f), Range: r, ETag: fileETag(&f), release: release}
	if req.Head {
		return d, nil
	}
	if err := checkFirstChunk(obj, r.Start); err != nil {
		_ = obj.Close()
		return nil, err
	}
	counted := countsDownload(r, kind, resumed)
	if counted {
		if err := s.consume(ctx, d); err != nil {
			d.Close()
			return nil, err
		}
		if s.keyring != nil {
			d.Resume, _, err = s.signToken(encryption.PurposeResume, tokenKindResume, &f,
				strconv.FormatInt(f.BlobID, 10), s.now().Unix(), ResumeTokenSeconds)
			if err != nil {
				d.Close()
				return nil, err
			}
		}
	}
	req.note(&f, models.EventFileDownload)
	d.done = func(sent int64, _ bool) {
		s.logAccess(ctx, models.EventFileDownload, &f, req)
		s.addStat(models.UsageStat{Downloads: boolCount(counted), BytesSent: sent})
	}
	return d, nil
}

// redirectURL returns the presigned URL of the content of f when its
// storage delivers by redirect (S3 with delivery redirect) and f has no
// server-side encryption layer, no end-to-end encryption, no password and
// unlimited downloads; "" means the server sends the content itself. The
// URL fixes the response to an attachment named after f with the type
// application/octet-stream.
func (s *Files) redirectURL(ctx context.Context, f *models.File) (string, error) {
	if f.E2EMeta != nil || f.PasswordHash != nil || f.DownloadsRemaining != nil {
		return "", nil
	}
	blob, err := models.GetBlob(ctx, s.db, f.BlobID)
	if err != nil {
		return "", err
	}
	if blob.ServerHeader != nil || blob.StorageBackendID == models.LocalStorageBackendID {
		return "", nil
	}
	remote, err := s.backends.S3(ctx, blob.StorageBackendID)
	if err != nil {
		slog.Error("failed to open the storage of a file", "file_id", f.ID, "backend", blob.StorageBackendID, "error", err)
		return "", errStorage
	}
	if remote.Delivery() != storage.DeliveryRedirect {
		return "", nil
	}
	url, err := remote.PresignGet(ctx, blob.ObjectKey, security.ContentDisposition("attachment", f.Name))
	if err != nil {
		slog.Error("failed to presign a stored object", "file_id", f.ID, "error", err)
		return "", errStorage
	}
	return url, nil
}

// redirectShare answers req with the presigned URL of f. A request that
// counts consumes one download, writes file.download_redirected to the
// access log, adds one download (and no bytes) to the statistics and
// returns a new resume permit.
func (s *Files) redirectShare(ctx context.Context, req *PublicRequest, f models.File, counted bool, url string, release func()) (*Delivery, error) {
	d := &Delivery{File: f, Redirect: url, release: release}
	req.note(&f, models.EventFileDownloadRedirected)
	if !counted {
		return d, nil
	}
	if err := s.consume(ctx, d); err != nil {
		return nil, err
	}
	if s.keyring != nil {
		resume, _, err := s.signToken(encryption.PurposeResume, tokenKindResume, &f,
			strconv.FormatInt(f.BlobID, 10), s.now().Unix(), ResumeTokenSeconds)
		if err != nil {
			return nil, err
		}
		d.Resume = resume
	}
	s.logAccess(ctx, models.EventFileDownloadRedirected, &f, req)
	s.addStat(models.UsageStat{Downloads: 1})
	return d, nil
}

// boolCount returns 1 for true and 0 for false.
func boolCount(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// consume counts one download of the file of d; a file that is no longer
// usable is not_found.
func (s *Files) consume(ctx context.Context, d *Delivery) error {
	now := s.now().Unix()
	ok, err := models.CountFileDownload(ctx, s.db, d.File.ID, d.File.BlobID, now)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	if d.File.DownloadsRemaining != nil {
		if *d.File.DownloadsRemaining <= 1 {
			s.kick(now + models.FilePurgeDelay)
		}
		left := *d.File.DownloadsRemaining - 1
		d.File.DownloadsRemaining = &left
	}
	s.audit.Notify(ctx, fileEvent(&d.File))
	return nil
}

// servedType returns the Content-Type of the content of f.
func servedType(f *models.File) string {
	if f.E2EMeta != nil {
		return security.OctetStream
	}
	return security.ServedContentType(f.ContentType)
}

// Hotlink prepares GET or HEAD /i/{token}: only the part of the token
// before the first dot is matched. A file with a download limit (an image)
// is sent whole on GET and consumes one download; an unlimited file
// supports ranges and counts the GETs from the start. Every failure about
// the file or the settings is ErrNotFound.
func (s *Files) Hotlink(ctx context.Context, req PublicRequest) (*Delivery, error) {
	if err := s.checkMisses(req.IP); err != nil {
		return nil, err
	}
	snap := s.snapshot(ctx)
	token, _, _ := strings.Cut(req.Token, ".")
	token, ok := security.ParseLinkToken(token)
	var f models.File
	var err error
	if ok {
		f, err = models.GetFileByHotlinkToken(ctx, s.db, token)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if !ok || err != nil {
		s.missed(req.IP)
		return nil, ErrNotFound
	}
	now := s.now().Unix()
	_, video, _ := security.HotlinkFormat(f.ContentType, f.Name)
	if !snap.Bool(settings.HotlinkEnabled) || !models.FileUsable(&f, now) || hotlinkProblem(&f) != "" ||
		(video && !snap.Bool(settings.HotlinkAllowVideo)) {
		return nil, ErrNotFound
	}
	release, err := s.limits.acquire(security.IPKey(req.IP))
	if err != nil {
		return nil, err
	}
	limited := f.DownloadsRemaining != nil
	r, kind := ByteRange{End: f.SizeBytes - 1}, rangeNone
	if !limited {
		if r, kind, err = resolveRange(&req, &f); err != nil {
			release()
			return nil, err
		}
	}
	obj, err := s.openContent(ctx, &f)
	if err != nil {
		release()
		return nil, err
	}
	if !req.Head {
		if err := checkFirstChunk(obj, r.Start); err != nil {
			_ = obj.Close()
			release()
			return nil, err
		}
	}
	d := &Delivery{File: f, Object: obj, ContentType: servedType(&f), Range: r, ETag: fileETag(&f), release: release}
	if !limited {
		d.MaxAge = HotlinkMaxAge
		if f.ExpiresAt != nil {
			d.MaxAge = max(0, min(HotlinkMaxAge, *f.ExpiresAt-now))
		}
	}
	if req.Head {
		return d, nil
	}
	counted := limited || kind != rangeSingle || r.Start == 0
	if counted {
		if err := s.consume(ctx, d); err != nil {
			d.Close()
			return nil, err
		}
	}
	d.done = func(sent int64, _ bool) {
		s.addStat(models.UsageStat{Downloads: boolCount(counted), BytesSent: sent})
	}
	return d, nil
}

// FileContent prepares GET or HEAD /files/{id}/content for actor: the
// download right of the file, ranges, no download consumed. A GET from the
// start (no range, several ranges, or one range from 0) is audited
// (file.content_downloaded); a GET of a later range is not.
func (s *Files) FileContent(ctx context.Context, actor *Actor, id int64, req PublicRequest) (*Delivery, error) {
	f, rights, err := loadFile(ctx, s.db, actor, id)
	if err != nil {
		return nil, err
	}
	if err := rights.require(rights.download); err != nil {
		return nil, err
	}
	r, kind, err := resolveRange(&req, &f)
	if err != nil {
		return nil, err
	}
	obj, err := s.openContent(ctx, &f)
	if err != nil {
		return nil, err
	}
	d := &Delivery{File: f, Object: obj, ContentType: servedType(&f), Range: r, ETag: fileETag(&f)}
	if req.Head {
		return d, nil
	}
	if err := checkFirstChunk(obj, r.Start); err != nil {
		d.Close()
		return nil, err
	}
	d.done = func(sent int64, _ bool) { s.addStat(models.UsageStat{BytesSent: sent}) }
	if kind == rangeSingle && r.Start > 0 {
		return d, nil
	}
	err = s.audit.inTx(ctx, s.db, func(tx *sql.Tx, b *auditBatch) error {
		return b.add(ctx, tx, actor, AuditEvent{Action: ActionFileContentDownloaded, TargetType: TargetFile, TargetID: f.ID})
	})
	if err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

// FilePreview prepares GET /files/{id}/preview for actor: an image of a
// hotlink format that the actor may see, sent inline; other files are
// forbidden.
func (s *Files) FilePreview(ctx context.Context, actor *Actor, id int64) (*Delivery, error) {
	f, rights, err := loadFile(ctx, s.db, actor, id)
	if err != nil {
		return nil, err
	}
	_, video, ok := security.HotlinkFormat(f.ContentType, f.Name)
	if err := rights.require(rights.download && ok && !video && f.E2EMeta == nil); err != nil {
		return nil, err
	}
	obj, err := s.openContent(ctx, &f)
	if err != nil {
		return nil, err
	}
	if err := checkFirstChunk(obj, 0); err != nil {
		_ = obj.Close()
		return nil, err
	}
	return &Delivery{File: f, Object: obj, ContentType: servedType(&f), Range: ByteRange{End: f.SizeBytes - 1},
		ETag: fileETag(&f)}, nil
}
