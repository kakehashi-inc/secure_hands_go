package cli

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"

	"secure_hands/app/modules"
	"secure_hands/app/modules/services"
)

// RequestMembersCmd adds and removes the members of a link, or lists them.
type RequestMembersCmd struct {
	ID          string         `arg:"" placeholder:"ID" help:"ID of the link"`
	Add         []string       `placeholder:"USER" help:"Users to add (email address or ID), repeated or comma-separated"`
	Remove      []string       `placeholder:"USER" help:"Users to remove (email address or ID), repeated or comma-separated"`
	AddGroup    []string       `name:"add-group" placeholder:"GROUP" help:"Groups to add (name or ID), repeated; their members become members of the link"`
	RemoveGroup []string       `name:"remove-group" placeholder:"GROUP" help:"Groups to remove (name or ID), repeated"`
	Unlock      E2EUnlockFlags `embed:""`
}

func (c *RequestMembersCmd) stdinArgs() []*string {
	return c.Unlock.files()
}

// requestMemberChange is the JSON result of the changes of the members of
// a link.
type requestMemberChange struct {
	Added         []services.MemberUser `json:"added"`
	Removed       []int64               `json:"removed"`
	AddedGroups   []int64               `json:"added_groups"`
	RemovedGroups []int64               `json:"removed_groups"`
	// RequestShares is the number of shares of the link key handed to the
	// new members, given for a link with end-to-end encryption.
	RequestShares *int `json:"request_shares,omitzero"`
}

// Run lists the members, or adds --add and --add-group and then removes
// --remove and --remove-group. --add sends the email address or the id as
// given; the others name the user or the group in the path, so they are
// resolved to ids first. In the remote mode, members added to a link with
// end-to-end encryption get its key (handOver).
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
		if c.Unlock.given() {
			return argumentErrorf("--passphrase-file and --recovery-key-file hand the key of the link to the members added")
		}
		return c.list(ctx, env, b, id)
	}
	keys, err := c.linkKeys(ctx, env, b, id, len(add)+len(c.AddGroup) > 0)
	if err != nil {
		return err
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
	if keys != nil {
		shared, err := shareLinkPending(ctx, keys, id)
		if err != nil {
			return err
		}
		res.RequestShares = &shared.RequestShares
		env.Text("Handed over %d link key shares.", shared.RequestShares)
		if shared.Failed > 0 {
			if err := env.JSON(res); err != nil {
				return err
			}
			return modules.NewExitErrorf(modules.ExitExec, "%d keys could not be handed over", shared.Failed)
		}
	}
	return env.JSON(res)
}

// linkKeys returns the unlocked keys that hand the key of the link with id
// to the members added when added is set and the link has end-to-end
// encryption, before anything changes: nil in the local mode (which adds
// members without wrapping), for a link without end-to-end encryption,
// and, with a WARN, when no secret unlocks the end-to-end key.
func (c *RequestMembersCmd) linkKeys(ctx context.Context, env *Env, b Backend, id int64, added bool) (*e2eKeys, error) {
	rb, ok := b.(*RemoteBackend)
	switch {
	case !ok && c.Unlock.given():
		return nil, argumentErrorf("%s", e2eRemoteMessage)
	case !ok || !added:
		return nil, nil
	}
	link, err := rb.GetFileRequest(ctx, id)
	if err != nil || !link.E2E {
		return nil, err
	}
	if !c.Unlock.usable(env) {
		slog.Warn(fmt.Sprintf("the new members wait for the key of link %d: a holder hands it over with \"request share-keys %d\"", id, id))
		return nil, nil
	}
	keys := newE2EKeys(env, rb, &c.Unlock)
	if _, err := keys.unlocked(ctx); err != nil {
		return nil, err
	}
	return keys, nil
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
