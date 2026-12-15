package services

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"secure_hands/app/models"
)

// LoadAccess reads into a.Permissions and a.GroupIDs the effective
// permissions and the groups of the user of a: every permission for an
// administrator and the CLI in local mode, otherwise the union of the
// permissions granted directly and through the groups the user belongs to.
// Nothing is cached; a read request uses what it read at its
// authentication, and a write reads again inside its transaction.
func LoadAccess(ctx context.Context, q models.Querier, a *Actor) error {
	if a.Local {
		a.Permissions, a.GroupIDs = slices.Clone(models.AllPermissions), nil
		return nil
	}
	groups, err := models.ListUserGroupIDs(ctx, q, a.User.ID)
	if err != nil {
		return err
	}
	perms := slices.Clone(models.AllPermissions)
	if a.User.Role != models.RoleAdmin {
		if perms, err = models.ListUserEffectivePermissions(ctx, q, a.User.ID); err != nil {
			return err
		}
		perms = orderPermissions(perms)
	}
	a.Permissions, a.GroupIDs = perms, groups
	return nil
}

// RequireAdmin returns ErrForbidden unless the actor has the rights of an
// administrator.
func RequireAdmin(a *Actor) error {
	if !a.IsAdmin() {
		return ErrForbidden
	}
	return nil
}

// refreshAccess reads the user of a, its role, effective permissions and
// groups again through q, the transaction of a write, so that the write is
// judged by what is committed at that point. A user deleted since the
// authentication is ErrUnauthenticated. The CLI in local mode is left as it
// is.
func refreshAccess(ctx context.Context, q models.Querier, a *Actor) error {
	if a.Local {
		return nil
	}
	user, err := models.GetUser(ctx, q, a.User.ID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && user.DeletedAt != nil) {
		return ErrUnauthenticated
	}
	if err != nil {
		return err
	}
	a.User = user
	return LoadAccess(ctx, q, a)
}

// requireAdminIn returns ErrForbidden unless the actor, read again through
// q inside the transaction of a write (refreshAccess), has the rights of an
// administrator.
func requireAdminIn(ctx context.Context, q models.Querier, a *Actor) error {
	if err := refreshAccess(ctx, q, a); err != nil {
		return err
	}
	return RequireAdmin(a)
}

// CanLookup reports whether the actor may look up users by email address
// and groups by name, and name users by address in API fields: an
// administrator, a user with requests.create, others.view or shared.view, a
// user who belongs to a group, and a user who owns a link directly or
// through a group.
func CanLookup(ctx context.Context, q models.Querier, a *Actor) (bool, error) {
	if a.IsAdmin() || len(a.GroupIDs) > 0 ||
		a.Has(models.PermissionRequestsCreate) || a.Has(models.PermissionOthersView) || a.Has(models.PermissionSharedView) {
		return true, nil
	}
	return models.OwnsFileRequest(ctx, q, a.User.ID)
}

// managedView maps each manage permission to the view permission of the
// same range.
var managedView = map[string]string{
	models.PermissionSharedManage: models.PermissionSharedView,
	models.PermissionOthersManage: models.PermissionOthersView,
}

// NormalizePermissions checks the permission names of the API field field
// and returns them without duplicates, each manage permission with the view
// permission of its range, in the order of models.AllPermissions. An
// unknown name is validation_failed (invalid_format).
func NormalizePermissions(names []string, field string) ([]string, error) {
	set := make([]string, 0, len(names)+len(managedView))
	for _, name := range names {
		if !slices.Contains(models.AllPermissions, name) {
			return nil, Invalid(Field(field, RuleInvalidFormat))
		}
		set = append(set, name)
		if view, ok := managedView[name]; ok {
			set = append(set, view)
		}
	}
	return orderPermissions(set), nil
}

// orderPermissions returns the distinct names of names in the order of
// models.AllPermissions; names outside it are dropped.
func orderPermissions(names []string) []string {
	out := make([]string, 0, len(names))
	for _, p := range models.AllPermissions {
		if slices.Contains(names, p) {
			out = append(out, p)
		}
	}
	return out
}

// permissionChanges returns the permissions of after that are not in before
// (added) and those of before that are not in after (removed), both in the
// order of models.AllPermissions.
func permissionChanges(before, after []string) (added, removed []string) {
	added, removed = []string{}, []string{}
	for _, p := range models.AllPermissions {
		in, out := slices.Contains(before, p), slices.Contains(after, p)
		switch {
		case out && !in:
			added = append(added, p)
		case in && !out:
			removed = append(removed, p)
		}
	}
	return added, removed
}
