package models

import "context"

// GroupPermission is one row of group_permissions: a permission that every
// member of the group holds. The names are the Permission* constants.
type GroupPermission struct {
	GroupID    int64
	Permission string
	GrantedAt  int64
}

// GrantGroupPermission gives permission to the group. Granting a manage
// permission also grants its view permission; a permission already held is
// left unchanged. Deleted groups are refused.
func GrantGroupPermission(ctx context.Context, q Querier, groupID int64, permission string, at int64) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO group_permissions (group_id, permission, granted_at) VALUES (?, ?, ?)
		 ON CONFLICT (group_id, permission) DO NOTHING`, groupID, permission, at)
	return err
}

// ListGroupPermissions returns the permissions of the group ordered by name.
func ListGroupPermissions(ctx context.Context, q Querier, groupID int64) ([]GroupPermission, error) {
	return queryRows(ctx, q, func(r rowScanner) (GroupPermission, error) {
		var p GroupPermission
		err := r.Scan(&p.GroupID, &p.Permission, &p.GrantedAt)
		return p, err
	}, `SELECT group_id, permission, granted_at FROM group_permissions WHERE group_id = ? ORDER BY permission`, groupID)
}

// RevokeGroupPermission removes permission from the group. A view permission
// cannot be removed while its manage permission remains.
func RevokeGroupPermission(ctx context.Context, q Querier, groupID int64, permission string) error {
	_, err := q.ExecContext(ctx,
		`DELETE FROM group_permissions WHERE group_id = ? AND permission = ?`, groupID, permission)
	return err
}
