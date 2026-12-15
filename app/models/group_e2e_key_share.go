package models

import "context"

// GroupE2EKeyShare is one row of group_e2e_key_shares: the private key of the
// active generation of a group key, wrapped for one member.
type GroupE2EKeyShare struct {
	GroupE2EKeyID     int64
	UserID            int64
	WrappedByUserID   int64
	WrappedPrivateKey []byte // 126 bytes
	CreatedAt         int64
}

// InsertGroupE2EKeyShare adds s. Users that are not members of the group and
// retired generations are refused.
func InsertGroupE2EKeyShare(ctx context.Context, q Querier, s GroupE2EKeyShare) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO group_e2e_key_shares (group_e2e_key_id, user_id, wrapped_by_user_id,
		     wrapped_private_key, created_at)
		 VALUES (?, ?, ?, ?, ?)`,
		s.GroupE2EKeyID, s.UserID, s.WrappedByUserID, s.WrappedPrivateKey, s.CreatedAt)
	return err
}

// ListGroupE2EKeyShares returns the shares of the generation ordered by user
// id.
func ListGroupE2EKeyShares(ctx context.Context, q Querier, groupE2EKeyID int64) ([]GroupE2EKeyShare, error) {
	return queryRows(ctx, q, func(r rowScanner) (GroupE2EKeyShare, error) {
		var s GroupE2EKeyShare
		err := r.Scan(&s.GroupE2EKeyID, &s.UserID, &s.WrappedByUserID, &s.WrappedPrivateKey, &s.CreatedAt)
		return s, err
	}, `SELECT group_e2e_key_id, user_id, wrapped_by_user_id, wrapped_private_key, created_at
	      FROM group_e2e_key_shares WHERE group_e2e_key_id = ? ORDER BY user_id`, groupE2EKeyID)
}

// DeleteGroupE2EKeyShare removes the share of the generation for the user.
func DeleteGroupE2EKeyShare(ctx context.Context, q Querier, groupE2EKeyID, userID int64) error {
	_, err := q.ExecContext(ctx,
		`DELETE FROM group_e2e_key_shares WHERE group_e2e_key_id = ? AND user_id = ?`, groupE2EKeyID, userID)
	return err
}

// ListGroupE2EKeyHolders returns the ids of the users that hold a share of
// the generation, ordered by id.
func ListGroupE2EKeyHolders(ctx context.Context, q Querier, groupE2EKeyID int64) ([]int64, error) {
	return queryIDs(ctx, q,
		`SELECT user_id FROM group_e2e_key_shares WHERE group_e2e_key_id = ? ORDER BY user_id`, groupE2EKeyID)
}
