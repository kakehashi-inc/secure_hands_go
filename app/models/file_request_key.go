package models

import "context"

// FileRequestKey is one row of file_request_keys: an ECDH key pair of a link
// for end-to-end encrypted uploads. A link has at most one active key. A key
// detached from its link (FileRequestID nil) is always retired.
type FileRequestKey struct {
	ID              int64
	FileRequestID   *int64
	PublicKey       []byte // 65 bytes, uncompressed P-256 point
	CreatedByUserID int64
	CreatedAt       int64
	RetiredAt       *int64
}

func scanFileRequestKey(r rowScanner) (FileRequestKey, error) {
	var k FileRequestKey
	err := r.Scan(&k.ID, &k.FileRequestID, &k.PublicKey, &k.CreatedByUserID, &k.CreatedAt, &k.RetiredAt)
	return k, err
}

// InsertFileRequestKey adds k and sets k.ID.
func InsertFileRequestKey(ctx context.Context, q Querier, k *FileRequestKey) error {
	id, err := insertRow(ctx, q,
		`INSERT INTO file_request_keys (file_request_id, public_key, created_by_user_id, created_at, retired_at)
		 VALUES (?, ?, ?, ?, ?)`, k.FileRequestID, k.PublicKey, k.CreatedByUserID, k.CreatedAt, k.RetiredAt)
	if err != nil {
		return err
	}
	k.ID = id
	return nil
}

// GetFileRequestKey returns the key with id, or sql.ErrNoRows.
func GetFileRequestKey(ctx context.Context, q Querier, id int64) (FileRequestKey, error) {
	return scanFileRequestKey(q.QueryRowContext(ctx,
		`SELECT id, file_request_id, public_key, created_by_user_id, created_at, retired_at
		   FROM file_request_keys WHERE id = ?`, id))
}

// GetActiveFileRequestKey returns the active key of the link, or
// sql.ErrNoRows.
func GetActiveFileRequestKey(ctx context.Context, q Querier, fileRequestID int64) (FileRequestKey, error) {
	return scanFileRequestKey(q.QueryRowContext(ctx,
		`SELECT id, file_request_id, public_key, created_by_user_id, created_at, retired_at
		   FROM file_request_keys WHERE file_request_id = ? AND retired_at IS NULL`, fileRequestID))
}

// DeleteFileRequestKey removes the key with id and its shares. A key that
// files or uploads still point to cannot be removed.
func DeleteFileRequestKey(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM file_request_keys WHERE id = ?`, id)
	return err
}

// ListFileRequestKeys returns the keys of the link, the newest first.
func ListFileRequestKeys(ctx context.Context, q Querier, fileRequestID int64) ([]FileRequestKey, error) {
	return queryRows(ctx, q, scanFileRequestKey,
		`SELECT id, file_request_id, public_key, created_by_user_id, created_at, retired_at
		   FROM file_request_keys WHERE file_request_id = ? ORDER BY id DESC`, fileRequestID)
}

// RetireFileRequestKey marks the active key of the link as retired at at.
func RetireFileRequestKey(ctx context.Context, q Querier, fileRequestID, at int64) error {
	_, err := q.ExecContext(ctx,
		`UPDATE file_request_keys SET retired_at = ? WHERE file_request_id = ? AND retired_at IS NULL`,
		at, fileRequestID)
	return err
}

// DetachRequestKeys gives the received files of the links ids that are not
// deleted, before they leave their links for the user toUserID, keys of
// their own: for each key of the links that such files point to, a retired
// copy without a link (detached at at) that keeps only the shares of the
// user and of the groups of the user, and points those files to it.
func DetachRequestKeys(ctx context.Context, q Querier, ids []int64, toUserID, at int64) error {
	if len(ids) == 0 {
		return nil
	}
	keys, err := queryIDs(ctx, q,
		`SELECT DISTINCT e2e_request_key_id FROM files
		  WHERE file_request_id IN (SELECT value FROM json_each(?)) AND deleted_at IS NULL
		    AND e2e_request_key_id IS NOT NULL ORDER BY 1`, int64sJSON(ids))
	if err != nil {
		return err
	}
	for _, key := range keys {
		detached, err := insertRow(ctx, q,
			`INSERT INTO file_request_keys (file_request_id, public_key, created_by_user_id, created_at, retired_at)
			 SELECT NULL, public_key, created_by_user_id, created_at, ? FROM file_request_keys WHERE id = ?`, at, key)
		if err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx,
			`INSERT INTO file_request_key_shares (file_request_key_id, user_id, group_id, group_key_id,
			     wrapped_by_user_id, wrapped_private_key, created_at)
			 SELECT ?1, user_id, group_id, group_key_id, wrapped_by_user_id, wrapped_private_key, created_at
			   FROM file_request_key_shares
			  WHERE file_request_key_id = ?2
			    AND (user_id = ?3 OR group_id IN (SELECT group_id FROM group_members WHERE user_id = ?3))`,
			detached, key, toUserID); err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx,
			`UPDATE files SET e2e_request_key_id = ?
			  WHERE file_request_id IN (SELECT value FROM json_each(?)) AND deleted_at IS NULL
			    AND e2e_request_key_id = ?`, detached, int64sJSON(ids), key); err != nil {
			return err
		}
	}
	return nil
}

// DeleteUnusedDetachedFileRequestKey removes the key with id and its shares
// when it has no link and no file and no upload session points to it.
func DeleteUnusedDetachedFileRequestKey(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx,
		`DELETE FROM file_request_keys
		  WHERE id = ?1 AND file_request_id IS NULL
		    AND NOT EXISTS (SELECT 1 FROM files WHERE e2e_request_key_id = ?1)
		    AND NOT EXISTS (SELECT 1 FROM upload_sessions WHERE e2e_request_key_id = ?1)`, id)
	return err
}

// ListActiveFileRequestKeys returns the active keys of the links ids.
func ListActiveFileRequestKeys(ctx context.Context, q Querier, ids []int64) ([]FileRequestKey, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return queryRows(ctx, q, scanFileRequestKey,
		`SELECT id, file_request_id, public_key, created_by_user_id, created_at, retired_at
		   FROM file_request_keys
		  WHERE file_request_id IN (SELECT value FROM json_each(?)) AND retired_at IS NULL`, int64sJSON(ids))
}

// ListOpenableFileRequestKeys returns, ordered by id, at most limit keys
// with an id above afterID of links that are not deleted that the user can
// open (a share for the user, or for a group whose active generation the
// user holds): the active keys and the retired ones that files point to.
func ListOpenableFileRequestKeys(ctx context.Context, q Querier, userID, afterID int64, limit int) ([]FileRequestKey, error) {
	return queryRows(ctx, q, scanFileRequestKey,
		`SELECT k.id, k.file_request_id, k.public_key, k.created_by_user_id, k.created_at, k.retired_at
		   FROM file_request_keys k JOIN file_requests r ON r.id = k.file_request_id
		  WHERE r.deleted_at IS NULL AND k.id > ?2
		    AND (k.retired_at IS NULL OR EXISTS (SELECT 1 FROM files f WHERE f.e2e_request_key_id = k.id))
		    AND EXISTS (SELECT 1 FROM file_request_key_shares s
		                 WHERE s.file_request_key_id = k.id
		                   AND (s.user_id = ?1
		                        OR s.group_id IN (SELECT gk.group_id FROM group_e2e_keys gk
		                                            JOIN group_e2e_key_shares gs ON gs.group_e2e_key_id = gk.id
		                                           WHERE gk.retired_at IS NULL AND gs.user_id = ?1)))
		  ORDER BY k.id LIMIT ?3`, userID, afterID, limit)
}
