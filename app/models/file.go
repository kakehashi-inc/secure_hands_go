package models

import "context"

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
