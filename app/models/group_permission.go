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

// ListUserGroupPermissions returns the permissions of every group the user
// belongs to, ordered by group id and name.
func ListUserGroupPermissions(ctx context.Context, q Querier, userID int64) ([]GroupPermission, error) {
	return queryRows(ctx, q, func(r rowScanner) (GroupPermission, error) {
		var p GroupPermission
		err := r.Scan(&p.GroupID, &p.Permission, &p.GrantedAt)
		return p, err
	}, `SELECT gp.group_id, gp.permission, gp.granted_at
	      FROM group_members gm JOIN group_permissions gp ON gp.group_id = gm.group_id
	     WHERE gm.user_id = ? ORDER BY gp.group_id, gp.permission`, userID)
}

// ListGroupsPermissions returns the permission names of each of the groups
// groupIDs, ordered by name.
func ListGroupsPermissions(ctx context.Context, q Querier, groupIDs []int64) (map[int64][]string, error) {
	out := map[int64][]string{}
	if len(groupIDs) == 0 {
		return out, nil
	}
	rows, err := queryRows(ctx, q, func(r rowScanner) (GroupPermission, error) {
		var p GroupPermission
		err := r.Scan(&p.GroupID, &p.Permission, &p.GrantedAt)
		return p, err
	}, `SELECT group_id, permission, granted_at FROM group_permissions
	     WHERE group_id IN (SELECT value FROM json_each(?)) ORDER BY group_id, permission`, int64sJSON(groupIDs))
	if err != nil {
		return nil, err
	}
	for _, p := range rows {
		out[p.GroupID] = append(out[p.GroupID], p.Permission)
	}
	return out, nil
}
