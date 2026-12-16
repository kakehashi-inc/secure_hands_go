package cli

import (
	"context"
	"slices"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/control"
	"secure_hands/app/modules/mail"
	"secure_hands/app/modules/services"
)

// UserCmd groups the commands that manage the users (administrators only;
// lookup for anyone who may look up users).
type UserCmd struct {
	List            UserListCmd            `cmd:"" help:"List the users"`
	Show            UserShowCmd            `cmd:"" help:"Show a user with the groups, the effective permissions and the storage use"`
	Lookup          UserLookupCmd          `cmd:"" help:"Find an active user by email address"`
	Create          UserCreateCmd          `cmd:"" help:"Create a user"`
	Update          UserUpdateCmd          `cmd:"" help:"Change the email address, display name, role, language, time zone or storage limit of a user"`
	Perm            UserPermCmd            `cmd:"" help:"Grant or revoke direct permissions of a user, or show them"`
	ReissuePassword UserReissuePasswordCmd `cmd:"" name:"reissue-password" help:"Set a new password for a user, who must change it at the next login"`
	Sessions        UserSessionsCmd        `cmd:"" help:"List the browser sessions of a user"`
	RevokeSessions  UserRevokeSessionsCmd  `cmd:"" name:"revoke-sessions" help:"Remove the browser sessions of a user, or of every user (--all, local mode only)"`
	ResetTwoFA      UserResetTwoFACmd      `cmd:"" name:"reset-2fa" help:"Turn off two-factor authentication of a user, or of every user (--all, local mode only)"`
	Unlock          UserUnlockCmd          `cmd:"" help:"Clear the failed logins of an email address in the running server (local mode only)"`
	Delete          UserDeleteCmd          `cmd:"" help:"Delete a user"`
	Anonymize       UserAnonymizeCmd       `cmd:"" help:"Make a deleted user anonymous: remove the address, the display name and the addresses in the audit log of the user"`
}

// userListHeader is the header of the user table.
var userListHeader = []string{"ID", "EMAIL", "DISPLAY NAME", "ROLE", "PERMISSIONS", "GROUPS", "2FA", "LAST LOGIN", "FILES", "STATUS"}

// UserListCmd lists the users.
type UserListCmd struct {
	Deleted bool      `help:"List the deleted users only"`
	Q       string    `name:"q" placeholder:"TEXT" help:"Only users whose email address or display name contains TEXT"`
	Page    PageFlags `embed:""`
}

// Run prints the users.
func (c *UserListCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	p, err := fetchPages(c.Page, func(limit int, cursor string, total bool) (page[services.AdminUser], error) {
		res, err := b.ListUsers(ctx, services.UserQuery{Deleted: c.Deleted, Q: c.Q, Limit: limit, Cursor: cursor, WithTotal: total})
		return page[services.AdminUser](res), err
	})
	if err != nil {
		return err
	}
	return printPage(ctx, env, p, userListHeader, func(u services.AdminUser, loc *time.Location) []string {
		email := "-"
		if u.Email != nil {
			email = *u.Email
		}
		return []string{idText(u.ID), email, u.DisplayName, u.Role, joinOrDash(u.Permissions), joinOrDash(groupNames(u.Groups)),
			onOff(u.TOTPEnabled), tableTime(u.LastLoginAt, loc), idText(u.FileCount), userStatus(u)}
	}, func(u services.AdminUser) int64 { return u.ID })
}

// userStatus renders the state of a user: active, deleted or anonymized.
func userStatus(u services.AdminUser) string {
	switch {
	case u.Anonymized:
		return "anonymized"
	case u.DeletedAt != nil:
		return "deleted"
	}
	return "active"
}

// UserShowCmd shows one user.
type UserShowCmd struct {
	User string `arg:"" placeholder:"USER" help:"Email address or ID of the user"`
}

// Run prints the user.
func (c *UserShowCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	id, err := b.UserID(ctx, c.User)
	if err != nil {
		return err
	}
	u, err := b.GetUser(ctx, id)
	if err != nil {
		return err
	}
	return printItem(ctx, env, u, idText(u.ID), func(loc *time.Location) [][2]string {
		return userPairs(u, loc)
	})
}

// userPairs returns the rows of one user.
func userPairs(u services.AdminUserDetail, loc *time.Location) [][2]string {
	email := "-"
	if u.Email != nil {
		email = *u.Email
	}
	quota := "default"
	if u.QuotaBytes != nil {
		quota = formatBytes(uint64(*u.QuotaBytes))
		if *u.QuotaBytes == 0 {
			quota = "unlimited"
		}
	}
	effective := effectivePermissions(u.EffectivePermissions, u.Permissions, u.GroupPermissions, u.Groups)
	return [][2]string{
		{"ID", idText(u.ID)},
		{"Email", email},
		{"Display name", u.DisplayName},
		{"Role", u.Role},
		{"Status", userStatus(u.AdminUser)},
		{"Language", u.Language},
		{"Time zone", u.Timezone},
		{"Groups", joinOrDash(groupNames(u.Groups))},
		{"Permissions", joinOrDash(u.Permissions)},
		{"Effective permissions", joinOrDash(effective)},
		{"2FA", onOff(u.TOTPEnabled)},
		{"Must change password", onOff(u.MustChangePassword)},
		{"Storage limit", quota},
		{"Storage", quotaText(u.Quota)},
		{"Files", idText(u.FileCount)},
		{"Last login", tableTime(u.LastLoginAt, loc)},
		{"Created", tableTime(&u.CreatedAt, loc)},
		{"Updated", tableTime(&u.UpdatedAt, loc)},
		{"Deleted", tableTime(u.DeletedAt, loc)},
	}
}

// UserLookupCmd finds an active user by email address.
type UserLookupCmd struct {
	Email string `arg:"" placeholder:"EMAIL" help:"Email address of the user"`
}

// Run prints the user found.
func (c *UserLookupCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	u, err := b.LookupUser(ctx, c.Email)
	if err != nil {
		return err
	}
	return printItem(ctx, env, u, idText(u.ID), func(*time.Location) [][2]string {
		return [][2]string{{"ID", idText(u.ID)}, {"Email", u.Email}, {"Display name", u.DisplayName}}
	})
}

// PasswordFlags give a new password: from a file, or generated by the
// server.
type PasswordFlags struct {
	PasswordFile     *string `name:"password-file" placeholder:"FILE|-" help:"File with the new password on its first line (- for the standard input)" xor:"password"`
	GeneratePassword bool    `name:"generate-password" help:"Generate the password and print it" xor:"password"`
}

// read returns the password of the file, or "" with generate set. One of
// the two is required.
func (f *PasswordFlags) read(env *Env) (password string, generate bool, err error) {
	switch {
	case f.GeneratePassword:
		return "", true, nil
	case f.PasswordFile != nil:
		p, err := readPasswordFile(env, *f.PasswordFile)
		return p, false, err
	}
	return "", false, argumentErrorf("give --password-file or --generate-password")
}

// QuotaFlag is the storage limit of a user: a size, default (the setting)
// or unlimited.
type QuotaFlag struct {
	Quota *string `placeholder:"SIZE|default|unlimited" help:"Storage limit: a size such as 10GiB, default (the site setting) or unlimited"`
}

// value returns the storage limit: nil for default, 0 for unlimited.
func (f *QuotaFlag) value() (*int64, error) {
	switch *f.Quota {
	case "default":
		return nil, nil
	case "unlimited":
		zero := int64(0)
		return &zero, nil
	}
	n, err := parseSize("--quota", *f.Quota)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, argumentErrorf("invalid --quota %q: use unlimited for no limit", *f.Quota)
	}
	return &n, nil
}

// UserCreateCmd creates a user.
type UserCreateCmd struct {
	Email              string        `arg:"" placeholder:"EMAIL" help:"Email address (login ID) of the new user"`
	DisplayName        *string       `name:"display-name" placeholder:"NAME" help:"Display name (default: the part of the email address before @)"`
	Role               *string       `placeholder:"admin|user" enum:"admin,user" help:"Role (default: user)"`
	Language           *string       `placeholder:"CODE" help:"Language (default: the site default)"`
	Timezone           *string       `placeholder:"ZONE" help:"Time zone (default: the site default)"`
	Password           PasswordFlags `embed:""`
	MustChangePassword bool          `name:"must-change-password" negatable:"" default:"true" help:"Ask for a new password at the first login (default: yes)"`
	Quota              QuotaFlag     `embed:""`
	Grant              []string      `placeholder:"P" help:"Direct permissions, repeated or comma-separated (default: the setting users.default_permissions); not with --role admin"`
	Reauth             ReauthFlags   `embed:""`
}

func (c *UserCreateCmd) stdinArgs() []*string {
	return []*string{c.Password.PasswordFile, c.Reauth.ReauthPasswordFile}
}

// Run creates the user and prints it, with the generated password.
func (c *UserCreateCmd) Run(env *Env) error {
	ctx := context.Background()
	if c.Role != nil && *c.Role == models.RoleAdmin && len(c.Grant) > 0 {
		return argumentErrorf("--grant cannot be used with --role admin: administrators have every permission")
	}
	in := services.UserCreate{
		Email:              services.Value(c.Email),
		MustChangePassword: services.Value(c.MustChangePassword),
	}
	setOptional(&in.DisplayName, c.DisplayName)
	setOptional(&in.Role, c.Role)
	setOptional(&in.Language, c.Language)
	setOptional(&in.Timezone, c.Timezone)
	if c.Quota.Quota != nil {
		q, err := c.Quota.value()
		if err != nil {
			return err
		}
		if q != nil {
			in.QuotaBytes = services.Value(*q)
		}
	}
	if len(c.Grant) > 0 {
		in.Permissions = services.Value(splitList(c.Grant))
	}
	password, generate, err := c.Password.read(env)
	if err != nil {
		return err
	}
	if generate {
		in.GeneratePassword = services.Value(true)
	} else {
		in.Password = services.Value(password)
	}
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	u, err := b.CreateUser(ctx, in)
	if err != nil {
		return err
	}
	if env.Mode == modules.OutputQuiet {
		if u.Password != "" {
			env.Quiet(u.Password)
		} else {
			env.Quiet(idText(u.ID))
		}
		return nil
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	if env.Mode == modules.OutputJSON {
		return env.JSONAt(u, loc)
	}
	env.Text("Created user %d.", u.ID)
	env.Pairs(userPairs(u.AdminUserDetail, loc))
	if u.Password != "" {
		env.Text("")
		env.Text("Password: %s", u.Password)
		env.Text("Give the password to the user over a safe channel; it is not shown again.")
	}
	return nil
}

// setOptional sets o to the value of p when p is not nil.
func setOptional[T any](o *services.Optional[T], p *T) {
	if p != nil {
		*o = services.Value(*p)
	}
}

// UserUpdateCmd changes a user.
type UserUpdateCmd struct {
	User          string      `arg:"" placeholder:"USER" help:"Email address or ID of the user"`
	Email         *string     `placeholder:"ADDRESS" help:"New email address (login ID), changed without a confirmation email"`
	DisplayName   *string     `name:"display-name" placeholder:"NAME" help:"New display name"`
	Role          *string     `placeholder:"admin|user" enum:"admin,user" help:"New role"`
	Language      *string     `placeholder:"CODE" help:"New language"`
	Timezone      *string     `placeholder:"ZONE" help:"New time zone"`
	Quota         QuotaFlag   `embed:""`
	AcceptE2ELoss bool        `name:"accept-e2e-loss" help:"Accept that end-to-end encrypted received files become unreadable (with --role user)"`
	Reauth        ReauthFlags `embed:""`
}

func (c *UserUpdateCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run changes the user and prints it.
func (c *UserUpdateCmd) Run(env *Env) error {
	ctx := context.Background()
	if c.Email == nil && c.DisplayName == nil && c.Role == nil && c.Language == nil && c.Timezone == nil && c.Quota.Quota == nil {
		return argumentErrorf("nothing to change: give --email, --display-name, --role, --language, --timezone or --quota")
	}
	if c.AcceptE2ELoss && (c.Role == nil || *c.Role != models.RoleUser) {
		return argumentErrorf("--accept-e2e-loss can be used only with --role user")
	}
	var in services.UserUpdate
	setOptional(&in.Email, c.Email)
	setOptional(&in.DisplayName, c.DisplayName)
	setOptional(&in.Role, c.Role)
	setOptional(&in.Language, c.Language)
	setOptional(&in.Timezone, c.Timezone)
	if c.Quota.Quota != nil {
		q, err := c.Quota.value()
		if err != nil {
			return err
		}
		if q == nil {
			in.QuotaBytes = services.Null[int64]()
		} else {
			in.QuotaBytes = services.Value(*q)
		}
	}
	if c.AcceptE2ELoss {
		in.AcceptE2ELoss = services.Value(true)
	}
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	id, err := b.UserID(ctx, c.User)
	if err != nil {
		return err
	}
	u, err := b.UpdateUser(ctx, id, in)
	if err != nil {
		return err
	}
	env.Text("Updated user %d.", u.ID)
	return printItem(ctx, env, u, idText(u.ID), func(loc *time.Location) [][2]string { return userPairs(u, loc) })
}

// UserPermCmd changes the direct permissions of a user.
type UserPermCmd struct {
	User   string      `arg:"" placeholder:"USER" help:"Email address or ID of the user"`
	Grant  []string    `placeholder:"P" help:"Permissions to add, repeated or comma-separated"`
	Revoke []string    `placeholder:"P" help:"Permissions to remove, repeated or comma-separated"`
	Reauth ReauthFlags `embed:""`
}

func (c *UserPermCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run adds --grant to and removes --revoke from the direct permissions of
// the user and prints the result; without either it prints them.
func (c *UserPermCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	id, err := b.UserID(ctx, c.User)
	if err != nil {
		return err
	}
	u, err := b.GetUser(ctx, id)
	if err != nil {
		return err
	}
	perms := u.Permissions
	if len(c.Grant) > 0 || len(c.Revoke) > 0 {
		res, err := b.SetUserPermissions(ctx, id, changePermissions(perms, c.Grant, c.Revoke))
		if err != nil {
			return err
		}
		perms = res.Permissions
	}
	return printPermissions(env, perms)
}

// changePermissions returns current with grant added and revoke removed.
func changePermissions(current, grant, revoke []string) []string {
	out := []string{}
	removed := splitList(revoke)
	for _, p := range append(slices.Clone(current), splitList(grant)...) {
		if !slices.Contains(removed, p) && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// printPermissions prints permissions: one per line in the text and quiet
// modes, and {"permissions": [...]} with --json.
func printPermissions(env *Env, perms []string) error {
	if perms == nil {
		perms = []string{}
	}
	for _, p := range perms {
		env.Text("%s", p)
		env.Quiet(p)
	}
	return env.JSON(services.Permissions{Permissions: perms})
}

// UserReissuePasswordCmd sets a new password for a user.
type UserReissuePasswordCmd struct {
	User     string        `arg:"" placeholder:"USER" help:"Email address or ID of the user"`
	Password PasswordFlags `embed:""`
	Reauth   ReauthFlags   `embed:""`
}

func (c *UserReissuePasswordCmd) stdinArgs() []*string {
	return []*string{c.Password.PasswordFile, c.Reauth.ReauthPasswordFile}
}

// Run sets the password and prints it when generated.
func (c *UserReissuePasswordCmd) Run(env *Env) error {
	ctx := context.Background()
	password, generate, err := c.Password.read(env)
	if err != nil {
		return err
	}
	in := services.PasswordReissue{}
	if generate {
		in.GeneratePassword = services.Value(true)
	} else {
		in.Password = services.Value(password)
	}
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	id, err := b.UserID(ctx, c.User)
	if err != nil {
		return err
	}
	res, err := b.ReissuePassword(ctx, id, in)
	if err != nil {
		return err
	}
	if res.Password != "" {
		env.Text("Password: %s", res.Password)
		env.Text("Give the password to the user over a safe channel; it is not shown again.")
		env.Quiet(res.Password)
	} else {
		env.Text("Set a new password for user %d.", id)
		env.Quiet(idText(id))
	}
	return env.JSON(res)
}

// UserSessionsCmd lists the browser sessions of a user.
type UserSessionsCmd struct {
	User string `arg:"" placeholder:"USER" help:"Email address or ID of the user"`
}

// Run prints the sessions.
func (c *UserSessionsCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	id, err := b.UserID(ctx, c.User)
	if err != nil {
		return err
	}
	list, err := b.ListUserSessions(ctx, id)
	if err != nil {
		return err
	}
	return printSessions(ctx, env, list)
}

// UserRevokeSessionsCmd removes the browser sessions of a user or of every
// user.
type UserRevokeSessionsCmd struct {
	User string `arg:"" optional:"" placeholder:"USER" help:"Email address or ID of the user"`
	All  bool   `help:"Remove the sessions of every user (local mode only)"`
	Yes  bool   `short:"y" help:"Do not ask for confirmation"`
}

// Run removes the sessions.
func (c *UserRevokeSessionsCmd) Run(env *Env) error {
	ctx := context.Background()
	if (c.User == "") == !c.All {
		return argumentErrorf("give USER or --all")
	}
	if c.All {
		if env.Conn.Remote {
			return argumentErrorf("--all can be used only in the local mode")
		}
		b, err := env.localBackend()
		if err != nil {
			return err
		}
		if err := env.confirm(c.Yes, "Remove the browser sessions of every user?"); err != nil {
			return err
		}
		n, err := b.RevokeAllSessions(ctx)
		if err != nil {
			return err
		}
		env.Text("Removed %d sessions.", n)
		env.Quiet(idText(int64(n)))
		return env.JSON(map[string]int{"revoked": n})
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	id, err := b.UserID(ctx, c.User)
	if err != nil {
		return err
	}
	if err := b.RevokeUserSessions(ctx, id); err != nil {
		return err
	}
	env.Text("Removed the sessions of user %d.", id)
	env.Quiet(idText(id))
	return env.JSON(map[string]int64{"user_id": id})
}

// UserResetTwoFACmd turns off two-factor authentication of a user or of
// every user.
type UserResetTwoFACmd struct {
	User   string      `arg:"" optional:"" placeholder:"USER" help:"Email address or ID of the user"`
	All    bool        `help:"Turn it off for every user (local mode only)"`
	Yes    bool        `short:"y" help:"Do not ask for confirmation (--all)"`
	Reauth ReauthFlags `embed:""`
}

func (c *UserResetTwoFACmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run turns it off; the sessions of each user it applies to are removed.
// --all prints the number of users.
func (c *UserResetTwoFACmd) Run(env *Env) error {
	ctx := context.Background()
	if (c.User == "") == !c.All {
		return argumentErrorf("give USER or --all")
	}
	if c.All {
		if env.Conn.Remote {
			return argumentErrorf("--all can be used only in the local mode")
		}
		b, err := env.localBackend()
		if err != nil {
			return err
		}
		if err := env.confirm(c.Yes, "Turn off two-factor authentication of every user and sign them out?"); err != nil {
			return err
		}
		n, err := b.ResetAllTOTP(ctx)
		if err != nil {
			return err
		}
		env.Text("Turned off two-factor authentication of %d users.", n)
		env.Quiet(idText(int64(n)))
		return env.JSON(map[string]int{"reset": n})
	}
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	id, err := b.UserID(ctx, c.User)
	if err != nil {
		return err
	}
	if err := b.ResetUserTOTP(ctx, id); err != nil {
		return err
	}
	env.Text("Turned off two-factor authentication of user %d and removed the sessions of the user.", id)
	env.Quiet(idText(id))
	return env.JSON(map[string]int64{"user_id": id})
}

// UserUnlockCmd clears the failed logins of an email address.
type UserUnlockCmd struct {
	localCommand
	Email string `arg:"" placeholder:"EMAIL" help:"Email address, registered or not"`
}

// Run asks the running server to clear the records of the normalized
// address (POST /unblock on the control socket).
func (c *UserUnlockCmd) Run(env *Env) error {
	email, err := mail.NormalizeAddress(c.Email)
	if err != nil {
		return argumentErrorf("invalid EMAIL %q: not a valid email address", c.Email)
	}
	return clearFailedLogins(env, control.UnblockEmail, email, "email", "of "+email)
}

// UserDeleteCmd deletes a user.
type UserDeleteCmd struct {
	User          string      `arg:"" placeholder:"USER" help:"Email address or ID of the user"`
	Files         *string     `placeholder:"delete|move-to-shared|transfer" enum:"delete,move-to-shared,transfer" help:"What to do with the files and links of the user (required when the user owns any)"`
	ToUser        *string     `name:"to-user" placeholder:"USER" help:"User who receives the files and links (--files transfer); in the local mode also the user who receives the received files"`
	ToGroup       *string     `name:"to-group" placeholder:"GROUP" help:"Group that receives the files and links (--files transfer)"`
	Received      *string     `placeholder:"delete|move" enum:"delete,move" help:"What to do with the files received through the deleted links"`
	AcceptE2ELoss bool        `name:"accept-e2e-loss" help:"Accept that end-to-end encrypted received files become unreadable"`
	Yes           bool        `short:"y" help:"Do not ask for confirmation"`
	Reauth        ReauthFlags `embed:""`
}

func (c *UserDeleteCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// ownedValue returns the API value of a --files or --items argument.
func ownedValue(p *string) string {
	if p == nil {
		return ""
	}
	if *p == "move-to-shared" {
		return services.OwnedMoveToShared
	}
	return *p
}

// checkDestination checks --to-user and --to-group of a deletion that
// handles what is owned with owned ("" when absent): transfer needs exactly
// one; in the remote mode they are for transfer only; in the local mode
// --to-user is also the user who receives the received files, and moving
// them (--received move, or move-to-shared, which moves the received files
// without a link) needs it.
func checkDestination(env *Env, flag, owned string, toUser, toGroup, received *string) error {
	transfer := owned == services.OwnedTransfer
	switch {
	case transfer && (toUser == nil) == (toGroup == nil):
		return argumentErrorf("%s transfer needs exactly one of --to-user and --to-group", flag)
	case !transfer && toGroup != nil:
		return argumentErrorf("--to-group can be used only with %s transfer", flag)
	case env.Conn.Remote && !transfer && toUser != nil:
		return argumentErrorf("--to-user can be used only with %s transfer in the remote mode", flag)
	case !env.Conn.Remote && !transfer && toUser == nil &&
		((received != nil && *received == services.ReceivedMove) || owned == services.OwnedMoveToShared):
		return argumentErrorf("the local mode needs --to-user for the user who receives the received files")
	}
	return nil
}

// receiverID returns the user of --to-user who receives the received files
// in the local mode, which has no user of its own, when owned is not
// transfer (where --to-user is the destination); 0 otherwise.
func receiverID(ctx context.Context, b Backend, owned string, toUser *string) (int64, error) {
	if b.Mode() != ModeLocal || owned == services.OwnedTransfer || toUser == nil {
		return 0, nil
	}
	return b.UserID(ctx, *toUser)
}

// Run deletes the user after the confirmation: typing the email address
// of the user when its files are deleted, a yes otherwise.
func (c *UserDeleteCmd) Run(env *Env) error {
	ctx := context.Background()
	files := ownedValue(c.Files)
	if err := checkDestination(env, "--files", files, c.ToUser, c.ToGroup, c.Received); err != nil {
		return err
	}
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	id, err := b.UserID(ctx, c.User)
	if err != nil {
		return err
	}
	in := services.UserDelete{Files: files, AcceptE2ELoss: c.AcceptE2ELoss}
	if c.Received != nil {
		in.Received = *c.Received
	}
	if in.ReceiverUserID, err = receiverID(ctx, b, files, c.ToUser); err != nil {
		return err
	}
	if files == services.OwnedTransfer {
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
	if files == services.OwnedDelete && !c.Yes {
		if !env.Interactive() {
			return argumentErrorf("%s", confirmationMessage)
		}
		// The details are read only to ask for the confirmation, so the
		// request is auxiliary.
		u, err := b.GetUser(client.Auxiliary(ctx), id)
		if err != nil {
			return err
		}
		email := ""
		if u.Email != nil {
			email = *u.Email
		}
		if err := env.confirmTyped(false, "This deletes the user and the files and links of the user. Type the email address of the user to confirm", email); err != nil {
			return err
		}
	} else if err := env.confirm(c.Yes, "Delete the user "+c.User+"?"); err != nil {
		return err
	}
	if err := b.DeleteUser(ctx, id, in); err != nil {
		return err
	}
	env.Text("Deleted user %d.", id)
	env.Quiet(idText(id))
	return env.JSON(map[string]int64{"deleted": id})
}

// UserAnonymizeCmd makes a deleted user anonymous.
type UserAnonymizeCmd struct {
	ID     int64       `arg:"" placeholder:"ID" help:"ID of the deleted user (user list --deleted)"`
	Yes    bool        `short:"y" help:"Do not ask for confirmation"`
	Reauth ReauthFlags `embed:""`
}

func (c *UserAnonymizeCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Help explains what the anonymization changes.
func (c *UserAnonymizeCmd) Help() string {
	return "Only a deleted user can be anonymized, and it cannot be undone. The address becomes " +
		"deleted-<ID>@anonymized.invalid, the display name is removed, the audit rows of the user show deleted-<ID> " +
		"without the IP address and the user agent, and the sessions and API keys of the user are deleted. " +
		"The user is given by ID only, because the address of a deleted user can belong to another user."
}

// Run asks for confirmation and anonymizes the user; -q prints the ID and
// --json the user.
func (c *UserAnonymizeCmd) Run(env *Env) error {
	ctx := context.Background()
	if c.ID < 1 {
		return argumentErrorf("invalid ID %d: give the ID of a deleted user", c.ID)
	}
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	if err := env.confirm(c.Yes, "Anonymize the deleted user "+idText(c.ID)+"? This cannot be undone."); err != nil {
		return err
	}
	u, err := b.AnonymizeUser(ctx, c.ID)
	if err != nil {
		return err
	}
	if env.Mode == modules.OutputQuiet {
		env.Quiet(idText(u.ID))
		return nil
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	env.Text("Anonymized user %d.", u.ID)
	return env.JSONAt(u, loc)
}
