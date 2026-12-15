package services

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
	"secure_hands/app/modules/storage"
)

// Limits of the upload sessions.
const (
	// UploadIdleSeconds is how long an open session lives after its last
	// chunk (or its creation).
	UploadIdleSeconds = 3600
	// UploadLifetimeSeconds is how long an open session lives at most.
	UploadLifetimeSeconds = 86400
	// MaxOpenUploads is the most open sessions of one user.
	MaxOpenUploads = 10
	// MaxChunkBytes is the largest chunk.
	MaxChunkBytes = 64 << 20
	// chunkUnit is the step of the chunk sizes.
	chunkUnit = 1 << 20
	// TargetChunkCount is the number of chunks above which the chunks grow.
	TargetChunkCount = 10000
	// UploadCompleteTimeout bounds the completion of a session, which a
	// client that goes away does not cancel.
	UploadCompleteTimeout = 120 * time.Second
	// UploadRetryDelay is how long, in seconds, a completing session waits
	// before the expiry timer completes it again.
	UploadRetryDelay = 600
	// UploadRowRetention is how long, in seconds, the row of a finished
	// session is kept.
	UploadRowRetention = 86400
	// uploadsKind is params.kind of concurrency_limited for the sessions.
	uploadsKind = "uploads"
	// chunkBusyRetryAfter is the Retry-After of a chunk being written.
	chunkBusyRetryAfter = 1
	// uploadSniffBytes is how many bytes of chunk 0 the media type is
	// detected from.
	uploadSniffBytes = security.SniffBytes
	// bodyField names the request body in the errors of a chunk.
	bodyField = "body"
)

// Upload errors.
var (
	ErrUploadNotFound = NewError(CodeUploadNotFound, "the upload does not exist")
	ErrUploadExpired  = NewError(CodeUploadExpired, "the upload has ended")
	ErrUploadRevoked  = NewError(CodeUploadRevoked, "the upload was cancelled")
	// ErrInsufficientStorage has no params, so that nothing about the disk
	// is disclosed.
	ErrInsufficientStorage = NewError(CodeInsufficientStorage, "the server does not have enough free space")
	errUploadCompleted     = NewError(CodeStateConflict, "the upload has completed")
	errDigestMismatch      = NewError(CodeDigestMismatch, "the chunk does not match its Content-Digest")
)

// UploadCreate is the body of POST /uploads.
type UploadCreate struct {
	FileLimits
	Name             Optional[string]         `json:"name"`
	Size             Optional[int64]          `json:"size"`
	ContentType      Optional[string]         `json:"content_type"`
	E2E              Optional[jsontext.Value] `json:"e2e"`
	Password         Optional[string]         `json:"password"`
	Shared           Optional[bool]           `json:"shared"`
	OwnerGroupID     Optional[int64]          `json:"owner_group_id"`
	ReplaceFileID    Optional[int64]          `json:"replace_file_id"`
	ServerEncryption Optional[bool]           `json:"server_encryption"`
	// OwnerUserID is the owner that the CLI in local mode chooses when it
	// chooses neither the shared area nor a group.
	OwnerUserID int64 `json:"-"`
}

// UploadOptions is the JSON of the X-SH-Upload-Options header of
// POST /files.
type UploadOptions struct {
	FileLimits
	Name             Optional[string] `json:"name"`
	Password         Optional[string] `json:"password"`
	Shared           Optional[bool]   `json:"shared"`
	OwnerGroupID     Optional[int64]  `json:"owner_group_id"`
	ServerEncryption Optional[bool]   `json:"server_encryption"`
}

// UploadCreated is the answer of POST /uploads.
type UploadCreated struct {
	ID              string       `json:"id"`
	UploadToken     string       `json:"upload_token,omitzero"`
	ChunkSize       int64        `json:"chunk_size"`
	ChunkBodySize   int64        `json:"chunk_body_size"`
	ChunkCount      int64        `json:"chunk_count"`
	UploadExpiresAt i18n.UTCTime `json:"upload_expires_at"`
}

// UploadSession is an upload session in the answers of the API.
type UploadSession struct {
	ID              string       `json:"id"`
	Status          string       `json:"status"`
	ErrorCode       *string      `json:"error_code"`
	Name            string       `json:"name"`
	Size            int64        `json:"size"`
	ChunkCount      int64        `json:"chunk_count"`
	ReceivedChunks  []int64      `json:"received_chunks"`
	FileID          *int64       `json:"file_id"`
	CreatedAt       i18n.UTCTime `json:"created_at"`
	UploadExpiresAt i18n.UTCTime `json:"upload_expires_at"`
}

// UploadSessionList is the answer of GET /uploads.
type UploadSessionList struct {
	Items []UploadSession `json:"items"`
}

// ChunkSize returns the chunk size of a file of size bytes: chunkBytes, or
// size / TargetChunkCount when that is larger, rounded up to a whole MiB.
func ChunkSize(chunkBytes, size int64) int64 {
	c := max(chunkBytes, (size+TargetChunkCount-1)/TargetChunkCount)
	return (c + chunkUnit - 1) / chunkUnit * chunkUnit
}

// chunkCount returns the number of chunks of chunk bytes of a file of size
// bytes; an empty file has one empty chunk.
func chunkCount(size, chunk int64) int64 {
	return max(1, (size+chunk-1)/chunk)
}

// chunkLength returns the length of chunk index of s.
func chunkLength(s *models.UploadSession, index int64) int64 {
	if index < s.ChunkCount-1 {
		return s.ChunkBytes
	}
	return s.DeclaredSize - index*s.ChunkBytes
}

// uploadExpiry returns when a session created at created and active at now
// expires.
func uploadExpiry(created, now int64) int64 {
	return min(now+UploadIdleSeconds, created+UploadLifetimeSeconds)
}

// chunkLocks marks the chunks being written, so that a second request for
// the same chunk is refused while the first runs.
type chunkLocks struct {
	mu   sync.Mutex
	busy map[chunkKey]struct{}
}

// chunkKey names one chunk of one session.
type chunkKey struct {
	session int64
	index   int64
}

// lock marks the chunk k and reports whether it was free.
func (l *chunkLocks) lock(k chunkKey) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.busy[k]; ok {
		return false
	}
	if l.busy == nil {
		l.busy = map[chunkKey]struct{}{}
	}
	l.busy[k] = struct{}{}
	return true
}

// unlock frees the chunk k.
func (l *chunkLocks) unlock(k chunkKey) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.busy, k)
}

// checkServerEncryption checks whether a new file may be stored
// under policy when the request asks for explicit. The storage keeps the
// files in plain form: explicit true is policy_violation
// server_encryption_unavailable, and the policy required is
// policy_violation server_encryption_required.
func checkServerEncryption(policy string, explicit Optional[bool], errs *[]FieldError) error {
	if explicit.Null {
		*errs = append(*errs, Field(encryptionField, RuleNotNullable))
		return nil
	}
	switch {
	case policy == settings.PolicyRequired:
		return PolicyViolation(PolicyServerEncryptionRequired)
	case explicit.Present() && explicit.Value:
		return PolicyViolation(PolicyServerEncryptionUnavailable)
	}
	return nil
}

// declaredContentType returns the media type a client declared, without
// parameters and in lower case, or application/octet-stream when it
// declared none.
func declaredContentType(v Optional[string], errs *[]FieldError) string {
	if v.Null {
		*errs = append(*errs, Field("content_type", RuleNotNullable))
		return ""
	}
	if !v.Present() {
		return security.OctetStream
	}
	mt, _, err := mime.ParseMediaType(v.Value)
	if err != nil || len(mt) < 3 || len(mt) > 255 || !strings.Contains(mt, "/") {
		*errs = append(*errs, Field("content_type", RuleInvalidFormat))
		return ""
	}
	return mt
}

// uploadPlan is a checked request to create a session.
type uploadPlan struct {
	in          UploadCreate
	name        string
	contentType string
	expiresAt   *int64
	expiresIn   *int64
	downloads   *int64
	password    *string
	lastValues  map[string]any
}

// planUpload checks in at now and hashes its password.
func (s *Files) planUpload(ctx context.Context, snap *settings.Snapshot, in UploadCreate, now int64) (uploadPlan, error) {
	p := uploadPlan{in: in}
	errs := notNullable(nullMember{fileNameField, in.Name.Null}, nullMember{"size", in.Size.Null},
		nullMember{sharedField, in.Shared.Null}, nullMember{ownerGroupField, in.OwnerGroupID.Null},
		nullMember{"replace_file_id", in.ReplaceFileID.Null}, nullMember{passwordField, in.Password.Null},
		nullMember{e2eField, in.E2E.Null})
	if in.Name.Present() {
		p.name = fileName(in.Name.Value, fileNameField, &errs)
	} else if !in.Name.Null {
		errs = append(errs, Field(fileNameField, RuleRequired))
	}
	switch {
	case !in.Size.Present() && !in.Size.Null:
		errs = append(errs, Field("size", RuleRequired))
	case in.Size.Present() && in.Size.Value < 0:
		errs = append(errs, FieldLimit("size", RuleOutOfRange, 0))
	}
	p.contentType = declaredContentType(in.ContentType, &errs)
	if in.E2E.Present() {
		errs = append(errs, Field(e2eField, RuleNotAllowed))
	}
	policyErr := checkServerEncryption(snap.String(settings.EncryptionServerPolicy), in.ServerEncryption, &errs)
	if policyErr == nil && snap.String(settings.EncryptionE2EPolicy) == settings.PolicyRequired {
		policyErr = PolicyViolation(PolicyE2ERequired)
	}
	if in.ReplaceFileID.Present() {
		kept := []struct {
			name string
			set  bool
		}{{expiresAtField, in.ExpiresAt.Set}, {expiresInField, in.ExpiresIn.Set}, {noExpiryField, in.NoExpiry.Set},
			{downloadsField, in.DownloadsRemaining.Set}, {unlimitedField, in.UnlimitedDownloads.Set},
			{sharedField, in.Shared.Set}, {ownerGroupField, in.OwnerGroupID.Set}, {passwordField, in.Password.Set}}
		for _, m := range kept {
			if m.set {
				errs = append(errs, Field(m.name, RuleNotAllowed))
			}
		}
	} else {
		errs = append(errs, in.nullErrors()...)
		at, secs, lastExpiry, err := fileExpiry(snap, in.FileLimits, now, &errs)
		if policyErr == nil {
			policyErr = err
		}
		n, lastDownloads, err := fileDownloads(snap, in.FileLimits, &errs)
		if policyErr == nil {
			policyErr = err
		}
		p.expiresAt, p.expiresIn, p.downloads = at, secs, n
		p.lastValues = map[string]any{"expiry": lastExpiry, "downloads": lastDownloads,
			"password_enabled": in.Password.Present(), "shared": in.Shared.Present() && in.Shared.Value,
			"owner_group_id": nil, "server_encryption": false, "e2e": false}
		if in.OwnerGroupID.Present() {
			p.lastValues["owner_group_id"] = in.OwnerGroupID.Value
		}
	}
	if len(errs) > 0 {
		return p, Invalid(errs...)
	}
	if policyErr != nil {
		return p, policyErr
	}
	if limit := snap.Int(settings.UploadMaxFileBytes); in.Size.Value > limit {
		return p, &Error{Code: CodePayloadTooLarge, Message: "the file is too large", Params: map[string]any{"limit": limit}}
	}
	if ChunkSize(snap.Int(settings.UploadChunkBytes), in.Size.Value) > MaxChunkBytes {
		return p, NewError(CodeTooManyChunks, "the file needs too many chunks")
	}
	var hashErrs []FieldError
	hash, err := s.newFilePassword(ctx, in.Password, passwordField, &hashErrs)
	if err != nil {
		return p, err
	}
	if len(hashErrs) > 0 {
		return p, Invalid(hashErrs...)
	}
	p.password = hash
	return p, nil
}

// CreateUpload opens an upload session of actor: a new file (kind user) of
// the owner that in chooses, or a new content for the file
// in.ReplaceFileID (kind replace), which keeps its limits, password and
// owner. The checks inside the transaction are the open sessions of the
// user (MaxOpenUploads), the quota and the free space; the temporary file
// is created before. The last upload values of the user are stored for a
// new file, except for the CLI in local mode.
func (s *Files) CreateUpload(ctx context.Context, actor *Actor, in UploadCreate) (UploadCreated, error) {
	return s.createUpload(ctx, actor, in, false)
}

// createUpload opens the session of CreateUpload; single makes the whole
// file one chunk.
func (s *Files) createUpload(ctx context.Context, actor *Actor, in UploadCreate, single bool) (UploadCreated, error) {
	snap := s.snapshot(ctx)
	now := s.now().Unix()
	plan, err := s.planUpload(ctx, snap, in, now)
	if err != nil {
		return UploadCreated{}, err
	}
	free, err := s.store.Free()
	if err != nil {
		return UploadCreated{}, err
	}
	publicID, err := security.NewLinkToken()
	if err != nil {
		return UploadCreated{}, err
	}
	key, err := storage.NewObjectKey()
	if err != nil {
		return UploadCreated{}, err
	}
	writeToken := make([]byte, 32)
	if _, err := rand.Read(writeToken); err != nil {
		return UploadCreated{}, err
	}
	if err := s.store.CreateUpload(publicID); err != nil {
		return UploadCreated{}, err
	}
	size := in.Size.Value
	chunk := ChunkSize(snap.Int(settings.UploadChunkBytes), size)
	if single {
		chunk = max(1, size)
	}
	sess := models.UploadSession{
		PublicID: publicID, WriteTokenHash: security.TokenHash(hex.EncodeToString(writeToken)),
		Kind: models.UploadKindUser, StorageBackendID: models.LocalStorageBackendID, ObjectKey: key,
		Name: plan.name, DeclaredContentType: plan.contentType, DeclaredSize: size, ChunkBytes: chunk,
		ChunkCount: chunkCount(size, chunk), FileExpiresAt: plan.expiresAt, FileExpiresIn: plan.expiresIn,
		FileDownloads: plan.downloads, FilePasswordHash: plan.password, Status: models.UploadOpen,
		CreatedAt: now, LastActivityAt: now, ExpiresAt: uploadExpiry(now, now),
	}
	if actor.APIKey != nil {
		sess.APIKeyID = &actor.APIKey.ID
	}
	err = s.audit.inTx(ctx, s.db, func(tx *sql.Tx, _ *auditBatch) error {
		if err := refreshAccess(ctx, tx, actor); err != nil {
			return err
		}
		var charged *int64
		var amount int64
		if in.ReplaceFileID.Present() {
			target, rights, err := loadFile(ctx, tx, actor, in.ReplaceFileID.Value)
			if err != nil {
				return err
			}
			if err := rights.require(rights.manage); err != nil {
				return err
			}
			if target.Received || target.E2EMeta != nil {
				return Invalid(Field("replace_file_id", RuleNotAllowed))
			}
			sess.Kind, sess.ReplaceFileID, sess.UserID = models.UploadKindReplace, &target.ID, actorUserID(actor)
			if user, n := replaceCharge(actor, &target, size); user != 0 {
				charged, amount = &user, n
			}
		} else {
			owner, err := chooseOwner(ctx, tx, actor, in.Shared, in.OwnerGroupID, in.OwnerUserID)
			if err != nil {
				return err
			}
			sess.UserID, sess.OwnerGroupID, sess.AsShared = uploaderOf(actor, owner), owner.groupID, owner.shared
			charged, amount = sess.UserID, size
		}
		if sess.UserID != nil {
			open, err := models.CountUserOpenUploads(ctx, tx, *sess.UserID)
			if err != nil {
				return err
			}
			if open >= MaxOpenUploads {
				return ConcurrencyLimited(MaxOpenUploads, uploadsKind)
			}
		}
		if charged != nil {
			if err := checkQuota(ctx, tx, snap, *charged, amount); err != nil {
				return err
			}
		}
		pending, err := models.SumPendingUploadBytes(ctx, tx)
		if err != nil {
			return err
		}
		if free-pending-snap.Int(settings.UploadMinFreeBytes) < size {
			return ErrInsufficientStorage
		}
		if err := models.InsertUploadSession(ctx, tx, &sess); err != nil {
			return err
		}
		if sess.Kind == models.UploadKindUser && !actor.Local {
			values, err := json.Marshal(plan.lastValues)
			if err != nil {
				return err
			}
			return models.SetUserUploadLastValues(ctx, tx, actor.User.ID, string(values))
		}
		return nil
	})
	if err != nil {
		s.removeTemp(sess.PublicID)
		return UploadCreated{}, err
	}
	s.kick(sess.ExpiresAt)
	return UploadCreated{
		ID: sess.PublicID, ChunkSize: chunk, ChunkBodySize: chunk, ChunkCount: sess.ChunkCount,
		UploadExpiresAt: utcTime(sess.ExpiresAt),
	}, nil
}

// removeTemp removes the temporary file of the session publicID; a failure
// is logged and left to the cleanup at the next start.
func (s *Files) removeTemp(publicID string) {
	if err := s.store.RemoveUpload(publicID); err != nil {
		slog.Warn("failed to remove the temporary file of an upload", "error", err)
	}
}

// loadUpload reads the session publicID of actor: a session of another
// user, of a link, or that does not exist is upload_not_found. The CLI in
// local mode reaches every session that is not of a link.
func loadUpload(ctx context.Context, q models.Querier, actor *Actor, publicID string) (models.UploadSession, error) {
	if _, ok := security.ParseLinkToken(publicID); !ok {
		return models.UploadSession{}, ErrUploadNotFound
	}
	sess, err := models.GetUploadSessionByPublicID(ctx, q, publicID)
	if errors.Is(err, sql.ErrNoRows) {
		return sess, ErrUploadNotFound
	}
	if err != nil {
		return sess, err
	}
	if sess.Kind == models.UploadKindRequest ||
		(!actor.Local && (sess.UserID == nil || !actor.IsSelf(*sess.UserID))) {
		return sess, ErrUploadNotFound
	}
	return sess, nil
}

// stateError returns the answer to a chunk, a completion or an abort of
// the session s that is not open, or nil when it is open and not past its
// expiry at now. A completed session gets errUploadCompleted.
func stateError(s *models.UploadSession, now int64) error {
	switch s.Status {
	case models.UploadOpen:
		if s.ExpiresAt <= now {
			return ErrUploadExpired
		}
		return nil
	case models.UploadCompleting:
		return errFinalizing()
	case models.UploadCompleted:
		return errUploadCompleted
	case models.UploadAborted:
		if s.ErrorCode != nil && *s.ErrorCode == CodeUploadRevoked {
			return ErrUploadRevoked
		}
	}
	return ErrUploadExpired
}

// uploadDTO returns the answer of the session s with its received chunks.
func uploadDTO(s *models.UploadSession, chunks []models.UploadChunk) UploadSession {
	received := make([]int64, 0, len(chunks))
	for _, c := range chunks {
		received = append(received, c.ChunkIndex)
	}
	return UploadSession{
		ID: s.PublicID, Status: s.Status, ErrorCode: s.ErrorCode, Name: s.Name, Size: s.DeclaredSize,
		ChunkCount: s.ChunkCount, ReceivedChunks: received, FileID: s.ResultFileID,
		CreatedAt: utcTime(s.CreatedAt), UploadExpiresAt: utcTime(s.ExpiresAt),
	}
}

// GetUpload returns the session publicID of actor in any state.
func (s *Files) GetUpload(ctx context.Context, actor *Actor, publicID string) (UploadSession, error) {
	sess, err := loadUpload(ctx, s.db, actor, publicID)
	if err != nil {
		return UploadSession{}, err
	}
	chunks, err := models.ListUploadChunks(ctx, s.db, sess.ID)
	if err != nil {
		return UploadSession{}, err
	}
	return uploadDTO(&sess, chunks), nil
}

// ListUploads returns the open and completing sessions of the user of
// actor, the newest first.
func (s *Files) ListUploads(ctx context.Context, actor *Actor) (UploadSessionList, error) {
	if actor.Local {
		return UploadSessionList{}, errNoAccount
	}
	list, err := models.ListUserActiveUploads(ctx, s.db, actor.User.ID)
	if err != nil {
		return UploadSessionList{}, err
	}
	out := UploadSessionList{Items: make([]UploadSession, 0, len(list))}
	for i := range list {
		chunks, err := models.ListUploadChunks(ctx, s.db, list[i].ID)
		if err != nil {
			return UploadSessionList{}, err
		}
		out.Items = append(out.Items, uploadDTO(&list[i], chunks))
	}
	return out, nil
}

// ChunkBody is the body of a chunk: its reader, the length that the
// request declared (-1 when unknown) and the SHA-256 that its
// Content-Digest gave (nil without one).
type ChunkBody struct {
	Body          io.Reader
	ContentLength int64
	SHA256        []byte
}

// PutChunk stores the chunk index of the session publicID of actor. The
// body must have the length of the chunk exactly; a chunk received before
// is accepted again only with the same content. The chunk is written to
// the temporary file before it is recorded, and only one request writes a
// chunk at a time.
func (s *Files) PutChunk(ctx context.Context, actor *Actor, publicID string, index int64, body ChunkBody) error {
	sess, err := loadUpload(ctx, s.db, actor, publicID)
	if err != nil {
		return err
	}
	if err := stateError(&sess, s.now().Unix()); err != nil {
		return err
	}
	if index < 0 || index >= sess.ChunkCount {
		return Invalid(FieldLimit("index", RuleOutOfRange, sess.ChunkCount-1))
	}
	want := chunkLength(&sess, index)
	lengthErr := Invalid(FieldLimit(bodyField, RuleOutOfRange, want))
	if body.ContentLength >= 0 && body.ContentLength != want {
		return lengthErr
	}
	k := chunkKey{session: sess.ID, index: index}
	if !s.chunks.lock(k) {
		return StateConflict(ReasonChunkInProgress, "the chunk is being written by another request", chunkBusyRetryAfter)
	}
	defer s.chunks.unlock(k)
	prev, err := models.GetUploadChunk(ctx, s.db, sess.ID, index)
	switch {
	case err == nil:
		return s.recheckChunk(prev, body, want, lengthErr)
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	free, err := s.store.Free()
	if err != nil {
		return err
	}
	if free-s.snapshot(ctx).Int(settings.UploadMinFreeBytes) < want {
		return ErrInsufficientStorage
	}
	h := sha256.New()
	var head bytes.Buffer
	r := io.TeeReader(io.LimitReader(body.Body, want+1), h)
	if index == 0 {
		r = io.TeeReader(r, &limitedBuffer{buf: &head, n: uploadSniffBytes})
	}
	n, err := s.store.WriteUpload(sess.PublicID, index*sess.ChunkBytes, r)
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok || (err == nil && n != want) {
		return lengthErr
	}
	switch {
	case errors.Is(err, storage.ErrNoSpace):
		return ErrInsufficientStorage
	case errors.Is(err, storage.ErrNotExist):
		return ErrUploadExpired
	case err != nil:
		return err
	}
	sum := h.Sum(nil)
	if body.SHA256 != nil && !bytes.Equal(sum, body.SHA256) {
		return errDigestMismatch
	}
	now := s.now().Unix()
	sumHex := hex.EncodeToString(sum)
	return inTx(ctx, s.db, func(tx *sql.Tx) error {
		ok, err := models.TouchUploadSession(ctx, tx, sess.ID, now, uploadExpiry(sess.CreatedAt, now))
		if err != nil {
			return err
		}
		if !ok {
			cur, err := models.GetUploadSession(ctx, tx, sess.ID)
			if err != nil {
				return err
			}
			return stateError(&cur, now)
		}
		if index == 0 && sess.E2EHeader == nil {
			if err := models.SetUploadDetectedContentType(ctx, tx, sess.ID, security.DetectContentType(head.Bytes())); err != nil {
				return err
			}
		}
		return models.PutUploadChunk(ctx, tx, models.UploadChunk{
			UploadSessionID: sess.ID, ChunkIndex: index, ReceivedSize: want, ReceivedSHA256: sumHex,
			StoredSHA256: sumHex, ReceivedAt: now,
		})
	})
}

// recheckChunk answers a chunk sent again: the body is read and hashed
// without being written; the same content succeeds and another one is
// state_conflict chunk_conflict.
func (s *Files) recheckChunk(prev models.UploadChunk, body ChunkBody, want int64, lengthErr error) error {
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(body.Body, want+1))
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok || (err == nil && n != want) {
		return lengthErr
	}
	if err != nil {
		return err
	}
	sum := h.Sum(nil)
	if body.SHA256 != nil && !bytes.Equal(sum, body.SHA256) {
		return errDigestMismatch
	}
	if hex.EncodeToString(sum) != prev.ReceivedSHA256 {
		return StateConflict(ReasonChunkConflict, "the chunk was received before with another content", 0)
	}
	return nil
}

// limitedBuffer keeps the first n bytes written to it.
type limitedBuffer struct {
	buf *bytes.Buffer
	n   int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if rest := b.n - b.buf.Len(); rest > 0 {
		b.buf.Write(p[:min(rest, len(p))])
	}
	return len(p), nil
}

// AbortUpload ends the open session publicID of actor (aborted without an
// error code) and removes its temporary file.
func (s *Files) AbortUpload(ctx context.Context, actor *Actor, publicID string) error {
	sess, err := loadUpload(ctx, s.db, actor, publicID)
	if err != nil {
		return err
	}
	now := s.now().Unix()
	err = inTx(ctx, s.db, func(tx *sql.Tx) error {
		cur, err := models.GetUploadSession(ctx, tx, sess.ID)
		if err != nil {
			return err
		}
		if cur.Status == models.UploadOpen {
			ok, err := models.FinishUploadSession(ctx, tx, sess.ID, models.UploadAborted, nil, now)
			if err != nil || ok {
				return err
			}
		}
		return stateError(&cur, now)
	})
	if err != nil {
		return err
	}
	s.removeTemp(sess.PublicID)
	s.recompute()
	return nil
}

// CompleteUpload makes the file of the session publicID of actor and
// reports whether it was created now (false: the session had completed and
// the same file is returned). All chunks must have been received
// (upload_incomplete with params.missing_chunks otherwise). The work after
// the session moved to completing runs to its end even when the client
// goes away, within UploadCompleteTimeout.
func (s *Files) CompleteUpload(ctx context.Context, actor *Actor, publicID string) (File, bool, error) {
	sess, err := loadUpload(ctx, s.db, actor, publicID)
	if err != nil {
		return File{}, false, err
	}
	now := s.now().Unix()
	if sess.Status == models.UploadCompleted {
		f, err := s.completedFile(ctx, actor, &sess)
		return f, false, err
	}
	if err := stateError(&sess, now); err != nil {
		return File{}, false, err
	}
	chunks, err := models.ListUploadChunks(ctx, s.db, sess.ID)
	if err != nil {
		return File{}, false, err
	}
	var received int64
	for _, c := range chunks {
		received += c.ReceivedSize
	}
	if int64(len(chunks)) != sess.ChunkCount || received != sess.DeclaredSize {
		return File{}, false, &Error{Code: CodeUploadIncomplete, Message: "chunks of the upload are missing",
			Params: map[string]any{"missing_chunks": sess.ChunkCount - int64(len(chunks))}}
	}
	changed := false
	err = inTx(ctx, s.db, func(tx *sql.Tx) error {
		cur, err := models.GetUploadSession(ctx, tx, sess.ID)
		if err != nil {
			return err
		}
		if err := stateError(&cur, now); err != nil {
			return err
		}
		ok, err := uploadTargetOK(ctx, tx, &cur)
		if err != nil {
			return err
		}
		if !ok {
			changed = true
			code := CodeStateConflict
			_, err := models.FinishUploadSession(ctx, tx, sess.ID, models.UploadFailed, &code, now)
			return err
		}
		started, err := models.StartUploadCompletion(ctx, tx, sess.ID, now)
		if err == nil && !started {
			err = errFinalizing()
		}
		return err
	})
	if err != nil {
		if errors.Is(err, errUploadCompleted) {
			return s.CompleteUpload(ctx, actor, publicID)
		}
		return File{}, false, err
	}
	if changed {
		s.removeTemp(sess.PublicID)
		return File{}, false, errTargetChanged()
	}
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), UploadCompleteTimeout)
	defer cancel()
	f, err := s.finishUpload(work, actor, sess.ID, chunks, false)
	if err != nil {
		return File{}, false, err
	}
	out, err := s.fileDTO(ctx, s.db, actor, f)
	return out, true, err
}

// errFinalizing returns the answer to a request for a completing session.
func errFinalizing() *Error {
	return StateConflict(ReasonUploadFinalizing, "the upload is being completed", uploadFinalizingRetryAfter)
}

// errTargetChanged returns the answer to a completion whose owner, group or
// replaced file no longer allows the upload.
func errTargetChanged() *Error {
	return StateConflict(ReasonUploadTargetChanged, "the destination of the upload changed", 0)
}

// completedFile returns the file of the completed session sess to actor;
// a file that is gone or hidden is upload_expired.
func (s *Files) completedFile(ctx context.Context, actor *Actor, sess *models.UploadSession) (File, error) {
	if sess.ResultFileID == nil {
		return File{}, ErrUploadExpired
	}
	f, _, err := loadFile(ctx, s.db, actor, *sess.ResultFileID)
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden) {
		return File{}, ErrUploadExpired
	}
	if err != nil {
		return File{}, err
	}
	return s.fileDTO(ctx, s.db, actor, f)
}

// sessionActor returns the actor of the user of the session sess, read
// through q: the CLI in local mode when it has no user, and ok false when
// the user is deleted.
func sessionActor(ctx context.Context, q models.Querier, sess *models.UploadSession) (*Actor, bool, error) {
	if sess.UserID == nil {
		return LocalActor(), true, nil
	}
	user, err := models.GetUser(ctx, q, *sess.UserID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && user.DeletedAt != nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	a := &Actor{User: user}
	return a, true, LoadAccess(ctx, q, a)
}

// uploadTargetOK reports whether the session sess may still complete: its
// user is not deleted, keeps shared.manage for a shared file and the group
// of a group file, which is not deleted, and may still change the file it
// replaces.
func uploadTargetOK(ctx context.Context, q models.Querier, sess *models.UploadSession) (bool, error) {
	actor, ok, err := sessionActor(ctx, q, sess)
	if err != nil || !ok {
		return false, err
	}
	switch {
	case sess.Kind == models.UploadKindReplace:
		if sess.ReplaceFileID == nil {
			return false, nil
		}
		f, rights, err := loadFile(ctx, q, actor, *sess.ReplaceFileID)
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden) {
			return false, nil
		}
		return err == nil && rights.manage && !f.Received && f.E2EMeta == nil, err
	case sess.AsShared:
		return actor.Has(models.PermissionSharedManage), nil
	case sess.OwnerGroupID != nil:
		err := checkGroupTarget(ctx, q, actor, *sess.OwnerGroupID, ownerGroupField)
		var se *Error
		if errors.As(err, &se) {
			return false, nil
		}
		return err == nil, err
	}
	return true, nil
}

// finishUpload completes the session id, which is completing, from its
// chunks: the temporary file becomes the object (unless retry finds it
// there already), and one transaction creates the blob and the file (or
// changes the replaced file) and marks the session completed. actor is the
// requester, nil for the expiry timer. On failure the session becomes
// failed with the code of the answer, and the object is queued for
// deletion.
func (s *Files) finishUpload(ctx context.Context, actor *Actor, id int64, chunks []models.UploadChunk, retry bool) (models.File, error) {
	sess, err := models.GetUploadSession(ctx, s.db, id)
	if err != nil {
		return models.File{}, err
	}
	placed := false
	if retry {
		placed, err = s.store.Exists(sess.ObjectKey)
		if err != nil {
			return models.File{}, s.failUpload(ctx, &sess, err, false, retry)
		}
	}
	if !placed {
		if err := s.store.CommitUpload(sess.PublicID, sess.ObjectKey); err != nil {
			return models.File{}, s.failUpload(ctx, &sess, err, false, retry)
		}
	}
	sums := make([]string, 0, len(chunks))
	for _, c := range chunks {
		sums = append(sums, c.StoredSHA256)
	}
	digest, err := storage.CombineDigests(sums)
	if err != nil {
		return models.File{}, s.failUpload(ctx, &sess, err, true, retry)
	}
	var f models.File
	var purgeAt int64
	changed := false
	err = s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
		cur, err := models.GetUploadSession(ctx, tx, id)
		if err != nil {
			return err
		}
		if cur.Status != models.UploadCompleting {
			return stateError(&cur, s.now().Unix())
		}
		ok, err := uploadTargetOK(ctx, tx, &cur)
		if err != nil {
			return err
		}
		now := s.now().Unix()
		if !ok {
			changed = true
			code := CodeStateConflict
			if _, err := models.FinishUploadSession(ctx, tx, id, models.UploadFailed, &code, now); err != nil {
				return err
			}
			return queueObject(ctx, tx, &cur, now)
		}
		blob := models.Blob{
			StorageBackendID: cur.StorageBackendID, ObjectKey: cur.ObjectKey, ContentSize: cur.DeclaredSize,
			StoredSize: cur.DeclaredSize, StoredDigest: digest, DigestChunkBytes: cur.ChunkBytes, CreatedAt: now,
		}
		if err := models.InsertBlob(ctx, tx, &blob); err != nil {
			return err
		}
		sniffed := ""
		if cur.DetectedContentType != nil {
			sniffed = *cur.DetectedContentType
		}
		contentType := security.ResolveContentType(cur.Name, sniffed)
		event := AuditEvent{Action: ActionFileUpload, TargetType: TargetFile}
		var before models.File
		if cur.Kind == models.UploadKindReplace {
			f, err = models.GetFile(ctx, tx, *cur.ReplaceFileID)
			if err != nil {
				return err
			}
			before = f
			f.BlobID, f.SizeBytes, f.ContentType, f.TypeCategory = blob.ID, cur.DeclaredSize, contentType, security.TypeCategory(contentType)
			f.Name, f.NameFold, f.UploadedByUserID = cur.Name, FoldName(cur.Name), cur.UserID
			recheckHotlink(&f)
			if err := saveFile(ctx, tx, &f, now); err != nil {
				return err
			}
			event.Action = ActionFileReplace
			event.Details = map[string]any{"upload_id": cur.ID}
		} else {
			token, err := security.NewLinkToken()
			if err != nil {
				return err
			}
			f = models.File{
				ShareToken: &token, OwnerGroupID: cur.OwnerGroupID, UploadedByUserID: cur.UserID, BlobID: blob.ID,
				Name: cur.Name, NameFold: FoldName(cur.Name), ContentType: contentType,
				TypeCategory: security.TypeCategory(contentType), SizeBytes: cur.DeclaredSize,
				PasswordHash: cur.FilePasswordHash, ExpiresAt: cur.FileExpiresAt, DownloadsRemaining: cur.FileDownloads,
				CreatedAt: now, UpdatedAt: now,
			}
			if cur.FileExpiresIn != nil {
				at := now + *cur.FileExpiresIn
				f.ExpiresAt = &at
			}
			switch {
			case cur.AsShared:
				f.SharedByUserID = cur.UserID
			case cur.OwnerGroupID == nil:
				f.OwnerUserID = cur.UserID
			}
			if err := models.InsertFile(ctx, tx, &f); err != nil {
				return err
			}
			before = f
		}
		event.TargetID = f.ID
		if done, err := models.CompleteUploadSession(ctx, tx, id, f.ID, now); err != nil || !done {
			if err == nil {
				err = errors.New("the upload session left the completing state")
			}
			return err
		}
		if at, ok := models.FilePurgeAt(&f); ok {
			purgeAt = at
		}
		if err := audit.add(ctx, tx, actor, event); err != nil {
			return err
		}
		audit.notify(fileEvent(&before, &f))
		return nil
	})
	if err != nil {
		return models.File{}, s.failUpload(ctx, &sess, err, true, retry)
	}
	s.removeTemp(sess.PublicID)
	if changed {
		return models.File{}, errTargetChanged()
	}
	s.addStat(models.UsageStat{Uploads: 1, BytesReceived: sess.DeclaredSize})
	if purgeAt > 0 {
		s.kick(purgeAt)
	}
	return f, nil
}

// queueObject queues the object of the session sess for deletion at now.
func queueObject(ctx context.Context, q models.Querier, sess *models.UploadSession, now int64) error {
	return models.InsertStorageGarbage(ctx, q, &models.StorageGarbage{
		StorageBackendID: sess.StorageBackendID, ObjectKey: sess.ObjectKey, Reason: models.GarbageUnreferenced,
		EnqueuedAt: now, NotBefore: now,
	})
}

// failUpload marks the completing session sess failed after cause, with
// the error code of the answer to cause (internal_error for a retry), and
// queues its object for deletion when placed; the temporary file is
// removed once that committed. When the session cannot be marked, it stays
// completing for the expiry timer. It returns the answer. A cause that is
// an answer about the state of the session is returned as it is.
func (s *Files) failUpload(ctx context.Context, sess *models.UploadSession, cause error, placed, retry bool) error {
	answer := uploadFailure(cause)
	switch answer.Code {
	case CodeStateConflict, CodeUploadExpired, CodeUploadRevoked:
		return answer
	}
	slog.Error("failed to complete an upload", "upload_id", sess.ID, "error", cause)
	now := s.now().Unix()
	code := answer.Code
	if retry {
		code = CodeInternalError
	}
	ctx = context.WithoutCancel(ctx)
	err := inTx(ctx, s.db, func(tx *sql.Tx) error {
		ok, err := models.FinishUploadSession(ctx, tx, sess.ID, models.UploadFailed, &code, now)
		if err != nil || !ok || !placed {
			return err
		}
		return queueObject(ctx, tx, sess, now)
	})
	if err != nil {
		slog.Error("failed to record the failure of an upload", "upload_id", sess.ID, "error", err)
		return answer
	}
	s.removeTemp(sess.PublicID)
	s.kick(now)
	return answer
}

// uploadFailure returns the answer to the failure err of a completion: an
// answer of the service as it is, server_busy for a busy database or an
// expired context, storage_unavailable for the storage, and internal_error
// otherwise.
func uploadFailure(err error) *Error {
	var se *Error
	switch {
	case errors.As(err, &se):
		return se
	case models.IsBusy(err), errors.Is(err, context.DeadlineExceeded):
		return ServerBusy(1)
	case errors.Is(err, storage.ErrNotExist), errors.Is(err, storage.ErrNoSpace):
		return NewError(CodeStorageUnavailable, "the storage is not available")
	}
	return NewError(CodeInternalError, "internal error")
}

// UploadFile stores a whole file sent in one request of size bytes with
// the options opts: an upload session of one chunk that is created,
// written and completed at once.
func (s *Files) UploadFile(ctx context.Context, actor *Actor, opts UploadOptions, size int64, body ChunkBody) (File, error) {
	if size < 0 {
		return File{}, Invalid(Field(bodyField, RuleRequired))
	}
	in := UploadCreate{
		FileLimits: opts.FileLimits, Name: opts.Name, Size: Value(size), Password: opts.Password,
		Shared: opts.Shared, OwnerGroupID: opts.OwnerGroupID, ServerEncryption: opts.ServerEncryption,
	}
	created, err := s.createUpload(ctx, actor, in, true)
	if err != nil {
		return File{}, err
	}
	body.ContentLength = size
	if err := s.PutChunk(ctx, actor, created.ID, 0, body); err != nil {
		if abortErr := s.AbortUpload(context.WithoutCancel(ctx), actor, created.ID); abortErr != nil {
			slog.Warn("failed to abort a single upload", "error", abortErr)
		}
		return File{}, err
	}
	f, _, err := s.CompleteUpload(ctx, actor, created.ID)
	return f, err
}
