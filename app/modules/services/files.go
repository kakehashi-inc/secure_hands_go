package services

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
	"secure_hands/app/modules/storage"
)

// Limits of the file operations.
const (
	// MaxBulkFiles is the most files of one bulk operation or ZIP archive.
	MaxBulkFiles = 1000
	// FileDeleteGrace is how long, in seconds, a deleted file can be
	// restored before it is removed.
	FileDeleteGrace = 30
	// MaxFileDownloads is the largest download limit of a file.
	MaxFileDownloads = 1000000
	// MinFileExpirySeconds is the shortest expiry of a file, from the time
	// it is set.
	MinFileExpirySeconds = 60
	// MaxFileExpirySeconds is the longest expiry of a file when
	// upload.max_expiry_days is 0 (3,650 days).
	MaxFileExpirySeconds = 315360000
)

// Values of owner_kind.
const (
	OwnerKindUser    = "user"
	OwnerKindGroup   = "group"
	OwnerKindShared  = "shared"
	OwnerKindRequest = "request"
)

// Target type of the audit rows of files.
const TargetFile = "file"

// Target type and audit action of a stored content that fails its
// integrity check while it is delivered.
const (
	TargetBlob                 = "blob"
	ActionBlobIntegrityFailure = "blob.integrity_failure"
)

// Audit actions of the files.
const (
	ActionFileUpload            = "file.upload"
	ActionFileUpdate            = "file.update"
	ActionFileDelete            = "file.delete"
	ActionFileRestore           = "file.restore"
	ActionFileDuplicate         = "file.duplicate"
	ActionFileReplace           = "file.replace"
	ActionFileTransfer          = "file.transfer"
	ActionFileLinksRegenerate   = "file.links_regenerate"
	ActionFileHotlinkCreate     = "file.hotlink_create"
	ActionFileHotlinkDelete     = "file.hotlink_delete"
	ActionFilePurge             = "file.purge"
	ActionFileContentDownloaded = "file.content_downloaded"
	ActionFileZipDownloaded     = "file.zip_downloaded"
	ActionFileUnlockSuspended   = "file.unlock_suspended"
)

// Values of params.cause of hotlink_not_allowed.
const (
	HotlinkCauseNotMedia     = "not_media"
	HotlinkCauseFormat       = "unsupported_format"
	HotlinkCausePassword     = "password"
	HotlinkCauseE2E          = "e2e"
	HotlinkCauseReceived     = "received"
	HotlinkCauseLimitedVideo = "limited_video"
)

// Values of params.policy of policy_violation.
const (
	PolicyUnlimitedNotAllowed         = "unlimited_not_allowed"
	PolicyServerEncryptionRequired    = "server_encryption_required"
	PolicyServerEncryptionUnavailable = "server_encryption_unavailable"
	PolicyE2ERequired                 = "e2e_required"
	PolicyE2EUnavailable              = "e2e_unavailable"
)

// Members of the bodies of the file operations named in the errors.
const (
	fileNameField   = "name"
	sharedField     = "shared"
	ownerGroupField = "owner_group_id"
	ownerUserField  = "owner_user_id"
	expiresAtField  = "expires_at"
	expiresInField  = "expires_in"
	noExpiryField   = "no_expiry"
	downloadsField  = "downloads_remaining"
	unlimitedField  = "unlimited_downloads"
	passwordField   = "password"
	encryptionField = "server_encryption"
	e2eField        = "e2e"
	sourceFileField = "source_file_id"
	fileIDField     = "id"
)

// PolicyViolation returns the policy_violation error with params.policy.
func PolicyViolation(policy string) *Error {
	return &Error{Code: CodePolicyViolation, Message: "the request breaks a policy of the site", Params: map[string]any{"policy": policy}}
}

// Files runs the operations on the files: the uploads, the changes, the
// lists and the downloads, in the database and in the storage. The rate
// limits, the chunks being written, the ZIP tickets and the download
// connections are counted in memory.
type Files struct {
	db        *sql.DB
	snapshot  func(context.Context) *settings.Snapshot
	users     *Users
	audit     *Audit
	store     *storage.Local
	backends  *Backends
	keyring   *encryption.Keyring
	passwords *security.PasswordPool
	now       func() time.Time
	// Kick and Recompute, when set, tell the expiry timer about a new or
	// earlier deadline and about removed or later ones.
	Kick      func(at int64)
	Recompute func()
	// AuthLog, when set, receives the failed unlocks and the rate limits
	// of the public routes.
	AuthLog *AuthLog

	chunks    chunkLocks
	archives  *archiveTickets
	limits    *downloadLimits
	requests  *requestLimits
	usage     *usageStats
	sweepTemp atomic.Bool
	garbage   garbageWarnings
}

// NewFiles returns the file operations of the users' database, storing the
// content in the storage backends of the database: store for the local one
// and the temporary files of the uploads, and the S3 backends, whose
// secrets keyring opens. keyring also signs the unlock and resume tokens;
// it may be nil for the CLI in local mode, which serves no download links.
func NewFiles(users *Users, store *storage.Local, keyring *encryption.Keyring) *Files {
	return &Files{
		db: users.db, snapshot: users.snapshot, users: users, audit: users.audit, store: store,
		backends: newBackends(users.db, store, keyring), keyring: keyring, passwords: security.PublicPasswords,
		now: time.Now, archives: newArchiveTickets(), limits: newDownloadLimits(), requests: newRequestLimits(),
		usage: newUsageStats(users.db),
	}
}

// Reschedule makes the expiry timer compute its next deadline again.
func (s *Files) Reschedule() {
	s.recompute()
}

// Backends returns the storage backends of the files.
func (s *Files) Backends() *Backends {
	return s.backends
}

// kick tells the expiry timer about the deadline at.
func (s *Files) kick(at int64) {
	if s.Kick != nil {
		s.Kick(at)
	}
}

// recompute tells the expiry timer that deadlines were removed or moved
// later.
func (s *Files) recompute() {
	if s.Recompute != nil {
		s.Recompute()
	}
}

// File is a file in the answers of the API.
type File struct {
	ID               int64         `json:"id"`
	Name             string        `json:"name"`
	Size             int64         `json:"size"`
	ContentType      string        `json:"content_type"`
	TypeCategory     string        `json:"type_category"`
	OwnerKind        string        `json:"owner_kind"`
	OwnerUser        *UserRef      `json:"owner_user"`
	OwnerGroup       *GroupRef     `json:"owner_group"`
	UploadedByUser   *UserRef      `json:"uploaded_by_user"`
	SharedByUser     *UserRef      `json:"shared_by_user"`
	Received         bool          `json:"received"`
	FileRequestID    *int64        `json:"file_request_id"`
	FileRequestTitle *string       `json:"file_request_title"`
	Comment          *string       `json:"comment"`
	E2EComment       *string       `json:"e2e_comment"`
	ServerEncryption bool          `json:"server_encryption"`
	E2E              bool          `json:"e2e"`
	E2EHeader        *string       `json:"e2e_header"`
	E2EMeta          *string       `json:"e2e_meta"`
	E2EEnvelope      *E2EEnvelope  `json:"e2e_envelope"`
	E2EEnvelopeKind  *string       `json:"e2e_envelope_kind"`
	HasPassword      bool          `json:"has_password"`
	ExpiresAt        *i18n.UTCTime `json:"expires_at"`
	Downloads        *int64        `json:"downloads_remaining"`
	DownloadCount    int64         `json:"download_count"`
	ShareURL         *string       `json:"share_url"`
	DirectURL        *string       `json:"direct_url"`
	HotlinkURL       *string       `json:"hotlink_url"`
	// PurgeAt is when the file is removed unless its limits change
	// (models.FilePurgeAt), and null while it has no expiry and downloads
	// left.
	PurgeAt   *i18n.UTCTime `json:"purge_at"`
	CreatedAt i18n.UTCTime  `json:"created_at"`
	UpdatedAt i18n.UTCTime  `json:"updated_at"`
	DeletedAt *i18n.UTCTime `json:"deleted_at"`
	// RowVersion is the ETag of the file.
	RowVersion int64 `json:"-"`
}

// FileUpdate is the body of PATCH /files/{id}.
type FileUpdate struct {
	Name               Optional[string]       `json:"name"`
	E2EMeta            Optional[string]       `json:"e2e_meta"`
	ExpiresAt          Optional[i18n.UTCTime] `json:"expires_at"`
	ExpiresIn          Optional[int64]        `json:"expires_in"`
	DownloadsRemaining Optional[int64]        `json:"downloads_remaining"`
	Password           Optional[string]       `json:"password"`
}

// FileLimits are the expiry and the download limit given when a file is
// created: exactly one of ExpiresAt, ExpiresIn and NoExpiry, and exactly
// one of DownloadsRemaining and UnlimitedDownloads.
type FileLimits struct {
	ExpiresAt          Optional[i18n.UTCTime] `json:"expires_at"`
	ExpiresIn          Optional[int64]        `json:"expires_in"`
	NoExpiry           Optional[bool]         `json:"no_expiry"`
	DownloadsRemaining Optional[int64]        `json:"downloads_remaining"`
	UnlimitedDownloads Optional[bool]         `json:"unlimited_downloads"`
}

// FileDuplicate is the body of POST /files/{id}/duplicate.
type FileDuplicate struct {
	FileLimits
	Name         Optional[string]      `json:"name"`
	Shared       Optional[bool]        `json:"shared"`
	OwnerGroupID Optional[int64]       `json:"owner_group_id"`
	Password     Optional[string]      `json:"password"`
	E2E          Optional[E2EEnvelope] `json:"e2e"`
	// OwnerUserID is the owner that the CLI in local mode chooses when it
	// chooses neither the shared area nor a group.
	OwnerUserID int64 `json:"-"`
}

// FileReplace is the body of POST /files/{id}/replace.
type FileReplace struct {
	SourceFileID Optional[int64]  `json:"source_file_id"`
	Name         Optional[string] `json:"name"`
}

// FileTransfer is the body of POST /files/{id}/transfer.
type FileTransfer struct {
	OwnerUserID   Optional[int64]       `json:"owner_user_id"`
	OwnerEmail    Optional[string]      `json:"owner_email"`
	OwnerGroupID  Optional[int64]       `json:"owner_group_id"`
	E2ERewrap     Optional[E2EEnvelope] `json:"e2e_rewrap"`
	AcceptE2ELoss Optional[bool]        `json:"accept_e2e_loss"`
}

// RegenerateLinks is the body of POST /files/{id}/regenerate-links.
type RegenerateLinks struct {
	Share   Optional[bool] `json:"share"`
	Hotlink Optional[bool] `json:"hotlink"`
}

// Hotlink is the answer of POST /files/{id}/hotlink.
type Hotlink struct {
	HotlinkURL string `json:"hotlink_url"`
}

// Bulk actions of POST /files/bulk.
const (
	BulkDelete       = "delete"
	BulkRestore      = "restore"
	BulkMoveToShared = "move_to_shared"
)

// BulkAction is the body of POST /files/bulk.
type BulkAction struct {
	Action  Optional[string]  `json:"action"`
	FileIDs Optional[[]int64] `json:"file_ids"`
}

// BulkError is the error of one file of a bulk operation.
type BulkError struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Params  map[string]any `json:"params"`
}

// BulkItem is the result of one file of a bulk operation.
type BulkItem struct {
	ID    int64      `json:"id"`
	OK    bool       `json:"ok"`
	Error *BulkError `json:"error,omitzero"`
}

// BulkResult is the answer of POST /files/bulk.
type BulkResult struct {
	Results []BulkItem `json:"results"`
}

// fileRights is what an actor may do with a file. A file that is not
// visible is answered as not found; an operation that is not allowed on a
// visible file is forbidden.
type fileRights struct {
	visible  bool
	download bool
	manage   bool
	// duplicate is the right to copy the file into a new sent file.
	duplicate bool
	// denied is set for a file that is not visible to an actor who sees
	// the link it was received through: a refusal is then forbidden.
	denied bool
}

// require returns nil when ok, forbidden when the file is visible (or its
// link is), and not_found otherwise.
func (r fileRights) require(ok bool) error {
	switch {
	case ok:
		return nil
	case r.visible, r.denied:
		return ErrForbidden
	}
	return ErrNotFound
}

// rightsOf returns the rights of actor on f, which is not in its deletion
// grace period. Sent files follow the owner: the own files and those of the
// groups of the actor allow everything; the files of other users and groups
// need others.view (to see and download) and others.manage (to change);
// shared files need shared.view and shared.manage, and the user who moved a
// shared file there sees it without shared.view. Received files follow
// their link, or their owner when they have none.
func rightsOf(ctx context.Context, q models.Querier, actor *Actor, f *models.File) (fileRights, error) {
	if actor.IsAdmin() {
		return fileRights{visible: true, download: true, manage: true, duplicate: true}, nil
	}
	own := (f.OwnerUserID != nil && actor.IsSelf(*f.OwnerUserID)) ||
		(f.OwnerGroupID != nil && slices.Contains(actor.GroupIDs, *f.OwnerGroupID))
	if f.Received {
		return receivedRights(ctx, q, actor, f, own)
	}
	switch {
	case own:
		return fileRights{visible: true, download: true, manage: true, duplicate: true}, nil
	case f.OwnerUserID != nil || f.OwnerGroupID != nil:
		return fileRights{
			visible: actor.Has(models.PermissionOthersView), download: actor.Has(models.PermissionOthersView),
			manage: actor.Has(models.PermissionOthersManage), duplicate: actor.Has(models.PermissionOthersManage),
		}, nil
	}
	movedBySelf := f.SharedByUserID != nil && actor.IsSelf(*f.SharedByUserID)
	return fileRights{
		visible:  actor.Has(models.PermissionSharedView) || movedBySelf,
		download: actor.Has(models.PermissionSharedView),
		manage:   actor.Has(models.PermissionSharedManage), duplicate: actor.Has(models.PermissionSharedManage),
	}, nil
}

// receivedRights returns the rights on a received file: the owner of its
// link, directly or through a group, and the members of the link see,
// download and delete it, and the link owners copy it unless it is
// end-to-end encrypted; those who see only the row of the link are refused
// with forbidden. A file without a link belongs to its owner (own), and
// others.view and others.manage reach the files of others.
func receivedRights(ctx context.Context, q models.Querier, actor *Actor, f *models.File, own bool) (fileRights, error) {
	plain := f.E2EMeta == nil
	if f.FileRequestID == nil {
		if own {
			return fileRights{visible: true, download: true, manage: true, duplicate: plain}, nil
		}
		return fileRights{
			visible: actor.Has(models.PermissionOthersView), download: actor.Has(models.PermissionOthersView),
			manage: actor.Has(models.PermissionOthersManage),
		}, nil
	}
	req, err := models.GetFileRequest(ctx, q, *f.FileRequestID)
	if err != nil {
		return fileRights{}, err
	}
	rights, err := requestRightsOf(ctx, q, actor, &req)
	switch {
	case err != nil:
		return fileRights{}, err
	case rights.owner:
		return fileRights{visible: true, download: true, manage: true, duplicate: plain}, nil
	case rights.files:
		return fileRights{visible: true, download: true, manage: true}, nil
	}
	return fileRights{denied: rights.visible}, nil
}

// loadFile reads the file with id that is not in its deletion grace period,
// with the rights of actor; a missing or deleted file and a file the actor
// may not see are not_found (forbidden when the actor sees its link).
func loadFile(ctx context.Context, q models.Querier, actor *Actor, id int64) (models.File, fileRights, error) {
	f, err := models.GetFile(ctx, q, id)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && f.DeletedAt != nil) {
		return f, fileRights{}, ErrNotFound
	}
	if err != nil {
		return f, fileRights{}, err
	}
	rights, err := rightsOf(ctx, q, actor, &f)
	if err != nil {
		return f, rights, err
	}
	if !rights.visible {
		return f, rights, rights.require(false)
	}
	return f, rights, nil
}

// ownerKind returns the owner_kind of f.
func ownerKind(f *models.File) string {
	switch {
	case f.OwnerUserID != nil:
		return OwnerKindUser
	case f.OwnerGroupID != nil:
		return OwnerKindGroup
	case f.Received:
		return OwnerKindRequest
	}
	return OwnerKindShared
}

// ownerRef returns the owner of f for the audit details: {type, id}.
func ownerRef(f *models.File) map[string]any {
	switch {
	case f.OwnerUserID != nil:
		return map[string]any{"type": OwnerKindUser, "id": *f.OwnerUserID}
	case f.OwnerGroupID != nil:
		return map[string]any{"type": OwnerKindGroup, "id": *f.OwnerGroupID}
	}
	return map[string]any{"type": OwnerKindShared}
}

// fileEvent returns the file.changed notification of the files (the same
// file before and after a change): to the users who own, uploaded or moved
// it, the members of its groups, and those who see shared files or the
// files of others.
func fileEvent(files ...*models.File) Event {
	ev := Event{Kind: EventFileChanged}
	for _, f := range files {
		ev.ID = f.ID
		for _, u := range []*int64{f.OwnerUserID, f.UploadedByUserID, f.SharedByUserID} {
			if u != nil && !slices.Contains(ev.Users, *u) {
				ev.Users = append(ev.Users, *u)
			}
		}
		if f.OwnerGroupID != nil && !slices.Contains(ev.Groups, *f.OwnerGroupID) {
			ev.Groups = append(ev.Groups, *f.OwnerGroupID)
		}
		switch {
		case f.OwnerUserID != nil || f.OwnerGroupID != nil:
			ev.Owned = true
		case !f.Received:
			ev.Shared = true
		}
	}
	return ev
}

// publicURL returns the public URL of the site, without a trailing "/".
func (s *Files) publicURL(ctx context.Context) string {
	return strings.TrimSuffix(s.snapshot(ctx).String(settings.ServerPublicURL), "/")
}

// hotlinkURL returns the URL of the hotlink of f, or "" when it has none.
func hotlinkURL(base string, f *models.File) string {
	if f.HotlinkToken == nil {
		return ""
	}
	ext := security.HotlinkExtension(f.ContentType)
	if ext == "" {
		return base + "/i/" + *f.HotlinkToken
	}
	return base + "/i/" + *f.HotlinkToken + "." + ext
}

// fileDTOs returns the answers of files to actor.
func (s *Files) fileDTOs(ctx context.Context, q models.Querier, actor *Actor, files []models.File) ([]File, error) {
	var userIDs, groupIDs, blobIDs, requestIDs []int64
	for _, f := range files {
		for _, id := range []*int64{f.OwnerUserID, f.UploadedByUserID, f.SharedByUserID} {
			if id != nil {
				userIDs = append(userIDs, *id)
			}
		}
		if f.OwnerGroupID != nil {
			groupIDs = append(groupIDs, *f.OwnerGroupID)
		}
		if f.FileRequestID != nil {
			requestIDs = append(requestIDs, *f.FileRequestID)
		}
		blobIDs = append(blobIDs, f.BlobID)
	}
	users, err := models.ListUsersByIDs(ctx, q, compactIDs(userIDs))
	if err != nil {
		return nil, err
	}
	groups, err := models.ListGroupsByIDs(ctx, q, compactIDs(groupIDs))
	if err != nil {
		return nil, err
	}
	blobs, err := models.ListBlobsByIDs(ctx, q, compactIDs(blobIDs))
	if err != nil {
		return nil, err
	}
	titles := map[int64]string{}
	for _, id := range compactIDs(requestIDs) {
		req, err := models.GetFileRequest(ctx, q, id)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		titles[id] = req.Title
	}
	userByID := usersByID(users)
	groupByID := map[int64]models.Group{}
	for _, g := range groups {
		groupByID[g.ID] = g
	}
	serverEncrypted := map[int64]bool{}
	e2eHeaders := map[int64][]byte{}
	for _, b := range blobs {
		serverEncrypted[b.ID] = b.ServerHeader != nil
		e2eHeaders[b.ID] = b.E2EHeader
	}
	userRef := func(id *int64) *UserRef {
		if id == nil {
			return nil
		}
		u, ok := userByID[*id]
		if !ok {
			return nil
		}
		ref := NewUserRef(actor, u)
		return &ref
	}
	base := s.publicURL(ctx)
	out := make([]File, 0, len(files))
	for i := range files {
		f := &files[i]
		d := File{
			ID: f.ID, Name: f.Name, Size: f.SizeBytes, ContentType: f.ContentType, TypeCategory: f.TypeCategory,
			OwnerKind: ownerKind(f), OwnerUser: userRef(f.OwnerUserID), UploadedByUser: userRef(f.UploadedByUserID),
			SharedByUser: userRef(f.SharedByUserID), Received: f.Received, FileRequestID: f.FileRequestID,
			ServerEncryption: serverEncrypted[f.BlobID], E2E: f.E2EMeta != nil,
			HasPassword: f.PasswordHash != nil, ExpiresAt: optionalUTCTime(f.ExpiresAt),
			Downloads: f.DownloadsRemaining, DownloadCount: f.DownloadCount,
			CreatedAt: utcTime(f.CreatedAt), UpdatedAt: utcTime(f.UpdatedAt), DeletedAt: optionalUTCTime(f.DeletedAt),
			RowVersion: f.RowVersion,
		}
		if f.OwnerGroupID != nil {
			if g, ok := groupByID[*f.OwnerGroupID]; ok {
				d.OwnerGroup = &GroupRef{ID: g.ID, Name: g.Name, Deleted: g.DeletedAt != nil}
			}
		}
		if f.FileRequestID != nil {
			title := titles[*f.FileRequestID]
			d.FileRequestTitle = &title
		}
		if f.Received && showComment(actor, f) {
			comment := f.Comment
			d.Comment = &comment
			d.E2EComment = base64Of(f.E2EComment)
		}
		if f.E2EMeta != nil {
			d.E2EHeader, d.E2EMeta = base64Of(e2eHeaders[f.BlobID]), base64Of(f.E2EMeta)
			if d.E2EEnvelope, err = fileEnvelope(ctx, q, actor, f); err != nil {
				return nil, err
			}
			d.E2EEnvelopeKind = envelopeKind(f)
		}
		if f.ShareToken != nil {
			share := base + "/s/" + *f.ShareToken
			d.ShareURL = &share
			if f.E2EMeta == nil {
				direct := base + "/dl/" + *f.ShareToken
				d.DirectURL = &direct
			}
		}
		if u := hotlinkURL(base, f); u != "" {
			d.HotlinkURL = &u
		}
		if at, ok := models.FilePurgeAt(f); ok {
			d.PurgeAt = optionalUTCTime(&at)
		}
		out = append(out, d)
	}
	return out, nil
}

// showComment reports whether actor sees the comment of the received file
// f: on a file of a link, which only its owners and members see, and on a
// file without a link of the actor or of its groups.
func showComment(actor *Actor, f *models.File) bool {
	return actor.IsAdmin() || f.FileRequestID != nil ||
		(f.OwnerUserID != nil && actor.IsSelf(*f.OwnerUserID)) ||
		(f.OwnerGroupID != nil && slices.Contains(actor.GroupIDs, *f.OwnerGroupID))
}

// compactIDs returns ids sorted and without duplicates.
func compactIDs(ids []int64) []int64 {
	slices.Sort(ids)
	return slices.Compact(ids)
}

// fileDTO returns the answer of f to actor.
func (s *Files) fileDTO(ctx context.Context, q models.Querier, actor *Actor, f models.File) (File, error) {
	out, err := s.fileDTOs(ctx, q, actor, []models.File{f})
	if err != nil {
		return File{}, err
	}
	return out[0], nil
}

// GetFile returns the file with id to actor.
func (s *Files) GetFile(ctx context.Context, actor *Actor, id int64) (File, error) {
	f, _, err := loadFile(ctx, s.db, actor, id)
	if err != nil {
		return File{}, err
	}
	return s.fileDTO(ctx, s.db, actor, f)
}

// change runs fn in a write transaction on the file with id, read again
// with the access of actor; fn returns the audit event of the change, or
// an empty Action when nothing changed. The answer is the file after the
// change, and the notification goes to the owners before and after.
func (s *Files) change(ctx context.Context, actor *Actor, id int64,
	fn func(tx *sql.Tx, f *models.File, rights fileRights, now int64) (AuditEvent, error)) (File, error) {
	var out File
	err := s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := refreshAccess(ctx, tx, actor); err != nil {
			return err
		}
		f, rights, err := loadFile(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		before := f
		now := s.now().Unix()
		event, err := fn(tx, &f, rights, now)
		if err != nil {
			return err
		}
		if event.Action != "" {
			if err := audit.add(ctx, tx, actor, event); err != nil {
				return err
			}
			ev, err := receivedFileEvent(ctx, tx, &before, &f)
			if err != nil {
				return err
			}
			audit.notify(ev)
		}
		out, err = s.fileDTO(ctx, tx, actor, f)
		return err
	})
	return out, err
}

// saveFile writes f at now; a row changed by another request since it was
// read is precondition_failed.
func saveFile(ctx context.Context, tx *sql.Tx, f *models.File, now int64) error {
	ok, err := models.UpdateFile(ctx, tx, f, now)
	if err != nil {
		return err
	}
	if !ok {
		return ErrPreconditionFailed
	}
	return nil
}

// actorUserID returns the id of the user of actor, or nil for the CLI in
// local mode.
func actorUserID(actor *Actor) *int64 {
	if actor.Local {
		return nil
	}
	id := actor.User.ID
	return &id
}

// hotlinkProblem returns why f cannot have a hotlink, or "" when it can.
func hotlinkProblem(f *models.File) string {
	switch {
	case f.Received:
		return HotlinkCauseReceived
	case f.E2EMeta != nil:
		return HotlinkCauseE2E
	case f.PasswordHash != nil:
		return HotlinkCausePassword
	}
	major, _, _ := strings.Cut(f.ContentType, "/")
	if major != "image" && major != "video" {
		return HotlinkCauseNotMedia
	}
	_, video, ok := security.HotlinkFormat(f.ContentType, f.Name)
	switch {
	case !ok:
		return HotlinkCauseFormat
	case video && f.DownloadsRemaining != nil:
		return HotlinkCauseLimitedVideo
	}
	return ""
}

// recheckHotlink drops the hotlink of f when f no longer meets the
// conditions of one, and with it detaches the imported hotlinks of f
// through q.
func recheckHotlink(ctx context.Context, q models.Querier, f *models.File) error {
	if f.HotlinkToken == nil || hotlinkProblem(f) == "" {
		return nil
	}
	f.HotlinkToken = nil
	return models.ClearLegacyLinks(ctx, q, f.ID, models.LegacyLinkHotlink)
}

// fileName returns the sanitized name of field, or the field error.
func fileName(name, field string, errs *[]FieldError) string {
	if strings.TrimSpace(name) == "" {
		*errs = append(*errs, Field(field, RuleRequired))
		return ""
	}
	return security.SanitizeFileName(name)
}

// expiryLimit returns the latest expiry of a file set at now under snap.
func expiryLimit(snap *settings.Snapshot, now int64) int64 {
	if days := snap.Int(settings.UploadMaxExpiryDays); days > 0 {
		return now + days*86400
	}
	return now + MaxFileExpirySeconds
}

// downloadsLimit returns the largest download limit under snap.
func downloadsLimit(snap *settings.Snapshot) int64 {
	if n := snap.Int(settings.UploadMaxDownloads); n > 0 {
		return min(n, MaxFileDownloads)
	}
	return MaxFileDownloads
}

// nullErrors returns the errors of the members of in sent as null.
func (in FileLimits) nullErrors() []FieldError {
	return notNullable(nullMember{expiresAtField, in.ExpiresAt.Null}, nullMember{expiresInField, in.ExpiresIn.Null},
		nullMember{noExpiryField, in.NoExpiry.Null}, nullMember{downloadsField, in.DownloadsRemaining.Null},
		nullMember{unlimitedField, in.UnlimitedDownloads.Null})
}

// givesExpiry reports whether in gives an expiry (no_expiry false gives
// none).
func (in FileLimits) givesExpiry() bool {
	return in.ExpiresAt.Present() || in.ExpiresIn.Present() || (in.NoExpiry.Present() && in.NoExpiry.Value)
}

// givesDownloads reports whether in gives a download limit
// (unlimited_downloads false gives none).
func (in FileLimits) givesDownloads() bool {
	return in.DownloadsRemaining.Present() || (in.UnlimitedDownloads.Present() && in.UnlimitedDownloads.Value)
}

// fileExpiry returns the expiry that in gives at now under snap: a time
// (expiresAt), seconds from the time the file is created (expiresIn), or
// none. Exactly one of expires_at, expires_in and no_expiry is required;
// no expiry where it is not allowed is policy_violation. last is the value
// of the last upload values.
func fileExpiry(snap *settings.Snapshot, in FileLimits, now int64, errs *[]FieldError) (
	expiresAt, expiresIn *int64, last any, err error) {
	noExpiry := in.NoExpiry.Present() && in.NoExpiry.Value
	switch n := countTrue(in.ExpiresAt.Present(), in.ExpiresIn.Present(), noExpiry); {
	case n == 0:
		*errs = append(*errs, Field(expiresAtField, RuleRequired))
	case n > 1:
		*errs = append(*errs, exclusive(presentMember{expiresAtField, in.ExpiresAt.Present()},
			presentMember{expiresInField, in.ExpiresIn.Present()}, presentMember{noExpiryField, noExpiry})...)
	case noExpiry:
		if !snap.Bool(settings.UploadAllowNoExpiry) {
			return nil, nil, nil, PolicyViolation(PolicyUnlimitedNotAllowed)
		}
		return nil, nil, "none", nil
	case in.ExpiresIn.Present():
		secs := in.ExpiresIn.Value
		if limit := expiryLimit(snap, now) - now; secs < MinFileExpirySeconds || secs > limit {
			*errs = append(*errs, FieldLimit(expiresInField, RuleOutOfRange, limit))
			return nil, nil, nil, nil
		}
		return nil, &secs, secs, nil
	default:
		at := in.ExpiresAt.Value.Time().Unix()
		if limit := expiryLimit(snap, now); at < now+MinFileExpirySeconds || at > limit {
			*errs = append(*errs, FieldLimit(expiresAtField, RuleOutOfRange, limit))
			return nil, nil, nil, nil
		}
		return &at, nil, "custom", nil
	}
	return nil, nil, nil, nil
}

// fileDownloads returns the download limit that in gives under snap, nil
// for none. Exactly one of downloads_remaining and unlimited_downloads is
// required; no limit where it is not allowed is policy_violation. last is
// the value of the last upload values.
func fileDownloads(snap *settings.Snapshot, in FileLimits, errs *[]FieldError) (downloads *int64, last any, err error) {
	unlimited := in.UnlimitedDownloads.Present() && in.UnlimitedDownloads.Value
	switch n := countTrue(in.DownloadsRemaining.Present(), unlimited); {
	case n == 0:
		*errs = append(*errs, Field(downloadsField, RuleRequired))
	case n > 1:
		*errs = append(*errs, exclusive(presentMember{downloadsField, in.DownloadsRemaining.Present()},
			presentMember{unlimitedField, unlimited})...)
	case unlimited:
		if !snap.Bool(settings.UploadAllowUnlimitedDownloads) {
			return nil, nil, PolicyViolation(PolicyUnlimitedNotAllowed)
		}
		return nil, "unlimited", nil
	default:
		v := in.DownloadsRemaining.Value
		if limit := downloadsLimit(snap); v < 1 || v > limit {
			*errs = append(*errs, FieldLimit(downloadsField, RuleOutOfRange, limit))
			return nil, nil, nil
		}
		return &v, v, nil
	}
	return nil, nil, nil
}

// countTrue returns how many of values are true.
func countTrue(values ...bool) int {
	n := 0
	for _, v := range values {
		if v {
			n++
		}
	}
	return n
}

// newFilePassword returns the hash of the download password of field (nil
// without one); the hashing runs before any write transaction.
func (s *Files) newFilePassword(ctx context.Context, password Optional[string], field string, errs *[]FieldError) (*string, error) {
	if !password.Present() {
		return nil, nil
	}
	p, err := security.NormalizePassword(password.Value)
	if err == nil {
		err = security.CheckPublicPassword(p)
	}
	if err != nil {
		return nil, fieldErrors(passwordError(err, field), errs)
	}
	hash, err := s.passwords.Hash(ctx, p)
	if err != nil {
		return nil, passwordPoolError(err)
	}
	return &hash, nil
}

// ownerChoice is the owner of a new file: a user, a group or the shared
// area.
type ownerChoice struct {
	userID  *int64
	groupID *int64
	shared  bool
}

// chooseOwner returns the owner of a new file of actor: the shared area
// (shared.manage), a group the actor belongs to (any group for an
// administrator), or else the user of the actor. Both at once is
// validation_failed; a group the actor is not in is forbidden
// (not_group_member) and a deleted group validation_failed (not_allowed).
// The CLI in local mode names a user in localUser when it chooses neither.
func chooseOwner(ctx context.Context, q models.Querier, actor *Actor, shared Optional[bool], groupID Optional[int64],
	localUser int64) (ownerChoice, error) {
	errs := notNullable(nullMember{sharedField, shared.Null}, nullMember{ownerGroupField, groupID.Null})
	if len(errs) > 0 {
		return ownerChoice{}, Invalid(errs...)
	}
	isShared := shared.Present() && shared.Value
	switch {
	case isShared && groupID.Present():
		return ownerChoice{}, Invalid(Field(ownerGroupField, RuleNotAllowed))
	case isShared:
		if !actor.Has(models.PermissionSharedManage) {
			return ownerChoice{}, ErrForbidden
		}
		return ownerChoice{shared: true}, nil
	case groupID.Present():
		if err := checkGroupTarget(ctx, q, actor, groupID.Value, ownerGroupField); err != nil {
			return ownerChoice{}, err
		}
		id := groupID.Value
		return ownerChoice{groupID: &id}, nil
	case actor.Local:
		if localUser == 0 {
			return ownerChoice{}, Invalid(Field(ownerUserField, RuleRequired))
		}
		if _, err := getActiveUser(ctx, q, localUser); err != nil {
			return ownerChoice{}, Invalid(Field(ownerUserField, RuleNotAllowed))
		}
		return ownerChoice{userID: &localUser}, nil
	}
	return ownerChoice{userID: actorUserID(actor)}, nil
}

// uploaderOf returns the user recorded as the uploader of a new file of
// owner created by actor: the user of actor, or for the CLI in local mode
// the owner it chose, and nobody when it chose the shared area or a group.
func uploaderOf(actor *Actor, owner ownerChoice) *int64 {
	if actor.Local {
		return owner.userID
	}
	return actorUserID(actor)
}

// checkGroupTarget checks that actor may make the group with id the owner
// of a file: a group the actor belongs to (any group for an administrator)
// that is not deleted.
func checkGroupTarget(ctx context.Context, q models.Querier, actor *Actor, id int64, field string) error {
	if !actor.IsAdmin() && !slices.Contains(actor.GroupIDs, id) {
		return Forbidden(ReasonNotGroupMember)
	}
	g, err := models.GetGroup(ctx, q, id)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && g.DeletedAt != nil) {
		return Invalid(Field(field, RuleNotAllowed))
	}
	return err
}

// usage returns the use of the quota of the user with id.
func usage(ctx context.Context, q models.Querier, userID int64) (QuotaBreakdown, int64, error) {
	files, err := models.SumUserFileUsage(ctx, q, userID)
	if err != nil {
		return QuotaBreakdown{}, 0, err
	}
	open, err := models.SumUserOpenUploadReservations(ctx, q, userID)
	if err != nil {
		return QuotaBreakdown{}, 0, err
	}
	b := QuotaBreakdown{OwnFiles: files.Own, GroupUploads: files.Group, SharedUploads: files.Shared, OpenUploads: open}
	return b, b.OwnFiles + b.GroupUploads + b.SharedUploads + b.OpenUploads, nil
}

// checkQuota returns quota_exceeded when adding extra bytes to the use of
// the user with id exceeds the limit of the user.
func checkQuota(ctx context.Context, q models.Querier, snap *settings.Snapshot, userID, extra int64) error {
	if extra <= 0 {
		return nil
	}
	user, err := models.GetUser(ctx, q, userID)
	if err != nil {
		return err
	}
	limit := effectiveQuota(snap, &user)
	if limit == nil {
		return nil
	}
	_, used, err := usage(ctx, q, userID)
	if err != nil {
		return err
	}
	if used+extra > *limit {
		return &Error{Code: CodeQuotaExceeded, Message: "the storage quota would be exceeded",
			Params: map[string]any{"limit": *limit, "used": used}}
	}
	return nil
}

// replaceCharge returns the user whose quota a replacement of target by
// size bytes counts against and the amount: the growth for the owner of a
// user's file; for a shared or group file the growth for its uploader and
// the whole size for anyone else. The CLI in local mode counts against no
// one.
func replaceCharge(actor *Actor, target *models.File, size int64) (int64, int64) {
	if actor.Local {
		return 0, 0
	}
	growth := max(0, size-target.SizeBytes)
	switch {
	case target.OwnerUserID != nil:
		return *target.OwnerUserID, growth
	case target.UploadedByUserID != nil && actor.IsSelf(*target.UploadedByUserID):
		return actor.User.ID, growth
	}
	return actor.User.ID, size
}

// UpdateFile changes the name, the expiry, the download limit or the
// password of the file with id (members left out are kept; null removes
// the expiry, the limit or the password). The limits are checked as for a
// new file, from now; a password change advances password_version. A
// hotlink that the change makes impossible is removed. The name of an
// end-to-end encrypted file is in its metadata envelope, which e2e_meta
// replaces (recorded as a name change).
func (s *Files) UpdateFile(ctx context.Context, actor *Actor, id int64, in FileUpdate, ifMatch string) (File, error) {
	snap := s.snapshot(ctx)
	errs := notNullable(nullMember{fileNameField, in.Name.Null}, nullMember{"e2e_meta", in.E2EMeta.Null},
		nullMember{expiresInField, in.ExpiresIn.Null})
	var meta []byte
	if in.E2EMeta.Present() {
		meta = decodeSized(e2eMetaField, in.E2EMeta.Value, encryption.E2EMetaEnvelopeSize, &errs)
	}
	if in.ExpiresAt.Set && in.ExpiresIn.Set {
		errs = append(errs, Field(expiresInField, RuleNotAllowed))
	}
	name := ""
	if in.Name.Present() {
		name = fileName(in.Name.Value, fileNameField, &errs)
	}
	hash, err := s.newFilePassword(ctx, in.Password, passwordField, &errs)
	if err != nil {
		return File{}, err
	}
	if len(errs) > 0 {
		return File{}, Invalid(errs...)
	}
	out, err := s.change(ctx, actor, id, func(tx *sql.Tx, f *models.File, rights fileRights, now int64) (AuditEvent, error) {
		if err := rights.require(rights.manage); err != nil {
			return AuditEvent{}, err
		}
		if err := matchETag(ifMatch, f.RowVersion); err != nil {
			return AuditEvent{}, err
		}
		var changed []string
		if f.Received {
			return AuditEvent{}, Invalid(Field(fileIDField, RuleNotAllowed))
		}
		if f.E2EMeta != nil && in.Name.Set {
			return AuditEvent{}, Invalid(Field(fileNameField, RuleNotAllowed))
		}
		if f.E2EMeta == nil && meta != nil {
			return AuditEvent{}, Invalid(Field(e2eMetaField, RuleNotAllowed))
		}
		if meta != nil && !bytes.Equal(meta, f.E2EMeta) {
			f.E2EMeta = meta
			changed = append(changed, fileNameField)
		}
		if in.Name.Present() && name != f.Name {
			f.Name, f.NameFold = name, FoldName(name)
			changed = append(changed, fileNameField)
		}
		if err := applyEditLimits(snap, in, f, now, &changed); err != nil {
			return AuditEvent{}, err
		}
		if in.Password.Set {
			if in.Password.Null && f.PasswordHash != nil || hash != nil {
				f.PasswordHash = hash
				f.PasswordVersion++
				changed = append(changed, passwordField)
			}
		}
		if len(changed) == 0 {
			return AuditEvent{}, nil
		}
		if err := recheckHotlink(ctx, tx, f); err != nil {
			return AuditEvent{}, err
		}
		if err := saveFile(ctx, tx, f, now); err != nil {
			return AuditEvent{}, err
		}
		return AuditEvent{Action: ActionFileUpdate, TargetType: TargetFile, TargetID: f.ID,
			Details: map[string]any{"fields": changed}}, nil
	})
	if err == nil {
		s.recompute()
	}
	return out, err
}

// applyEditLimits applies the expiry and the download limit of an edit to
// f at now, and adds the names of the changed members to changed.
func applyEditLimits(snap *settings.Snapshot, in FileUpdate, f *models.File, now int64, changed *[]string) error {
	switch {
	case in.ExpiresAt.Null:
		if !snap.Bool(settings.UploadAllowNoExpiry) {
			return PolicyViolation(PolicyUnlimitedNotAllowed)
		}
		f.ExpiresAt = nil
		*changed = append(*changed, expiresAtField)
	case in.ExpiresAt.Present():
		at := in.ExpiresAt.Value.Time().Unix()
		if limit := expiryLimit(snap, now); at < now+MinFileExpirySeconds || at > limit {
			return Invalid(FieldLimit(expiresAtField, RuleOutOfRange, limit))
		}
		f.ExpiresAt = &at
		*changed = append(*changed, expiresAtField)
	case in.ExpiresIn.Present():
		secs := in.ExpiresIn.Value
		if limit := expiryLimit(snap, now) - now; secs < MinFileExpirySeconds || secs > limit {
			return Invalid(FieldLimit(expiresInField, RuleOutOfRange, limit))
		}
		at := now + secs
		f.ExpiresAt = &at
		*changed = append(*changed, expiresAtField)
	}
	switch {
	case in.DownloadsRemaining.Null:
		if !snap.Bool(settings.UploadAllowUnlimitedDownloads) {
			return PolicyViolation(PolicyUnlimitedNotAllowed)
		}
		f.DownloadsRemaining = nil
		*changed = append(*changed, downloadsField)
	case in.DownloadsRemaining.Present():
		v := in.DownloadsRemaining.Value
		if limit := downloadsLimit(snap); v < 1 || v > limit {
			return Invalid(FieldLimit(downloadsField, RuleOutOfRange, limit))
		}
		f.DownloadsRemaining = &v
		*changed = append(*changed, downloadsField)
	}
	return nil
}

// DeleteFile deletes the file with id: it is hidden at once and removed
// after FileDeleteGrace seconds, until when it can be restored.
func (s *Files) DeleteFile(ctx context.Context, actor *Actor, id int64, ifMatch string) error {
	var at int64
	_, err := s.change(ctx, actor, id, func(tx *sql.Tx, f *models.File, rights fileRights, now int64) (AuditEvent, error) {
		if err := rights.require(rights.manage); err != nil {
			return AuditEvent{}, err
		}
		if err := matchETag(ifMatch, f.RowVersion); err != nil {
			return AuditEvent{}, err
		}
		f.DeletedAt, f.DeletedByUserID, at = &now, actorUserID(actor), now
		if err := saveFile(ctx, tx, f, now); err != nil {
			return AuditEvent{}, err
		}
		return AuditEvent{Action: ActionFileDelete, TargetType: TargetFile, TargetID: f.ID}, nil
	})
	if err == nil {
		s.kick(at + FileDeleteGrace)
	}
	return err
}

// RestoreFile restores the file with id within its grace period: the user
// who deleted it, or anyone who may delete it. After the grace period the
// file is not_found; the file of a deleted user or group cannot come back
// (state_conflict owner_deleted), nor a received file whose link is being
// deleted (state_conflict parent_deleted) or has no room for it any more
// (request_full, requestFull).
func (s *Files) RestoreFile(ctx context.Context, actor *Actor, id int64) (File, error) {
	var out File
	err := s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := refreshAccess(ctx, tx, actor); err != nil {
			return err
		}
		f, err := models.GetFile(ctx, tx, id)
		now := s.now().Unix()
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (f.DeletedAt == nil || *f.DeletedAt+FileDeleteGrace <= now)) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		rights, err := rightsOf(ctx, tx, actor, &f)
		if err != nil {
			return err
		}
		deleter := f.DeletedByUserID != nil && actor.IsSelf(*f.DeletedByUserID)
		if !deleter && !rights.manage {
			if rights.visible {
				return ErrForbidden
			}
			return ErrNotFound
		}
		if deleted, err := ownerDeleted(ctx, tx, f.OwnerUserID, f.OwnerGroupID); err != nil || deleted {
			if err == nil {
				err = StateConflict(ReasonOwnerDeleted, "the user or group that owns the file was deleted", 0)
			}
			return err
		}
		if f.FileRequestID != nil {
			req, err := models.GetFileRequest(ctx, tx, *f.FileRequestID)
			if err != nil {
				return err
			}
			if req.DeletedAt != nil {
				return StateConflict(ReasonParentDeleted, "the link of the file is being deleted", 0)
			}
			full, err := requestFull(ctx, tx, &req, now)
			if err != nil {
				return err
			}
			if full {
				return errRequestFull
			}
		}
		f.DeletedAt, f.DeletedByUserID, f.DeletedByUploader = nil, nil, false
		if err := saveFile(ctx, tx, &f, now); err != nil {
			return err
		}
		if err := audit.add(ctx, tx, actor, AuditEvent{Action: ActionFileRestore, TargetType: TargetFile, TargetID: f.ID}); err != nil {
			return err
		}
		ev, err := receivedFileEvent(ctx, tx, &f)
		if err != nil {
			return err
		}
		audit.notify(ev)
		out, err = s.fileDTO(ctx, tx, actor, f)
		return err
	})
	if err == nil {
		s.recompute()
	}
	return out, err
}

// CreateHotlink gives the file with id a hotlink and returns its URL; a
// file that has one answers the same URL. A file that cannot have one is
// state_conflict hotlink_not_allowed with params.cause.
func (s *Files) CreateHotlink(ctx context.Context, actor *Actor, id int64) (Hotlink, error) {
	var url string
	_, err := s.change(ctx, actor, id, func(tx *sql.Tx, f *models.File, rights fileRights, now int64) (AuditEvent, error) {
		if err := rights.require(rights.manage); err != nil {
			return AuditEvent{}, err
		}
		if cause := hotlinkProblem(f); cause != "" {
			e := StateConflict(ReasonHotlinkNotAllowed, "the file cannot have a hotlink", 0)
			e.Params["cause"] = cause
			return AuditEvent{}, e
		}
		if f.HotlinkToken != nil {
			url = hotlinkURL(s.publicURL(ctx), f)
			return AuditEvent{}, nil
		}
		token, err := security.NewLinkToken()
		if err != nil {
			return AuditEvent{}, err
		}
		f.HotlinkToken = &token
		if err := saveFile(ctx, tx, f, now); err != nil {
			return AuditEvent{}, err
		}
		url = hotlinkURL(s.publicURL(ctx), f)
		return AuditEvent{Action: ActionFileHotlinkCreate, TargetType: TargetFile, TargetID: f.ID}, nil
	})
	return Hotlink{HotlinkURL: url}, err
}

// DeleteHotlink removes the hotlink of the file with id; a file without one
// is left as it is.
func (s *Files) DeleteHotlink(ctx context.Context, actor *Actor, id int64) error {
	_, err := s.change(ctx, actor, id, func(tx *sql.Tx, f *models.File, rights fileRights, now int64) (AuditEvent, error) {
		if err := rights.require(rights.manage); err != nil {
			return AuditEvent{}, err
		}
		if f.HotlinkToken == nil {
			return AuditEvent{}, nil
		}
		f.HotlinkToken = nil
		if err := models.ClearLegacyLinks(ctx, tx, f.ID, models.LegacyLinkHotlink); err != nil {
			return AuditEvent{}, err
		}
		if err := saveFile(ctx, tx, f, now); err != nil {
			return AuditEvent{}, err
		}
		return AuditEvent{Action: ActionFileHotlinkDelete, TargetType: TargetFile, TargetID: f.ID}, nil
	})
	return err
}

// RegenerateLinks gives the file with id a new share token (share, the
// default) or hotlink token (hotlink): the old URLs and the imported links
// stop working. A file without a hotlink cannot regenerate it.
func (s *Files) RegenerateLinks(ctx context.Context, actor *Actor, id int64, in RegenerateLinks) (File, error) {
	if errs := notNullable(nullMember{"share", in.Share.Null}, nullMember{"hotlink", in.Hotlink.Null}); len(errs) > 0 {
		return File{}, Invalid(errs...)
	}
	share := !in.Share.Set || in.Share.Value
	hotlink := in.Hotlink.Present() && in.Hotlink.Value
	return s.change(ctx, actor, id, func(tx *sql.Tx, f *models.File, rights fileRights, now int64) (AuditEvent, error) {
		if err := rights.require(rights.manage); err != nil {
			return AuditEvent{}, err
		}
		if f.Received {
			return AuditEvent{}, Invalid(Field(fileIDField, RuleNotAllowed))
		}
		if hotlink && f.HotlinkToken == nil {
			return AuditEvent{}, StateConflict(ReasonHotlinkNotAllowed, "the file has no hotlink", 0)
		}
		var kinds []string
		if share {
			token, err := security.NewLinkToken()
			if err != nil {
				return AuditEvent{}, err
			}
			f.ShareToken = &token
			if err := models.ClearLegacyLinks(ctx, tx, f.ID, models.LegacyLinkDownload); err != nil {
				return AuditEvent{}, err
			}
			kinds = append(kinds, "share")
		}
		if hotlink {
			token, err := security.NewLinkToken()
			if err != nil {
				return AuditEvent{}, err
			}
			f.HotlinkToken = &token
			if err := models.ClearLegacyLinks(ctx, tx, f.ID, models.LegacyLinkHotlink); err != nil {
				return AuditEvent{}, err
			}
			kinds = append(kinds, "hotlink")
		}
		if len(kinds) == 0 {
			return AuditEvent{}, nil
		}
		if err := saveFile(ctx, tx, f, now); err != nil {
			return AuditEvent{}, err
		}
		return AuditEvent{Action: ActionFileLinksRegenerate, TargetType: TargetFile, TargetID: f.ID,
			Details: map[string]any{"links": kinds}}, nil
	})
}

// MoveToShared moves the file with id to the shared area: it needs
// shared.manage, and others.manage for a file of another user or group. The
// user who moved it is recorded (none for the CLI in local mode). A
// received file cannot move there.
func (s *Files) MoveToShared(ctx context.Context, actor *Actor, id int64) (File, error) {
	return s.change(ctx, actor, id, func(tx *sql.Tx, f *models.File, rights fileRights, now int64) (AuditEvent, error) {
		if f.Received {
			return AuditEvent{}, Invalid(Field(fileIDField, RuleNotAllowed))
		}
		if f.OwnerUserID == nil && f.OwnerGroupID == nil {
			return AuditEvent{}, nil
		}
		if err := rights.require(rights.manage && actor.Has(models.PermissionSharedManage)); err != nil {
			return AuditEvent{}, err
		}
		from := ownerRef(f)
		f.OwnerUserID, f.OwnerGroupID, f.SharedByUserID = nil, nil, actorUserID(actor)
		if err := saveFile(ctx, tx, f, now); err != nil {
			return AuditEvent{}, err
		}
		return AuditEvent{Action: ActionFileTransfer, TargetType: TargetFile, TargetID: f.ID,
			Details: map[string]any{"from": from, "to": ownerRef(f)}}, nil
	})
}

// TransferFile changes the owner of the file with id to the user or the
// group of in (exactly one of owner_user_id, owner_email and
// owner_group_id). An administrator moves any file to any user or group
// that is not deleted; others move their own files to a group they belong
// to, the files of a group to another group they belong to as well, and a
// shared file they moved there back to themselves. The quota is not
// checked. An end-to-end encrypted file keeps its envelope unless
// e2e_rewrap gives one for the new owner (checkRewrap); a received file
// without a link whose new owner side could not open its envelope
// needs accept_e2e_loss (state_conflict e2e_loss_not_accepted), which no
// other file takes.
func (s *Files) TransferFile(ctx context.Context, actor *Actor, id int64, in FileTransfer) (File, error) {
	errs := notNullable(nullMember{"owner_user_id", in.OwnerUserID.Null}, nullMember{"owner_email", in.OwnerEmail.Null},
		nullMember{ownerGroupField, in.OwnerGroupID.Null}, nullMember{e2eRewrapField, in.E2ERewrap.Null},
		nullMember{acceptE2ELossField, in.AcceptE2ELoss.Null})
	if countTrue(in.OwnerUserID.Present(), in.OwnerEmail.Present(), in.OwnerGroupID.Present()) == 0 {
		errs = append(errs, Field(ownerUserField, RuleRequired))
	}
	errs = append(errs, exclusive(presentMember{ownerUserField, in.OwnerUserID.Present()},
		presentMember{"owner_email", in.OwnerEmail.Present()}, presentMember{ownerGroupField, in.OwnerGroupID.Present()})...)
	var rewrap *e2eUpload
	if in.E2ERewrap.Present() {
		rewrap = parseEnvelope(e2eRewrapField, in.E2ERewrap.Value, &errs)
	}
	if len(errs) > 0 {
		return File{}, Invalid(errs...)
	}
	return s.change(ctx, actor, id, func(tx *sql.Tx, f *models.File, rights fileRights, now int64) (AuditEvent, error) {
		var userID, groupID *int64
		switch {
		case in.OwnerGroupID.Present():
			if err := checkGroupTarget(ctx, tx, actor, in.OwnerGroupID.Value, ownerGroupField); err != nil {
				return AuditEvent{}, err
			}
			groupID = &in.OwnerGroupID.Value
		default:
			uid := in.OwnerUserID.Value
			if in.OwnerEmail.Present() {
				u, err := s.users.ResolveEmail(ctx, tx, actor, in.OwnerEmail.Value)
				if err != nil {
					return AuditEvent{}, err
				}
				uid = u.ID
			}
			if _, err := getActiveUser(ctx, tx, uid); err != nil {
				return AuditEvent{}, Invalid(Field(ownerUserField, RuleNotAllowed))
			}
			userID = &uid
		}
		if err := checkTransfer(actor, f, rights, userID, groupID); err != nil {
			return AuditEvent{}, err
		}
		unlinkedE2E := f.Received && f.E2ERequestKeyID != nil
		switch {
		case rewrap != nil && f.E2EMeta == nil:
			return AuditEvent{}, Invalid(Field(e2eRewrapField, RuleNotAllowed))
		case in.AcceptE2ELoss.Present() && !unlinkedE2E:
			return AuditEvent{}, Invalid(Field(acceptE2ELossField, RuleNotAllowed))
		}
		if (userID != nil && f.OwnerUserID != nil && *userID == *f.OwnerUserID) ||
			(groupID != nil && f.OwnerGroupID != nil && *groupID == *f.OwnerGroupID) {
			return AuditEvent{}, nil
		}
		loss, err := startE2ELoss(ctx, tx, models.E2EScope{FileIDs: []int64{f.ID}})
		if err != nil {
			return AuditEvent{}, err
		}
		detached := f.E2ERequestKeyID
		from := ownerRef(f)
		f.OwnerUserID, f.OwnerGroupID, f.SharedByUserID = userID, groupID, nil
		if rewrap != nil {
			if err := checkRewrap(ctx, tx, actor, userID, groupID, rewrap); err != nil {
				return AuditEvent{}, err
			}
			f.E2EWrappedKey, f.E2EUserKeyID, f.E2EGroupKeyID, f.E2ERequestKeyID =
				rewrap.wrapped, rewrap.userKeyID, rewrap.groupKeyID, nil
		}
		if err := saveFile(ctx, tx, f, now); err != nil {
			return AuditEvent{}, err
		}
		if rewrap != nil && detached != nil {
			if err := models.DeleteUnusedDetachedFileRequestKey(ctx, tx, *detached); err != nil {
				return AuditEvent{}, err
			}
		}
		if unlinkedE2E && rewrap == nil {
			if err := loss.confirm(ctx, tx, in.AcceptE2ELoss.Value); err != nil {
				return AuditEvent{}, err
			}
		}
		return AuditEvent{Action: ActionFileTransfer, TargetType: TargetFile, TargetID: f.ID,
			Details: map[string]any{"from": from, "to": ownerRef(f)}}, nil
	})
}

// Members of the bodies of the end-to-end rules of the file operations.
const (
	e2eRewrapField     = "e2e_rewrap"
	acceptE2ELossField = "accept_e2e_loss"
)

// parseEnvelope checks the owner envelope in of the member field: a
// wrapped key with exactly one of user_key_id (61 bytes) and group_key_id
// (126 bytes).
func parseEnvelope(field string, in E2EEnvelope, errs *[]FieldError) *e2eUpload {
	out := &e2eUpload{}
	size := encryption.E2EECDHWrapSize
	switch {
	case in.RequestKeyID != 0 || (in.UserKeyID != 0) == (in.GroupKeyID != 0) || in.UserKeyID < 0 || in.GroupKeyID < 0:
		*errs = append(*errs, Field(field, RuleInvalidFormat))
		return nil
	case in.UserKeyID != 0:
		out.userKeyID, size = &in.UserKeyID, encryption.E2EWrapSize
	default:
		out.groupKeyID = &in.GroupKeyID
	}
	out.wrapped = decodeSized(field+".wrapped_key", in.WrappedKey, size, errs)
	return out
}

// checkRewrap checks a new owner envelope e of a file that moves to the
// user userID or the group groupID: for a group the active generation of
// that group (state_conflict group_key_changed otherwise), for a user only
// the user of actor with its active end-to-end key (validation_failed
// e2e_rewrap not_allowed for another user, e2e_key_changed for another
// key).
func checkRewrap(ctx context.Context, q models.Querier, actor *Actor, userID, groupID *int64, e *e2eUpload) error {
	switch {
	case groupID != nil && e.groupKeyID != nil:
		return checkOwnerEnvelope(ctx, q, actor, groupID, e)
	case userID != nil && e.userKeyID != nil && actor.IsSelf(*userID):
		return checkOwnerEnvelope(ctx, q, actor, nil, e)
	}
	return Invalid(Field(e2eRewrapField, RuleNotAllowed))
}

// checkTransfer applies the table of owner changes to a move of f by actor
// to the user userID or the group groupID; the group membership of the
// target was checked before. A received file of a link follows its link and
// never moves alone; one without a link moves to a group like a sent file.
func checkTransfer(actor *Actor, f *models.File, rights fileRights, userID, groupID *int64) error {
	if f.Received && f.FileRequestID != nil {
		return Invalid(Field(fileIDField, RuleNotAllowed))
	}
	if actor.IsAdmin() {
		return nil
	}
	switch {
	case userID != nil && actor.IsSelf(*userID) && !f.Received:
		movedBySelf := f.OwnerUserID == nil && f.OwnerGroupID == nil &&
			f.SharedByUserID != nil && actor.IsSelf(*f.SharedByUserID)
		if movedBySelf || (f.OwnerUserID != nil && actor.IsSelf(*f.OwnerUserID)) {
			return nil
		}
	case groupID != nil:
		ownFile := f.OwnerUserID != nil && actor.IsSelf(*f.OwnerUserID)
		groupFile := f.OwnerGroupID != nil && slices.Contains(actor.GroupIDs, *f.OwnerGroupID)
		if ownFile || groupFile {
			return nil
		}
	}
	return rights.require(false)
}

// DuplicateFile copies the file with id into a new sent file of actor, or
// of the shared area or a group (in.Shared, in.OwnerGroupID): a new share
// token, no downloads and no hotlink; the name, the password and the limits
// are those of the source unless in gives others. A limit that the source
// cannot pass on (a received file, an expired file, no downloads left) is
// required; one over the current maximum is cut to it, and a disallowed
// unlimited one is required. The size counts against the quota of actor.
// The copy of an end-to-end encrypted file keeps its content and metadata
// envelope and needs e2e, its owner envelope (checkOwnerEnvelope).
func (s *Files) DuplicateFile(ctx context.Context, actor *Actor, id int64, in FileDuplicate) (File, error) {
	snap := s.snapshot(ctx)
	var errs []FieldError
	name := ""
	if in.Name.Present() {
		name = fileName(in.Name.Value, fileNameField, &errs)
	} else if in.Name.Null {
		errs = append(errs, Field(fileNameField, RuleNotNullable))
	}
	hash, err := s.newFilePassword(ctx, in.Password, passwordField, &errs)
	if err != nil {
		return File{}, err
	}
	var env *e2eUpload
	if in.E2E.Present() {
		env = parseEnvelope(e2eField, in.E2E.Value, &errs)
	} else if in.E2E.Null {
		errs = append(errs, Field(e2eField, RuleNotNullable))
	}
	if len(errs) > 0 {
		return File{}, Invalid(errs...)
	}
	var out File
	var purgeAt int64
	err = s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := refreshAccess(ctx, tx, actor); err != nil {
			return err
		}
		src, rights, err := loadFile(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		if src.Received && src.E2EMeta != nil {
			return Invalid(Field(fileIDField, RuleNotAllowed))
		}
		if err := rights.require(rights.duplicate); err != nil {
			return err
		}
		switch {
		case src.E2EMeta == nil && in.E2E.Set:
			return Invalid(Field(e2eField, RuleNotAllowed))
		case src.E2EMeta != nil && name != "":
			return Invalid(Field(fileNameField, RuleNotAllowed))
		case src.E2EMeta != nil && env == nil:
			return StateConflict(ReasonE2EKeyRequired, "the copy of an end-to-end encrypted file needs its key", 0)
		}
		owner, err := chooseOwner(ctx, tx, actor, in.Shared, in.OwnerGroupID, in.OwnerUserID)
		if err != nil {
			return err
		}
		if env != nil {
			if err := checkOwnerEnvelope(ctx, tx, actor, owner.groupID, env); err != nil {
				return err
			}
		}
		now := s.now().Unix()
		expiresAt, downloads, err := duplicateLimits(snap, in.FileLimits, &src, now)
		if err != nil {
			return err
		}
		uploader := uploaderOf(actor, owner)
		if uploader != nil {
			if err := checkQuota(ctx, tx, snap, *uploader, src.SizeBytes); err != nil {
				return err
			}
		}
		token, err := security.NewLinkToken()
		if err != nil {
			return err
		}
		f := models.File{
			ShareToken: &token, OwnerUserID: owner.userID, OwnerGroupID: owner.groupID,
			UploadedByUserID: uploader, BlobID: src.BlobID, Name: src.Name, NameFold: src.NameFold,
			ContentType: src.ContentType, TypeCategory: src.TypeCategory, SizeBytes: src.SizeBytes,
			PasswordHash: src.PasswordHash, ExpiresAt: expiresAt, DownloadsRemaining: downloads,
			CreatedAt: now, UpdatedAt: now,
		}
		if owner.shared {
			f.SharedByUserID = actorUserID(actor)
		}
		if name != "" {
			f.Name, f.NameFold = name, FoldName(name)
		}
		if in.Password.Present() {
			f.PasswordHash = hash
		} else if in.Password.Null {
			f.PasswordHash = nil
		}
		if env != nil {
			f.E2EMeta, f.E2EWrappedKey, f.E2EUserKeyID, f.E2EGroupKeyID = src.E2EMeta, env.wrapped, env.userKeyID, env.groupKeyID
		}
		if err := models.InsertFile(ctx, tx, &f); err != nil {
			return err
		}
		if at, ok := models.FilePurgeAt(&f); ok {
			purgeAt = at
		}
		if err := audit.add(ctx, tx, actor, AuditEvent{Action: ActionFileDuplicate, TargetType: TargetFile, TargetID: f.ID,
			Details: map[string]any{"source_file_id": src.ID, "owner": ownerRef(&f)}}); err != nil {
			return err
		}
		audit.notify(fileEvent(&f))
		out, err = s.fileDTO(ctx, tx, actor, f)
		return err
	})
	if err == nil && purgeAt > 0 {
		s.kick(purgeAt)
	}
	return out, err
}

// duplicateLimits returns the expiry and the download limit of a copy of
// src made at now: those that in gives, checked as for a new file, or else
// those of src cut to the current maxima. A limit that src cannot pass on
// (a received file, an expired file, no downloads left, or none where none
// is no longer allowed) is required.
func duplicateLimits(snap *settings.Snapshot, in FileLimits, src *models.File, now int64) (expiresAt, downloads *int64, err error) {
	errs := in.nullErrors()
	var policyErr error
	if in.givesExpiry() {
		at, secs, _, err := fileExpiry(snap, in, now, &errs)
		if secs != nil {
			v := now + *secs
			at = &v
		}
		expiresAt, policyErr = at, err
	} else {
		switch {
		case src.Received, models.FileExpired(src, now),
			src.ExpiresAt == nil && !snap.Bool(settings.UploadAllowNoExpiry):
			errs = append(errs, Field(expiresAtField, RuleRequired))
		case src.ExpiresAt != nil:
			v := min(*src.ExpiresAt, expiryLimit(snap, now))
			expiresAt = &v
		}
	}
	if in.givesDownloads() {
		n, _, err := fileDownloads(snap, in, &errs)
		downloads = n
		if policyErr == nil {
			policyErr = err
		}
	} else {
		switch {
		case src.Received, models.FileExhausted(src),
			src.DownloadsRemaining == nil && !snap.Bool(settings.UploadAllowUnlimitedDownloads):
			errs = append(errs, Field(downloadsField, RuleRequired))
		case src.DownloadsRemaining != nil:
			v := min(*src.DownloadsRemaining, downloadsLimit(snap))
			downloads = &v
		}
	}
	if len(errs) > 0 {
		return nil, nil, Invalid(errs...)
	}
	return expiresAt, downloads, policyErr
}

// ReplaceFile replaces the content of the file with id by that of the file
// in.SourceFileID, which stays as it is: the target keeps its id, links,
// limits, counts, password and owner, takes the name of the source (or
// in.Name) and actor as its uploader. The target needs the right to
// change it and the source the right to download it; neither may be
// end-to-end encrypted. The growth counts against the quota (replaceCharge).
func (s *Files) ReplaceFile(ctx context.Context, actor *Actor, id int64, in FileReplace) (File, error) {
	var errs []FieldError
	if !in.SourceFileID.Present() {
		errs = append(errs, Field(sourceFileField, RuleRequired))
	} else if in.SourceFileID.Value == id {
		errs = append(errs, Field(sourceFileField, RuleNotAllowed))
	}
	name := ""
	if in.Name.Null {
		errs = append(errs, Field(fileNameField, RuleNotNullable))
	} else if in.Name.Present() {
		name = fileName(in.Name.Value, fileNameField, &errs)
	}
	if len(errs) > 0 {
		return File{}, Invalid(errs...)
	}
	snap := s.snapshot(ctx)
	return s.change(ctx, actor, id, func(tx *sql.Tx, f *models.File, rights fileRights, now int64) (AuditEvent, error) {
		if err := rights.require(rights.manage); err != nil {
			return AuditEvent{}, err
		}
		if f.Received || f.E2EMeta != nil {
			return AuditEvent{}, Invalid(Field(fileIDField, RuleNotAllowed))
		}
		src, srcRights, err := loadFile(ctx, tx, actor, in.SourceFileID.Value)
		if err != nil {
			return AuditEvent{}, err
		}
		if err := srcRights.require(srcRights.download); err != nil {
			return AuditEvent{}, err
		}
		if src.E2EMeta != nil {
			return AuditEvent{}, Invalid(Field(sourceFileField, RuleNotAllowed))
		}
		if user, amount := replaceCharge(actor, f, src.SizeBytes); user != 0 {
			if err := checkQuota(ctx, tx, snap, user, amount); err != nil {
				return AuditEvent{}, err
			}
		}
		if name == "" {
			name = src.Name
		}
		f.BlobID, f.SizeBytes, f.ContentType, f.TypeCategory = src.BlobID, src.SizeBytes, src.ContentType, src.TypeCategory
		f.Name, f.NameFold, f.UploadedByUserID = name, FoldName(name), actorUserID(actor)
		if err := recheckHotlink(ctx, tx, f); err != nil {
			return AuditEvent{}, err
		}
		if err := saveFile(ctx, tx, f, now); err != nil {
			return AuditEvent{}, err
		}
		return AuditEvent{Action: ActionFileReplace, TargetType: TargetFile, TargetID: f.ID,
			Details: map[string]any{"source_file_id": src.ID}}, nil
	})
}

// Bulk runs action on each file of ids independently and returns the
// result of each. delete and restore need the scope files:delete and
// move_to_shared files:write; the route checked that the request has one
// of them.
func (s *Files) Bulk(ctx context.Context, actor *Actor, in BulkAction) (BulkResult, error) {
	var errs []FieldError
	switch {
	case !in.Action.Present():
		errs = append(errs, Field("action", RuleRequired))
	case !slices.Contains([]string{BulkDelete, BulkRestore, BulkMoveToShared}, in.Action.Value):
		errs = append(errs, Field("action", RuleInvalidFormat))
	}
	switch {
	case !in.FileIDs.Present() || len(in.FileIDs.Value) == 0:
		errs = append(errs, FieldLimit("file_ids", RuleTooShort, 1))
	case len(in.FileIDs.Value) > MaxBulkFiles:
		errs = append(errs, FieldLimit("file_ids", RuleTooLong, MaxBulkFiles))
	}
	if len(errs) > 0 {
		return BulkResult{}, Invalid(errs...)
	}
	scope := models.ScopeFilesDelete
	if in.Action.Value == BulkMoveToShared {
		scope = models.ScopeFilesWrite
	}
	if !actor.HasScope(scope) {
		return BulkResult{}, InsufficientScope(scope)
	}
	out := BulkResult{Results: make([]BulkItem, 0, len(in.FileIDs.Value))}
	for _, id := range in.FileIDs.Value {
		var err error
		switch {
		case id < 1:
			err = ErrNotFound
		case in.Action.Value == BulkDelete:
			err = s.DeleteFile(ctx, actor, id, "")
		case in.Action.Value == BulkRestore:
			_, err = s.RestoreFile(ctx, actor, id)
		default:
			_, err = s.MoveToShared(ctx, actor, id)
		}
		out.Results = append(out.Results, bulkItem(ctx, id, err))
	}
	return out, nil
}

// bulkItem returns the result of one file of a bulk operation; an error
// that is not a *Error is logged and reported as internal_error.
func bulkItem(ctx context.Context, id int64, err error) BulkItem {
	if err == nil {
		return BulkItem{ID: id, OK: true}
	}
	var se *Error
	if !errors.As(err, &se) {
		if ctx.Err() == nil {
			slog.Error("bulk operation failed", "file_id", id, "error", err)
		}
		se = NewError(CodeInternalError, "internal error")
	}
	params := se.Params
	if params == nil {
		params = map[string]any{}
	}
	return BulkItem{ID: id, Error: &BulkError{Code: se.Code, Message: se.Message, Params: params}}
}
