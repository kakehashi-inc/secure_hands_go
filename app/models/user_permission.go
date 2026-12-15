package models

import (
	"context"
	"slices"
)

// Permission names of user_permissions and group_permissions. A manage
// permission always comes with the view permission of the same area.
const (
	PermissionSharedView     = "shared.view"
	PermissionSharedManage   = "shared.manage"
	PermissionOthersView     = "others.view"
	PermissionOthersManage   = "others.manage"
	PermissionRequestsCreate = "requests.create"
	PermissionAPIKeysCreate  = "api_keys.create"
	PermissionLogsView       = "logs.view"
)

// AllPermissions lists every permission name.
var AllPermissions = []string{
	PermissionSharedView, PermissionSharedManage, PermissionOthersView, PermissionOthersManage,
	PermissionRequestsCreate, PermissionAPIKeysCreate, PermissionLogsView,
}

// UserPermission is one row of user_permissions: a permission granted to a
// user directly.
type UserPermission struct {
	UserID     int64
	Permission string
	GrantedAt  int64
}

// GrantUserPermission gives permission to the user. Granting a manage
// permission also grants its view permission; a permission already held is
// left unchanged.
func GrantUserPermission(ctx context.Context, q Querier, userID int64, permission string, at int64) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO user_permissions (user_id, permission, granted_at) VALUES (?, ?, ?)
		 ON CONFLICT (user_id, permission) DO NOTHING`, userID, permission, at)
	return err
}

// ListUserPermissions returns the permissions granted to the user directly,
// ordered by name.
func ListUserPermissions(ctx context.Context, q Querier, userID int64) ([]UserPermission, error) {
	return queryRows(ctx, q, func(r rowScanner) (UserPermission, error) {
		var p UserPermission
		err := r.Scan(&p.UserID, &p.Permission, &p.GrantedAt)
		return p, err
	}, `SELECT user_id, permission, granted_at FROM user_permissions WHERE user_id = ? ORDER BY permission`, userID)
}

// RevokeUserPermission removes permission from the user. A view permission
// cannot be removed while its manage permission remains.
func RevokeUserPermission(ctx context.Context, q Querier, userID int64, permission string) error {
	_, err := q.ExecContext(ctx,
		`DELETE FROM user_permissions WHERE user_id = ? AND permission = ?`, userID, permission)
	return err
}

// DeleteUserPermissions removes every permission granted to the user
// directly, the manage permissions first, and returns the names it removed
// ordered by name.
func DeleteUserPermissions(ctx context.Context, q Querier, userID int64) ([]string, error) {
	manage, err := queryRows(ctx, q, scanString,
		`DELETE FROM user_permissions WHERE user_id = ? AND permission LIKE '%.manage' RETURNING permission`, userID)
	if err != nil {
		return nil, err
	}
	rest, err := queryRows(ctx, q, scanString,
		`DELETE FROM user_permissions WHERE user_id = ? RETURNING permission`, userID)
	if err != nil {
		return nil, err
	}
	names := append(manage, rest...)
	slices.Sort(names)
	return names, nil
}

// ListUserEffectivePermissions returns the permissions of the user granted
// directly or through any group the user belongs to, ordered by name. The
// role is not considered.
func ListUserEffectivePermissions(ctx context.Context, q Querier, userID int64) ([]string, error) {
	return queryRows(ctx, q, scanString,
		`SELECT permission FROM user_permissions WHERE user_id = ?1
		 UNION
		 SELECT gp.permission FROM group_members gm JOIN group_permissions gp ON gp.group_id = gm.group_id
		  WHERE gm.user_id = ?1
		 ORDER BY 1`, userID)
}
