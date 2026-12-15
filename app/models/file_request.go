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

// OwnsFileRequest reports whether the user, or a group the user belongs to,
// owns a link that is not deleted.
func OwnsFileRequest(ctx context.Context, q Querier, userID int64) (bool, error) {
	var ok bool
	err := q.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM file_requests
		                 WHERE deleted_at IS NULL
		                   AND (owner_user_id = ?1
		                        OR owner_group_id IN (SELECT group_id FROM group_members WHERE user_id = ?1)))`,
		userID).Scan(&ok)
	return ok, err
}

// HasRequestAccess reports whether the user has a link to work with: a link
// that is not deleted owned by the user or a group of the user, or of which
// the user is a member directly or through a group, or a received file
// without a link that is not deleted, owned by the user or a group of the
// user.
func HasRequestAccess(ctx context.Context, q Querier, userID int64) (bool, error) {
	var ok bool
	err := q.QueryRowContext(ctx,
		`WITH my_groups AS (SELECT group_id FROM group_members WHERE user_id = ?1)
		 SELECT EXISTS (SELECT 1 FROM file_requests
		                 WHERE deleted_at IS NULL
		                   AND (owner_user_id = ?1 OR owner_group_id IN (SELECT group_id FROM my_groups)))
		     OR EXISTS (SELECT 1 FROM file_request_members m JOIN file_requests r ON r.id = m.file_request_id
		                 WHERE m.user_id = ?1 AND r.deleted_at IS NULL)
		     OR EXISTS (SELECT 1 FROM file_request_member_groups mg JOIN file_requests r ON r.id = mg.file_request_id
		                 WHERE mg.group_id IN (SELECT group_id FROM my_groups) AND r.deleted_at IS NULL)
		     OR EXISTS (SELECT 1 FROM files
		                 WHERE received = 1 AND file_request_id IS NULL AND deleted_at IS NULL
		                   AND (owner_user_id = ?1 OR owner_group_id IN (SELECT group_id FROM my_groups)))`,
		userID).Scan(&ok)
	return ok, err
}

// CountGroupsFileRequests returns, for each of the groups groupIDs that owns
// any, the number of links the group owns that are not deleted.
func CountGroupsFileRequests(ctx context.Context, q Querier, groupIDs []int64) (map[int64]int64, error) {
	if len(groupIDs) == 0 {
		return map[int64]int64{}, nil
	}
	return queryCounts(ctx, q,
		`SELECT owner_group_id, count(*) FROM file_requests
		  WHERE owner_group_id IN (SELECT value FROM json_each(?)) AND deleted_at IS NULL
		  GROUP BY owner_group_id`, int64sJSON(groupIDs))
}

// SuggestRekeyOfGroupRecipientLinks sets e2e_rekey_suggested_at to at on
// every link whose key, in any generation, is wrapped for the group, and
// returns how many links it changed.
func SuggestRekeyOfGroupRecipientLinks(ctx context.Context, q Querier, groupID, at int64) (int64, error) {
	return execAffected(ctx, q,
		`UPDATE file_requests SET e2e_rekey_suggested_at = ?
		  WHERE id IN (SELECT k.file_request_id FROM file_request_key_shares s
		                 JOIN file_request_keys k ON k.id = s.file_request_key_id
		                WHERE s.group_id = ? AND k.file_request_id IS NOT NULL)`, at, groupID)
}

// CountDeletedGroupFileRequests returns the number of the links that are not
// deleted and whose owner is a deleted group.
func CountDeletedGroupFileRequests(ctx context.Context, q Querier) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM file_requests r JOIN groups g ON g.id = r.owner_group_id
		  WHERE r.deleted_at IS NULL AND g.deleted_at IS NOT NULL`).Scan(&n)
	return n, err
}
