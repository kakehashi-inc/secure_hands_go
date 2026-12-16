package models

import "context"

// FileRequestMember is one row of file_request_members: a user who is a
// member of a link.
type FileRequestMember struct {
	FileRequestID int64
	UserID        int64
	AddedByUserID *int64 // nil when added by the CLI in local mode
	AddedAt       int64
}

// InsertFileRequestMember adds m. The owner of the link and deleted users are
// refused.
func InsertFileRequestMember(ctx context.Context, q Querier, m FileRequestMember) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO file_request_members (file_request_id, user_id, added_by_user_id, added_at)
		 VALUES (?, ?, ?, ?)`, m.FileRequestID, m.UserID, m.AddedByUserID, m.AddedAt)
	return err
}

// ListFileRequestMembers returns the user members of the link ordered by
// user id.
func ListFileRequestMembers(ctx context.Context, q Querier, fileRequestID int64) ([]FileRequestMember, error) {
	return queryRows(ctx, q, func(r rowScanner) (FileRequestMember, error) {
		var m FileRequestMember
		err := r.Scan(&m.FileRequestID, &m.UserID, &m.AddedByUserID, &m.AddedAt)
		return m, err
	}, `SELECT file_request_id, user_id, added_by_user_id, added_at FROM file_request_members
	    WHERE file_request_id = ? ORDER BY user_id`, fileRequestID)
}

// DeleteFileRequestMember removes the user from the members of the link
// and reports whether the user was one.
func DeleteFileRequestMember(ctx context.Context, q Querier, fileRequestID, userID int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`DELETE FROM file_request_members WHERE file_request_id = ? AND user_id = ?`, fileRequestID, userID)
	return n > 0, err
}

// DeleteOwnedFileRequestsMember removes the user from the members of the
// links of the owner that are not deleted and returns the ids of the links
// that the user was a member of.
func DeleteOwnedFileRequestsMember(ctx context.Context, q Querier, owner ItemOwner, userID int64) ([]int64, error) {
	col, id := owner.column()
	return queryIDs(ctx, q,
		`DELETE FROM file_request_members WHERE user_id = ?
		    AND file_request_id IN (SELECT id FROM file_requests WHERE `+col+` = ? AND deleted_at IS NULL)
		 RETURNING file_request_id`, userID, id)
}
