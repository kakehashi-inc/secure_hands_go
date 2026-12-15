package models

import "context"

// Kinds of upload_sessions.kind.
const (
	UploadKindUser    = "user"
	UploadKindRequest = "request"
	UploadKindReplace = "replace"
)

// States of upload_sessions.status.
const (
	UploadOpen       = "open"
	UploadCompleting = "completing"
	UploadCompleted  = "completed"
	UploadAborted    = "aborted"
	UploadExpired    = "expired"
	UploadFailed     = "failed"
)

// UploadSession is one row of upload_sessions: a chunked upload that becomes
// a file when it completes. The session is end-to-end encrypted when
// E2EHeader is not nil; its Name is then empty.
type UploadSession struct {
	ID                  int64
	PublicID            string // 26 characters of [a-z2-7]
	WriteTokenHash      string
	Kind                string
	UserID              *int64
	OwnerGroupID        *int64
	APIKeyID            *int64
	FileRequestID       *int64
	ReplaceFileID       *int64
	StorageBackendID    int64
	ObjectKey           string
	S3UploadID          *string
	Name                string
	DeclaredContentType string
	DetectedContentType *string
	DeclaredSize        int64
	ChunkBytes          int64
	ChunkCount          int64
	ServerHeader        []byte
	KEKID               *int64
	WrappedDEK          []byte
	E2EHeader           []byte
	E2EUserKeyID        *int64
	E2ERequestKeyID     *int64
	E2EGroupKeyID       *int64
	E2EWrappedKey       []byte
	E2EMeta             []byte
	Comment             string
	E2EComment          []byte
	UploaderTokenHash   *string
	AsShared            bool
	FileExpiresAt       *int64
	FileExpiresIn       *int64 // seconds after completion
	FileDownloads       *int64
	FilePasswordHash    *string
	UploaderIP          *string
	Status              string
	ErrorCode           *string
	ResultFileID        *int64
	CreatedAt           int64
	LastActivityAt      int64
	ExpiresAt           int64
	FinishedAt          *int64
}

const uploadSessionColumns = `id, public_id, write_token_hash, kind, user_id, owner_group_id,
	api_key_id, file_request_id, replace_file_id, storage_backend_id, object_key, s3_upload_id,
	name, declared_content_type, detected_content_type, declared_size, chunk_bytes, chunk_count,
	server_header, kek_id, wrapped_dek, e2e_header, e2e_user_key_id, e2e_request_key_id,
	e2e_group_key_id, e2e_wrapped_key, e2e_meta, comment, e2e_comment, uploader_token_hash,
	as_shared, file_expires_at, file_expires_in, file_downloads, file_password_hash, uploader_ip,
	status, error_code, result_file_id, created_at, last_activity_at, expires_at, finished_at`

func scanUploadSession(r rowScanner) (UploadSession, error) {
	var s UploadSession
	err := r.Scan(&s.ID, &s.PublicID, &s.WriteTokenHash, &s.Kind, &s.UserID, &s.OwnerGroupID,
		&s.APIKeyID, &s.FileRequestID, &s.ReplaceFileID, &s.StorageBackendID, &s.ObjectKey,
		&s.S3UploadID, &s.Name, &s.DeclaredContentType, &s.DetectedContentType, &s.DeclaredSize,
		&s.ChunkBytes, &s.ChunkCount, &s.ServerHeader, &s.KEKID, &s.WrappedDEK, &s.E2EHeader,
		&s.E2EUserKeyID, &s.E2ERequestKeyID, &s.E2EGroupKeyID, &s.E2EWrappedKey, &s.E2EMeta,
		&s.Comment, &s.E2EComment, &s.UploaderTokenHash, &s.AsShared, &s.FileExpiresAt,
		&s.FileExpiresIn, &s.FileDownloads, &s.FilePasswordHash, &s.UploaderIP, &s.Status,
		&s.ErrorCode, &s.ResultFileID, &s.CreatedAt, &s.LastActivityAt, &s.ExpiresAt, &s.FinishedAt)
	return s, err
}

// InsertUploadSession adds s and sets s.ID.
func InsertUploadSession(ctx context.Context, q Querier, s *UploadSession) error {
	id, err := insertRow(ctx, q,
		`INSERT INTO upload_sessions (public_id, write_token_hash, kind, user_id, owner_group_id,
		     api_key_id, file_request_id, replace_file_id, storage_backend_id, object_key,
		     s3_upload_id, name, declared_content_type, detected_content_type, declared_size,
		     chunk_bytes, chunk_count, server_header, kek_id, wrapped_dek, e2e_header,
		     e2e_user_key_id, e2e_request_key_id, e2e_group_key_id, e2e_wrapped_key, e2e_meta,
		     comment, e2e_comment, uploader_token_hash, as_shared, file_expires_at,
		     file_expires_in, file_downloads, file_password_hash, uploader_ip, status, error_code,
		     result_file_id, created_at, last_activity_at, expires_at, finished_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?,
		         ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.PublicID, s.WriteTokenHash, s.Kind, s.UserID, s.OwnerGroupID, s.APIKeyID,
		s.FileRequestID, s.ReplaceFileID, s.StorageBackendID, s.ObjectKey, s.S3UploadID, s.Name,
		s.DeclaredContentType, s.DetectedContentType, s.DeclaredSize, s.ChunkBytes, s.ChunkCount,
		s.ServerHeader, s.KEKID, s.WrappedDEK, s.E2EHeader, s.E2EUserKeyID, s.E2ERequestKeyID,
		s.E2EGroupKeyID, s.E2EWrappedKey, s.E2EMeta, s.Comment, s.E2EComment, s.UploaderTokenHash,
		s.AsShared, s.FileExpiresAt, s.FileExpiresIn, s.FileDownloads, s.FilePasswordHash,
		s.UploaderIP, s.Status, s.ErrorCode, s.ResultFileID, s.CreatedAt, s.LastActivityAt,
		s.ExpiresAt, s.FinishedAt)
	if err != nil {
		return err
	}
	s.ID = id
	return nil
}

// GetUploadSession returns the session with id, or sql.ErrNoRows.
func GetUploadSession(ctx context.Context, q Querier, id int64) (UploadSession, error) {
	return scanUploadSession(q.QueryRowContext(ctx,
		`SELECT `+uploadSessionColumns+` FROM upload_sessions WHERE id = ?`, id))
}

// GetUploadSessionByPublicID returns the session with publicID, or
// sql.ErrNoRows.
func GetUploadSessionByPublicID(ctx context.Context, q Querier, publicID string) (UploadSession, error) {
	return scanUploadSession(q.QueryRowContext(ctx,
		`SELECT `+uploadSessionColumns+` FROM upload_sessions WHERE public_id = ?`, publicID))
}

// FinishUploadSession moves the open or completing session with id to
// status, which is completed, aborted, expired or failed, at at. It reports
// whether the session was open or completing.
func FinishUploadSession(ctx context.Context, q Querier, id int64, status string, errorCode *string, at int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE upload_sessions SET status = ?, error_code = ?, finished_at = ?, last_activity_at = ?
		 WHERE id = ? AND status IN ('open', 'completing')`, status, errorCode, at, at, id)
	return n == 1, err
}

// DeleteUploadSession removes the session with id and its chunks.
func DeleteUploadSession(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM upload_sessions WHERE id = ?`, id)
	return err
}

// ListUploadSessionKEKIDs returns the distinct kek_id values of the upload
// sessions that have one.
func ListUploadSessionKEKIDs(ctx context.Context, q Querier) ([]int64, error) {
	return queryRows(ctx, q, scanInt64,
		`SELECT DISTINCT kek_id FROM upload_sessions WHERE kek_id IS NOT NULL`)
}

// AbortUserUploadSessions moves the open sessions of the user to aborted
// without an error code at at and returns how many it changed.
func AbortUserUploadSessions(ctx context.Context, q Querier, userID, at int64) (int64, error) {
	return execAffected(ctx, q,
		`UPDATE upload_sessions SET status = 'aborted', error_code = NULL, finished_at = ?, last_activity_at = ?
		  WHERE user_id = ? AND status = 'open'`, at, at, userID)
}

// CountGroupFinalizingUploads returns the number of sessions in completing
// that create a file owned by the group or replace a file of the group.
func CountGroupFinalizingUploads(ctx context.Context, q Querier, groupID int64) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx,
		`SELECT count(*) FROM upload_sessions
		  WHERE status = 'completing'
		    AND (owner_group_id = ?1 OR replace_file_id IN (SELECT id FROM files WHERE owner_group_id = ?1))`,
		groupID).Scan(&n)
	return n, err
}

// AbortGroupUploadSessions moves to aborted with errorCode at at the open
// sessions that create a file owned by the group or replace a file of the
// group, only those of the user with userID when it is not 0, and returns
// how many it changed.
func AbortGroupUploadSessions(ctx context.Context, q Querier, groupID, userID int64, errorCode string, at int64) (int64, error) {
	return execAffected(ctx, q,
		`UPDATE upload_sessions SET status = 'aborted', error_code = ?1, finished_at = ?2, last_activity_at = ?2
		  WHERE status = 'open'
		    AND (owner_group_id = ?3 OR replace_file_id IN (SELECT id FROM files WHERE owner_group_id = ?3))
		    AND (?4 = 0 OR user_id = ?4)`, errorCode, at, groupID, userID)
}
