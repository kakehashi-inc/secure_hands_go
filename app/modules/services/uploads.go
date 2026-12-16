package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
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
	Name             Optional[string]    `json:"name"`
	Size             Optional[int64]     `json:"size"`
	ContentType      Optional[string]    `json:"content_type"`
	E2E              Optional[UploadE2E] `json:"e2e"`
	Password         Optional[string]    `json:"password"`
	Shared           Optional[bool]      `json:"shared"`
	OwnerGroupID     Optional[int64]     `json:"owner_group_id"`
	ReplaceFileID    Optional[int64]     `json:"replace_file_id"`
	ServerEncryption Optional[bool]      `json:"server_encryption"`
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

// uploadServerEncryption returns whether a new file is encrypted on the server
// under policy when the request asks for explicit. Without a value the
// policy decides: true for optional_on and required, false for optional_off
// and disabled. A value against the policy is policy_violation: true under
// disabled (server_encryption_unavailable) and false under required
// (server_encryption_required).
func uploadServerEncryption(policy string, explicit Optional[bool], errs *[]FieldError) (bool, error) {
	if explicit.Null {
		*errs = append(*errs, Field(encryptionField, RuleNotNullable))
		return false, nil
	}
	if !explicit.Present() {
		return policy == settings.PolicyOptionalOn || policy == settings.PolicyRequired, nil
	}
	switch {
	case policy == settings.PolicyDisabled && explicit.Value:
		return false, PolicyViolation(PolicyServerEncryptionUnavailable)
	case policy == settings.PolicyRequired && !explicit.Value:
		return true, PolicyViolation(PolicyServerEncryptionRequired)
	}
	return explicit.Value, nil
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
	encrypt     bool
	e2e         *e2eUpload
	lastValues  map[string]any
}

// planUpload checks in at now and hashes its password.
func (s *Files) planUpload(ctx context.Context, snap *settings.Snapshot, in UploadCreate, now int64) (uploadPlan, error) {
	p := uploadPlan{in: in}
	errs := notNullable(nullMember{fileNameField, in.Name.Null}, nullMember{"size", in.Size.Null},
		nullMember{sharedField, in.Shared.Null}, nullMember{ownerGroupField, in.OwnerGroupID.Null},
		nullMember{"replace_file_id", in.ReplaceFileID.Null}, nullMember{passwordField, in.Password.Null},
		nullMember{e2eField, in.E2E.Null})
	if in.E2E.Present() {
		p.e2e = parseUploadE2E(in.E2E.Value, false, &errs)
	}
	switch {
	case p.e2e != nil:
		if in.Name.Present() && in.Name.Value != "" {
			errs = append(errs, Field(fileNameField, RuleNotAllowed))
		}
		if in.ContentType.Present() {
			errs = append(errs, Field("content_type", RuleNotAllowed))
		}
		if in.Size.Present() && !validE2ESize(in.Size.Value) {
			errs = append(errs, Field("size", RuleInvalidFormat))
		}
	case in.Name.Present():
		p.name = fileName(in.Name.Value, fileNameField, &errs)
	case !in.Name.Null:
		errs = append(errs, Field(fileNameField, RuleRequired))
	}
	switch {
	case !in.Size.Present() && !in.Size.Null:
		errs = append(errs, Field("size", RuleRequired))
	case in.Size.Present() && in.Size.Value < 0:
		errs = append(errs, FieldLimit("size", RuleOutOfRange, 0))
	}
	if p.e2e == nil {
		p.contentType = declaredContentType(in.ContentType, &errs)
	} else {
		p.contentType = e2eContentType
	}
	encrypt, policyErr := uploadServerEncryption(snap.String(settings.EncryptionServerPolicy), in.ServerEncryption, &errs)
	p.encrypt = encrypt
	if policyErr == nil {
		policyErr = e2eUploadPolicy(snap, p.e2e != nil)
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
			"owner_group_id": nil, "server_encryption": encrypt, "e2e": p.e2e != nil}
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
// owner (openUpload). The checks of the kind are the open sessions of the
// user (MaxOpenUploads) and the quota. The last upload values of the user
// are stored for a new file, except for the CLI in local mode.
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
	spec := sessionSpec{
		kind: models.UploadKindUser, name: plan.name, contentType: plan.contentType, size: in.Size.Value,
		encrypt: plan.encrypt, single: single, e2e: plan.e2e != nil,
	}
	spec.reserve = func(tx *sql.Tx, sess *models.UploadSession) error {
		sess.FileExpiresAt, sess.FileExpiresIn, sess.FileDownloads = plan.expiresAt, plan.expiresIn, plan.downloads
		sess.FilePasswordHash = plan.password
		if actor.APIKey != nil {
			sess.APIKeyID = &actor.APIKey.ID
		}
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
			if target.Received {
				return Invalid(Field("replace_file_id", RuleNotAllowed))
			}
			if plan.e2e != nil {
				if err := checkOwnerEnvelope(ctx, tx, actor, target.OwnerGroupID, plan.e2e); err != nil {
					return err
				}
			}
			sess.Kind, sess.ReplaceFileID, sess.UserID = models.UploadKindReplace, &target.ID, actorUserID(actor)
			if user, n := replaceCharge(actor, &target, sess.DeclaredSize); user != 0 {
				charged, amount = &user, n
			}
		} else {
			owner, err := chooseOwner(ctx, tx, actor, in.Shared, in.OwnerGroupID, in.OwnerUserID)
			if err != nil {
				return err
			}
			sess.UserID, sess.OwnerGroupID, sess.AsShared = uploaderOf(actor, owner), owner.groupID, owner.shared
			charged, amount = sess.UserID, sess.DeclaredSize
			if plan.e2e != nil {
				if err := checkOwnerEnvelope(ctx, tx, actor, owner.groupID, plan.e2e); err != nil {
					return err
				}
			}
		}
		if plan.e2e != nil {
			setSessionE2E(sess, plan.e2e)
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
			return checkQuota(ctx, tx, snap, *charged, amount)
		}
		return nil
	}
	spec.record = func(tx *sql.Tx, sess *models.UploadSession) error {
		if sess.Kind != models.UploadKindUser || actor.Local {
			return nil
		}
		values, err := json.Marshal(plan.lastValues)
		if err != nil {
			return err
		}
		return models.SetUserUploadLastValues(ctx, tx, actor.User.ID, string(values))
	}
	sess, _, err := s.openUpload(ctx, snap, spec, now)
	if err != nil {
		return UploadCreated{}, err
	}
	return uploadCreated(&sess, ""), nil
}

// uploadCreated returns the answer to the creation of sess with its write
// token (empty for a session that the token does not authorize). The
// chunks of an end-to-end upload carry chunk_size plain bytes of the file
// as chunk_body_size bytes of ciphertext.
func uploadCreated(sess *models.UploadSession, token string) UploadCreated {
	plain := sess.ChunkBytes
	if sess.E2EHeader != nil {
		plain = e2ePlainChunk(sess.ChunkBytes)
	}
	return UploadCreated{
		ID: sess.PublicID, UploadToken: token, ChunkSize: plain, ChunkBodySize: sess.ChunkBytes,
		ChunkCount: sess.ChunkCount, UploadExpiresAt: utcTime(sess.ExpiresAt),
	}
}

// e2eUploadPolicy returns the policy_violation of an upload that is end-to-end
// encrypted when e2e is set: e2e_unavailable when end-to-end encryption is
// unavailable (E2EAvailable), and e2e_required for a plain upload while the
// settings require end-to-end encryption.
func e2eUploadPolicy(snap *settings.Snapshot, e2e bool) error {
	switch {
	case e2e && !E2EAvailable(snap):
		return PolicyViolation(PolicyE2EUnavailable)
	case !e2e && e2eRequired(snap):
		return PolicyViolation(PolicyE2ERequired)
	}
	return nil
}

// sessionSpec is an upload session for openUpload: the file it makes and
// the checks of its kind.
type sessionSpec struct {
	kind        string
	name        string
	contentType string
	size        int64
	encrypt     bool
	// e2e marks an upload of end-to-end ciphertext: its chunks are whole
	// end-to-end chunks, which the server layer encrypts one by one.
	e2e bool
	// single makes the whole file one chunk.
	single bool
	// reserve runs first in the transaction of the creation: it checks
	// what the kind of the session needs and fills in its target.
	reserve func(tx *sql.Tx, sess *models.UploadSession) error
	// record, when set, runs in the same transaction after the session is
	// inserted.
	record func(tx *sql.Tx, sess *models.UploadSession) error
}

// openUpload opens the session spec at now, stored on the storage backend
// that receives new uploads, and returns it with its write token. The
// temporary file of the local storage, or the multipart upload of an S3
// backend (none for an empty file), is created before the transaction,
// which runs spec.reserve, checks the free space for the local storage and
// inserts the session.
func (s *Files) openUpload(ctx context.Context, snap *settings.Snapshot, spec sessionSpec, now int64) (models.UploadSession, string, error) {
	free, err := s.store.Free()
	if err != nil {
		return models.UploadSession{}, "", err
	}
	target, err := models.GetUploadTargetStorageBackend(ctx, s.db)
	if err != nil {
		return models.UploadSession{}, "", err
	}
	var remote *storage.S3
	if target.ID != models.LocalStorageBackendID {
		if remote, err = s.backends.s3Of(ctx, &target); err != nil {
			slog.Error("failed to open the S3 storage", "backend", target.ID, "error", err)
			return models.UploadSession{}, "", errStorage
		}
	}
	publicID, err := security.NewLinkToken()
	if err != nil {
		return models.UploadSession{}, "", err
	}
	key, err := storage.NewObjectKey()
	if err != nil {
		return models.UploadSession{}, "", err
	}
	token, tokenHash, err := security.NewPrefixedToken(security.UploadTokenPrefix)
	if err != nil {
		return models.UploadSession{}, "", err
	}
	size := spec.size
	chunk := ChunkSize(snap.Int(settings.UploadChunkBytes), size)
	layerChunk := int64(encryption.SHC1ChunkSize)
	switch {
	case spec.single:
		chunk = max(1, size)
	case spec.e2e:
		chunk, layerChunk = e2eBodyChunk(chunk), encryption.SHC1DoubleChunkSize
	}
	stored := size
	var dek []byte
	var header *encryption.SHC1Header
	if spec.encrypt {
		if dek, header, err = newServerLayer(s.keyring, layerChunk); err != nil {
			return models.UploadSession{}, "", err
		}
		stored = encryption.SHC1StoredSize(size, header.ChunkSize())
	}
	sess := models.UploadSession{
		PublicID: publicID, WriteTokenHash: tokenHash, Kind: spec.kind, StorageBackendID: target.ID,
		ObjectKey: key, Name: spec.name, DeclaredContentType: spec.contentType, DeclaredSize: size,
		ChunkBytes: chunk, ChunkCount: chunkCount(size, chunk), Status: models.UploadOpen,
		CreatedAt: now, LastActivityAt: now, ExpiresAt: uploadExpiry(now, now),
	}
	switch {
	case remote == nil:
		if err := s.store.CreateUpload(publicID); err != nil {
			return models.UploadSession{}, "", err
		}
	case size > 0:
		id, err := remote.CreateMultipart(ctx, key)
		if err != nil {
			slog.Error("failed to start an S3 multipart upload", "backend", target.ID, "error", err)
			return models.UploadSession{}, "", errStorage
		}
		sess.S3UploadID = &id
	}
	err = s.audit.inTx(ctx, s.db, func(tx *sql.Tx, _ *auditBatch) error {
		if err := spec.reserve(tx, &sess); err != nil {
			return err
		}
		if remote == nil {
			pending, err := models.SumPendingUploadBytes(ctx, tx)
			if err != nil {
				return err
			}
			if free-pending-snap.Int(settings.UploadMinFreeBytes) < stored {
				return ErrInsufficientStorage
			}
		}
		if err := models.InsertUploadSession(ctx, tx, &sess); err != nil {
			return err
		}
		if dek != nil {
			if err := s.wrapDataKey(ctx, tx, encryption.DataKeyTableUploadSessions, sess.ID, header, dek); err != nil {
				return err
			}
		}
		if spec.record != nil {
			return spec.record(tx, &sess)
		}
		return nil
	})
	if err != nil {
		s.removeTemp(sess.PublicID)
		if sess.S3UploadID != nil {
			s.abortUnused(ctx, remote, sess.StorageBackendID, sess.ObjectKey, *sess.S3UploadID)
		}
		return models.UploadSession{}, "", err
	}
	s.kick(sess.ExpiresAt)
	return sess, token, nil
}

// abortUnused aborts the multipart upload uploadID of key, which nothing
// refers to, on the S3 backend remote (the row backendID). When that
// fails, the upload is queued in storage_garbage to be aborted later; when
// that fails too, it is logged and left to maintenance verify and the
// lifecycle rule of the bucket.
func (s *Files) abortUnused(ctx context.Context, remote *storage.S3, backendID int64, key, uploadID string) {
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), storage.CheckStepTimeout)
	defer cancel()
	err := remote.AbortMultipart(work, key, uploadID)
	if err == nil {
		return
	}
	now := s.now().Unix()
	qerr := inTx(work, s.db, func(tx *sql.Tx) error {
		return models.InsertStorageGarbage(work, tx, &models.StorageGarbage{
			StorageBackendID: backendID, ObjectKey: key, Reason: models.GarbageIncompleteUpload,
			S3UploadID: &uploadID, EnqueuedAt: now, NotBefore: now + garbageRetryWait(0),
		})
	})
	if qerr != nil {
		slog.Error("failed to abort an unused S3 multipart upload", "backend", backendID,
			"key", key, "error", err, "queue_error", qerr)
		return
	}
	s.kick(now + garbageRetryWait(0))
}

// newServerLayer returns a new data key and the SHC1 header of the server
// layer with the plaintext chunk chunkSize for it (SHC1ChunkSize over plain
// content, SHC1DoubleChunkSize over end-to-end ciphertext). keyring must be
// set.
func newServerLayer(keyring *encryption.Keyring, chunkSize int64) ([]byte, *encryption.SHC1Header, error) {
	if keyring == nil {
		return nil, nil, errors.New("server-side encryption needs secret.key")
	}
	dek, err := encryption.NewDataKey()
	if err != nil {
		return nil, nil, err
	}
	header, err := encryption.NewSHC1Header(dek, encryption.LayerServer, chunkSize)
	return dek, header, err
}

// wrapDataKey stores in the row id of table (blobs or upload_sessions),
// inside the transaction tx that inserted it, the SHC1 header and the data
// key dek wrapped for that row with the current key generation, which it
// first checks against the database (Keyring.Sync).
func (s *Files) wrapDataKey(ctx context.Context, tx *sql.Tx, table string, id int64, header *encryption.SHC1Header, dek []byte) error {
	if err := s.keyring.Sync(ctx, tx); err != nil {
		return err
	}
	wrapped, gen, err := s.keyring.WrapDataKey(table, id, dek)
	if err != nil {
		return err
	}
	if table == encryption.DataKeyTableBlobs {
		return models.SetBlobDataKey(ctx, tx, id, header.Bytes(), gen, wrapped)
	}
	return models.SetUploadSessionDataKey(ctx, tx, id, header.Bytes(), gen, wrapped)
}

// sessionCipher returns the SHC1 cipher of the session sess, which is
// encrypted on the server.
func (s *Files) sessionCipher(sess *models.UploadSession) (*encryption.SHC1Cipher, []byte, error) {
	dek, err := s.keyring.UnwrapDataKey(encryption.DataKeyTableUploadSessions, sess.ID, sess.WrappedDEK)
	if err != nil {
		return nil, nil, err
	}
	c, err := encryption.NewSHC1Cipher(sess.ServerHeader, dek)
	return c, dek, err
}

// storedChunkBytes returns the stored length of a chunk of the session sess
// that holds chunkBytes bytes of content; c is its cipher, nil for a plain
// session. The content chunks are whole SHC1 chunks except the last one.
func storedChunkBytes(c *encryption.SHC1Cipher, chunkBytes int64) int64 {
	if c == nil {
		return chunkBytes
	}
	return encryption.SHC1StoredSize(chunkBytes, c.Header().ChunkSize())
}

// removeTemp removes the temporary files of the session publicID
// (removeTemps).
func (s *Files) removeTemp(publicID string) {
	s.removeTemps([]string{publicID})
}

// removeTemps removes the temporary files of the sessions ids: the file of
// a session of the local storage, and the files of the chunks of an S3
// session. A failure is logged and left to the cleanup at the next start.
func (s *Files) removeTemps(ids []string) {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	names, err := s.store.ListUploads()
	if err != nil {
		slog.Warn("failed to list the temporary files of the uploads", "error", err)
		return
	}
	for _, name := range names {
		if set[tempSession(name)] {
			s.removeFile(name)
		}
	}
}

// removeFile removes the temporary file name of tmp/uploads; a failure is
// logged and left to the cleanup at the next start.
func (s *Files) removeFile(name string) {
	if err := s.store.RemoveUpload(name); err != nil {
		slog.Warn("failed to remove the temporary file of an upload", "error", err)
	}
}

// tempSession returns the public ID of the session of the temporary file
// name: the name up to its first dot.
func tempSession(name string) string {
	id, _, _ := strings.Cut(name, ".")
	return id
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
// is accepted again only with the same content. The chunk is written before
// it is recorded, and only one request writes a chunk at a time: to its
// place in the temporary file of a session of the local storage, or, for an
// S3 backend, to a temporary file of its own that, once its digest is
// checked, is sent as the part index+1 of the multipart upload (its ETag is
// recorded) and removed. Before the first part of a chunk is sent, the
// chunk is reserved with its digest (models.ReserveUploadChunk), and a
// reserved chunk is sent again only with the same content: the SHC1 nonce
// of a chunk depends on its index only, so the storage never receives two
// different contents encrypted with one nonce. The one empty chunk of an
// empty file on S3 stays in its temporary file until the completion.
func (s *Files) PutChunk(ctx context.Context, actor *Actor, publicID string, index int64, body ChunkBody) error {
	sess, err := loadUpload(ctx, s.db, actor, publicID)
	if err != nil {
		return err
	}
	return s.putChunk(ctx, sess, index, body)
}

// putChunk stores the chunk index of the session sess (PutChunk).
func (s *Files) putChunk(ctx context.Context, sess models.UploadSession, index int64, body ChunkBody) error {
	var err error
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
	var enc *encryption.SHC1Cipher
	if sess.ServerHeader != nil {
		if enc, _, err = s.sessionCipher(&sess); err != nil {
			return err
		}
		if sess.ChunkCount > 1 && sess.ChunkBytes%enc.Header().ChunkSize() != 0 {
			return errors.New("the chunks of the session are not whole SHC1 chunks")
		}
	}
	storedLen := storedChunkBytes(enc, want)
	k := chunkKey{session: sess.ID, index: index}
	if !s.chunks.lock(k) {
		return StateConflict(ReasonChunkInProgress, "the chunk is being written by another request", chunkBusyRetryAfter)
	}
	defer s.chunks.unlock(k)
	var reserved *models.UploadChunk
	prev, err := models.GetUploadChunk(ctx, s.db, sess.ID, index)
	switch {
	case err == nil && sess.S3UploadID != nil && prev.ETag == nil:
		reserved = &prev
	case err == nil:
		return s.recheckChunk(prev, body, want, lengthErr)
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	free, err := s.store.Free()
	if err != nil {
		return err
	}
	if free-s.snapshot(ctx).Int(settings.UploadMinFreeBytes) < storedLen {
		return ErrInsufficientStorage
	}
	temp, offset := sess.PublicID, index*storedChunkBytes(enc, sess.ChunkBytes)
	var remote *storage.S3
	if sess.StorageBackendID != models.LocalStorageBackendID {
		if remote, err = s.backends.S3(ctx, sess.StorageBackendID); err != nil {
			slog.Error("failed to open the S3 storage", "backend", sess.StorageBackendID, "error", err)
			return errStorage
		}
		temp, offset = chunkTempName(sess.PublicID, index), 0
		if err := s.store.RemoveUpload(temp); err != nil {
			return err
		}
		if err := s.store.CreateUpload(temp); err != nil {
			return err
		}
		defer func() {
			if temp != "" {
				s.removeFile(temp)
			}
		}()
	}
	h := sha256.New()
	var head bytes.Buffer
	var r io.Reader = io.TeeReader(io.LimitReader(body.Body, want+1), h)
	if index == 0 {
		r = io.TeeReader(r, &limitedBuffer{buf: &head, n: uploadSniffBytes})
	}
	storedHash := h
	if enc != nil {
		cs := enc.Header().ChunkSize()
		er, err := enc.EncryptChunks(r, sess.DeclaredSize, index*sess.ChunkBytes/cs, want)
		if err != nil {
			return err
		}
		storedHash = sha256.New()
		r = io.TeeReader(er, storedHash)
	} else {
		r = &exactReader{r: r, n: want}
	}
	n, err := s.store.WriteUpload(temp, offset, r)
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok || errors.Is(err, encryption.ErrInputLength) ||
		(err == nil && n != storedLen) {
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
	sumHex, storedHex := hex.EncodeToString(sum), hex.EncodeToString(storedHash.Sum(nil))
	var etag *string
	if remote != nil && sess.S3UploadID != nil {
		if reserved == nil {
			reserved, err = s.reserveChunk(ctx, &sess, models.UploadChunk{UploadSessionID: sess.ID, ChunkIndex: index,
				ReceivedSize: want, ReceivedSHA256: sumHex, StoredSHA256: storedHex})
			if err != nil {
				return err
			}
		}
		if reserved.ReceivedSHA256 != sumHex {
			return chunkConflict()
		}
		e, err := s.sendPart(ctx, remote, &sess, index, temp, storedLen)
		if err != nil {
			return err
		}
		etag = &e
	}
	now := s.now().Unix()
	err = inTx(ctx, s.db, func(tx *sql.Tx) error {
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
			StoredSHA256: storedHex, ETag: etag, ReceivedAt: now,
		})
	})
	if err == nil && remote != nil && sess.S3UploadID == nil {
		temp = "" // the empty chunk of an empty file is sent at the completion
	}
	return err
}

// chunkTempName returns the name of the temporary file of the chunk index
// of the S3 session publicID.
func chunkTempName(publicID string, index int64) string {
	return publicID + "." + strconv.FormatInt(index, 10)
}

// reserveChunk reserves the chunk c of the open S3 session sess
// (models.ReserveUploadChunk) and returns the row of the chunk that is
// stored, which is another one when the chunk was reserved or received
// meanwhile.
func (s *Files) reserveChunk(ctx context.Context, sess *models.UploadSession, c models.UploadChunk) (*models.UploadChunk, error) {
	var row models.UploadChunk
	now := s.now().Unix()
	c.ReceivedAt = now
	err := inTx(ctx, s.db, func(tx *sql.Tx) error {
		cur, err := models.GetUploadSession(ctx, tx, sess.ID)
		if err != nil {
			return err
		}
		if err := stateError(&cur, now); err != nil {
			return err
		}
		row, err = models.ReserveUploadChunk(ctx, tx, c)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// chunkConflict returns the error of a chunk sent again with another
// content than the one received or reserved first.
func chunkConflict() error {
	return StateConflict(ReasonChunkConflict, "the chunk was received before with another content", 0)
}

// sendPart sends the size bytes of the temporary file temp as the part of
// the chunk index of the S3 session sess, and returns its ETag. A failure of
// the storage is storage_unavailable.
func (s *Files) sendPart(ctx context.Context, remote *storage.S3, sess *models.UploadSession, index int64, temp string, size int64) (string, error) {
	f, err := s.store.OpenUpload(temp)
	if err != nil {
		return "", err
	}
	defer f.Close()
	etag, err := remote.UploadPart(ctx, sess.ObjectKey, *sess.S3UploadID, int32(index+1), f, size)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		slog.Error("failed to send a part to the S3 storage", "backend", sess.StorageBackendID,
			"upload_id", sess.ID, "chunk", index, "error", err)
		return "", errStorage
	}
	return etag, nil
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
		return chunkConflict()
	}
	return nil
}

// exactReader passes on the first n bytes of r and then fails with
// encryption.ErrInputLength when r holds more, so that a body longer than
// its chunk writes nothing past the chunk.
type exactReader struct {
	r io.Reader
	n int64
}

func (e *exactReader) Read(p []byte) (int, error) {
	if e.n <= 0 {
		var one [1]byte
		if n, _ := io.ReadFull(e.r, one[:]); n > 0 {
			return 0, encryption.ErrInputLength
		}
		return 0, io.EOF
	}
	if int64(len(p)) > e.n {
		p = p[:e.n]
	}
	n, err := e.r.Read(p)
	e.n -= int64(n)
	if err == io.EOF && e.n <= 0 {
		err = nil
	}
	return n, err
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
	return s.abortUpload(ctx, &sess)
}

// abortUpload ends the open session sess (AbortUpload).
func (s *Files) abortUpload(ctx context.Context, sess *models.UploadSession) error {
	now := s.now().Unix()
	err := inTx(ctx, s.db, func(tx *sql.Tx) error {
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
// the same file is returned, upload_expired when the file is gone or
// hidden from the actor) (completeSession).
func (s *Files) CompleteUpload(ctx context.Context, actor *Actor, publicID string) (File, bool, error) {
	sess, err := loadUpload(ctx, s.db, actor, publicID)
	if err != nil {
		return File{}, false, err
	}
	f, created, err := s.completeSession(ctx, actor, sess)
	if err != nil {
		return File{}, false, err
	}
	if !created {
		out, err := s.completedFile(ctx, actor, f.ID)
		return out, false, err
	}
	out, err := s.fileDTO(ctx, s.db, actor, f)
	return out, true, err
}

// completeSession makes the file of the session sess for actor and reports
// whether it was created now; a session that had completed returns its
// file as it is now (upload_expired when it is gone). All chunks must have
// been received (upload_incomplete with params.missing_chunks otherwise).
// The work after the session moved to completing runs to its end even when
// the client goes away, within UploadCompleteTimeout.
func (s *Files) completeSession(ctx context.Context, actor *Actor, sess models.UploadSession) (models.File, bool, error) {
	if sess.Status == models.UploadCompleted {
		f, err := resultFile(ctx, s.db, &sess)
		return f, false, err
	}
	now := s.now().Unix()
	if err := stateError(&sess, now); err != nil {
		return models.File{}, false, err
	}
	chunks, err := models.ListUploadChunks(ctx, s.db, sess.ID)
	if err != nil {
		return models.File{}, false, err
	}
	var received int64
	for _, c := range chunks {
		received += c.ReceivedSize
	}
	if int64(len(chunks)) != sess.ChunkCount || received != sess.DeclaredSize {
		return models.File{}, false, &Error{Code: CodeUploadIncomplete, Message: "chunks of the upload are missing",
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
			cur, err := models.GetUploadSession(ctx, s.db, sess.ID)
			if err != nil {
				return models.File{}, false, err
			}
			f, err := resultFile(ctx, s.db, &cur)
			return f, false, err
		}
		return models.File{}, false, err
	}
	if changed {
		s.removeTemp(sess.PublicID)
		return models.File{}, false, errTargetChanged()
	}
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), UploadCompleteTimeout)
	defer cancel()
	f, err := s.finishUpload(work, actor, sess.ID, chunks, false)
	return f, err == nil, err
}

// resultFile returns the file of the completed session sess;
// upload_expired when it is gone.
func resultFile(ctx context.Context, q models.Querier, sess *models.UploadSession) (models.File, error) {
	if sess.ResultFileID == nil {
		return models.File{}, ErrUploadExpired
	}
	f, err := models.GetFile(ctx, q, *sess.ResultFileID)
	if errors.Is(err, sql.ErrNoRows) {
		return f, ErrUploadExpired
	}
	return f, err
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

// completedFile returns the file with id of a completed session to actor;
// a file that is gone or hidden is upload_expired.
func (s *Files) completedFile(ctx context.Context, actor *Actor, id int64) (File, error) {
	f, _, err := loadFile(ctx, s.db, actor, id)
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

// uploadTargetOK reports whether the session sess may still complete: the
// link of a session of a link is not deleted; the user of another session
// is not deleted, keeps shared.manage for a shared file and the group of a
// group file, which is not deleted, and may still change the file it
// replaces.
func uploadTargetOK(ctx context.Context, q models.Querier, sess *models.UploadSession) (bool, error) {
	if sess.Kind == models.UploadKindRequest {
		if sess.FileRequestID == nil {
			return false, nil
		}
		r, err := models.GetFileRequest(ctx, q, *sess.FileRequestID)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return err == nil && r.DeletedAt == nil, err
	}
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
		return err == nil && rights.manage && !f.Received, err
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
// changes the replaced file, or creates the received file of a session of
// a link) and marks the session completed. actor is the requester (the
// anonymous actor of the uploader for a session of a link), nil for the
// expiry timer. On failure the session becomes failed with the code of the
// answer, and the object is queued for deletion.
func (s *Files) finishUpload(ctx context.Context, actor *Actor, id int64, chunks []models.UploadChunk, retry bool) (models.File, error) {
	sess, err := models.GetUploadSession(ctx, s.db, id)
	if err != nil {
		return models.File{}, err
	}
	placed := false
	if retry {
		placed, err = s.objectExists(ctx, &sess)
		if err != nil {
			return models.File{}, s.failUpload(ctx, &sess, err, false, retry)
		}
	}
	if !placed {
		if err := s.placeObject(ctx, &sess, chunks); err != nil {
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
	var link models.FileRequest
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
			if !queuesObject(&cur, true) {
				return nil
			}
			return queueObject(ctx, tx, &cur, now)
		}
		blob := models.Blob{
			StorageBackendID: cur.StorageBackendID, ObjectKey: cur.ObjectKey, ContentSize: cur.DeclaredSize,
			StoredSize: cur.DeclaredSize, StoredDigest: digest, DigestChunkBytes: cur.ChunkBytes,
			E2EHeader: cur.E2EHeader, CreatedAt: now,
		}
		var enc *encryption.SHC1Cipher
		var dek []byte
		if cur.ServerHeader != nil {
			if enc, dek, err = s.sessionCipher(&cur); err != nil {
				return err
			}
			blob.StoredSize = encryption.SHC1StoredSize(cur.DeclaredSize, enc.Header().ChunkSize())
			blob.DigestChunkBytes = storedChunkBytes(enc, cur.ChunkBytes)
		}
		if err := models.InsertBlob(ctx, tx, &blob); err != nil {
			return err
		}
		if enc != nil {
			if err := s.wrapDataKey(ctx, tx, encryption.DataKeyTableBlobs, blob.ID, enc.Header(), dek); err != nil {
				return err
			}
		}
		sniffed := ""
		if cur.DetectedContentType != nil {
			sniffed = *cur.DetectedContentType
		}
		contentType := security.ResolveContentType(cur.Name, sniffed)
		if cur.E2EHeader != nil {
			contentType = e2eContentType
		}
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
			setFileE2E(&f, &cur)
			if err := recheckHotlink(ctx, tx, &f); err != nil {
				return err
			}
			if err := saveFile(ctx, tx, &f, now); err != nil {
				return err
			}
			event.Action = ActionFileReplace
			event.Details = map[string]any{"upload_id": cur.ID}
		} else if cur.Kind == models.UploadKindRequest {
			if link, err = models.GetFileRequest(ctx, tx, *cur.FileRequestID); err != nil {
				return err
			}
			f = models.File{
				Received: true, FileRequestID: cur.FileRequestID, BlobID: blob.ID, Name: cur.Name,
				NameFold: FoldName(cur.Name), ContentType: contentType, TypeCategory: security.TypeCategory(contentType),
				SizeBytes: cur.DeclaredSize, Comment: cur.Comment, UploaderTokenHash: cur.UploaderTokenHash,
				CreatedAt: now, UpdatedAt: now,
			}
			setFileE2E(&f, &cur)
			if err := models.InsertFile(ctx, tx, &f); err != nil {
				return err
			}
			before = f
			event.Details = map[string]any{"file_request_id": link.ID}
			if actor == nil {
				actor = &Actor{}
			}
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
			setFileE2E(&f, &cur)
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
		if cur.Kind != models.UploadKindRequest {
			audit.notify(fileEvent(&before, &f))
			return nil
		}
		for _, notice := range []func() (Event, error){
			func() (Event, error) { return receivedFileEvent(ctx, tx, &f) },
			func() (Event, error) { return requestEvent(ctx, tx, &link) },
		} {
			ev, err := notice()
			if err != nil {
				return err
			}
			audit.notify(ev)
		}
		return nil
	})
	if err != nil {
		return models.File{}, s.failUpload(ctx, &sess, err, true, retry)
	}
	s.removeTemp(sess.PublicID)
	if changed {
		return models.File{}, errTargetChanged()
	}
	if link.ID != 0 {
		s.logRequestAccess(ctx, models.EventRequestUploadCompleted, &link, &f, actor)
	}
	s.addStat(models.UsageStat{Uploads: 1, BytesReceived: sess.DeclaredSize})
	if purgeAt > 0 {
		s.kick(purgeAt)
	}
	return f, nil
}

// objectExists reports whether the object of the session sess is in its
// storage backend.
func (s *Files) objectExists(ctx context.Context, sess *models.UploadSession) (bool, error) {
	if sess.StorageBackendID == models.LocalStorageBackendID {
		return s.store.Exists(sess.ObjectKey)
	}
	remote, err := s.backends.S3(ctx, sess.StorageBackendID)
	if err != nil {
		return false, err
	}
	return remote.Exists(ctx, sess.ObjectKey)
}

// placeObject makes the object of the session sess from what it received:
// the temporary file of the local storage becomes the object; on S3, the
// multipart upload is completed from the ETags of chunks, or the empty
// chunk of an empty file is sent with PutObject.
func (s *Files) placeObject(ctx context.Context, sess *models.UploadSession, chunks []models.UploadChunk) error {
	if sess.StorageBackendID == models.LocalStorageBackendID {
		return s.store.CommitUpload(sess.PublicID, sess.ObjectKey)
	}
	remote, err := s.backends.S3(ctx, sess.StorageBackendID)
	if err != nil {
		return err
	}
	if sess.S3UploadID != nil {
		etags := make([]string, len(chunks))
		for i, c := range chunks {
			if c.ChunkIndex != int64(i) || c.ETag == nil {
				return fmt.Errorf("chunk %d has no part ETag", i)
			}
			etags[i] = *c.ETag
		}
		return remote.CompleteMultipart(ctx, sess.ObjectKey, *sess.S3UploadID, etags)
	}
	f, err := s.store.OpenUpload(chunkTempName(sess.PublicID, 0))
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	return remote.Put(ctx, sess.ObjectKey, f, fi.Size())
}

// queuesObject reports whether a failed session sess leaves an object to
// queue for deletion: a placed object of the local storage, and any
// object that the PutObject of an empty file on S3 may have made. The
// object of a multipart upload is queued with the upload by the schema
// trigger.
func queuesObject(sess *models.UploadSession, placed bool) bool {
	if sess.S3UploadID != nil {
		return false
	}
	return placed || sess.StorageBackendID != models.LocalStorageBackendID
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
// queues the object it may have left for deletion (queuesObject; the
// multipart upload of an S3 session is queued by the schema trigger); the
// temporary files are removed once that committed. When the session cannot be marked, it stays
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
		if err != nil || !ok || !queuesObject(sess, placed) {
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
	case errors.Is(err, storage.ErrNotExist), errors.Is(err, storage.ErrNoSpace), errors.Is(err, storage.ErrUnavailable):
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
