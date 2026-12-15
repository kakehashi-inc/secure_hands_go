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
// link.
func DeleteFileRequestMemberGroup(ctx context.Context, q Querier, fileRequestID, groupID int64) error {
	_, err := q.ExecContext(ctx,
		`DELETE FROM file_request_member_groups WHERE file_request_id = ? AND group_id = ?`, fileRequestID, groupID)
	return err
}
