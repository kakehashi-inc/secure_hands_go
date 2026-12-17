package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// The public routes of the links.
const (
	// AcceptanceTokenSeconds is how long an acceptance token lives after
	// its last use.
	AcceptanceTokenSeconds = 3600
	// AcceptanceMaxSeconds is how long an acceptance token lives at most
	// after the unlock that issued it.
	AcceptanceMaxSeconds = 86400
	// acceptanceRenewSeconds: a request with an acceptance token that has
	// less left gets a renewed one.
	acceptanceRenewSeconds = 1800
	// tokenKindAccept is the kind of the acceptance tokens in the MAC input.
	tokenKindAccept = "accept"
	// MaxPublicUploads is the most open sessions of links from one IP.
	MaxPublicUploads = 3
	// MaxCommentLength is the longest comment of a received file, in code
	// points.
	MaxCommentLength = 1000
	// AcceptanceCookiePrefix starts the name of the acceptance cookie of a
	// link (CookieName with the ID of the link).
	AcceptanceCookiePrefix = "sh_accept_"
	// UploaderCookiePrefix starts the name of the uploader cookie of a link.
	UploaderCookiePrefix = "sh_uploader_"
	// UploaderCookieSeconds is the Max-Age of the uploader cookie.
	UploaderCookieSeconds = 400 * 86400
	// myFilesCursorSort names the cursors of the uploader's file list.
	myFilesCursorSort = "my_files"
	commentField      = "comment"
	e2eMetaField      = "e2e_meta"
	e2eCommentField   = "e2e_comment"
	ifMatchField      = "If-Match"
)

// errRequestFull answers an uploader with files of a link that reached its
// file limit.
var errRequestFull = NewError(CodeRequestFull, "the link accepts no more files")

// The rate limits of the public routes of the links.
var (
	// publicUploadRule: 200 sessions of links created from one IP within
	// an hour block further ones until the hour ends.
	publicUploadRule = security.WindowRule{Max: 200, Window: time.Hour}
	// myFilesRule: 60 requests of the uploader's operations from one IP
	// within a minute block further ones until the minute ends.
	myFilesRule = security.WindowRule{Max: 60, Window: time.Minute}
)

// requestLimits are the counters of the public routes of the links, in
// memory: the unlocks (counted apart from those of the files), the
// creation of sessions, the uploader's operations and the open sessions of
// each IP.
type requestLimits struct {
	unlock  *downloadLimits
	uploads *security.WindowLimiter
	myFiles *security.WindowLimiter

	mu       sync.Mutex
	open     map[string][]int64
	reserved map[string]int
}

func newRequestLimits() *requestLimits {
	return &requestLimits{
		unlock:  newDownloadLimits(),
		uploads: security.NewWindowLimiter(security.RateLimitRecords),
		myFiles: security.NewWindowLimiter(security.RateLimitRecords),
		open:    map[string][]int64{}, reserved: map[string]int{},
	}
}

// reserveSession takes one of the MaxPublicUploads open sessions of the IP
// key, or returns concurrency_limited. The sessions of the key that are no
// longer open are dropped when the key is full, and those of every key
// when the keys reach security.RateLimitRecords. The returned function
// ends the reservation and records the session id when it is not 0.
func (s *Files) reserveSession(ctx context.Context, key string) (func(id int64), error) {
	l := s.requests
	l.mu.Lock()
	defer l.mu.Unlock()
	now := s.now().Unix()
	if _, ok := l.open[key]; !ok && len(l.open) >= security.RateLimitRecords {
		var all []int64
		for _, ids := range l.open {
			all = append(all, ids...)
		}
		open, err := models.ListOpenUploadIDs(ctx, s.db, all, now)
		if err != nil {
			return nil, err
		}
		for k, ids := range l.open {
			l.keep(k, ids, open)
		}
		if len(l.open) >= security.RateLimitRecords {
			return nil, ConcurrencyLimited(MaxPublicUploads, uploadsKind)
		}
	}
	if len(l.open[key])+l.reserved[key] >= MaxPublicUploads {
		open, err := models.ListOpenUploadIDs(ctx, s.db, l.open[key], now)
		if err != nil {
			return nil, err
		}
		l.keep(key, l.open[key], open)
		if len(l.open[key])+l.reserved[key] >= MaxPublicUploads {
			return nil, ConcurrencyLimited(MaxPublicUploads, uploadsKind)
		}
	}
	l.reserved[key]++
	if _, ok := l.open[key]; !ok {
		l.open[key] = nil
	}
	var once sync.Once
	return func(id int64) {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.reserved[key]--; l.reserved[key] <= 0 {
				delete(l.reserved, key)
			}
			if id != 0 {
				l.open[key] = append(l.open[key], id)
			} else if len(l.open[key]) == 0 && l.reserved[key] == 0 {
				delete(l.open, key)
			}
		})
	}, nil
}

// keep sets the sessions of key to those of ids that are in open; a key
// without sessions or reservations is dropped. l.mu is held.
func (l *requestLimits) keep(key string, ids, open []int64) {
	var kept []int64
	for _, id := range ids {
		if containsID(open, id) {
			kept = append(kept, id)
		}
	}
	if len(kept) == 0 && l.reserved[key] == 0 {
		delete(l.open, key)
		return
	}
	l.open[key] = kept
}

// containsID reports whether ids holds id.
func containsID(ids []int64, id int64) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

// UploaderCookieName returns the name, without the prefix of the site, of
// the uploader cookie of the link with the URL token: UploaderCookiePrefix
// and the first 8 bytes of the SHA-256 of the token in lower case, in
// hexadecimal.
func UploaderCookieName(token string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(token)))
	return UploaderCookiePrefix + hex.EncodeToString(sum[:8])
}

// PublicRequestLocked is the answer of GET /public/requests/{token} for a
// link whose access password is needed; PasswordRequired is always true.
type PublicRequestLocked struct {
	PasswordRequired bool   `json:"password_required"`
	SiteName         string `json:"site_name"`
	Title            string `json:"title"`
}

// PublicRequestKey is the public key of a link with end-to-end encryption.
type PublicRequestKey struct {
	RequestKeyID int64  `json:"request_key_id"`
	PublicKey    string `json:"public_key"`
}

// PublicRequestView is the answer of GET /public/requests/{token} for a
// link without an access password or unlocked; PasswordRequired is always
// false. E2EBlobMaxBytes is the largest end-to-end file that a browser
// saving through a Blob may download.
type PublicRequestView struct {
	PasswordRequired bool              `json:"password_required"`
	SiteName         string            `json:"site_name"`
	Title            string            `json:"title"`
	OwnerName        string            `json:"owner_name"`
	Note             string            `json:"note"`
	ExpiresAt        *i18n.UTCTime     `json:"expires_at"`
	RemainingFiles   *int64            `json:"remaining_files"`
	MaxFileBytes     int64             `json:"max_file_bytes"`
	ServerEncryption bool              `json:"server_encryption"`
	E2E              bool              `json:"e2e"`
	E2EKey           *PublicRequestKey `json:"e2e_key"`
	HasMyFiles       bool              `json:"has_my_files"`
	E2EBlobMaxBytes  int64             `json:"e2e_blob_max_bytes"`
}

// RequestUnlocked is the answer of POST /public/requests/{token}/unlock.
type RequestUnlocked struct {
	AcceptanceToken string       `json:"acceptance_token"`
	ExpiresAt       i18n.UTCTime `json:"expires_at"`
	// FileRequestID names the acceptance cookie of the token.
	FileRequestID int64 `json:"-"`
}

// PublicUploadCreate is the body of POST /public/requests/{token}/uploads.
type PublicUploadCreate struct {
	Name        Optional[string]    `json:"name"`
	Size        Optional[int64]     `json:"size"`
	ContentType Optional[string]    `json:"content_type"`
	E2E         Optional[UploadE2E] `json:"e2e"`
	Comment     Optional[string]    `json:"comment"`
}

// MyFile is a file of the uploader in the answers of the public routes of
// the links.
type MyFile struct {
	ID         int64         `json:"id"`
	Name       string        `json:"name"`
	Size       int64         `json:"size"`
	CreatedAt  i18n.UTCTime  `json:"created_at"`
	Comment    string        `json:"comment"`
	DeletedAt  *i18n.UTCTime `json:"deleted_at"`
	ETag       string        `json:"etag"`
	E2EHeader  *string       `json:"e2e_header"`
	E2EMeta    *string       `json:"e2e_meta"`
	E2EComment *string       `json:"e2e_comment"`
}

// MyFiles is the answer of GET /public/requests/{token}/my-files.
type MyFiles struct {
	Items      []MyFile `json:"items"`
	NextCursor *string  `json:"next_cursor"`
}

// MyFileUpdate is the body of PATCH /public/requests/{token}/my-files/{id}.
type MyFileUpdate struct {
	Name       Optional[string] `json:"name"`
	E2EMeta    Optional[string] `json:"e2e_meta"`
	Comment    Optional[string] `json:"comment"`
	E2EComment Optional[string] `json:"e2e_comment"`
}

// uploaderComment returns the comment s of a received file: NFC, CRLF and
// CR as LF, without the control characters other than LF and without the
// bidirectional embedding, override and isolate characters, white space
// kept. More than MaxCommentLength code points are too_long.
func uploaderComment(s string, errs *[]FieldError) string {
	s = norm.NFC.String(strings.ToValidUTF8(s, ""))
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	s = strings.Map(func(r rune) rune {
		if (unicode.Is(unicode.Cc, r) && r != '\n') || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
			return -1
		}
		return r
	}, s)
	if utf8.RuneCountInString(s) > MaxCommentLength {
		*errs = append(*errs, FieldLimit(commentField, RuleTooLong, MaxCommentLength))
	}
	return s
}

// requestRow returns the link of the URL token of req in any state,
// rate_limited while the IP is blocked, and not_found for a token that is
// malformed or names no link, which counts against the IP.
func (s *Files) requestRow(ctx context.Context, req *PublicRequest) (models.FileRequest, error) {
	if err := s.checkMisses(req.IP); err != nil {
		return models.FileRequest{}, err
	}
	token, ok := security.ParseLinkToken(req.Token)
	var r models.FileRequest
	var err error
	if ok {
		r, err = models.GetFileRequestByToken(ctx, s.db, token)
	}
	if !ok || errors.Is(err, sql.ErrNoRows) {
		s.missed(req.IP)
		return r, ErrNotFound
	}
	if err == nil {
		req.noteRequest(&r)
	}
	return r, err
}

// noteRequest records the link r of req for the access log.
func (req *PublicRequest) noteRequest(r *models.FileRequest) {
	if req.Outcome != nil {
		req.Outcome.FileRequestID = r.ID
	}
}

// openRequest is a link that accepts files, as a public request sees it.
type openRequest struct {
	link models.FileRequest
	snap *settings.Snapshot
	// uploader is the hash of the valid uploader token of the request, or
	// "".
	uploader string
	// remaining is the number of files the link still accepts, nil without
	// a limit.
	remaining *int64
	hasFiles  bool
}

// acceptingRequest returns the link of req when it accepts files
// (requestStatus); a link that does not is not_found. A link that reached
// its file limit is not_found too, except for an uploader with files of the
// link when full is false.
func (s *Files) acceptingRequest(ctx context.Context, req *PublicRequest, full bool) (openRequest, error) {
	r, err := s.requestRow(ctx, req)
	if err != nil {
		return openRequest{}, err
	}
	o := openRequest{link: r, snap: s.snapshot(ctx)}
	now := s.now().Unix()
	if requestStatus(o.snap, &r, now) != RequestAccepting {
		return o, ErrNotFound
	}
	if security.ValidPrefixedToken(security.UploaderTokenPrefix, req.Uploader) {
		o.uploader = security.TokenHash(req.Uploader)
		if o.hasFiles, err = models.HasUploaderFiles(ctx, s.db, r.ID, o.uploader); err != nil {
			return o, err
		}
	}
	if r.MaxFiles != nil {
		used, err := requestUsed(ctx, s.db, r.ID, now)
		if err != nil {
			return o, err
		}
		left := max(0, *r.MaxFiles-used)
		o.remaining = &left
		if left == 0 && (full || !o.hasFiles) {
			return o, ErrNotFound
		}
	}
	return o, nil
}

// requestUsed returns how many of its files the link with id has used at
// now: its received files that are not deleted and its sessions that may
// still add one.
func requestUsed(ctx context.Context, q models.Querier, id, now int64) (int64, error) {
	counts, err := models.CountRequestsReceivedFiles(ctx, q, []int64{id})
	if err != nil {
		return 0, err
	}
	pending, err := models.CountRequestPendingUploads(ctx, q, id, now)
	return counts[id] + pending, err
}

// requestFull reports whether the link r has no room for one more file at
// now: it has a file limit that requestUsed reaches.
func requestFull(ctx context.Context, q models.Querier, r *models.FileRequest, now int64) (bool, error) {
	if r.MaxFiles == nil {
		return false, nil
	}
	used, err := requestUsed(ctx, q, r.ID, now)
	return used >= *r.MaxFiles, err
}

// requestMaxFileBytes returns the largest file that the link r accepts
// under snap: its limit, at most upload.max_file_bytes.
func requestMaxFileBytes(snap *settings.Snapshot, r *models.FileRequest) int64 {
	limit := snap.Int(settings.UploadMaxFileBytes)
	if r.MaxFileBytes != nil {
		limit = min(limit, *r.MaxFileBytes)
	}
	return limit
}

// requestEncrypts reports whether the files that the link r receives get
// server-side encryption under snap: the link asks for it or the policy
// requires it.
func requestEncrypts(snap *settings.Snapshot, r *models.FileRequest) bool {
	return r.ServerEncryption || snap.String(settings.EncryptionServerPolicy) == settings.PolicyRequired
}

// accepted reports whether req may use the link r at now: r has no access
// password, or req carries a valid acceptance token (at most
// AcceptanceTokenSeconds left and AcceptanceMaxSeconds after its unlock)
// in X-SH-Acceptance-Token or, without that header, in the acceptance
// cookie of r. A token with less than acceptanceRenewSeconds left is
// renewed in req.Outcome, keeping its time of issue; a token of the cookie
// that is not valid marks the cookie stale in req.Outcome.
func (s *Files) accepted(req *PublicRequest, r *models.FileRequest, now int64) bool {
	if r.PasswordHash == nil {
		return true
	}
	if s.keyring == nil {
		return false
	}
	key, err := s.keyring.Derive(encryption.PurposeRequest)
	if err != nil {
		return false
	}
	value := s.token(req, req.Acceptance, AcceptanceCookiePrefix, r.ID)
	iat, exp, ok := parseSignedToken(key, tokenKindAccept, r.ID, r.PasswordVersion, "", value, now)
	if !ok || exp > iat+AcceptanceMaxSeconds+tokenSkew || exp-now > AcceptanceTokenSeconds+tokenSkew {
		if req.Acceptance == "" && value != "" && req.Outcome != nil {
			req.Outcome.AcceptanceStale = true
		}
		return false
	}
	if next := min(now+AcceptanceTokenSeconds, iat+AcceptanceMaxSeconds); exp-now < acceptanceRenewSeconds &&
		next > exp && req.Outcome != nil {
		if token, err := signedToken(key, tokenKindAccept, r.ID, r.PasswordVersion, "", iat, next); err == nil {
			req.Outcome.Acceptance, req.Outcome.AcceptanceExpires = token, next
		}
	}
	return true
}

// RequestPage reports whether the upload page of the token shows a link
// that accepts files (acceptingRequest); rate_limited while the IP is
// blocked.
func (s *Files) RequestPage(ctx context.Context, req PublicRequest) (bool, error) {
	_, err := s.acceptingRequest(ctx, &req, false)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// GetPublicRequest returns the public view of the link of the token: only
// the site name and the title while its access password is needed. A link
// that does not accept files is not_found (acceptingRequest).
func (s *Files) GetPublicRequest(ctx context.Context, req PublicRequest) (any, error) {
	o, err := s.acceptingRequest(ctx, &req, false)
	if err != nil {
		return nil, err
	}
	r := &o.link
	site := o.snap.String(settings.SiteName)
	if !s.accepted(&req, r, s.now().Unix()) {
		return PublicRequestLocked{PasswordRequired: true, SiteName: site, Title: r.Title}, nil
	}
	owner, err := s.publicOwnerName(ctx, r, site)
	if err != nil {
		return nil, err
	}
	view := PublicRequestView{
		SiteName: site, Title: r.Title, OwnerName: owner, Note: r.Note, ExpiresAt: optionalUTCTime(r.ExpiresAt),
		RemainingFiles: o.remaining, MaxFileBytes: requestMaxFileBytes(o.snap, r),
		ServerEncryption: requestEncrypts(o.snap, r), E2E: r.E2E, HasMyFiles: o.hasFiles,
		E2EBlobMaxBytes: o.snap.Int(settings.E2EBlobFallbackMaxBytes),
	}
	if r.E2E {
		k, err := models.GetActiveFileRequestKey(ctx, s.db, r.ID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err == nil {
			view.E2EKey = &PublicRequestKey{RequestKeyID: k.ID, PublicKey: b64(k.PublicKey)}
		}
	}
	return view, nil
}

// publicOwnerName returns the owner of the link r as the upload page
// shows it: the display name of the owner user, the name of the owner
// group, or site for a shared link. It never gives an email address.
func (s *Files) publicOwnerName(ctx context.Context, r *models.FileRequest, site string) (string, error) {
	switch {
	case r.OwnerUserID != nil:
		u, err := models.GetUser(ctx, s.db, *r.OwnerUserID)
		return u.DisplayName, err
	case r.OwnerGroupID != nil:
		g, err := models.GetGroup(ctx, s.db, *r.OwnerGroupID)
		return g.Name, err
	}
	return site, nil
}

// UnlockRequest checks the access password of the link of the token and
// returns an acceptance token. Failures are counted apart from those of
// the files: per IP and link (backoff), per link (suspension, audited) and
// per IP.
func (s *Files) UnlockRequest(ctx context.Context, req PublicRequest, password string) (RequestUnlocked, error) {
	o, err := s.acceptingRequest(ctx, &req, false)
	if err != nil {
		return RequestUnlocked{}, err
	}
	r := &o.link
	if s.keyring == nil {
		return RequestUnlocked{}, errors.New("no keyring signs the acceptance tokens")
	}
	now := s.now()
	if r.PasswordHash != nil {
		l := s.requests.unlock
		ipKey := security.IPKey(req.IP)
		pairKey := ipKey + " " + strconv.FormatInt(r.ID, 10)
		target := strconv.FormatInt(r.ID, 10)
		wait := max(l.pairWait(pairKey, now), l.targets.Blocked(target, now, unlockTargetRule),
			l.ips.Blocked(ipKey, now, unlockIPRule))
		if wait > 0 {
			return RequestUnlocked{}, RateLimited(security.RetryAfterSeconds(wait))
		}
		ok := false
		if p, err := security.NormalizePassword(password); err == nil {
			ok, _, err = s.passwords.Verify(ctx, p, *r.PasswordHash)
			if err != nil {
				return RequestUnlocked{}, passwordPoolError(err)
			}
		}
		if !ok {
			s.requestUnlockFailed(ctx, r, &req, pairKey, target, ipKey, now)
			return RequestUnlocked{}, ErrPasswordIncorrect
		}
		l.pairSucceeded(pairKey)
	}
	key, err := s.keyring.Derive(encryption.PurposeRequest)
	if err != nil {
		return RequestUnlocked{}, err
	}
	exp := now.Unix() + AcceptanceTokenSeconds
	token, err := signedToken(key, tokenKindAccept, r.ID, r.PasswordVersion, "", now.Unix(), exp)
	return RequestUnlocked{AcceptanceToken: token, ExpiresAt: utcTime(exp), FileRequestID: r.ID}, err
}

// requestUnlockFailed records a wrong access password for r from req.
func (s *Files) requestUnlockFailed(ctx context.Context, r *models.FileRequest, req *PublicRequest, pairKey, target, ipKey string, now time.Time) {
	l := s.requests.unlock
	l.pairFailed(pairKey, now)
	if s.AuthLog != nil {
		s.AuthLog.Failure(req.IP, AuthKindUnlock)
	}
	if l.ips.Add(ipKey, now, unlockIPRule) && s.AuthLog != nil {
		s.AuthLog.RateLimited(req.IP, AuthKindUnlock)
	}
	s.logRequestAccess(ctx, models.EventRequestUnlockFailed, r, nil, &Actor{IP: req.IP, UserAgent: req.UserAgent})
	if req.Outcome != nil {
		req.Outcome.Event = models.EventRequestUnlockFailed
	}
	if l.targets.Add(target, now, unlockTargetRule) {
		slog.Warn("unlocking of a file request link suspended after repeated failures", "file_request_id", r.ID)
		err := s.audit.inTx(context.WithoutCancel(ctx), s.db, func(tx *sql.Tx, b *auditBatch) error {
			return b.add(ctx, tx, nil, AuditEvent{Action: ActionRequestUnlockSuspended, TargetType: TargetFileRequest,
				TargetID: r.ID})
		})
		if err != nil {
			slog.Warn("failed to audit a suspended unlock", "file_request_id", r.ID, "error", err)
		}
	}
}

// logRequestAccess writes the access_logs row of event on the link r (and
// the file f when it is set) from actor.
func (s *Files) logRequestAccess(ctx context.Context, event string, r *models.FileRequest, f *models.File, actor *Actor) {
	mode := s.snapshot(ctx).String(settings.LogsIPMode)
	row := models.AccessLog{
		OccurredAt: s.now().Unix(), Event: event, FileRequestID: &r.ID, RequestTitle: &r.Title,
		IP: RecordedIP(actor.IP, mode), UserAgent: RecordedUserAgent(actor.UserAgent, mode, auditUserAgentRunes),
	}
	if f != nil {
		row.FileID = &f.ID
		if f.E2EMeta == nil {
			row.FileName = &f.Name
		}
	}
	if err := models.InsertAccessLog(context.WithoutCancel(ctx), s.db, &row); err != nil {
		slog.Warn("failed to write an access log row", "event", event, "error", err)
	}
}

// CreatePublicUpload opens an upload session of a received file on the
// link of the token (POST /public/requests/{token}/uploads) and returns
// it with its write token and the uploader token, which is the valid one
// that req carries or a new one. The link must accept files and, with an
// access password, req must carry a valid acceptance token (not_found
// otherwise). The limits are the sessions created from the IP within an
// hour (rate_limited), its open sessions (MaxPublicUploads,
// concurrency_limited), the largest file of the link (payload_too_large)
// and, inside the transaction, its file limit: not_found, or request_full
// for an uploader with files of the link.
func (s *Files) CreatePublicUpload(ctx context.Context, req PublicRequest, in PublicUploadCreate) (UploadCreated, string, error) {
	o, err := s.acceptingRequest(ctx, &req, false)
	if err != nil {
		return UploadCreated{}, "", err
	}
	now := s.now()
	if !s.accepted(&req, &o.link, now.Unix()) {
		return UploadCreated{}, "", ErrNotFound
	}
	ipKey := security.IPKey(req.IP)
	if wait := s.requests.uploads.Blocked(ipKey, now, publicUploadRule); wait > 0 {
		return UploadCreated{}, "", RateLimited(security.RetryAfterSeconds(wait))
	}
	errs := notNullable(nullMember{fileNameField, in.Name.Null}, nullMember{"size", in.Size.Null},
		nullMember{e2eField, in.E2E.Null}, nullMember{commentField, in.Comment.Null})
	name, contentType, comment := "", "", ""
	var e2e *e2eUpload
	switch {
	case !o.link.E2E && in.E2E.Present():
		errs = append(errs, Field(e2eField, RuleNotAllowed))
	case o.link.E2E && !in.E2E.Present():
		errs = append(errs, Field(e2eField, RuleRequired))
	case o.link.E2E:
		e2e, contentType = parseUploadE2E(in.E2E.Value, true, &errs), e2eContentType
		for _, m := range []struct {
			name    string
			present bool
		}{{fileNameField, in.Name.Present() && in.Name.Value != ""}, {"content_type", in.ContentType.Present()},
			{commentField, in.Comment.Present()}} {
			if m.present {
				errs = append(errs, Field(m.name, RuleNotAllowed))
			}
		}
		if in.Size.Present() && !validE2ESize(in.Size.Value) {
			errs = append(errs, Field("size", RuleInvalidFormat))
		}
	}
	if e2e == nil {
		if in.Name.Present() {
			name = fileName(in.Name.Value, fileNameField, &errs)
		} else if !in.Name.Null {
			errs = append(errs, Field(fileNameField, RuleRequired))
		}
		contentType = declaredContentType(in.ContentType, &errs)
		if in.Comment.Present() {
			comment = uploaderComment(in.Comment.Value, &errs)
		}
	}
	switch {
	case !in.Size.Present() && !in.Size.Null:
		errs = append(errs, Field("size", RuleRequired))
	case in.Size.Present() && in.Size.Value < 0:
		errs = append(errs, FieldLimit("size", RuleOutOfRange, 0))
	}
	if len(errs) > 0 {
		return UploadCreated{}, "", Invalid(errs...)
	}
	if e2e != nil && !E2EAvailable(o.snap) {
		return UploadCreated{}, "", PolicyViolation(PolicyE2EUnavailable)
	}
	size := in.Size.Value
	if limit := requestMaxFileBytes(o.snap, &o.link); size > limit {
		return UploadCreated{}, "", &Error{Code: CodePayloadTooLarge, Message: "the file is too large",
			Params: map[string]any{"limit": limit}}
	}
	if ChunkSize(o.snap.Int(settings.UploadChunkBytes), size) > MaxChunkBytes {
		return UploadCreated{}, "", NewError(CodeTooManyChunks, "the file needs too many chunks")
	}
	uploader := req.Uploader
	if o.uploader == "" {
		if uploader, o.uploader, err = security.NewPrefixedToken(security.UploaderTokenPrefix); err != nil {
			return UploadCreated{}, "", err
		}
	}
	release, err := s.reserveSession(ctx, ipKey)
	if err != nil {
		return UploadCreated{}, "", err
	}
	link := o.link
	spec := sessionSpec{
		kind: models.UploadKindRequest, name: name, contentType: contentType, size: size,
		encrypt: requestEncrypts(o.snap, &link), e2e: e2e != nil,
	}
	spec.reserve = func(tx *sql.Tx, sess *models.UploadSession) error {
		cur, err := models.GetFileRequest(ctx, tx, link.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if cur.RequestToken != link.RequestToken || cur.PasswordVersion != link.PasswordVersion ||
			cur.ServerEncryption != link.ServerEncryption || cur.E2E != link.E2E ||
			requestStatus(o.snap, &cur, sess.CreatedAt) != RequestAccepting {
			return ErrNotFound
		}
		if e2e != nil {
			active, err := models.GetActiveFileRequestKey(ctx, tx, cur.ID)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && active.ID != *e2e.requestKeyID) {
				return StateConflict(ReasonRequestKeyChanged, "the link key changed", 0)
			}
			if err != nil {
				return err
			}
			setSessionE2E(sess, e2e)
		}
		full, err := requestFull(ctx, tx, &cur, sess.CreatedAt)
		if err != nil {
			return err
		}
		if full {
			mine, err := models.HasUploaderFiles(ctx, tx, cur.ID, o.uploader)
			switch {
			case err != nil:
				return err
			case !mine:
				return ErrNotFound
			}
			return errRequestFull
		}
		sess.FileRequestID, sess.Comment, sess.UploaderTokenHash = &cur.ID, comment, &o.uploader
		sess.UploaderIP = RecordedIP(req.IP, o.snap.String(settings.LogsIPMode))
		return nil
	}
	sess, token, err := s.openUpload(ctx, o.snap, spec, now.Unix())
	release(sess.ID)
	if err != nil {
		return UploadCreated{}, "", err
	}
	if s.requests.uploads.Add(ipKey, now, publicUploadRule) && s.AuthLog != nil {
		s.AuthLog.RateLimited(req.IP, AuthKindUploader)
	}
	return uploadCreated(&sess, token), uploader, nil
}

// publicUpload returns the session publicID of a link that token
// authorizes; rate_limited while the IP is blocked, and upload_not_found
// for an identifier of another form or a session that does not exist, is
// not of a link or has another write token, which counts against the IP.
func (s *Files) publicUpload(ctx context.Context, req *PublicRequest, publicID, token string) (models.UploadSession, error) {
	if err := s.checkMisses(req.IP); err != nil {
		return models.UploadSession{}, err
	}
	var sess models.UploadSession
	var err error
	id, ok := security.ParseLinkToken(publicID)
	ok = ok && id == publicID
	if ok {
		sess, err = models.GetUploadSessionByPublicID(ctx, s.db, publicID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return sess, err
		}
		ok = err == nil && sess.Kind == models.UploadKindRequest &&
			security.ValidPrefixedToken(security.UploadTokenPrefix, token) &&
			subtle.ConstantTimeCompare([]byte(security.TokenHash(token)), []byte(sess.WriteTokenHash)) == 1
	}
	if !ok {
		s.missed(req.IP)
		return models.UploadSession{}, ErrUploadNotFound
	}
	if req.Outcome != nil && sess.FileRequestID != nil {
		req.Outcome.FileRequestID = *sess.FileRequestID
	}
	return sess, nil
}

// GetPublicUpload returns the session publicID of a link in any state.
func (s *Files) GetPublicUpload(ctx context.Context, req PublicRequest, publicID, token string) (UploadSession, error) {
	sess, err := s.publicUpload(ctx, &req, publicID, token)
	if err != nil {
		return UploadSession{}, err
	}
	chunks, err := models.ListUploadChunks(ctx, s.db, sess.ID)
	if err != nil {
		return UploadSession{}, err
	}
	return uploadDTO(&sess, chunks), nil
}

// PutPublicChunk stores the chunk index of the session publicID of a link
// (as PutChunk).
func (s *Files) PutPublicChunk(ctx context.Context, req PublicRequest, publicID, token string, index int64, body ChunkBody) error {
	sess, err := s.publicUpload(ctx, &req, publicID, token)
	if err != nil {
		return err
	}
	return s.putChunk(ctx, sess, index, body)
}

// AbortPublicUpload ends the open session publicID of a link (as
// AbortUpload).
func (s *Files) AbortPublicUpload(ctx context.Context, req PublicRequest, publicID, token string) error {
	sess, err := s.publicUpload(ctx, &req, publicID, token)
	if err != nil {
		return err
	}
	return s.abortUpload(ctx, &sess)
}

// CompletePublicUpload makes the received file of the session publicID of
// a link (completeSession), audited as file.upload by the anonymous actor
// of req, and reports whether it was created now. A session that had
// completed returns its file while the uploader still sees it
// (upload_expired otherwise).
func (s *Files) CompletePublicUpload(ctx context.Context, req PublicRequest, publicID, token string) (MyFile, bool, error) {
	sess, err := s.publicUpload(ctx, &req, publicID, token)
	if err != nil {
		return MyFile{}, false, err
	}
	f, created, err := s.completeSession(ctx, &Actor{IP: req.IP, UserAgent: req.UserAgent}, sess)
	if err != nil {
		return MyFile{}, false, err
	}
	if !created && !uploaderSees(&f, *sess.FileRequestID, *sess.UploaderTokenHash, s.now().Unix()) {
		return MyFile{}, false, ErrUploadExpired
	}
	if created && req.Outcome != nil {
		req.Outcome.FileID, req.Outcome.Event = f.ID, models.EventRequestUploadCompleted
	}
	out, err := s.myFileDTO(ctx, &f)
	return out, created, err
}

// uploaderSees reports whether the uploader with the token hash sees the
// file f of the link with requestID at now: a received file of the link
// with that hash, not deleted or deleted by the uploader within its grace
// period.
func uploaderSees(f *models.File, requestID int64, hash string, now int64) bool {
	return f.Received && f.FileRequestID != nil && *f.FileRequestID == requestID && f.UploaderTokenHash != nil &&
		subtle.ConstantTimeCompare([]byte(*f.UploaderTokenHash), []byte(hash)) == 1 &&
		(f.DeletedAt == nil || (f.DeletedByUploader && *f.DeletedAt+FileDeleteGrace > now))
}

// myFileDTO returns the answer of the uploader's file f.
func (s *Files) myFileDTO(ctx context.Context, f *models.File) (MyFile, error) {
	out := MyFile{
		ID: f.ID, Name: f.Name, Size: f.SizeBytes, CreatedAt: utcTime(f.CreatedAt), Comment: f.Comment,
		DeletedAt: optionalUTCTime(f.DeletedAt), ETag: ETag(f.RowVersion), E2EMeta: base64Of(f.E2EMeta),
		E2EComment: base64Of(f.E2EComment),
	}
	if f.E2EMeta != nil {
		blob, err := models.GetBlob(ctx, s.db, f.BlobID)
		if err != nil {
			return MyFile{}, err
		}
		out.E2EHeader = base64Of(blob.E2EHeader)
	}
	return out, nil
}

// uploaderLink returns the link of req and the hash of the uploader token
// of req for the uploader's operations: at most 60 requests a minute from
// one IP (rate_limited); the link must accept files, its file limit aside,
// and with acceptance (all but the download) req must carry a valid
// acceptance token for a link with an access password. A link that does
// not is not_found; a missing or malformed uploader token is not_found too
// and counts against the IP.
func (s *Files) uploaderLink(ctx context.Context, req *PublicRequest, acceptance bool) (models.FileRequest, string, error) {
	now := s.now()
	wait, started := s.requests.myFiles.Allow(security.IPKey(req.IP), now, myFilesRule)
	if started && s.AuthLog != nil {
		s.AuthLog.RateLimited(req.IP, AuthKindUploaderFiles)
	}
	if wait > 0 {
		return models.FileRequest{}, "", RateLimited(security.RetryAfterSeconds(wait))
	}
	r, err := s.requestRow(ctx, req)
	if err != nil {
		return r, "", err
	}
	if requestStatus(s.snapshot(ctx), &r, now.Unix()) != RequestAccepting || (acceptance && !s.accepted(req, &r, now.Unix())) {
		return r, "", ErrNotFound
	}
	if !security.ValidPrefixedToken(security.UploaderTokenPrefix, req.Uploader) {
		s.missed(req.IP)
		return r, "", ErrNotFound
	}
	return r, security.TokenHash(req.Uploader), nil
}

// uploaderFile returns the file with id of the uploader of the link r
// with the token hash (uploaderSees); another file is not_found and counts
// against the IP.
func (s *Files) uploaderFile(ctx context.Context, q models.Querier, req *PublicRequest, r *models.FileRequest, hash string, id int64) (models.File, error) {
	f, err := models.GetFile(ctx, q, id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return f, err
	}
	if err != nil || !uploaderSees(&f, r.ID, hash, s.now().Unix()) {
		s.missed(req.IP)
		return f, ErrNotFound
	}
	return f, nil
}

// ListMyFiles returns a page of the files of the link of req that its
// uploader sees (uploaderLink), the newest first.
func (s *Files) ListMyFiles(ctx context.Context, req PublicRequest, cursor string) (MyFiles, error) {
	r, hash, err := s.uploaderLink(ctx, &req, true)
	if err != nil {
		return MyFiles{}, err
	}
	var after *models.FileCursor
	if cursor = strings.TrimSpace(cursor); cursor != "" {
		var at int64
		id, err := decodeCursor(cursor, myFilesCursorSort, nil, &at)
		if err != nil {
			return MyFiles{}, err
		}
		after = &models.FileCursor{ID: id, Value: at}
	}
	files, err := models.ListUploaderFiles(ctx, s.db, r.ID, hash, after, DefaultPageLimit+1)
	if err != nil {
		return MyFiles{}, err
	}
	out := MyFiles{Items: []MyFile{}}
	if len(files) > DefaultPageLimit {
		files = files[:DefaultPageLimit]
		last := files[DefaultPageLimit-1]
		next, err := encodeCursor(myFilesCursorSort, last.CreatedAt, last.ID, nil)
		if err != nil {
			return MyFiles{}, err
		}
		out.NextCursor = &next
	}
	now := s.now().Unix()
	for i := range files {
		if !uploaderSees(&files[i], r.ID, hash, now) {
			continue
		}
		item, err := s.myFileDTO(ctx, &files[i])
		if err != nil {
			return MyFiles{}, err
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

// DownloadMyFile prepares GET /public/requests/{token}/my-files/{id}/content:
// a file of the uploader that is not deleted, with ranges, no acceptance
// token needed and no download consumed, within the simultaneous anonymous
// downloads of the IP.
func (s *Files) DownloadMyFile(ctx context.Context, req PublicRequest, id int64) (*Delivery, error) {
	r, hash, err := s.uploaderLink(ctx, &req, false)
	if err != nil {
		return nil, err
	}
	f, err := s.uploaderFile(ctx, s.db, &req, &r, hash, id)
	if err != nil {
		return nil, err
	}
	if f.DeletedAt != nil {
		return nil, ErrNotFound
	}
	rng, _, err := resolveRange(&req, &f)
	if err != nil {
		return nil, err
	}
	release, err := s.limits.acquire(security.IPKey(req.IP))
	if err != nil {
		return nil, err
	}
	obj, err := s.openContent(ctx, &f)
	if err != nil {
		release()
		return nil, err
	}
	d := &Delivery{File: f, Object: obj, ContentType: servedType(&f), Range: rng, ETag: fileETag(&f), release: release}
	if req.Head {
		return d, nil
	}
	if err := checkFirstChunk(obj, rng.Start); err != nil {
		d.Close()
		return nil, err
	}
	d.done = func(sent int64, _ bool) { s.addStat(models.UsageStat{BytesSent: sent}) }
	return d, nil
}

// changeMyFile runs fn in a write transaction on the uploader's file with
// id (uploaderLink with the acceptance token, uploaderFile); fn returns the
// audit event of the change by the anonymous actor of req, or an empty
// Action when nothing changed. The answer is the file after the change.
func (s *Files) changeMyFile(ctx context.Context, req *PublicRequest, id int64,
	fn func(tx *sql.Tx, f *models.File, now int64) (AuditEvent, error)) (MyFile, error) {
	r, hash, err := s.uploaderLink(ctx, req, true)
	if err != nil {
		return MyFile{}, err
	}
	var f models.File
	actor := &Actor{IP: req.IP, UserAgent: req.UserAgent}
	err = s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
		if f, err = s.uploaderFile(ctx, tx, req, &r, hash, id); err != nil {
			return err
		}
		event, err := fn(tx, &f, s.now().Unix())
		if err != nil || event.Action == "" {
			return err
		}
		event.TargetType, event.TargetID = TargetFile, f.ID
		if event.Details == nil {
			event.Details = map[string]any{}
		}
		event.Details["file_request_id"] = r.ID
		if err := audit.add(ctx, tx, actor, event); err != nil {
			return err
		}
		ev, err := receivedFileEvent(ctx, tx, &f)
		if err != nil {
			return err
		}
		audit.notify(ev)
		return nil
	})
	if err != nil {
		return MyFile{}, err
	}
	return s.myFileDTO(ctx, &f)
}

// UpdateMyFile changes the name or the comment of the uploader's file with
// id that is not deleted; If-Match is required. The members of the end-to-
// end encryption are refused for a file without it, and name and comment
// for a file with it.
func (s *Files) UpdateMyFile(ctx context.Context, req PublicRequest, id int64, in MyFileUpdate, ifMatch string) (MyFile, error) {
	if ifMatch == "" {
		return MyFile{}, Invalid(Field(ifMatchField, RuleRequired))
	}
	return s.changeMyFile(ctx, &req, id, func(tx *sql.Tx, f *models.File, now int64) (AuditEvent, error) {
		if f.DeletedAt != nil {
			return AuditEvent{}, ErrNotFound
		}
		errs := notNullable(nullMember{fileNameField, in.Name.Null}, nullMember{e2eMetaField, in.E2EMeta.Null},
			nullMember{commentField, in.Comment.Null}, nullMember{e2eCommentField, in.E2EComment.Null})
		e2e := f.E2EMeta != nil
		for _, m := range []struct {
			name    string
			present bool
			allowed bool
		}{{fileNameField, in.Name.Present(), !e2e}, {commentField, in.Comment.Present(), !e2e},
			{e2eMetaField, in.E2EMeta.Present(), e2e}, {e2eCommentField, in.E2EComment.Present(), e2e}} {
			if m.present && !m.allowed {
				errs = append(errs, Field(m.name, RuleNotAllowed))
			}
		}
		name, comment := f.Name, f.Comment
		meta, e2eComment := f.E2EMeta, f.E2EComment
		if in.Name.Present() {
			name = fileName(in.Name.Value, fileNameField, &errs)
		}
		if in.Comment.Present() {
			comment = uploaderComment(in.Comment.Value, &errs)
		}
		if e2e && in.E2EMeta.Present() {
			meta = decodeSized(e2eMetaField, in.E2EMeta.Value, encryption.E2EMetaEnvelopeSize, &errs)
		}
		if e2e && in.E2EComment.Present() {
			e2eComment = decodeSized(e2eCommentField, in.E2EComment.Value, encryption.E2ECommentEnvelopeSize, &errs)
		}
		if len(errs) > 0 {
			return AuditEvent{}, Invalid(errs...)
		}
		if err := matchETag(ifMatch, f.RowVersion); err != nil {
			return AuditEvent{}, err
		}
		var fields []string
		if name != f.Name || !bytes.Equal(meta, f.E2EMeta) {
			fields = append(fields, fileNameField)
		}
		if comment != f.Comment || !bytes.Equal(e2eComment, f.E2EComment) {
			fields = append(fields, commentField)
		}
		if len(fields) == 0 {
			return AuditEvent{}, nil
		}
		f.Name, f.NameFold, f.Comment = name, FoldName(name), comment
		f.E2EMeta, f.E2EComment = meta, e2eComment
		if err := saveFile(ctx, tx, f, now); err != nil {
			return AuditEvent{}, err
		}
		return AuditEvent{Action: ActionRequestUploaderFileUpdate, Details: map[string]any{"fields": fields}}, nil
	})
}

// DeleteMyFile deletes the uploader's file with id that is not deleted,
// with the grace period of the files (deleted_by_uploader set).
func (s *Files) DeleteMyFile(ctx context.Context, req PublicRequest, id int64) error {
	var at int64
	_, err := s.changeMyFile(ctx, &req, id, func(tx *sql.Tx, f *models.File, now int64) (AuditEvent, error) {
		if f.DeletedAt != nil {
			return AuditEvent{}, ErrNotFound
		}
		f.DeletedAt, f.DeletedByUserID, f.DeletedByUploader, at = &now, nil, true, now
		if err := saveFile(ctx, tx, f, now); err != nil {
			return AuditEvent{}, err
		}
		return AuditEvent{Action: ActionRequestUploaderFileDelete}, nil
	})
	if err == nil {
		s.kick(at + FileDeleteGrace)
	}
	return err
}

// RestoreMyFile restores the uploader's file with id that the uploader
// deleted, within its grace period; request_full when the link has no room
// for it any more (requestFull).
func (s *Files) RestoreMyFile(ctx context.Context, req PublicRequest, id int64) (MyFile, error) {
	out, err := s.changeMyFile(ctx, &req, id, func(tx *sql.Tx, f *models.File, now int64) (AuditEvent, error) {
		if f.DeletedAt == nil {
			return AuditEvent{}, ErrNotFound
		}
		r, err := models.GetFileRequest(ctx, tx, *f.FileRequestID)
		if err != nil {
			return AuditEvent{}, err
		}
		full, err := requestFull(ctx, tx, &r, now)
		if err != nil {
			return AuditEvent{}, err
		}
		if full {
			return AuditEvent{}, errRequestFull
		}
		f.DeletedAt, f.DeletedByUserID, f.DeletedByUploader = nil, nil, false
		if err := saveFile(ctx, tx, f, now); err != nil {
			return AuditEvent{}, err
		}
		return AuditEvent{Action: ActionRequestUploaderFileRestore}, nil
	})
	if err == nil {
		s.recompute()
	}
	return out, err
}
