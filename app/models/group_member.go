package models

import "context"

// GroupMember is one row of group_members: a user belonging to a group.
type GroupMember struct {
	GroupID       int64
	UserID        int64
	AddedByUserID *int64 // nil when added by the CLI in local mode
	AddedAt       int64
}

func scanGroupMember(r rowScanner) (GroupMember, error) {
	var m GroupMember
	err := r.Scan(&m.GroupID, &m.UserID, &m.AddedByUserID, &m.AddedAt)
	return m, err
}

// InsertGroupMember adds m. Deleted groups and deleted users are refused.
func InsertGroupMember(ctx context.Context, q Querier, m GroupMember) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO group_members (group_id, user_id, added_by_user_id, added_at) VALUES (?, ?, ?, ?)`,
		m.GroupID, m.UserID, m.AddedByUserID, m.AddedAt)
	return err
}

// ListGroupMembers returns the members of the group ordered by user id.
func ListGroupMembers(ctx context.Context, q Querier, groupID int64) ([]GroupMember, error) {
	return queryRows(ctx, q, scanGroupMember,
		`SELECT group_id, user_id, added_by_user_id, added_at FROM group_members
		 WHERE group_id = ? ORDER BY user_id`, groupID)
}

// ListUserGroupMemberships returns the memberships of the user ordered by
// group id.
func ListUserGroupMemberships(ctx context.Context, q Querier, userID int64) ([]GroupMember, error) {
	return queryRows(ctx, q, scanGroupMember,
		`SELECT group_id, user_id, added_by_user_id, added_at FROM group_members
		 WHERE user_id = ? ORDER BY group_id`, userID)
}

// DeleteGroupMember removes the user from the group, together with the
// user's shares of the group keys.
func DeleteGroupMember(ctx context.Context, q Querier, groupID, userID int64) error {
	_, err := q.ExecContext(ctx,
		`DELETE FROM group_members WHERE group_id = ? AND user_id = ?`, groupID, userID)
	return err
}

// ListUserGroupIDs returns the ids of the groups the user belongs to,
// ordered by id.
func ListUserGroupIDs(ctx context.Context, q Querier, userID int64) ([]int64, error) {
	return queryIDs(ctx, q, `SELECT group_id FROM group_members WHERE user_id = ? ORDER BY group_id`, userID)
}

// GetGroupMember returns the membership of the user in the group, or
// sql.ErrNoRows.
func GetGroupMember(ctx context.Context, q Querier, groupID, userID int64) (GroupMember, error) {
	return scanGroupMember(q.QueryRowContext(ctx,
		`SELECT group_id, user_id, added_by_user_id, added_at FROM group_members
		 WHERE group_id = ? AND user_id = ?`, groupID, userID))
}

// ListGroupMembersAfter returns at most limit members of the group whose
// user id is greater than afterUserID, ordered by user id.
func ListGroupMembersAfter(ctx context.Context, q Querier, groupID, afterUserID int64, limit int) ([]GroupMember, error) {
	return queryRows(ctx, q, scanGroupMember,
		`SELECT group_id, user_id, added_by_user_id, added_at FROM group_members
		 WHERE group_id = ? AND user_id > ? ORDER BY user_id LIMIT ?`, groupID, afterUserID, limit)
}

// ListGroupsMembers returns the members of each of the groups groupIDs,
// ordered by user id.
func ListGroupsMembers(ctx context.Context, q Querier, groupIDs []int64) (map[int64][]GroupMember, error) {
	out := map[int64][]GroupMember{}
	if len(groupIDs) == 0 {
		return out, nil
	}
	members, err := queryRows(ctx, q, scanGroupMember,
		`SELECT group_id, user_id, added_by_user_id, added_at FROM group_members
		 WHERE group_id IN (SELECT value FROM json_each(?)) ORDER BY group_id, user_id`, int64sJSON(groupIDs))
	if err != nil {
		return nil, err
	}
	for _, m := range members {
		out[m.GroupID] = append(out[m.GroupID], m)
	}
	return out, nil
}

// CountGroupsMembers returns, for each of the groups groupIDs that has any,
// the number of its members.
func CountGroupsMembers(ctx context.Context, q Querier, groupIDs []int64) (map[int64]int64, error) {
	if len(groupIDs) == 0 {
		return map[int64]int64{}, nil
	}
	return queryCounts(ctx, q,
		`SELECT group_id, count(*) FROM group_members
		  WHERE group_id IN (SELECT value FROM json_each(?)) GROUP BY group_id`, int64sJSON(groupIDs))
}
