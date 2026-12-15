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
