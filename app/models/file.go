package models

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Values of files.type_category.
const (
	TypeImage    = "image"
	TypeVideo    = "video"
	TypeAudio    = "audio"
	TypeDocument = "document"
	TypeArchive  = "archive"
	TypeOther    = "other"
)

// File is one row of files. A sent file (Received false) is owned by a user,
// a group or the shared area (both owner ids nil). A received file came in
// through a link and follows the link's owner while FileRequestID is set. A
// file is end-to-end encrypted when E2EMeta is not nil; its Name is then
// empty.
type File struct {
	ID                 int64
	ShareToken         *string
	HotlinkToken       *string
	OwnerUserID        *int64
	OwnerGroupID       *int64
	SharedByUserID     *int64
	Received           bool
	UploadedByUserID   *int64
	DeletedByUserID    *int64
	FileRequestID      *int64
	BlobID             int64
	Name               string // NFC; 1 to 255 bytes
	NameFold           string
	ContentType        string
	TypeCategory       string
	SizeBytes          int64
	PasswordHash       *string
	PasswordVersion    int64
	ExpiresAt          *int64
	DownloadsRemaining *int64
	DownloadCount      int64
	LastDownloadedAt   *int64
	E2EUserKeyID       *int64
	E2ERequestKeyID    *int64
	E2EGroupKeyID      *int64
	E2EWrappedKey      []byte
	E2EMeta            []byte
	Comment            string
	E2EComment         []byte
	UploaderTokenHash  *string
	RowVersion         int64
	CreatedAt          int64
	UpdatedAt          int64
	DeletedAt          *int64
	DeletedByUploader  bool
}

const fileColumns = `id, share_token, hotlink_token, owner_user_id, owner_group_id,
	shared_by_user_id, received, uploaded_by_user_id, deleted_by_user_id, file_request_id, blob_id,
	name, name_fold, content_type, type_category, size_bytes, password_hash, password_version,
	expires_at, downloads_remaining, download_count, last_downloaded_at, e2e_user_key_id,
	e2e_request_key_id, e2e_group_key_id, e2e_wrapped_key, e2e_meta, comment, e2e_comment,
	uploader_token_hash, row_version, created_at, updated_at, deleted_at, deleted_by_uploader`

func scanFile(r rowScanner) (File, error) {
	var f File
	err := r.Scan(&f.ID, &f.ShareToken, &f.HotlinkToken, &f.OwnerUserID, &f.OwnerGroupID,
		&f.SharedByUserID, &f.Received, &f.UploadedByUserID, &f.DeletedByUserID, &f.FileRequestID,
		&f.BlobID, &f.Name, &f.NameFold, &f.ContentType, &f.TypeCategory, &f.SizeBytes,
		&f.PasswordHash, &f.PasswordVersion, &f.ExpiresAt, &f.DownloadsRemaining, &f.DownloadCount,
		&f.LastDownloadedAt, &f.E2EUserKeyID, &f.E2ERequestKeyID, &f.E2EGroupKeyID, &f.E2EWrappedKey,
		&f.E2EMeta, &f.Comment, &f.E2EComment, &f.UploaderTokenHash, &f.RowVersion, &f.CreatedAt,
		&f.UpdatedAt, &f.DeletedAt, &f.DeletedByUploader)
	return f, err
}

// InsertFile adds f and sets f.ID and f.RowVersion. The blob gains one
// reference; SizeBytes must equal its content size.
func InsertFile(ctx context.Context, q Querier, f *File) error {
	id, err := insertRow(ctx, q,
		`INSERT INTO files (share_token, hotlink_token, owner_user_id, owner_group_id,
		     shared_by_user_id, received, uploaded_by_user_id, deleted_by_user_id, file_request_id,
		     blob_id, name, name_fold, content_type, type_category, size_bytes, password_hash,
		     password_version, expires_at, downloads_remaining, download_count, last_downloaded_at,
		     e2e_user_key_id, e2e_request_key_id, e2e_group_key_id, e2e_wrapped_key, e2e_meta,
		     comment, e2e_comment, uploader_token_hash, created_at, updated_at, deleted_at,
		     deleted_by_uploader)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.ShareToken, f.HotlinkToken, f.OwnerUserID, f.OwnerGroupID, f.SharedByUserID, f.Received,
		f.UploadedByUserID, f.DeletedByUserID, f.FileRequestID, f.BlobID, f.Name, f.NameFold,
		f.ContentType, f.TypeCategory, f.SizeBytes, f.PasswordHash, f.PasswordVersion, f.ExpiresAt,
		f.DownloadsRemaining, f.DownloadCount, f.LastDownloadedAt, f.E2EUserKeyID, f.E2ERequestKeyID,
		f.E2EGroupKeyID, f.E2EWrappedKey, f.E2EMeta, f.Comment, f.E2EComment, f.UploaderTokenHash,
		f.CreatedAt, f.UpdatedAt, f.DeletedAt, f.DeletedByUploader)
	if err != nil {
		return err
	}
	f.ID, f.RowVersion = id, 1
	return nil
}

// GetFile returns the file with id, or sql.ErrNoRows.
func GetFile(ctx context.Context, q Querier, id int64) (File, error) {
	return scanFile(q.QueryRowContext(ctx, `SELECT `+fileColumns+` FROM files WHERE id = ?`, id))
}

// GetFileByShareToken returns the file with the share token, or
// sql.ErrNoRows.
func GetFileByShareToken(ctx context.Context, q Querier, token string) (File, error) {
	return scanFile(q.QueryRowContext(ctx, `SELECT `+fileColumns+` FROM files WHERE share_token = ?`, token))
}

// DeleteFile removes the file with id. The blob loses one reference and is
// removed, with its object queued for deletion, when none remains.
func DeleteFile(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM files WHERE id = ?`, id)
	return err
}

// CountUsersSentFiles returns, for each of the users userIDs that owns any,
// the number of sent files the user owns that are not deleted.
func CountUsersSentFiles(ctx context.Context, q Querier, userIDs []int64) (map[int64]int64, error) {
	if len(userIDs) == 0 {
		return map[int64]int64{}, nil
	}
	return queryCounts(ctx, q,
		`SELECT owner_user_id, count(*) FROM files
		  WHERE owner_user_id IN (SELECT value FROM json_each(?)) AND received = 0 AND deleted_at IS NULL
		  GROUP BY owner_user_id`, int64sJSON(userIDs))
}

// CountGroupsSentFiles returns, for each of the groups groupIDs that owns
// any, the number of sent files the group owns that are not deleted.
func CountGroupsSentFiles(ctx context.Context, q Querier, groupIDs []int64) (map[int64]int64, error) {
	if len(groupIDs) == 0 {
		return map[int64]int64{}, nil
	}
	return queryCounts(ctx, q,
		`SELECT owner_group_id, count(*) FROM files
		  WHERE owner_group_id IN (SELECT value FROM json_each(?)) AND received = 0 AND deleted_at IS NULL
		  GROUP BY owner_group_id`, int64sJSON(groupIDs))
}

// SumGroupSentFileSizes returns the total size_bytes of the sent files that
// the group owns and that are not deleted.
func SumGroupSentFileSizes(ctx context.Context, q Querier, groupID int64) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx,
		`SELECT coalesce(sum(size_bytes), 0) FROM files
		  WHERE owner_group_id = ? AND received = 0 AND deleted_at IS NULL`, groupID).Scan(&n)
	return n, err
}

// FilePurgeDelay is how long an expired or exhausted file stays before it
// is removed: the lifetime of a resume permit.
const FilePurgeDelay = 6 * 3600

// fileUsableSQL is the condition of a sent file that can be downloaded at
// the time given by the parameter ?1: not deleted, within its expiry and
// with downloads left.
const fileUsableSQL = `deleted_at IS NULL AND received = 0 AND (expires_at IS NULL OR expires_at > ?1)
	AND (downloads_remaining IS NULL OR downloads_remaining > 0)`

// FileUsable reports whether f can be downloaded at now through its links:
// a sent file that is not deleted, has not expired (expires_at is later than
// now) and has downloads left. It is the one rule of the public routes and
// of the state shown in the lists.
func FileUsable(f *File, now int64) bool {
	return f.DeletedAt == nil && !f.Received && !FileExpired(f, now) && !FileExhausted(f)
}

// FileExpired reports whether the expiry of f has come at now.
func FileExpired(f *File, now int64) bool {
	return f.ExpiresAt != nil && *f.ExpiresAt <= now
}

// FileExhausted reports whether f has no downloads left.
func FileExhausted(f *File) bool {
	return f.DownloadsRemaining != nil && *f.DownloadsRemaining <= 0
}

// FilePurgeAt returns when the expired or exhausted file f is removed, and
// false when it is neither going to expire nor exhausted. An expired file
// goes FilePurgeDelay after the later of its expiry and its creation, an
// exhausted file FilePurgeDelay after its last download, and a file that
// has expired by then as well at the later of the two.
func FilePurgeAt(f *File) (int64, bool) {
	var expired, exhausted int64
	hasExpiry := f.ExpiresAt != nil
	if hasExpiry {
		expired = max(*f.ExpiresAt, f.CreatedAt) + FilePurgeDelay
	}
	if FileExhausted(f) && f.LastDownloadedAt != nil {
		exhausted = *f.LastDownloadedAt + FilePurgeDelay
		if hasExpiry && *f.ExpiresAt <= exhausted {
			return max(expired, exhausted), true
		}
		return exhausted, true
	}
	return expired, hasExpiry
}

// UpdateFile writes the changeable columns of f (links, owner, uploader,
// content, name, limits, password and deletion) at updatedAt when the row
// is still at f.RowVersion, and then advances f.RowVersion. It reports
// whether the row was written.
func UpdateFile(ctx context.Context, q Querier, f *File, updatedAt int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE files SET share_token = ?, hotlink_token = ?, owner_user_id = ?, owner_group_id = ?,
		     shared_by_user_id = ?, uploaded_by_user_id = ?, deleted_by_user_id = ?, blob_id = ?,
		     name = ?, name_fold = ?, content_type = ?, type_category = ?, size_bytes = ?,
		     password_hash = ?, password_version = ?, expires_at = ?, downloads_remaining = ?,
		     deleted_at = ?, deleted_by_uploader = ?, updated_at = ?, row_version = row_version + 1
		  WHERE id = ? AND row_version = ?`,
		f.ShareToken, f.HotlinkToken, f.OwnerUserID, f.OwnerGroupID, f.SharedByUserID,
		f.UploadedByUserID, f.DeletedByUserID, f.BlobID, f.Name, f.NameFold, f.ContentType,
		f.TypeCategory, f.SizeBytes, f.PasswordHash, f.PasswordVersion, f.ExpiresAt,
		f.DownloadsRemaining, f.DeletedAt, f.DeletedByUploader, updatedAt, f.ID, f.RowVersion)
	if err != nil || n == 0 {
		return false, err
	}
	f.RowVersion++
	f.UpdatedAt = updatedAt
	return true, nil
}

// GetFileByHotlinkToken returns the file with the hotlink token, or
// sql.ErrNoRows.
func GetFileByHotlinkToken(ctx context.Context, q Querier, token string) (File, error) {
	return scanFile(q.QueryRowContext(ctx, `SELECT `+fileColumns+` FROM files WHERE hotlink_token = ?`, token))
}

// ListFilesByIDs returns the files with ids, in no particular order.
func ListFilesByIDs(ctx context.Context, q Querier, ids []int64) ([]File, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return queryRows(ctx, q, scanFile,
		`SELECT `+fileColumns+` FROM files WHERE id IN (SELECT value FROM json_each(?))`, int64sJSON(ids))
}

// CountFileDownload records one download of the usable file with id and
// blobID at now in a single statement: downloads_remaining goes down by one
// (NULL stays NULL), download_count up by one and last_downloaded_at is now.
// It reports false, changing nothing, when the file is no longer usable or
// its content changed.
func CountFileDownload(ctx context.Context, q Querier, id, blobID, now int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE files SET downloads_remaining = downloads_remaining - 1, download_count = download_count + 1,
		     last_downloaded_at = ?1
		  WHERE id = ?2 AND blob_id = ?3 AND `+fileUsableSQL, now, id, blobID)
	return n == 1, err
}

// FileUsage is the use of the quota of a user by the files, in bytes:
// the sent files the user owns, and the sent files the user uploaded that a
// group owns or that are shared.
type FileUsage struct {
	Own, Group, Shared int64
}

// SumUserFileUsage returns the FileUsage of the user. Deleted files in
// their grace period and received files are not counted.
func SumUserFileUsage(ctx context.Context, q Querier, userID int64) (FileUsage, error) {
	var u FileUsage
	err := q.QueryRowContext(ctx,
		`SELECT coalesce(sum(size_bytes), 0) FROM files
		  WHERE owner_user_id = ? AND received = 0 AND deleted_at IS NULL`, userID).Scan(&u.Own)
	if err != nil {
		return u, err
	}
	err = q.QueryRowContext(ctx,
		`SELECT coalesce(sum(CASE WHEN owner_group_id IS NOT NULL THEN size_bytes END), 0),
		        coalesce(sum(CASE WHEN owner_group_id IS NULL THEN size_bytes END), 0)
		   FROM files
		  WHERE uploaded_by_user_id = ? AND owner_user_id IS NULL AND file_request_id IS NULL
		    AND received = 0 AND deleted_at IS NULL`, userID).Scan(&u.Group, &u.Shared)
	return u, err
}

// OldestDeletedFileAt returns the earliest deleted_at of the files in their
// grace period, or nil when there are none.
func OldestDeletedFileAt(ctx context.Context, q Querier) (*int64, error) {
	return oldestAt(ctx, q, `SELECT deleted_at FROM files WHERE deleted_at IS NOT NULL ORDER BY deleted_at LIMIT 1`)
}

// ListDeletedFileIDs returns at most limit ids of the files deleted at or
// before cutoff, the earliest first.
func ListDeletedFileIDs(ctx context.Context, q Querier, cutoff int64, limit int) ([]int64, error) {
	return queryIDs(ctx, q,
		`SELECT id FROM files WHERE deleted_at IS NOT NULL AND deleted_at <= ? ORDER BY deleted_at LIMIT ?`,
		cutoff, limit)
}

// NextFilePurgeAt returns the earliest FilePurgeAt of the files that are
// not deleted, or nil when no file will be purged. It reads the exhausted
// files through their partial index and the files with an expiry in the
// order of expires_at, stopping once no later row can come earlier.
func NextFilePurgeAt(ctx context.Context, q Querier) (*int64, error) {
	var best *int64
	consider := func(f *File) {
		if at, ok := FilePurgeAt(f); ok && (best == nil || at < *best) {
			best = &at
		}
	}
	exhausted, err := queryRows(ctx, q, scanFile,
		`SELECT `+fileColumns+` FROM files WHERE downloads_remaining = 0 AND deleted_at IS NULL`)
	if err != nil {
		return nil, err
	}
	for i := range exhausted {
		consider(&exhausted[i])
	}
	rows, err := q.QueryContext(ctx,
		`SELECT `+fileColumns+` FROM files
		  WHERE expires_at IS NOT NULL AND deleted_at IS NULL
		    AND (downloads_remaining IS NULL OR downloads_remaining > 0)
		  ORDER BY expires_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		if best != nil && *f.ExpiresAt+FilePurgeDelay >= *best {
			break
		}
		consider(&f)
	}
	return best, rows.Err()
}

// ListFilePurgeCandidates returns at most limit files that are not deleted
// and whose expiry or last download, plus FilePurgeDelay, is at or before
// now; FilePurgeAt tells which of them are due.
func ListFilePurgeCandidates(ctx context.Context, q Querier, now int64, limit int) ([]File, error) {
	cutoff := now - FilePurgeDelay
	exhausted, err := queryRows(ctx, q, scanFile,
		`SELECT `+fileColumns+` FROM files
		  WHERE downloads_remaining = 0 AND last_downloaded_at <= ? AND deleted_at IS NULL
		  ORDER BY last_downloaded_at LIMIT ?`, cutoff, limit)
	if err != nil {
		return nil, err
	}
	expired, err := queryRows(ctx, q, scanFile,
		`SELECT `+fileColumns+` FROM files
		  WHERE expires_at <= ? AND deleted_at IS NULL ORDER BY expires_at LIMIT ?`, cutoff, limit)
	if err != nil {
		return nil, err
	}
	out := exhausted
	for _, f := range expired {
		if !slices.ContainsFunc(out, func(g File) bool { return g.ID == f.ID }) {
			out = append(out, f)
		}
	}
	return out, nil
}

// Sort keys of the file lists.
const (
	FileSortUploaded  = "uploaded"
	FileSortExpires   = "expires"
	FileSortName      = "name"
	FileSortSize      = "size"
	FileSortDownloads = "downloads"
)

// fileSortColumns maps each sort key to the column it orders by.
var fileSortColumns = map[string]string{
	FileSortUploaded: "created_at", FileSortExpires: "expires_at", FileSortName: "name_fold",
	FileSortSize: "size_bytes", FileSortDownloads: "download_count",
}

// Scopes of the sent-file list.
const (
	FileScopeAll    = "all"
	FileScopeMine   = "mine"
	FileScopeGroup  = "group"
	FileScopeShared = "shared"
	FileScopeOthers = "others"
)

// Values of the encryption condition of the file lists.
const (
	EncryptionNone   = "none"
	EncryptionServer = "server"
	EncryptionE2E    = "e2e"
	EncryptionBoth   = "both"
)

// FileViewer is who lists sent files: the user, the groups the user
// belongs to, and what the user may see beyond the own files, the files of
// those groups and the shared files the user moved there. Unrestricted
// sees every sent file.
type FileViewer struct {
	UserID       int64
	GroupIDs     []int64
	Unrestricted bool
	SharedView   bool
	OthersView   bool
}

// FileFilter is the condition of a sent-file list. Nil and zero members
// do not filter.
type FileFilter struct {
	Viewer FileViewer
	Scope  string
	// Now is the time of the conditions that depend on it.
	Now               int64
	HasExpiry         *bool
	HasPassword       *bool
	HasDownloadLimit  *bool
	HasHotlink        *bool
	Downloaded        *bool
	Inactive          *bool
	ExpiresWithinDays int64
	RemainingLTE      int64
	Encryption        []string
	OwnerUserID       int64
	OwnerGroupID      int64
	UploadedByUserID  int64
	Types             []string
	SizeMin, SizeMax  *int64
	// UploadedFrom and UploadedTo bound created_at: from inclusive, to
	// exclusive.
	UploadedFrom, UploadedTo *int64
	// Words are folded keywords that the folded name must all contain.
	Words []string
}

// sqlQuery is one statement and its arguments.
type sqlQuery struct {
	sql  string
	args []any
}

// sqlWhere collects the conditions of a statement joined with AND.
type sqlWhere struct {
	conds []string
	args  []any
}

// add appends a condition with its arguments.
func (w *sqlWhere) add(cond string, args ...any) {
	w.conds = append(w.conds, cond)
	w.args = append(w.args, args...)
}

// String returns the conditions joined with AND.
func (w *sqlWhere) String() string {
	return strings.Join(w.conds, " AND ")
}

// boolCond adds isTrue when *v is true and isFalse when it is false.
func (w *sqlWhere) boolCond(v *bool, isTrue, isFalse string) {
	if v == nil {
		return
	}
	if *v {
		w.add(isTrue)
	} else {
		w.add(isFalse)
	}
}

// viewerGroupsSQL expands the JSON array of the viewer's group ids.
const viewerGroupsSQL = `(SELECT value FROM json_each(?))`

// sharedFileSQL is the condition of a shared file among the sent files.
const sharedFileSQL = `owner_user_id IS NULL AND owner_group_id IS NULL`

// othersSQL returns the condition of the files of other users and of the
// groups the viewer does not belong to. The IS NOT NULL terms keep shared
// files out when the viewer has no group.
func othersSQL(v FileViewer) (string, []any) {
	return `((owner_user_id IS NOT NULL AND owner_user_id <> ?)
	         OR (owner_group_id IS NOT NULL AND owner_group_id NOT IN ` + viewerGroupsSQL + `))`,
		[]any{v.UserID, int64sJSON(v.GroupIDs)}
}

// where returns the conditions of f, and false when no file can match.
func (f FileFilter) where() (sqlWhere, bool) {
	var w sqlWhere
	w.add(`received = 0 AND deleted_at IS NULL`)
	v := f.Viewer
	switch f.Scope {
	case FileScopeMine:
		w.add(`owner_user_id = ?`, v.UserID)
	case FileScopeGroup:
		switch {
		case f.OwnerGroupID != 0:
			// The owner group condition below selects the group.
		case len(v.GroupIDs) == 0:
			return w, false
		case len(v.GroupIDs) == 1:
			w.add(`owner_group_id = ?`, v.GroupIDs[0])
		default:
			w.add(`owner_group_id IN `+viewerGroupsSQL, int64sJSON(v.GroupIDs))
		}
	case FileScopeShared:
		w.add(sharedFileSQL)
	case FileScopeOthers:
		cond, args := othersSQL(v)
		w.add(cond, args...)
	default:
		if !v.Unrestricted {
			cond := `owner_user_id = ? OR owner_group_id IN ` + viewerGroupsSQL + ` OR shared_by_user_id = ?`
			args := []any{v.UserID, int64sJSON(v.GroupIDs), v.UserID}
			if v.SharedView {
				cond += ` OR (` + sharedFileSQL + `)`
			}
			if v.OthersView {
				others, oargs := othersSQL(v)
				cond += ` OR ` + others
				args = append(args, oargs...)
			}
			w.add(`(`+cond+`)`, args...)
		}
	}
	w.boolCond(f.HasExpiry, `expires_at IS NOT NULL`, `expires_at IS NULL`)
	if f.ExpiresWithinDays > 0 {
		w.add(`expires_at > ? AND expires_at <= ?`, f.Now, f.Now+f.ExpiresWithinDays*86400)
	}
	w.boolCond(f.HasPassword, `password_hash IS NOT NULL`, `password_hash IS NULL`)
	w.boolCond(f.HasDownloadLimit, `downloads_remaining IS NOT NULL`, `downloads_remaining IS NULL`)
	if f.RemainingLTE > 0 {
		w.add(`downloads_remaining <= ?`, f.RemainingLTE)
	}
	// download_count < 1 rather than = 0 keeps the index of the downloads
	// sort usable when ANALYZE statistics exist.
	w.boolCond(f.Downloaded, `download_count > 0`, `download_count < 1`)
	w.boolCond(f.HasHotlink, `hotlink_token IS NOT NULL`, `hotlink_token IS NULL`)
	if len(f.Encryption) > 0 {
		const server = `(SELECT server_header IS NOT NULL FROM blobs WHERE id = blob_id)`
		var parts []string
		for _, e := range f.Encryption {
			switch e {
			case EncryptionNone:
				parts = append(parts, `(e2e_meta IS NULL AND NOT `+server+`)`)
			case EncryptionServer:
				parts = append(parts, server)
			case EncryptionE2E:
				parts = append(parts, `e2e_meta IS NOT NULL`)
			case EncryptionBoth:
				parts = append(parts, `(e2e_meta IS NOT NULL AND `+server+`)`)
			}
		}
		w.add(`(` + strings.Join(parts, ` OR `) + `)`)
	}
	if f.OwnerUserID != 0 {
		w.add(`owner_user_id = ?`, f.OwnerUserID)
	}
	if f.OwnerGroupID != 0 {
		w.add(`owner_group_id = ?`, f.OwnerGroupID)
	}
	if f.UploadedByUserID != 0 {
		w.add(`uploaded_by_user_id = ?`, f.UploadedByUserID)
	}
	if len(f.Types) > 0 {
		w.add(`type_category IN (SELECT value FROM json_each(?))`, stringsJSON(f.Types))
	}
	if f.SizeMin != nil {
		w.add(`size_bytes >= ?`, *f.SizeMin)
	}
	if f.SizeMax != nil {
		w.add(`size_bytes <= ?`, *f.SizeMax)
	}
	if f.UploadedFrom != nil {
		w.add(`created_at >= ?`, *f.UploadedFrom)
	}
	if f.UploadedTo != nil {
		w.add(`created_at < ?`, *f.UploadedTo)
	}
	w.boolCond(f.Inactive,
		`((expires_at IS NOT NULL AND expires_at <= `+strconv.FormatInt(f.Now, 10)+`) OR downloads_remaining = 0)`,
		`(expires_at IS NULL OR expires_at > `+strconv.FormatInt(f.Now, 10)+`)
		 AND (downloads_remaining IS NULL OR downloads_remaining > 0)`)
	for _, word := range f.Words {
		w.add(`instr(name_fold, ?) > 0`, word)
	}
	return w, true
}

// FileCursor is the position after the last file of a page: the part of a
// two-part order (1 for the files without an expiry or without a name), the
// value of the sort column and the id.
type FileCursor struct {
	Part  int
	Value any
	ID    int64
}

// FilePage selects one page of a file list: the order and the cursor.
type FilePage struct {
	Sort  string
	Desc  bool
	After *FileCursor
	Limit int
}

// pageQueries returns the statements of one page of the files that match
// where, selecting columns, in the order of page with ties in descending id
// order. The expires order puts the files without an expiry last, and the
// name order the files without a name (end-to-end encrypted) last, in both
// directions: those orders have two statements, the second for the last
// part in descending id order, and a page is the rows of the first followed
// by those of the second. Each statement reads files in the order of an
// index. A cursor goes after the page with the condition
// "k <= v AND (k < v OR id < i)" (">=" and ">" in ascending order), whose
// first term bounds the range of the index.
func pageQueries(columns string, where sqlWhere, page FilePage) []sqlQuery {
	col := fileSortColumns[page.Sort]
	if col == "" {
		col, page.Sort = "created_at", FileSortUploaded
	}
	dir, cmp := "ASC", ">"
	if page.Desc {
		dir, cmp = "DESC", "<"
	}
	limit := strconv.Itoa(page.Limit)
	build := func(cond, order string, after *FileCursor, byValue bool) sqlQuery {
		s := `SELECT ` + columns + ` FROM files WHERE ` + where.String() + cond
		args := slices.Clone(where.args)
		if after != nil {
			if byValue {
				s += fmt.Sprintf(` AND %[1]s %[2]s= ? AND (%[1]s %[2]s ? OR id < ?)`, col, cmp)
				args = append(args, after.Value, after.Value, after.ID)
			} else {
				s += ` AND id < ?`
				args = append(args, after.ID)
			}
		}
		return sqlQuery{s + ` ORDER BY ` + order + ` LIMIT ` + limit, args}
	}
	var first, rest string
	switch page.Sort {
	case FileSortExpires:
		first, rest = ` AND expires_at IS NOT NULL`, ` AND expires_at IS NULL`
	case FileSortName:
		first, rest = ` AND (name = '') = 0`, ` AND (name = '') = 1 AND name_fold = ''`
	default:
		return []sqlQuery{build("", col+" "+dir+", id DESC", page.After, true)}
	}
	if page.After != nil && page.After.Part == 1 {
		return []sqlQuery{build(rest, "id DESC", page.After, false)}
	}
	return []sqlQuery{
		build(first, col+" "+dir+", id DESC", page.After, true),
		build(rest, "id DESC", nil, false),
	}
}

// ListFiles returns one page of the sent files that match f in the order
// of page.
func ListFiles(ctx context.Context, q Querier, f FileFilter, page FilePage) ([]File, error) {
	where, ok := f.where()
	if !ok || page.Limit <= 0 {
		return nil, nil
	}
	var out []File
	for _, part := range pageQueries(fileColumns, where, page) {
		rows, err := queryRows(ctx, q, scanFile, part.sql, part.args...)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
		if len(out) >= page.Limit {
			return out[:page.Limit], nil
		}
	}
	return out, nil
}

// CountFiles returns the number of sent files that match f.
func CountFiles(ctx context.Context, q Querier, f FileFilter) (int64, error) {
	where, ok := f.where()
	if !ok {
		return 0, nil
	}
	var n int64
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM files WHERE `+where.String(), where.args...).Scan(&n)
	return n, err
}

// FileCursorOf returns the cursor after f in the order sort.
func FileCursorOf(f *File, sort string) FileCursor {
	c := FileCursor{ID: f.ID}
	switch sort {
	case FileSortExpires:
		if f.ExpiresAt == nil {
			c.Part = 1
		} else {
			c.Value = *f.ExpiresAt
		}
	case FileSortName:
		if f.Name == "" {
			c.Part = 1
		} else {
			c.Value = f.NameFold
		}
	case FileSortSize:
		c.Value = f.SizeBytes
	case FileSortDownloads:
		c.Value = f.DownloadCount
	default:
		c.Value = f.CreatedAt
	}
	return c
}

// FileNameFold is the name of a file with its stored folded form.
type FileNameFold struct {
	ID       int64
	Name     string
	NameFold string
}

// ListFileNameFolds returns, in id order, the name and the stored folded
// name of up to limit files whose id is above afterID, deleted or not.
func ListFileNameFolds(ctx context.Context, q Querier, afterID int64, limit int) ([]FileNameFold, error) {
	return queryRows(ctx, q, func(r rowScanner) (FileNameFold, error) {
		var f FileNameFold
		err := r.Scan(&f.ID, &f.Name, &f.NameFold)
		return f, err
	}, `SELECT id, name, name_fold FROM files WHERE id > ? ORDER BY id LIMIT ?`, afterID, limit)
}

// SetFileNameFold stores fold as the folded name of the file with id,
// provided that its name is still name, and reports whether it did. The
// row version and the time of the last change stay as they are.
func SetFileNameFold(ctx context.Context, q Querier, id int64, name, fold string) (bool, error) {
	n, err := execAffected(ctx, q, `UPDATE files SET name_fold = ? WHERE id = ? AND name = ?`, fold, id, name)
	return n == 1, err
}

// CountDeletedGroupFiles returns the number of the files that are not
// deleted and whose owner is a deleted group.
func CountDeletedGroupFiles(ctx context.Context, q Querier) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM files f JOIN groups g ON g.id = f.owner_group_id
		  WHERE f.deleted_at IS NULL AND g.deleted_at IS NOT NULL`).Scan(&n)
	return n, err
}
