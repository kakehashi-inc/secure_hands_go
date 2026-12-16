package cli

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/services"
)

// MeCmd groups the commands on the account of the owner of the API key
// (remote mode only).
type MeCmd struct {
	Show      MeShowCmd      `cmd:"" help:"Show your account with the groups, the effective permissions and the storage use"`
	Update    MeUpdateCmd    `cmd:"" help:"Change your display name, language, time zone, theme or list display"`
	Password  MePasswordCmd  `cmd:"" help:"Change your password"`
	Email     MeEmailCmd     `cmd:"" help:"Change your email address"`
	Groups    MeGroupsCmd    `cmd:"" help:"List your groups"`
	GroupKey  MeGroupKeyCmd  `cmd:"" name:"group-key" help:"Show the end-to-end key of a group, or make a new generation of it with --rekey"`
	ShareKeys MeShareKeysCmd `cmd:"" name:"share-keys" help:"Hand the end-to-end keys that you hold to the members and recipients waiting for them"`
	E2E       MeE2ECmd       `cmd:"" name:"e2e" help:"Manage your end-to-end key"`
	Sessions  MeSessionsCmd  `cmd:"" help:"List or remove your browser sessions"`
	Filters   MeFiltersCmd   `cmd:"" help:"Manage your saved filters of the file list"`
	TwoFA     MeTwoFACmd     `cmd:"" name:"2fa" help:"Manage your two-factor authentication"`
}

// rawText renders a JSON value of an answer on one line, "-" for none.
func rawText(v jsontext.Value) string {
	if len(v) == 0 || string(v) == "null" {
		return "-"
	}
	c := v.Clone()
	if err := c.Compact(); err != nil {
		return string(v)
	}
	return string(c)
}

// mePairs returns the rows of the account.
func mePairs(me services.Me, loc *time.Location) [][2]string {
	pending := "-"
	if me.PendingEmail != nil {
		pending = *me.PendingEmail + " (until " + tableTime(me.PendingEmailExpiresAt, loc) + ")"
	}
	return [][2]string{
		{"ID", idText(me.ID)},
		{"Email", me.Email},
		{"Display name", me.DisplayName},
		{"Role", me.Role},
		{"Language", me.Language},
		{"Time zone", me.Timezone},
		{"Theme", me.Theme},
		{"Groups", joinOrDash(groupNames(me.Groups))},
		{"Permissions", joinOrDash(me.Permissions)},
		{"Effective permissions", joinOrDash(effectivePermissions(me.EffectivePermissions, me.Permissions, me.GroupPermissions, me.Groups))},
		{"Request access", onOff(me.HasRequestAccess)},
		{"2FA", onOff(me.TOTPEnabled)},
		{"2FA required", onOff(me.TOTPRequired)},
		{"Recovery codes left", recoveryCodesText(me)},
		{"Must change password", onOff(me.MustChangePassword)},
		{"Pending email", pending},
		{"Upload last values", rawText(me.UploadLastValues)},
		{"List display", rawText(me.ListPreferences)},
		{"Storage", quotaText(me.Quota)},
	}
}

// recoveryCodesText renders the number of unused recovery codes, "-"
// without two-factor authentication.
func recoveryCodesText(me services.Me) string {
	if !me.TOTPEnabled {
		return "-"
	}
	return strconv.FormatInt(me.RecoveryCodesRemaining, 10)
}

// MeShowCmd shows the account.
type MeShowCmd struct {
	remoteCommand
}

// Run prints the account.
func (c *MeShowCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	me, _, err := b.GetMe(ctx)
	if err != nil {
		return err
	}
	return printItem(ctx, env, me, idText(me.ID), func(loc *time.Location) [][2]string { return mePairs(me, loc) })
}

// MeUpdateCmd changes the account.
type MeUpdateCmd struct {
	remoteCommand
	DisplayName *string `name:"display-name" placeholder:"NAME" help:"New display name"`
	Language    *string `placeholder:"CODE" help:"New language"`
	Timezone    *string `placeholder:"ZONE" help:"New time zone"`
	Theme       *string `placeholder:"auto|light|dark" enum:"auto,light,dark" help:"New theme"`
	Chips       *string `placeholder:"LIST" help:"Filter chips of the file lists, comma-separated (empty for the default chips; the names are listed above)"`
	Shortcuts   *bool   `negatable:"" help:"Enable or disable the keyboard shortcuts of the file lists"`
}

// Help returns the detailed help of me update: the names of the filter
// chips.
func (*MeUpdateCmd) Help() string {
	return "Filter chips (at most " + strconv.Itoa(services.MaxListChips) + "): " + strings.Join(services.ListChips, ", ") + "."
}

// Run sends the changes. A change of the list display reads the current
// display settings with their ETag first and sends all of them with
// If-Match, since the server replaces them as a whole.
func (c *MeUpdateCmd) Run(env *Env) error {
	ctx := context.Background()
	if c.DisplayName == nil && c.Language == nil && c.Timezone == nil && c.Theme == nil && c.Chips == nil && c.Shortcuts == nil {
		return argumentErrorf("nothing to change: give --display-name, --language, --timezone, --theme, --chips or --shortcuts")
	}
	var in services.MeUpdate
	setOptional(&in.DisplayName, c.DisplayName)
	setOptional(&in.Language, c.Language)
	setOptional(&in.Timezone, c.Timezone)
	setOptional(&in.Theme, c.Theme)
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	var etag int64
	if c.Chips != nil || c.Shortcuts != nil {
		me, tag, err := b.GetMe(ctx)
		if err != nil {
			return err
		}
		var prefs services.ListPreferences
		if len(me.ListPreferences) > 0 && string(me.ListPreferences) != "null" {
			if err := json.Unmarshal(me.ListPreferences, &prefs); err != nil {
				return modules.NewExitErrorf(modules.ExitExec, "the server sent list display settings that cannot be read: %v", err)
			}
		}
		if c.Chips != nil {
			prefs.Chips = splitList([]string{*c.Chips})
		}
		if c.Shortcuts != nil {
			prefs.ShortcutsEnabled = c.Shortcuts
		}
		in.ListPreferences = services.Value(prefs)
		etag = tag
	}
	me, err := b.UpdateMe(ctx, in, etag)
	if err != nil {
		return err
	}
	env.Text("Updated your account.")
	return printItem(ctx, env, me, idText(me.ID), func(loc *time.Location) [][2]string { return mePairs(me, loc) })
}

// MePasswordCmd changes the own password.
type MePasswordCmd struct {
	remoteCommand
	CurrentPasswordFile *string `name:"current-password-file" placeholder:"FILE|-" help:"File with your current password on its first line (default: ask on the terminal); it also serves as the re-authentication"`
	PasswordFile        *string `name:"password-file" placeholder:"FILE|-" help:"File with the new password on its first line (default: ask twice on the terminal)"`
	TOTPCode            *string `name:"totp-code" placeholder:"CODE" help:"Two-factor authentication code, for the re-authentication"`
}

func (c *MePasswordCmd) stdinArgs() []*string {
	return []*string{c.CurrentPasswordFile, c.PasswordFile}
}

// Run changes the password. The server removes every browser session of
// the account; the API keys stay valid.
func (c *MePasswordCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(&ReauthFlags{TOTPCode: c.TOTPCode})
	if err != nil {
		return err
	}
	var current, next string
	if c.CurrentPasswordFile != nil {
		current, err = readPasswordFile(env, *c.CurrentPasswordFile)
	} else if env.Interactive() {
		current, err = env.askSecret("Current password: ")
		err = cancelled(err)
	} else {
		err = argumentErrorf("give --current-password-file or run on a terminal")
	}
	if err != nil {
		return err
	}
	if current == "" {
		return argumentErrorf("the current password is required")
	}
	if c.PasswordFile != nil {
		next, err = readPasswordFile(env, *c.PasswordFile)
	} else if env.Interactive() {
		next, err = env.askNewPassword("New password")
	} else {
		err = argumentErrorf("give --password-file or run on a terminal")
	}
	if err != nil {
		return err
	}
	b.reauthPassword = current
	if err := b.ChangePassword(ctx, services.PasswordChange{
		CurrentPassword: services.Value(current), NewPassword: services.Value(next),
	}); err != nil {
		return err
	}
	env.Text("Changed your password. Your browser sessions were signed out; the API keys stay valid.")
	env.Quiet("changed")
	return env.JSON(map[string]bool{"changed": true})
}

// MeEmailCmd groups the commands on the change of the email address.
type MeEmailCmd struct {
	Change MeEmailChangeCmd `cmd:"" help:"Ask to change your email address; a verification code is sent to the new address"`
	Verify MeEmailVerifyCmd `cmd:"" help:"Confirm the change of your email address with the code sent to the new address"`
	Cancel MeEmailCancelCmd `cmd:"" help:"Cancel the pending change of your email address"`
}

// MeEmailChangeCmd asks to change the email address.
type MeEmailChangeCmd struct {
	remoteCommand
	Address string      `arg:"" placeholder:"ADDRESS" help:"New email address"`
	Reauth  ReauthFlags `embed:""`
}

func (c *MeEmailChangeCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run asks for the change; the server sends a verification code to the new
// address.
func (c *MeEmailChangeCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(&c.Reauth)
	if err != nil {
		return err
	}
	p, err := b.RequestEmailChange(ctx, c.Address)
	if err != nil {
		return err
	}
	if env.Mode == modules.OutputQuiet {
		env.Quiet(p.PendingEmail)
		return nil
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	env.Text("A verification code was sent to %s. Confirm it with \"me email verify\" or on the account security screen of the web until %s.",
		p.PendingEmail, tableTime(&p.ExpiresAt, loc))
	return env.JSONAt(p, loc)
}

// MeEmailVerifyCmd confirms the change of the email address.
type MeEmailVerifyCmd struct {
	remoteCommand
	Code *string `placeholder:"CODE" help:"Verification code from the mail sent to the new address (default: ask on the terminal)"`
}

// Run confirms the change with the code of --code or asked on the
// terminal, and prints the new address; -q prints the address and --json
// the account.
func (c *MeEmailVerifyCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	var code string
	if c.Code != nil {
		code = *c.Code
	} else {
		line, err := env.askSecret("Verification code: ")
		if err != nil {
			return cancelled(err)
		}
		code = line
	}
	if code = strings.TrimSpace(code); code == "" {
		return argumentErrorf("the verification code is empty")
	}
	me, err := b.VerifyEmailChange(ctx, code)
	if err != nil {
		return err
	}
	if env.Mode == modules.OutputQuiet {
		env.Quiet(me.Email)
		return nil
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	env.Text("Changed your email address to %s; it is also your login ID.", me.Email)
	return env.JSONAt(me, loc)
}

// MeEmailCancelCmd cancels the pending change of the email address.
type MeEmailCancelCmd struct {
	remoteCommand
}

// Run cancels the change.
func (c *MeEmailCancelCmd) Run(env *Env) error {
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	if err := b.CancelEmailChange(context.Background()); err != nil {
		return err
	}
	env.Text("Cancelled the change of your email address.")
	env.Quiet("cancelled")
	return env.JSON(map[string]bool{"cancelled": true})
}

// MeGroupsCmd lists the groups of the account.
type MeGroupsCmd struct {
	remoteCommand
}

// Run prints the groups: a table, the ids with -q, and the list with
// --json.
func (c *MeGroupsCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	list, err := b.ListMyGroups(ctx)
	if err != nil {
		return err
	}
	if env.Mode == modules.OutputQuiet {
		for _, g := range list.Items {
			env.Quiet(idText(g.ID))
		}
		return nil
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	if env.Mode == modules.OutputJSON {
		return env.JSONAt(list, loc)
	}
	rows := [][]string{{"ID", "NAME", "PERMISSIONS", "MEMBERS", "E2E KEY"}}
	for _, g := range list.Items {
		key := "-"
		if g.E2EKey != nil {
			key = g.E2EKey.Fingerprint
		}
		rows = append(rows, []string{idText(g.ID), g.Name, joinOrDash(g.Permissions), strconv.Itoa(len(g.Members)), key})
	}
	env.Table(rows)
	return nil
}

// MeSessionsCmd groups the commands on the browser sessions of the account.
type MeSessionsCmd struct {
	List   MeSessionsListCmd   `cmd:"" help:"List your browser sessions"`
	Revoke MeSessionsRevokeCmd `cmd:"" help:"Remove one browser session, or every one with --all (the API keys stay valid)"`
}

// MeSessionsListCmd lists the browser sessions.
type MeSessionsListCmd struct {
	remoteCommand
}

// Run prints the sessions.
func (c *MeSessionsListCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	list, err := b.ListMySessions(ctx)
	if err != nil {
		return err
	}
	return printSessions(ctx, env, list)
}

// MeSessionsRevokeCmd removes browser sessions.
type MeSessionsRevokeCmd struct {
	remoteCommand
	ID  string `arg:"" optional:"" placeholder:"ID" help:"ID of the session"`
	All bool   `help:"Remove every browser session of your account"`
	Yes bool   `short:"y" help:"Do not ask for confirmation"`
}

// Run removes the session of ID, or every session with --all, after the
// confirmation.
func (c *MeSessionsRevokeCmd) Run(env *Env) error {
	ctx := context.Background()
	if (c.ID == "") == !c.All {
		return argumentErrorf("give ID or --all")
	}
	var id int64
	if c.ID != "" {
		var ok bool
		if id, ok = parseID(c.ID); !ok {
			return argumentErrorf("invalid ID %q: give the number of the session", c.ID)
		}
	}
	b, err := env.remoteBackend(nil)
	if err != nil {
		return err
	}
	if c.All {
		if err := env.confirm(c.Yes, "Sign out every browser session of your account?"); err != nil {
			return err
		}
		if err := b.RevokeMySessions(ctx); err != nil {
			return err
		}
		env.Text("Removed every browser session of your account.")
		env.Quiet("revoked")
		return env.JSON(map[string]bool{"revoked": true})
	}
	if err := env.confirm(c.Yes, "Sign out the browser session "+c.ID+"?"); err != nil {
		return err
	}
	if err := b.RevokeMySession(ctx, id); err != nil {
		return err
	}
	env.Text("Removed the browser session %d.", id)
	env.Quiet(idText(id))
	return env.JSON(map[string]int64{"revoked": id})
}
