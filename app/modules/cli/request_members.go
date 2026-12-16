package cli

import (
	"context"
	"strconv"

	"secure_hands/app/modules"
	"secure_hands/app/modules/services"
)

// RequestMembersCmd adds and removes the members of a link, or lists them.
type RequestMembersCmd struct {
	ID          string   `arg:"" placeholder:"ID" help:"ID of the link"`
	Add         []string `placeholder:"USER" help:"Users to add (email address or ID), repeated or comma-separated"`
	Remove      []string `placeholder:"USER" help:"Users to remove (email address or ID), repeated or comma-separated"`
	AddGroup    []string `name:"add-group" placeholder:"GROUP" help:"Groups to add (name or ID), repeated; their members become members of the link"`
	RemoveGroup []string `name:"remove-group" placeholder:"GROUP" help:"Groups to remove (name or ID), repeated"`
}

// requestMemberChange is the JSON result of the changes of the members of
// a link.
type requestMemberChange struct {
	Added         []services.MemberUser `json:"added"`
	Removed       []int64               `json:"removed"`
	AddedGroups   []int64               `json:"added_groups"`
	RemovedGroups []int64               `json:"removed_groups"`
}

// Run lists the members, or adds --add and --add-group and then removes
// --remove and --remove-group. --add sends the email address or the id as
// given; the others name the user or the group in the path, so they are
// resolved to ids first.
func (c *RequestMembersCmd) Run(env *Env) error {
	ctx := context.Background()
	id, err := requestID(c.ID)
	if err != nil {
		return err
	}
	add, remove := splitList(c.Add), splitList(c.Remove)
	inputs := make([]services.FileRequestMemberAdd, 0, len(add))
	for _, u := range add {
		email, uid, err := parseUserArg(u)
		if err != nil {
			return err
		}
		if uid != 0 {
			inputs = append(inputs, services.FileRequestMemberAdd{UserID: services.Value(uid)})
		} else {
			inputs = append(inputs, services.FileRequestMemberAdd{Email: services.Value(email)})
		}
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	if len(add) == 0 && len(remove) == 0 && len(c.AddGroup) == 0 && len(c.RemoveGroup) == 0 {
		return c.list(ctx, env, b, id)
	}
	resolve := func(args []string, of func(context.Context, string) (int64, error)) ([]int64, error) {
		ids := make([]int64, 0, len(args))
		for _, a := range args {
			v, err := of(ctx, a)
			if err != nil {
				return nil, err
			}
			ids = append(ids, v)
		}
		return ids, nil
	}
	removeIDs, err := resolve(remove, b.UserID)
	if err != nil {
		return err
	}
	addGroups, err := resolve(c.AddGroup, b.GroupID)
	if err != nil {
		return err
	}
	removeGroups, err := resolve(c.RemoveGroup, b.GroupID)
	if err != nil {
		return err
	}
	res := requestMemberChange{Added: []services.MemberUser{}, Removed: []int64{}, AddedGroups: []int64{}, RemovedGroups: []int64{}}
	for _, in := range inputs {
		m, err := b.AddFileRequestMember(ctx, id, in)
		if err != nil {
			return err
		}
		res.Added = append(res.Added, m)
		env.Text("Added user %d.", m.ID)
		env.Quiet(idText(m.ID))
	}
	for _, gid := range addGroups {
		if err := b.PutFileRequestMemberGroup(ctx, id, gid); err != nil {
			return err
		}
		res.AddedGroups = append(res.AddedGroups, gid)
		env.Text("Added group %d.", gid)
		env.Quiet(idText(gid))
	}
	for _, uid := range removeIDs {
		if err := b.RemoveFileRequestMember(ctx, id, uid); err != nil {
			return err
		}
		res.Removed = append(res.Removed, uid)
		env.Text("Removed user %d.", uid)
		env.Quiet(idText(uid))
	}
	for _, gid := range removeGroups {
		if err := b.RemoveFileRequestMemberGroup(ctx, id, gid); err != nil {
			return err
		}
		res.RemovedGroups = append(res.RemovedGroups, gid)
		env.Text("Removed group %d.", gid)
		env.Quiet(idText(gid))
	}
	return env.JSON(res)
}

// list prints the members of the link: TYPE (user or group), ID, NAME,
// EMAIL (given to administrators only) and MEMBERS (of a group); -q
// prints user:ID and group:ID.
func (c *RequestMembersCmd) list(ctx context.Context, env *Env, b Backend, id int64) error {
	m, err := b.ListFileRequestMembers(ctx, id)
	if err != nil {
		return err
	}
	switch env.Mode {
	case modules.OutputJSON:
		return env.JSON(m)
	case modules.OutputQuiet:
		for _, u := range m.Users {
			env.Quiet("user:" + idText(u.ID))
		}
		for _, g := range m.Groups {
			env.Quiet("group:" + idText(g.ID))
		}
		return nil
	}
	rows := [][]string{{"TYPE", "ID", "NAME", "EMAIL", "MEMBERS"}}
	deleted := func(name string, gone bool) string {
		if gone {
			return "(deleted) " + name
		}
		return name
	}
	for _, u := range m.Users {
		rows = append(rows, []string{"user", idText(u.ID), deleted(u.DisplayName, u.Deleted), valueOrDash(u.Email), "-"})
	}
	for _, g := range m.Groups {
		rows = append(rows, []string{"group", idText(g.ID), deleted(g.Name, g.Deleted), "-", strconv.FormatInt(g.MemberCount, 10)})
	}
	env.Table(rows)
	return nil
}
