package models

import "context"

// FileRequestMemberGroup is one row of file_request_member_groups: a group
// whose members are members of a link.
type FileRequestMemberGroup struct {
	FileRequestID int64
	GroupID       int64
	AddedByUserID *int64 // nil when added by the CLI in local mode
	AddedAt       int64
}

// InsertFileRequestMemberGroup adds m. The group that owns the link and
// deleted groups are refused.
func InsertFileRequestMemberGroup(ctx context.Context, q Querier, m FileRequestMemberGroup) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO file_request_member_groups (file_request_id, group_id, added_by_user_id, added_at)
		 VALUES (?, ?, ?, ?)`, m.FileRequestID, m.GroupID, m.AddedByUserID, m.AddedAt)
	return err
}

// ListFileRequestMemberGroups returns the group members of the link ordered
// by group id.
func ListFileRequestMemberGroups(ctx context.Context, q Querier, fileRequestID int64) ([]FileRequestMemberGroup, error) {
	return queryRows(ctx, q, func(r rowScanner) (FileRequestMemberGroup, error) {
		var m FileRequestMemberGroup
		err := r.Scan(&m.FileRequestID, &m.GroupID, &m.AddedByUserID, &m.AddedAt)
		return m, err
	}, `SELECT file_request_id, group_id, added_by_user_id, added_at FROM file_request_member_groups
	    WHERE file_request_id = ? ORDER BY group_id`, fileRequestID)
}

// DeleteFileRequestMemberGroup removes the group from the members of the
// link and reports whether the group was one.
func DeleteFileRequestMemberGroup(ctx context.Context, q Querier, fileRequestID, groupID int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`DELETE FROM file_request_member_groups WHERE file_request_id = ? AND group_id = ?`, fileRequestID, groupID)
	return n > 0, err
}

// DeleteOwnedFileRequestsMemberGroup removes the group from the members of
// the links of the owner that are not deleted and returns the ids of the
// links that the group was a member of.
func DeleteOwnedFileRequestsMemberGroup(ctx context.Context, q Querier, owner ItemOwner, groupID int64) ([]int64, error) {
	col, id := owner.column()
	return queryIDs(ctx, q,
		`DELETE FROM file_request_member_groups WHERE group_id = ?
		    AND file_request_id IN (SELECT id FROM file_requests WHERE `+col+` = ? AND deleted_at IS NULL)
		 RETURNING file_request_id`, groupID, id)
}
