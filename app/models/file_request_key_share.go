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

// GetUserFileRequestKeyShare returns the share of the key for the user, or
// sql.ErrNoRows.
func GetUserFileRequestKeyShare(ctx context.Context, q Querier, fileRequestKeyID, userID int64) (FileRequestKeyShare, error) {
	var s FileRequestKeyShare
	err := q.QueryRowContext(ctx,
		`SELECT id, file_request_key_id, user_id, group_id, group_key_id, wrapped_by_user_id,
		        wrapped_private_key, created_at
		   FROM file_request_key_shares WHERE file_request_key_id = ? AND user_id = ?`, fileRequestKeyID, userID).
		Scan(&s.ID, &s.FileRequestKeyID, &s.UserID, &s.GroupID, &s.GroupKeyID, &s.WrappedByUserID,
			&s.WrappedPrivateKey, &s.CreatedAt)
	return s, err
}

// DeleteRequestKeySharesOutside removes the shares of the keys of the link
// whose user is not among userIDs or whose group is not among groupIDs,
// and returns how many it removed.
func DeleteRequestKeySharesOutside(ctx context.Context, q Querier, fileRequestID int64, userIDs, groupIDs []int64) (int64, error) {
	return execAffected(ctx, q,
		`DELETE FROM file_request_key_shares
		  WHERE file_request_key_id IN (SELECT id FROM file_request_keys WHERE file_request_id = ?1)
		    AND ((user_id IS NOT NULL AND user_id NOT IN (SELECT value FROM json_each(?2)))
		      OR (group_id IS NOT NULL AND group_id NOT IN (SELECT value FROM json_each(?3))))`,
		fileRequestID, int64sJSON(userIDs), int64sJSON(groupIDs))
}

// DeleteUserFileRequestKeyShares removes every share for the user and
// returns how many it removed.
func DeleteUserFileRequestKeyShares(ctx context.Context, q Querier, userID int64) (int64, error) {
	return execAffected(ctx, q, `DELETE FROM file_request_key_shares WHERE user_id = ?`, userID)
}

// nonRecipientLinksSQL selects the links whose key is wrapped for the user
// ?1 while the user neither owns the link nor is its member.
const nonRecipientLinksSQL = `SELECT k.file_request_id FROM file_request_key_shares s
	  JOIN file_request_keys k ON k.id = s.file_request_key_id
	 WHERE s.user_id = ?1 AND k.file_request_id IS NOT NULL
	   AND k.file_request_id NOT IN (SELECT id FROM file_requests WHERE owner_user_id = ?1)
	   AND k.file_request_id NOT IN (SELECT file_request_id FROM file_request_members WHERE user_id = ?1)`

// DeleteNonRecipientUserShares removes the shares for the user of the keys
// of the links the user neither owns nor is a member of, and returns how
// many it removed.
func DeleteNonRecipientUserShares(ctx context.Context, q Querier, userID int64) (int64, error) {
	return execAffected(ctx, q,
		`DELETE FROM file_request_key_shares
		  WHERE user_id = ?1
		    AND file_request_key_id IN (SELECT id FROM file_request_keys
		                                 WHERE file_request_id IN (`+nonRecipientLinksSQL+`))`, userID)
}
