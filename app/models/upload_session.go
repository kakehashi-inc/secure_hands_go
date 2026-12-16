package models

import (
	"context"
	"net/netip"
)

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
// status, which is completed, aborted, expired or failed, at at, clearing
// its server-side encryption (the header and the wrapped data key). It
// reports whether the session was open or completing.
func FinishUploadSession(ctx context.Context, q Querier, id int64, status string, errorCode *string, at int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE upload_sessions SET status = ?, error_code = ?, finished_at = ?, last_activity_at = ?,
		        server_header = NULL, kek_id = NULL, wrapped_dek = NULL
		 WHERE id = ? AND status IN ('open', 'completing')`, status, errorCode, at, at, id)
	return n == 1, err
}

// DeleteUploadSession removes the session with id and its chunks, with the
// end-to-end key rows that only the session pointed to (a revoked user key,
// the generations of a deleted group, a link key without a link).
func DeleteUploadSession(ctx context.Context, q Querier, id int64) error {
	refs, err := readE2EKeyRefs(ctx, q, "upload_sessions", id)
	if err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM upload_sessions WHERE id = ?`, id); err != nil {
		return err
	}
	return deleteUnusedE2EKeys(ctx, q, refs)
}

// ListUploadSessionKEKIDs returns the distinct kek_id values of the upload
// sessions that have one.
func ListUploadSessionKEKIDs(ctx context.Context, q Querier) ([]int64, error) {
	return queryRows(ctx, q, scanInt64,
		`SELECT DISTINCT kek_id FROM upload_sessions WHERE kek_id IS NOT NULL`)
}

// SetUploadSessionDataKey stores the server-side encryption of the session
// with id: its SHC1 header and its data key wrapped with the key generation
// kekID.
func SetUploadSessionDataKey(ctx context.Context, q Querier, id int64, header []byte, kekID int64, wrapped []byte) error {
	_, err := q.ExecContext(ctx,
		`UPDATE upload_sessions SET server_header = ?, kek_id = ?, wrapped_dek = ? WHERE id = ?`,
		header, kekID, wrapped, id)
	return err
}

// RewrapUploadSessionDataKey replaces the wrapped data key of the session
// with id by wrapped, of the key generation kekID.
func RewrapUploadSessionDataKey(ctx context.Context, q Querier, id, kekID int64, wrapped []byte) error {
	_, err := q.ExecContext(ctx,
		`UPDATE upload_sessions SET kek_id = ?, wrapped_dek = ? WHERE id = ?`, kekID, wrapped, id)
	return err
}

// ListUploadSessionDataKeysNotOf returns, in id order, up to limit wrapped
// data keys of sessions whose key generation is not gen.
func ListUploadSessionDataKeysNotOf(ctx context.Context, q Querier, gen int64, limit int) ([]SealedValue, error) {
	return queryRows(ctx, q, scanSealedValue,
		`SELECT id, wrapped_dek FROM upload_sessions WHERE kek_id IS NOT NULL AND kek_id <> ? ORDER BY id LIMIT ?`,
		gen, limit)
}

// AbortUserUploadSessions moves the open sessions of the user to aborted
// without an error code at at, clearing their server-side encryption, and
// returns how many it changed.
func AbortUserUploadSessions(ctx context.Context, q Querier, userID, at int64) (int64, error) {
	return execAffected(ctx, q,
		`UPDATE upload_sessions SET status = 'aborted', error_code = NULL, finished_at = ?, last_activity_at = ?,
		        server_header = NULL, kek_id = NULL, wrapped_dek = NULL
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

// AbortGroupUploadSessions moves to aborted with errorCode at at, clearing
// their server-side encryption, the open sessions that create a file owned
// by the group or replace a file of the group, only those of the user with
// userID when it is not 0, and returns how many it changed.
func AbortGroupUploadSessions(ctx context.Context, q Querier, groupID, userID int64, errorCode string, at int64) (int64, error) {
	return execAffected(ctx, q,
		`UPDATE upload_sessions SET status = 'aborted', error_code = ?1, finished_at = ?2, last_activity_at = ?2,
		        server_header = NULL, kek_id = NULL, wrapped_dek = NULL
		  WHERE status = 'open'
		    AND (owner_group_id = ?3 OR replace_file_id IN (SELECT id FROM files WHERE owner_group_id = ?3))
		    AND (?4 = 0 OR user_id = ?4)`, errorCode, at, groupID, userID)
}

// CountUserOpenUploads returns the number of open sessions of the user.
func CountUserOpenUploads(ctx context.Context, q Querier, userID int64) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx,
		`SELECT count(*) FROM upload_sessions WHERE user_id = ? AND status = 'open'`, userID).Scan(&n)
	return n, err
}

// SumUserOpenUploadReservations returns the bytes that the open sessions of
// the user reserve: the declared size, and for a replacement the growth
// over the file it replaces.
func SumUserOpenUploadReservations(ctx context.Context, q Querier, userID int64) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx,
		`SELECT coalesce(sum(CASE WHEN kind = 'replace'
		                          THEN max(0, declared_size
		                                      - coalesce((SELECT size_bytes FROM files WHERE id = replace_file_id), 0))
		                          ELSE declared_size END), 0)
		   FROM upload_sessions WHERE user_id = ? AND status = 'open'`, userID).Scan(&n)
	return n, err
}

// SumPendingUploadBytes returns the bytes that the open sessions of the
// local storage backend have declared and not yet received, with, for the
// sessions encrypted on the server, the 16-byte tag of every started 64 KiB
// of them.
func SumPendingUploadBytes(ctx context.Context, q Querier) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx,
		`SELECT coalesce(sum(p.rest + CASE WHEN p.encrypted THEN 16 * ((p.rest + 65535) / 65536) ELSE 0 END), 0)
		   FROM (SELECT s.server_header IS NOT NULL AS encrypted,
		                s.declared_size - coalesce((SELECT sum(c.received_size) FROM upload_chunks c
		                                             WHERE c.upload_session_id = s.id), 0) AS rest
		           FROM upload_sessions s WHERE s.status = 'open' AND s.storage_backend_id = ?) p`,
		LocalStorageBackendID).Scan(&n)
	return n, err
}

// SumUploadReceivedBytes returns the bytes received by the session with id.
func SumUploadReceivedBytes(ctx context.Context, q Querier, id int64) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx,
		`SELECT coalesce(sum(received_size), 0) FROM upload_chunks WHERE upload_session_id = ?`, id).Scan(&n)
	return n, err
}

// TouchUploadSession records a received chunk of the open session with id
// at now: last_activity_at is now and expires_at the earlier of
// now + idle and createdAt + lifetime. It reports whether the session was
// open.
func TouchUploadSession(ctx context.Context, q Querier, id, now, expiresAt int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE upload_sessions SET last_activity_at = ?, expires_at = ? WHERE id = ? AND status = 'open'`,
		now, expiresAt, id)
	return n == 1, err
}

// SetUploadDetectedContentType stores the sniffed media type of the
// session with id.
func SetUploadDetectedContentType(ctx context.Context, q Querier, id int64, contentType string) error {
	_, err := q.ExecContext(ctx, `UPDATE upload_sessions SET detected_content_type = ? WHERE id = ?`, contentType, id)
	return err
}

// StartUploadCompletion moves the open session with id to completing at
// now and reports whether it was open.
func StartUploadCompletion(ctx context.Context, q Querier, id, now int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE upload_sessions SET status = 'completing', last_activity_at = ? WHERE id = ? AND status = 'open'`,
		now, id)
	return n == 1, err
}

// CompleteUploadSession moves the completing session with id to completed
// with the file fileID at now, clearing its server-side encryption (the
// header and the wrapped data key), and reports whether it was completing.
func CompleteUploadSession(ctx context.Context, q Querier, id, fileID, now int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE upload_sessions SET status = 'completed', result_file_id = ?, finished_at = ?, last_activity_at = ?,
		        server_header = NULL, kek_id = NULL, wrapped_dek = NULL
		  WHERE id = ? AND status = 'completing'`, fileID, now, now, id)
	return n == 1, err
}

// ListUserActiveUploads returns the open and completing sessions of the
// user, the newest first.
func ListUserActiveUploads(ctx context.Context, q Querier, userID int64) ([]UploadSession, error) {
	return queryRows(ctx, q, scanUploadSession,
		`SELECT `+uploadSessionColumns+` FROM upload_sessions
		  WHERE user_id = ? AND status IN ('open', 'completing') ORDER BY created_at DESC, id DESC`, userID)
}

// ListActiveUploadPublicIDs returns the public ids of the open and
// completing sessions.
func ListActiveUploadPublicIDs(ctx context.Context, q Querier) ([]string, error) {
	return queryRows(ctx, q, scanString,
		`SELECT public_id FROM upload_sessions WHERE status IN ('open', 'completing')`)
}

// NextUploadExpiry returns the earliest expires_at of the open sessions, or
// nil when there are none.
func NextUploadExpiry(ctx context.Context, q Querier) (*int64, error) {
	return oldestAt(ctx, q,
		`SELECT expires_at FROM upload_sessions WHERE status = 'open' ORDER BY expires_at LIMIT 1`)
}

// ListExpiredUploads returns at most limit open sessions whose expires_at
// is at or before now.
func ListExpiredUploads(ctx context.Context, q Querier, now int64, limit int) ([]UploadSession, error) {
	return queryRows(ctx, q, scanUploadSession,
		`SELECT `+uploadSessionColumns+` FROM upload_sessions
		  WHERE status = 'open' AND expires_at <= ? ORDER BY expires_at LIMIT ?`, now, limit)
}

// OldestFinishedUploadAt returns the earliest finished_at of the finished
// sessions, or nil when there are none.
func OldestFinishedUploadAt(ctx context.Context, q Querier) (*int64, error) {
	return oldestAt(ctx, q,
		`SELECT finished_at FROM upload_sessions WHERE finished_at IS NOT NULL ORDER BY finished_at LIMIT 1`)
}

// ListFinishedUploads returns at most limit sessions that finished at or
// before cutoff, the earliest first.
func ListFinishedUploads(ctx context.Context, q Querier, cutoff int64, limit int) ([]UploadSession, error) {
	return queryRows(ctx, q, scanUploadSession,
		`SELECT `+uploadSessionColumns+` FROM upload_sessions
		  WHERE finished_at IS NOT NULL AND finished_at <= ? ORDER BY finished_at LIMIT ?`, cutoff, limit)
}

// OldestCompletingUploadAt returns the earliest last_activity_at of the
// completing sessions, or nil when there are none.
func OldestCompletingUploadAt(ctx context.Context, q Querier) (*int64, error) {
	return oldestAt(ctx, q,
		`SELECT last_activity_at FROM upload_sessions WHERE status = 'completing'
		  ORDER BY last_activity_at LIMIT 1`)
}

// ListCompletingUploads returns at most limit completing sessions whose
// last_activity_at is at or before cutoff.
func ListCompletingUploads(ctx context.Context, q Querier, cutoff int64, limit int) ([]UploadSession, error) {
	return queryRows(ctx, q, scanUploadSession,
		`SELECT `+uploadSessionColumns+` FROM upload_sessions
		  WHERE status = 'completing' AND last_activity_at <= ? ORDER BY last_activity_at LIMIT ?`, cutoff, limit)
}

// UploadKeyActive reports whether an open or completing session of any
// storage backend writes the object key. Each status is looked up through
// its partial index.
func UploadKeyActive(ctx context.Context, q Querier, key string) (bool, error) {
	var found bool
	err := q.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM upload_sessions WHERE status = 'open' AND object_key = ?)
		     OR EXISTS (SELECT 1 FROM upload_sessions WHERE status = 'completing' AND object_key = ?)`,
		key, key).Scan(&found)
	return found, err
}

// UploadMultipartActive reports whether an open or completing session of
// any storage backend has the S3 multipart upload uploadID. Each status is
// looked up through its partial index.
func UploadMultipartActive(ctx context.Context, q Querier, uploadID string) (bool, error) {
	var found bool
	err := q.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM upload_sessions WHERE status = 'open' AND s3_upload_id = ?)
		     OR EXISTS (SELECT 1 FROM upload_sessions WHERE status = 'completing' AND s3_upload_id = ?)`,
		uploadID, uploadID).Scan(&found)
	return found, err
}

// CountUploadSessionsOfBackend returns the number of sessions, in any
// status, of the storage backend.
func CountUploadSessionsOfBackend(ctx context.Context, q Querier, backendID int64) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM upload_sessions WHERE storage_backend_id = ?`, backendID).Scan(&n)
	return n, err
}

// CountExpiredUploads returns the number of open sessions whose expires_at
// is at or before now.
func CountExpiredUploads(ctx context.Context, q Querier, now int64) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM upload_sessions WHERE status = 'open' AND expires_at <= ?`, now).Scan(&n)
	return n, err
}

// CountRequestPendingUploads returns the number of the sessions of the link
// that may still add a file at now: open and not expired, or completing.
func CountRequestPendingUploads(ctx context.Context, q Querier, fileRequestID, now int64) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx,
		`SELECT count(*) FROM upload_sessions
		  WHERE file_request_id = ? AND (status = 'completing' OR (status = 'open' AND expires_at > ?))`,
		fileRequestID, now).Scan(&n)
	return n, err
}

// CountRequestsFinalizingUploads returns the number of the completing
// sessions of the links ids.
func CountRequestsFinalizingUploads(ctx context.Context, q Querier, ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var n int64
	err := q.QueryRowContext(ctx,
		`SELECT count(*) FROM upload_sessions
		  WHERE file_request_id IN (SELECT value FROM json_each(?)) AND status = 'completing'`,
		int64sJSON(ids)).Scan(&n)
	return n, err
}

// AbortRequestUploadSessions moves to aborted with errorCode at at,
// clearing their server-side encryption, the open sessions of the links
// ids, and returns how many it changed.
func AbortRequestUploadSessions(ctx context.Context, q Querier, ids []int64, errorCode string, at int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	return execAffected(ctx, q,
		`UPDATE upload_sessions SET status = 'aborted', error_code = ?1, finished_at = ?2, last_activity_at = ?2,
		        server_header = NULL, kek_id = NULL, wrapped_dek = NULL
		  WHERE status = 'open' AND file_request_id IN (SELECT value FROM json_each(?3))`,
		errorCode, at, int64sJSON(ids))
}

// DeleteFinishedRequestUploads removes the rows of the finished sessions
// (completed, aborted, expired and failed) of the link.
func DeleteFinishedRequestUploads(ctx context.Context, q Querier, fileRequestID int64) error {
	_, err := q.ExecContext(ctx,
		`DELETE FROM upload_sessions
		  WHERE file_request_id = ? AND status IN ('completed', 'aborted', 'expired', 'failed')`, fileRequestID)
	return err
}

// ListOpenUploadIDs returns those of the sessions ids that are open and not
// expired at now.
func ListOpenUploadIDs(ctx context.Context, q Querier, ids []int64, now int64) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return queryIDs(ctx, q,
		`SELECT id FROM upload_sessions
		  WHERE id IN (SELECT value FROM json_each(?)) AND status = 'open' AND expires_at > ?`,
		int64sJSON(ids), now)
}

// uploaderIPWhere returns the conditions on the sessions whose uploader_ip
// overlaps p and that were created from from to to (both included), and,
// with onlyFull, whose uploader_ip is a full address.
func uploaderIPWhere(p netip.Prefix, from, to int64, onlyFull bool) sqlWhere {
	var w sqlWhere
	w.add("created_at >= ? AND created_at <= ?", from, to)
	w.addIPCondition("uploader_ip", p)
	addIPPresence(&w, "uploader_ip", onlyFull)
	return w
}

// CountUploaderIPs returns the number of sessions whose uploader_ip
// overlaps p, created from from to to (both included), and, with onlyFull,
// whose uploader_ip is a full address.
func CountUploaderIPs(ctx context.Context, q Querier, p netip.Prefix, from, to int64, onlyFull bool) (int64, error) {
	w := uploaderIPWhere(p, from, to, onlyFull)
	var n int64
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM upload_sessions WHERE `+w.String(), w.args...).Scan(&n)
	return n, err
}

// AnonymizeUploaderIPs removes (truncate false) or truncates (truncate
// true) the uploader_ip of the sessions that CountUploaderIPs counts, and
// returns how many it changed.
func AnonymizeUploaderIPs(ctx context.Context, q Querier, p netip.Prefix, from, to int64, truncate bool) (int64, error) {
	w := uploaderIPWhere(p, from, to, truncate)
	set := "uploader_ip = NULL"
	if truncate {
		set = "uploader_ip = sh_ip_truncate(uploader_ip)"
	}
	return execAffected(ctx, q, `UPDATE upload_sessions SET `+set+` WHERE `+w.String(), w.args...)
}

// AnonymizeAllUploaderIPs removes (truncate false) or truncates (truncate
// true) the uploader_ip of every session that has one (only full addresses
// when truncating), and returns how many it changed.
func AnonymizeAllUploaderIPs(ctx context.Context, q Querier, truncate bool) (int64, error) {
	if truncate {
		return execAffected(ctx, q, `UPDATE upload_sessions SET uploader_ip = sh_ip_truncate(uploader_ip)
		  WHERE uploader_ip IS NOT NULL AND instr(uploader_ip, '/') = 0`)
	}
	return execAffected(ctx, q, `UPDATE upload_sessions SET uploader_ip = NULL WHERE uploader_ip IS NOT NULL`)
}

// CountOpenRequestUploads returns the number of open sessions of the links
// ids.
func CountOpenRequestUploads(ctx context.Context, q Querier, ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var n int64
	err := q.QueryRowContext(ctx,
		`SELECT count(*) FROM upload_sessions
		  WHERE status = 'open' AND file_request_id IN (SELECT value FROM json_each(?))`, int64sJSON(ids)).Scan(&n)
	return n, err
}
