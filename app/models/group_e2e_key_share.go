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

// GetGroupE2EKeyShare returns the share of the generation for the user, or
// sql.ErrNoRows.
func GetGroupE2EKeyShare(ctx context.Context, q Querier, groupE2EKeyID, userID int64) (GroupE2EKeyShare, error) {
	var s GroupE2EKeyShare
	err := q.QueryRowContext(ctx,
		`SELECT group_e2e_key_id, user_id, wrapped_by_user_id, wrapped_private_key, created_at
		   FROM group_e2e_key_shares WHERE group_e2e_key_id = ? AND user_id = ?`, groupE2EKeyID, userID).
		Scan(&s.GroupE2EKeyID, &s.UserID, &s.WrappedByUserID, &s.WrappedPrivateKey, &s.CreatedAt)
	return s, err
}

// DeleteGroupE2EKeyShares removes every share of the generation.
func DeleteGroupE2EKeyShares(ctx context.Context, q Querier, groupE2EKeyID int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM group_e2e_key_shares WHERE group_e2e_key_id = ?`, groupE2EKeyID)
	return err
}

// DeleteUserGroupE2EKeyShares removes every share held by the user and
// returns how many it removed.
func DeleteUserGroupE2EKeyShares(ctx context.Context, q Querier, userID int64) (int64, error) {
	return execAffected(ctx, q, `DELETE FROM group_e2e_key_shares WHERE user_id = ?`, userID)
}

// ListUserGroupE2EKeyIDs returns the ids of the active generations of the
// groups among groupIDs that the user holds a share of, ordered by id.
func ListUserGroupE2EKeyIDs(ctx context.Context, q Querier, userID int64, groupIDs []int64) ([]int64, error) {
	if len(groupIDs) == 0 {
		return nil, nil
	}
	return queryIDs(ctx, q,
		`SELECT k.id FROM group_e2e_keys k JOIN group_e2e_key_shares s ON s.group_e2e_key_id = k.id
		  WHERE s.user_id = ? AND k.retired_at IS NULL AND k.group_id IN (SELECT value FROM json_each(?))
		  ORDER BY k.id`, userID, int64sJSON(groupIDs))
}
