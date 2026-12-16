package cli

import (
	"context"

	"secure_hands/app/modules/services"
)

// chooseOwners returns the test of the owners (kind, user and group of a
// file or a link) that exactly one of all, shared, user and group chooses:
// every owner, the shared area, the user (not the groups of the user) or
// the group, with USER and GROUP resolved by b.
func chooseOwners(ctx context.Context, b Backend, all, shared bool, user, group *string) (func(kind string, u *services.UserRef, g *services.GroupRef) bool, error) {
	n := 0
	for _, given := range []bool{all, shared, user != nil, group != nil} {
		if given {
			n++
		}
	}
	if n != 1 {
		return nil, argumentErrorf("give exactly one of --all, --shared, --user and --group")
	}
	switch {
	case all:
		return func(string, *services.UserRef, *services.GroupRef) bool { return true }, nil
	case shared:
		return func(kind string, _ *services.UserRef, _ *services.GroupRef) bool {
			return kind == services.OwnerKindShared
		}, nil
	case user != nil:
		id, err := b.UserID(ctx, *user)
		if err != nil {
			return nil, err
		}
		return func(_ string, u *services.UserRef, _ *services.GroupRef) bool { return u != nil && u.ID == id }, nil
	}
	id, err := b.GroupID(ctx, *group)
	if err != nil {
		return nil, err
	}
	return func(_ string, _ *services.UserRef, g *services.GroupRef) bool { return g != nil && g.ID == id }, nil
}
