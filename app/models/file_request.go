package models

import "context"

// FileRequest is one row of file_requests: a link through which anyone who
// knows the URL can upload files. The owner is a user (OwnerUserID), a group
// (OwnerGroupID) or the shared area (both nil).
type FileRequest struct {
	ID                  int64
	RequestToken        string // 26 characters of [a-z2-7]
	OwnerUserID         *int64
	OwnerGroupID        *int64
	SharedByUserID      *int64
	CreatedByUserID     *int64 // nil when created by the CLI in local mode
	E2ERekeySuggestedAt *int64
	Title               string
	Note                string
	PasswordHash        *string
	PasswordVersion     int64
	ServerEncryption    bool
	E2E                 bool
	ExpiresAt           *int64
	MaxFiles            *int64
	MaxFileBytes        *int64
	RowVersion          int64
	CreatedAt           int64
	UpdatedAt           int64
	DeletedAt           *int64
	DeletedByUserID     *int64
}

const fileRequestColumns = `id, request_token, owner_user_id, owner_group_id, shared_by_user_id,
	created_by_user_id, e2e_rekey_suggested_at, title, note, password_hash, password_version,
	server_encryption, e2e, expires_at, max_files, max_file_bytes, row_version, created_at,
	updated_at, deleted_at, deleted_by_user_id`

func scanFileRequest(r rowScanner) (FileRequest, error) {
	var f FileRequest
	err := r.Scan(&f.ID, &f.RequestToken, &f.OwnerUserID, &f.OwnerGroupID, &f.SharedByUserID,
		&f.CreatedByUserID, &f.E2ERekeySuggestedAt, &f.Title, &f.Note, &f.PasswordHash,
		&f.PasswordVersion, &f.ServerEncryption, &f.E2E, &f.ExpiresAt, &f.MaxFiles, &f.MaxFileBytes,
		&f.RowVersion, &f.CreatedAt, &f.UpdatedAt, &f.DeletedAt, &f.DeletedByUserID)
	return f, err
}

// InsertFileRequest adds f and sets f.ID and f.RowVersion.
func InsertFileRequest(ctx context.Context, q Querier, f *FileRequest) error {
	id, err := insertRow(ctx, q,
		`INSERT INTO file_requests (request_token, owner_user_id, owner_group_id, shared_by_user_id,
		     created_by_user_id, e2e_rekey_suggested_at, title, note, password_hash, password_version,
		     server_encryption, e2e, expires_at, max_files, max_file_bytes, created_at, updated_at,
		     deleted_at, deleted_by_user_id)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.RequestToken, f.OwnerUserID, f.OwnerGroupID, f.SharedByUserID, f.CreatedByUserID,
		f.E2ERekeySuggestedAt, f.Title, f.Note, f.PasswordHash, f.PasswordVersion,
		f.ServerEncryption, f.E2E, f.ExpiresAt, f.MaxFiles, f.MaxFileBytes, f.CreatedAt, f.UpdatedAt,
		f.DeletedAt, f.DeletedByUserID)
	if err != nil {
		return err
	}
	f.ID, f.RowVersion = id, 1
	return nil
}

// GetFileRequest returns the link with id, or sql.ErrNoRows.
func GetFileRequest(ctx context.Context, q Querier, id int64) (FileRequest, error) {
	return scanFileRequest(q.QueryRowContext(ctx,
		`SELECT `+fileRequestColumns+` FROM file_requests WHERE id = ?`, id))
}

// GetFileRequestByToken returns the link with the token, or sql.ErrNoRows.
func GetFileRequestByToken(ctx context.Context, q Querier, token string) (FileRequest, error) {
	return scanFileRequest(q.QueryRowContext(ctx,
		`SELECT `+fileRequestColumns+` FROM file_requests WHERE request_token = ?`, token))
}

// DeleteFileRequest removes the link with id together with its members and
// keys. Files and uploads that still point to the link make it fail.
func DeleteFileRequest(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM file_requests WHERE id = ?`, id)
	return err
}
