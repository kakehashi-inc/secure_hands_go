package models

import "context"

// FileRequestKeyShare is one row of file_request_key_shares: the private key
// of a link key wrapped for one recipient, either a user (UserID) or a group
// (GroupID, wrapped with the group key generation GroupKeyID).
type FileRequestKeyShare struct {
	ID                int64
	FileRequestKeyID  int64
	UserID            *int64
	GroupID           *int64
	GroupKeyID        *int64
	WrappedByUserID   int64
	WrappedPrivateKey []byte // 126 bytes
	CreatedAt         int64
}

// InsertFileRequestKeyShare adds s and sets s.ID. Deleted recipients and a
// group key generation of another group are refused.
func InsertFileRequestKeyShare(ctx context.Context, q Querier, s *FileRequestKeyShare) error {
	id, err := insertRow(ctx, q,
		`INSERT INTO file_request_key_shares (file_request_key_id, user_id, group_id, group_key_id,
		     wrapped_by_user_id, wrapped_private_key, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		s.FileRequestKeyID, s.UserID, s.GroupID, s.GroupKeyID, s.WrappedByUserID, s.WrappedPrivateKey, s.CreatedAt)
	if err != nil {
		return err
	}
	s.ID = id
	return nil
}

// ListFileRequestKeyShares returns the shares of the key ordered by id.
func ListFileRequestKeyShares(ctx context.Context, q Querier, fileRequestKeyID int64) ([]FileRequestKeyShare, error) {
	return queryRows(ctx, q, func(r rowScanner) (FileRequestKeyShare, error) {
		var s FileRequestKeyShare
		err := r.Scan(&s.ID, &s.FileRequestKeyID, &s.UserID, &s.GroupID, &s.GroupKeyID,
			&s.WrappedByUserID, &s.WrappedPrivateKey, &s.CreatedAt)
		return s, err
	}, `SELECT id, file_request_key_id, user_id, group_id, group_key_id, wrapped_by_user_id,
	           wrapped_private_key, created_at
	      FROM file_request_key_shares WHERE file_request_key_id = ? ORDER BY id`, fileRequestKeyID)
}

// DeleteFileRequestKeyShare removes the share with id.
func DeleteFileRequestKeyShare(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM file_request_key_shares WHERE id = ?`, id)
	return err
}
