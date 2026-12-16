package cli

import (
	"context"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/services"
)

// GroupCmd groups the commands that manage the groups (administrators only;
// lookup for anyone who may look up groups).
type GroupCmd struct {
	List    GroupListCmd    `cmd:"" help:"List the groups"`
	Show    GroupShowCmd    `cmd:"" help:"Show a group with the state of its end-to-end encryption key"`
	Lookup  GroupLookupCmd  `cmd:"" help:"Find an active group by name"`
	Create  GroupCreateCmd  `cmd:"" help:"Create a group"`
	Update  GroupUpdateCmd  `cmd:"" help:"Change the name or the description of a group"`
	Perm    GroupPermCmd    `cmd:"" help:"Grant or revoke permissions of a group, or show them"`
	Members GroupMembersCmd `cmd:"" help:"Add or remove members of a group, or list them"`
	Delete  GroupDeleteCmd  `cmd:"" help:"Delete a group"`
}

// groupStatus renders the state of a group: active or deleted.
func groupStatus(g services.Group) string {
	if g.DeletedAt != nil {
		return "deleted"
	}
	return "active"
}

// GroupListCmd lists the groups.
type GroupListCmd struct {
	Deleted bool      `help:"List the deleted groups only"`
	Q       string    `name:"q" placeholder:"TEXT" help:"Only groups whose name contains TEXT"`
	Page    PageFlags `embed:""`
}

// Run prints the groups.
func (c *GroupListCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	p, err := fetchPages(c.Page, func(limit int, cursor string, total bool) (page[services.Group], error) {
		res, err := b.ListGroups(ctx, services.GroupQuery{Deleted: c.Deleted, Q: c.Q, Limit: limit, Cursor: cursor, WithTotal: total})
		return page[services.Group](res), err
	})
	if err != nil {
		return err
	}
	return printPage(ctx, env, p, []string{"ID", "NAME", "MEMBERS", "PERMISSIONS", "FILES", "REQUESTS", "STATUS"},
		func(g services.Group, _ *time.Location) []string {
			return []string{idText(g.ID), g.Name, idText(g.MemberCount), joinOrDash(g.Permissions), idText(g.FileCount),
				idText(g.RequestCount), groupStatus(g)}
		}, func(g services.Group) int64 { return g.ID })
}

// groupPairs returns the rows of one group.
func groupPairs(g services.GroupDetail, loc *time.Location) [][2]string {
	key, holders := "-", "-"
	if g.E2EKey != nil {
		key = "generation " + idText(g.E2EKey.GroupKeyID) + ", fingerprint " + g.E2EKey.Fingerprint
		holders = idText(g.E2EKeyHolders)
	}
	return [][2]string{
		{"ID", idText(g.ID)},
		{"Name", g.Name},
		{"Description", valueOrDash(g.Description)},
		{"Status", groupStatus(g.Group)},
		{"Permissions", joinOrDash(g.Permissions)},
		{"Members", idText(g.MemberCount)},
		{"Files", idText(g.FileCount)},
		{"Requests", idText(g.RequestCount)},
		{"Total size", formatBytes(uint64(g.TotalSize))},
		{"E2E key", key},
		{"E2E key holders", holders},
		{"E2E rekey suggested", tableTime(g.E2ERekeySuggestedAt, loc)},
		{"Created", tableTime(&g.CreatedAt, loc)},
		{"Updated", tableTime(&g.UpdatedAt, loc)},
		{"Deleted", tableTime(g.DeletedAt, loc)},
	}
}

// GroupShowCmd shows one group.
type GroupShowCmd struct {
	Group string `arg:"" placeholder:"GROUP" help:"Name or ID of the group"`
}

// Run prints the group.
func (c *GroupShowCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	id, err := b.GroupID(ctx, c.Group)
	if err != nil {
		return err
	}
	g, err := b.GetGroup(ctx, id)
	if err != nil {
		return err
	}
	return printItem(ctx, env, g, idText(g.ID), func(loc *time.Location) [][2]string { return groupPairs(g, loc) })
}

// GroupLookupCmd finds an active group by name.
type GroupLookupCmd struct {
	Name string `arg:"" placeholder:"NAME" help:"Name of the group"`
}

// Run prints the group found.
func (c *GroupLookupCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	g, err := b.LookupGroup(ctx, c.Name)
	if err != nil {
		return err
	}
	return printItem(ctx, env, g, idText(g.ID), func(*time.Location) [][2]string {
		return [][2]string{{"ID", idText(g.ID)}, {"Name", g.Name}}
	})
}

// GroupCreateCmd creates a group.
type GroupCreateCmd struct {
	Name        string      `arg:"" placeholder:"NAME" help:"Name of the new group"`
	Description *string     `placeholder:"TEXT" help:"Description of the group"`
	Grant       []string    `placeholder:"P" help:"Permissions of the group, repeated or comma-separated"`
	Member      []string    `placeholder:"USER" help:"Members (email address or ID), repeated or comma-separated"`
	Reauth      ReauthFlags `embed:""`
}

func (c *GroupCreateCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run creates the group and prints it.
func (c *GroupCreateCmd) Run(env *Env) error {
	ctx := context.Background()
	in := services.GroupCreate{Name: services.Value(c.Name)}
	setOptional(&in.Description, c.Description)
	if len(c.Grant) > 0 {
		in.Permissions = services.Value(splitList(c.Grant))
	}
	var ids []int64
	var emails []string
	for _, m := range splitList(c.Member) {
		email, id, err := parseUserArg(m)
		if err != nil {
			return err
		}
		if id != 0 {
			ids = append(ids, id)
		} else {
			emails = append(emails, email)
		}
	}
	if len(ids) > 0 {
		in.MemberUserIDs = services.Value(ids)
	}
	if len(emails) > 0 {
		in.MemberEmails = services.Value(emails)
	}
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	g, err := b.CreateGroup(ctx, in)
	if err != nil {
		return err
	}
	env.Text("Created group %d.", g.ID)
	return printItem(ctx, env, g, idText(g.ID), func(loc *time.Location) [][2]string { return groupPairs(g, loc) })
}

// GroupUpdateCmd changes a group.
type GroupUpdateCmd struct {
	Group       string  `arg:"" placeholder:"GROUP" help:"Name or ID of the group"`
	Name        *string `placeholder:"NAME" help:"New name"`
	Description *string `placeholder:"TEXT" help:"New description (empty to clear)"`
}

// Run changes the group and prints it.
func (c *GroupUpdateCmd) Run(env *Env) error {
	ctx := context.Background()
	if c.Name == nil && c.Description == nil {
		return argumentErrorf("nothing to change: give --name or --description")
	}
	var in services.GroupUpdate
	setOptional(&in.Name, c.Name)
	setOptional(&in.Description, c.Description)
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	id, err := b.GroupID(ctx, c.Group)
	if err != nil {
		return err
	}
	g, err := b.UpdateGroup(ctx, id, in)
	if err != nil {
		return err
	}
	env.Text("Updated group %d.", g.ID)
	return printItem(ctx, env, g, idText(g.ID), func(loc *time.Location) [][2]string { return groupPairs(g, loc) })
}

// GroupPermCmd changes the permissions of a group.
type GroupPermCmd struct {
	Group  string      `arg:"" placeholder:"GROUP" help:"Name or ID of the group"`
	Grant  []string    `placeholder:"P" help:"Permissions to add, repeated or comma-separated"`
	Revoke []string    `placeholder:"P" help:"Permissions to remove, repeated or comma-separated"`
	Reauth ReauthFlags `embed:""`
}

func (c *GroupPermCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run adds --grant to and removes --revoke from the permissions of the
// group and prints the result; without either it prints them.
func (c *GroupPermCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	id, err := b.GroupID(ctx, c.Group)
	if err != nil {
		return err
	}
	g, err := b.GetGroup(ctx, id)
	if err != nil {
		return err
	}
	perms := g.Permissions
	if len(c.Grant) > 0 || len(c.Revoke) > 0 {
		res, err := b.SetGroupPermissions(ctx, id, changePermissions(perms, c.Grant, c.Revoke))
		if err != nil {
			return err
		}
		perms = res.Permissions
	}
	return printPermissions(env, perms)
}

// GroupMembersCmd adds and removes members of a group, or lists them.
type GroupMembersCmd struct {
	Group         string      `arg:"" placeholder:"GROUP" help:"Name or ID of the group"`
	Add           []string    `placeholder:"USER" help:"Users to add (email address or ID), repeated or comma-separated"`
	Remove        []string    `placeholder:"USER" help:"Users to remove (email address or ID), repeated or comma-separated"`
	AcceptE2ELoss bool        `name:"accept-e2e-loss" help:"Accept that the removal leaves end-to-end encrypted files that nobody can read"`
	Page          PageFlags   `embed:""`
	Reauth        ReauthFlags `embed:""`
}

func (c *GroupMembersCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// groupMemberChange is the JSON result of the changes of group members.
type groupMemberChange struct {
	Added   []services.GroupMember `json:"added"`
	Removed []int64                `json:"removed"`
}

// Run lists the members, or adds --add and then removes --remove. --add
// sends the email address or the id as given; --remove names the user in
// the path, so an email address is resolved to its id first.
func (c *GroupMembersCmd) Run(env *Env) error {
	ctx := context.Background()
	add, remove := splitList(c.Add), splitList(c.Remove)
	if len(add) == 0 && len(remove) == 0 {
		if c.AcceptE2ELoss {
			return argumentErrorf("--accept-e2e-loss can be used only with --remove")
		}
		return c.list(ctx, env)
	}
	if c.Page.given() {
		return argumentErrorf("the page arguments can be used only to list the members")
	}
	inputs := make([]services.GroupMemberAdd, 0, len(add))
	for _, u := range add {
		email, uid, err := parseUserArg(u)
		if err != nil {
			return err
		}
		if uid != 0 {
			inputs = append(inputs, services.GroupMemberAdd{UserID: services.Value(uid)})
		} else {
			inputs = append(inputs, services.GroupMemberAdd{Email: services.Value(email)})
		}
	}
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	id, err := b.GroupID(ctx, c.Group)
	if err != nil {
		return err
	}
	removeIDs := make([]int64, 0, len(remove))
	for _, u := range remove {
		uid, err := b.UserID(ctx, u)
		if err != nil {
			return err
		}
		removeIDs = append(removeIDs, uid)
	}
	res := groupMemberChange{Added: []services.GroupMember{}, Removed: []int64{}}
	for _, in := range inputs {
		m, err := b.AddGroupMember(ctx, id, in)
		if err != nil {
			return err
		}
		res.Added = append(res.Added, m)
		env.Text("Added user %d (%s).", m.ID, m.E2EStatus)
		env.Quiet(idText(m.ID))
	}
	for _, uid := range removeIDs {
		if err := b.RemoveGroupMember(ctx, id, uid, c.AcceptE2ELoss); err != nil {
			return err
		}
		res.Removed = append(res.Removed, uid)
		env.Text("Removed user %d.", uid)
		env.Quiet(idText(uid))
	}
	if env.Mode != modules.OutputJSON {
		return nil
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	return env.JSONAt(res, loc)
}

// list prints the members of the group.
func (c *GroupMembersCmd) list(ctx context.Context, env *Env) error {
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	id, err := b.GroupID(ctx, c.Group)
	if err != nil {
		return err
	}
	p, err := fetchPages(c.Page, func(limit int, cursor string, total bool) (page[services.GroupMember], error) {
		res, err := b.ListGroupMembers(ctx, id, services.GroupMemberQuery{Limit: limit, Cursor: cursor, WithTotal: total})
		return page[services.GroupMember](res), err
	})
	if err != nil {
		return err
	}
	return printPage(ctx, env, p, []string{"ID", "EMAIL", "DISPLAY NAME", "E2E", "ADDED"},
		func(m services.GroupMember, loc *time.Location) []string {
			email := "-"
			if m.Email != nil {
				email = *m.Email
			}
			name := m.DisplayName
			if m.Deleted {
				name = "(deleted) " + name
			}
			return []string{idText(m.ID), email, name, m.E2EStatus, tableTime(&m.AddedAt, loc)}
		}, func(m services.GroupMember) int64 { return m.ID })
}

// GroupDeleteCmd deletes a group.
type GroupDeleteCmd struct {
	Group         string      `arg:"" placeholder:"GROUP" help:"Name or ID of the group"`
	Items         *string     `placeholder:"delete|move-to-shared|transfer" enum:"delete,move-to-shared,transfer" help:"What to do with the files and links of the group (required when it owns any)"`
	ToUser        *string     `name:"to-user" placeholder:"USER" help:"User who receives the files and links (--items transfer); in the local mode also the user who receives the received files"`
	ToGroup       *string     `name:"to-group" placeholder:"GROUP" help:"Group that receives the files and links (--items transfer)"`
	Received      *string     `placeholder:"delete|move" enum:"delete,move" help:"What to do with the files received through the deleted links"`
	AcceptE2ELoss bool        `name:"accept-e2e-loss" help:"Accept that end-to-end encrypted received files become unreadable"`
	Yes           bool        `short:"y" help:"Do not ask for confirmation"`
	Reauth        ReauthFlags `embed:""`
}

func (c *GroupDeleteCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run deletes the group after the confirmation: typing the name of the
// group when its files are deleted, a yes otherwise.
func (c *GroupDeleteCmd) Run(env *Env) error {
	ctx := context.Background()
	items := ownedValue(c.Items)
	if err := checkDestination(env, "--items", items, c.ToUser, c.ToGroup, c.Received); err != nil {
		return err
	}
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	id, err := b.GroupID(ctx, c.Group)
	if err != nil {
		return err
	}
	in := services.GroupDelete{Items: items, AcceptE2ELoss: c.AcceptE2ELoss}
	if c.Received != nil {
		in.Received = *c.Received
	}
	if in.ReceiverUserID, err = receiverID(ctx, b, items, c.ToUser); err != nil {
		return err
	}
	if items == services.OwnedTransfer {
		if c.ToUser != nil {
			email, uid, err := parseUserArg(*c.ToUser)
			if err != nil {
				return err
			}
			in.ToUserEmail, in.ToUserID = email, uid
		}
		if c.ToGroup != nil {
			if in.ToGroupID, err = b.GroupID(ctx, *c.ToGroup); err != nil {
				return err
			}
		}
	}
	if items == services.OwnedDelete && !c.Yes {
		if !env.Interactive() {
			return argumentErrorf("%s", confirmationMessage)
		}
		// The details are read only to ask for the confirmation, so the
		// request is auxiliary.
		g, err := b.GetGroup(client.Auxiliary(ctx), id)
		if err != nil {
			return err
		}
		if err := env.confirmTyped(false, "This deletes the group and the files and links of the group. Type the name of the group to confirm", g.Name); err != nil {
			return err
		}
	} else if err := env.confirm(c.Yes, "Delete the group "+c.Group+"?"); err != nil {
		return err
	}
	if err := b.DeleteGroup(ctx, id, in); err != nil {
		return err
	}
	env.Text("Deleted group %d.", id)
	env.Quiet(idText(id))
	return env.JSON(map[string]int64{"deleted": id})
}
