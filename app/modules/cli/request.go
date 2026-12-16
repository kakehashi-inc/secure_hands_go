package cli

import (
	"context"
	"net/url"
	"strconv"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/services"
)

// RequestCmd groups the commands on the file request links, through which
// anyone who knows the URL of a link sends files.
type RequestCmd struct {
	List           RequestListCmd           `cmd:"" help:"List the file request links"`
	Show           RequestShowCmd           `cmd:"" help:"Show a file request link"`
	Create         RequestCreateCmd         `cmd:"" help:"Create a file request link, through which anyone who knows its URL sends files"`
	Edit           RequestEditCmd           `cmd:"" help:"Change the title, note, expiration, limits, encryption or access password of a link"`
	Delete         RequestDeleteCmd         `cmd:"" help:"Delete a link; it can be restored during the grace period"`
	Restore        RequestRestoreCmd        `cmd:"" help:"Restore a deleted link during the grace period"`
	URL            RequestURLCmd            `cmd:"" name:"url" help:"Print the URL of a link"`
	RegenerateLink RequestRegenerateLinkCmd `cmd:"" name:"regenerate-link" help:"Give a link a new URL; the old one stops working"`
	ReissueLinks   RequestReissueLinksCmd   `cmd:"" name:"reissue-links" help:"Give new URLs to the links of a user, a group, the shared area or all of them (local mode only)"`
	Files          RequestFilesCmd          `cmd:"" help:"List the files received through a link"`
	Received       RequestReceivedCmd       `cmd:"" help:"List the received files across the links, including those whose link was deleted"`
	Zip            RequestZipCmd            `cmd:"" help:"Download received files of a link as one ZIP archive"`
	Members        RequestMembersCmd        `cmd:"" help:"Add and remove the members (users and groups) of a link, or list them"`
	Recipients     RequestRecipientsCmd     `cmd:"" help:"List who receives the end-to-end key of a link and whether they hold it (remote mode only)"`
	ShareKeys      RequestShareKeysCmd      `cmd:"" name:"share-keys" help:"Hand the end-to-end key of a link to the recipients waiting for it (remote mode only)"`
	Rekey          RequestRekeyCmd          `cmd:"" help:"Make a new end-to-end key for links; files received so far keep their key (remote mode only)"`
	MoveToShared   RequestMoveToSharedCmd   `cmd:"" name:"move-to-shared" help:"Move a link to the shared area"`
	SetOwner       RequestSetOwnerCmd       `cmd:"" name:"set-owner" help:"Give a link to a user or a group"`
	MyFiles        RequestMyFilesCmd        `cmd:"" name:"my-files" help:"List, download, rename, comment on, delete and restore the files you sent to a link (needs neither --remote nor an API key)"`
}

// Messages of the request commands.
const (
	localReceiverMessage = "the local mode needs --to-user for the user who receives the received files"
	e2eRemoteMessage     = "end-to-end encryption requires --remote"
)

// requestID reads the ID argument of a link.
func requestID(arg string) (int64, error) {
	id, ok := parseID(arg)
	if !ok {
		return 0, argumentErrorf("invalid ID %q: give the number of the link", arg)
	}
	return id, nil
}

// requestStatus renders the status of a link, with "rekey suggested" when
// its end-to-end key should be made again.
func requestStatus(r services.FileRequest) string {
	if r.E2ERekeySuggestedAt != nil {
		return r.Status + ", rekey suggested"
	}
	return r.Status
}

// requestLimitText renders a limit of a link: unlimited for none, else
// render of the value.
func requestLimitText(v *int64, render func(int64) string) string {
	if v == nil {
		return "unlimited"
	}
	return render(*v)
}

// requestPairs returns the rows of one link.
func requestPairs(r services.FileRequest, loc *time.Location) [][2]string {
	rows := [][2]string{
		{"ID", idText(r.ID)},
		{"Title", r.Title},
		{"Note", valueOrDash(r.Note)},
		{"URL", r.URL},
		{"Owner", ownerText(r.OwnerKind, r.OwnerUser, r.OwnerGroup)},
		{"Created by", refText(r.CreatedByUser)},
		{"Shared by", refText(r.SharedByUser)},
		{"Access password", onOff(r.HasPassword)},
		{"Server encryption", onOff(r.ServerEncryption)},
		{"End-to-end encryption", onOff(r.E2E)},
		{"Expires", expiresText(r.ExpiresAt, loc)},
		{"Max files", requestLimitText(r.MaxFiles, idText)},
		{"Max file size", requestLimitText(r.MaxFileBytes, func(n int64) string { return formatBytes(uint64(max(0, n))) })},
		{"Received", strconv.FormatInt(r.ReceivedCount, 10)},
		{"Status", requestStatus(r)},
		{"Created", tableTime(&r.CreatedAt, loc)},
		{"Updated", tableTime(&r.UpdatedAt, loc)},
	}
	if r.DeletedAt != nil {
		rows = append(rows, [2]string{"Deleted", tableTime(r.DeletedAt, loc)})
	}
	return rows
}

// printRequest prints one link: its rows, the ID with -q, and the link
// with --json.
func printRequest(ctx context.Context, env *Env, r services.FileRequest) error {
	return printItem(ctx, env, r, idText(r.ID), func(loc *time.Location) [][2]string { return requestPairs(r, loc) })
}

// printRequestDone prints a link after an operation: text, the ID with -q
// and the link with --json.
func printRequestDone(ctx context.Context, env *Env, r services.FileRequest, text string) error {
	env.Text("%s", text)
	env.Quiet(idText(r.ID))
	if env.Mode != modules.OutputJSON {
		return nil
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	return env.JSONAt(r, loc)
}

// RequestListCmd lists the links.
type RequestListCmd struct {
	Scope          *string   `placeholder:"all|mine|group|member|shared|others" enum:"all,mine,group,member,shared,others" help:"Which links: all that you see (default), your own, those of your groups, those you are a member of, the shared area, or those of others"`
	OwnerGroup     *string   `name:"owner-group" placeholder:"GROUP" help:"Only the links of this group, a name or ID"`
	RekeySuggested bool      `name:"rekey-suggested" help:"Only the links whose end-to-end key should be made again"`
	Sort           *string   `placeholder:"KEY" enum:"created,expires,title" help:"Sort by created (default), expires or title"`
	Order          *string   `placeholder:"asc|desc" enum:"asc,desc" help:"Sort order (default: desc for created, asc for the others)"`
	Page           PageFlags `embed:""`
}

// checkLocalScope rejects the scopes that need an account in the local
// mode, which has none and belongs to no group.
func (c *RequestListCmd) checkLocalScope() error {
	switch {
	case c.Scope == nil:
	case *c.Scope == "mine" || *c.Scope == "member":
		return argumentErrorf("--scope %s needs --remote: the local mode has no links of its own", *c.Scope)
	case *c.Scope == "group" && c.OwnerGroup == nil:
		return argumentErrorf("--scope group in the local mode needs --owner-group GROUP: the local mode belongs to no group")
	}
	return nil
}

// Run prints the links that match the conditions.
func (c *RequestListCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	if b.Mode() == ModeLocal {
		if err := c.checkLocalScope(); err != nil {
			return err
		}
	}
	q := url.Values{}
	for _, v := range []struct {
		name string
		v    *string
	}{{"scope", c.Scope}, {"sort", c.Sort}, {"order", c.Order}} {
		if v.v != nil {
			q.Set(v.name, *v.v)
		}
	}
	if c.RekeySuggested {
		q.Set("rekey_suggested", "true")
	}
	if c.OwnerGroup != nil {
		id, err := b.GroupID(ctx, *c.OwnerGroup)
		if err != nil {
			return err
		}
		q.Set("owner_group_id", strconv.FormatInt(id, 10))
	}
	p, err := fetchPages(c.Page, func(limit int, cursor string, total bool) (page[services.FileRequest], error) {
		query := pageQuery(limit, cursor, total)
		for k, v := range q {
			query[k] = v
		}
		res, err := b.ListFileRequests(ctx, query)
		return page[services.FileRequest](res), err
	})
	if err != nil {
		return err
	}
	return printPage(ctx, env, p, []string{"ID", "TITLE", "RECEIVED", "EXPIRES", "OWNER", "STATUS"},
		func(r services.FileRequest, loc *time.Location) []string {
			return []string{idText(r.ID), r.Title, strconv.FormatInt(r.ReceivedCount, 10), expiresText(r.ExpiresAt, loc),
				ownerText(r.OwnerKind, r.OwnerUser, r.OwnerGroup), requestStatus(r)}
		}, func(r services.FileRequest) int64 { return r.ID })
}

// RequestShowCmd shows a link.
type RequestShowCmd struct {
	ID string `arg:"" placeholder:"ID" help:"ID of the link"`
}

// Run prints the link.
func (c *RequestShowCmd) Run(env *Env) error {
	ctx := context.Background()
	id, err := requestID(c.ID)
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	r, err := b.GetFileRequest(ctx, id)
	if err != nil {
		return err
	}
	return printRequest(ctx, env, r)
}

// RequestURLCmd prints the URL of a link.
type RequestURLCmd struct {
	ID string `arg:"" placeholder:"ID" help:"ID of the link"`
}

// Run prints the URL (--json: {id, url}).
func (c *RequestURLCmd) Run(env *Env) error {
	id, err := requestID(c.ID)
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	r, err := b.GetFileRequest(context.Background(), id)
	if err != nil {
		return err
	}
	env.Text("%s", r.URL)
	env.Quiet(r.URL)
	return env.JSON(map[string]any{"id": r.ID, "url": r.URL})
}

// RequestLimitFlags are the limits of the files that a link accepts.
type RequestLimitFlags struct {
	MaxFiles          *int64  `name:"max-files" placeholder:"N" help:"Most files the link accepts (default: the setting requests.max_files)"`
	UnlimitedFiles    bool    `name:"unlimited-files" help:"Accept any number of files (administrators only)"`
	MaxFileSize       *string `name:"max-file-size" placeholder:"SIZE" help:"Largest file the link accepts, such as 2GiB (default: the setting requests.max_file_bytes)"`
	UnlimitedFileSize bool    `name:"unlimited-file-size" help:"Accept files up to the largest size of the site (administrators only)"`
}

// check checks that at most one limit of the number and one of the size
// are given.
func (f *RequestLimitFlags) check() error {
	switch {
	case f.MaxFiles != nil && f.UnlimitedFiles:
		return argumentErrorf("give only one of --max-files and --unlimited-files")
	case f.MaxFileSize != nil && f.UnlimitedFileSize:
		return argumentErrorf("give only one of --max-file-size and --unlimited-file-size")
	}
	return nil
}

// given reports whether a limit is given.
func (f *RequestLimitFlags) given() bool {
	return f.MaxFiles != nil || f.UnlimitedFiles || f.MaxFileSize != nil || f.UnlimitedFileSize
}

// maxFileBytes reads --max-file-size; nil when it is not given.
func (f *RequestLimitFlags) maxFileBytes() (*int64, error) {
	if f.MaxFileSize == nil {
		return nil, nil
	}
	n, err := parseSize("--max-file-size", *f.MaxFileSize)
	if err != nil {
		return nil, err
	}
	return &n, nil
}

// RequestOwnerFlags choose the owner of a new link.
type RequestOwnerFlags struct {
	Owner      *string `placeholder:"USER" help:"Owner of the new link, an email address or ID (local mode only)"`
	Shared     bool    `help:"Put the new link in the shared area"`
	OwnerGroup *string `name:"owner-group" placeholder:"GROUP" help:"Group that owns the new link, a name or ID"`
}

// RequestCreateCmd creates a link.
type RequestCreateCmd struct {
	Title            string            `arg:"" placeholder:"TITLE" help:"Title of the link, shown on its page (1 to 200 characters)"`
	Note             *string           `placeholder:"TEXT" help:"Note shown on the page of the link (up to 2000 characters)"`
	Expiry           ExpiryFlags       `embed:""`
	Limits           RequestLimitFlags `embed:""`
	ServerEncryption *bool             `name:"server-encryption" negatable:"" help:"Encrypt the received files on the server, or not (default: the policy of the site)"`
	E2E              *bool             `name:"e2e" negatable:"" help:"Receive the files with end-to-end encryption, or not (end-to-end encryption needs --remote)"`
	PasswordFile     *string           `name:"password-file" placeholder:"FILE|-" help:"File with the access password of the link on its first line"`
	Owner            RequestOwnerFlags `embed:""`
	Member           []string          `placeholder:"USER" help:"Members of the link (email address or ID), repeated or comma-separated"`
	MemberGroup      []string          `name:"member-group" placeholder:"GROUP" help:"Groups whose members become members of the link (name or ID), repeated"`
}

func (c *RequestCreateCmd) stdinArgs() []*string {
	return []*string{c.PasswordFile}
}

// Run creates the link with its members in one operation and prints it.
// The expiration and the limits left out take the settings of the site;
// end-to-end encryption needs --remote.
func (c *RequestCreateCmd) Run(env *Env) error {
	ctx := context.Background()
	if err := c.Expiry.check(); err != nil {
		return err
	}
	if err := c.Limits.check(); err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	if c.E2E != nil && *c.E2E && b.Mode() == ModeLocal {
		return argumentErrorf("%s", e2eRemoteMessage)
	}
	in := services.FileRequestCreate{Title: services.Value(c.Title)}
	setOptional(&in.Note, c.Note)
	switch {
	case c.Expiry.ExpiresIn != nil:
		secs, err := c.Expiry.expiresIn()
		if err != nil {
			return err
		}
		in.ExpiresIn = services.Value(secs)
	case c.Expiry.ExpiresAt != nil:
		at, err := c.Expiry.expiresAt(ctx, env)
		if err != nil {
			return err
		}
		in.ExpiresAt = services.Value(at)
	case c.Expiry.NoExpiry:
		in.NoExpiry = services.Value(true)
	}
	setOptional(&in.MaxFiles, c.Limits.MaxFiles)
	if c.Limits.UnlimitedFiles {
		in.UnlimitedFiles = services.Value(true)
	}
	size, err := c.Limits.maxFileBytes()
	if err != nil {
		return err
	}
	setOptional(&in.MaxFileBytes, size)
	if c.Limits.UnlimitedFileSize {
		in.UnlimitedFileBytes = services.Value(true)
	}
	setOptional(&in.ServerEncryption, c.ServerEncryption)
	setOptional(&in.E2E, c.E2E)
	if c.PasswordFile != nil {
		p, err := readPasswordFile(env, *c.PasswordFile)
		if err != nil {
			return err
		}
		in.Password = services.Value(p)
	}
	err = applyOwner(ctx, b, OwnerFlags(c.Owner), "link", func(userID int64, shared bool, groupID *int64) {
		in.OwnerUserID = userID
		if shared {
			in.Shared = services.Value(true)
		}
		setOptional(&in.OwnerGroupID, groupID)
	})
	if err != nil {
		return err
	}
	if err := c.members(ctx, b, &in); err != nil {
		return err
	}
	var waiting []int64
	if rb, ok := b.(*RemoteBackend); ok && c.E2E != nil && *c.E2E {
		keys := newE2EKeys(env, rb, nil)
		plan, err := createPlan(ctx, keys, in)
		if err != nil {
			return err
		}
		key, w, err := newLinkKey(ctx, keys, plan)
		if err != nil {
			return err
		}
		in.E2EKey, waiting = services.Value(key), w
	}
	r, err := b.CreateFileRequest(ctx, in)
	if err != nil {
		return err
	}
	if err := printRequest(ctx, env, r); err != nil {
		return err
	}
	if in.E2EKey.Present() {
		printWaiting(env, waiting, in.MemberUserIDs.Present() || in.MemberEmails.Present() || in.Shared.Present())
	}
	return nil
}

// members sets the members of --member (email addresses and ids as given)
// and --member-group (resolved to ids) on in.
func (c *RequestCreateCmd) members(ctx context.Context, b Backend, in *services.FileRequestCreate) error {
	var emails []string
	var ids, groups []int64
	for _, u := range splitList(c.Member) {
		email, id, err := parseUserArg(u)
		if err != nil {
			return err
		}
		if id != 0 {
			ids = append(ids, id)
		} else {
			emails = append(emails, email)
		}
	}
	for _, g := range c.MemberGroup {
		id, err := b.GroupID(ctx, g)
		if err != nil {
			return err
		}
		groups = append(groups, id)
	}
	if len(ids) > 0 {
		in.MemberUserIDs = services.Value(ids)
	}
	if len(emails) > 0 {
		in.MemberEmails = services.Value(emails)
	}
	if len(groups) > 0 {
		in.MemberGroupIDs = services.Value(groups)
	}
	return nil
}

// RequestEditCmd changes the settings of a link.
type RequestEditCmd struct {
	ID               string            `arg:"" placeholder:"ID" help:"ID of the link"`
	Title            *string           `placeholder:"TITLE" help:"New title"`
	Note             *string           `placeholder:"TEXT" help:"New note (empty to remove it)"`
	Expiry           ExpiryFlags       `embed:""`
	Limits           RequestLimitFlags `embed:""`
	ServerEncryption *bool             `name:"server-encryption" negatable:"" help:"Encrypt the files received from now on, or not"`
	E2E              *bool             `name:"e2e" negatable:"" help:"Receive the files from now on with end-to-end encryption, or not (end-to-end encryption needs --remote)"`
	PasswordFile     *string           `name:"password-file" placeholder:"FILE|-" help:"File with the new access password on its first line; uploads in progress go on"`
	NoPassword       bool              `name:"no-password" help:"Remove the access password"`
}

func (c *RequestEditCmd) stdinArgs() []*string {
	return []*string{c.PasswordFile}
}

// Run applies the changes given and prints the link: --no-expiry removes
// the expiration, --unlimited-files and --unlimited-file-size the limits.
func (c *RequestEditCmd) Run(env *Env) error {
	ctx := context.Background()
	id, err := requestID(c.ID)
	if err != nil {
		return err
	}
	if err := c.Expiry.check(); err != nil {
		return err
	}
	if err := c.Limits.check(); err != nil {
		return err
	}
	switch {
	case c.PasswordFile != nil && c.NoPassword:
		return argumentErrorf("give only one of --password-file and --no-password")
	case c.Title == nil && c.Note == nil && c.Expiry.count() == 0 && !c.Limits.given() && c.ServerEncryption == nil &&
		c.E2E == nil && c.PasswordFile == nil && !c.NoPassword:
		return argumentErrorf("give at least one change: --title, --note, the expiration, the limits, the encryption or the password")
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	if c.E2E != nil && *c.E2E && b.Mode() == ModeLocal {
		return argumentErrorf("%s", e2eRemoteMessage)
	}
	var in services.FileRequestUpdate
	setOptional(&in.Title, c.Title)
	setOptional(&in.Note, c.Note)
	switch {
	case c.Expiry.ExpiresIn != nil:
		secs, err := c.Expiry.expiresIn()
		if err != nil {
			return err
		}
		in.ExpiresIn = services.Value(secs)
	case c.Expiry.ExpiresAt != nil:
		at, err := c.Expiry.expiresAt(ctx, env)
		if err != nil {
			return err
		}
		in.ExpiresAt = services.Value(at)
	case c.Expiry.NoExpiry:
		in.ExpiresAt = services.Null[i18n.UTCTime]()
	}
	setOptional(&in.MaxFiles, c.Limits.MaxFiles)
	if c.Limits.UnlimitedFiles {
		in.MaxFiles = services.Null[int64]()
	}
	size, err := c.Limits.maxFileBytes()
	if err != nil {
		return err
	}
	setOptional(&in.MaxFileBytes, size)
	if c.Limits.UnlimitedFileSize {
		in.MaxFileBytes = services.Null[int64]()
	}
	setOptional(&in.ServerEncryption, c.ServerEncryption)
	setOptional(&in.E2E, c.E2E)
	var waiting []int64
	turnedOn := false
	if rb, ok := b.(*RemoteBackend); ok && c.E2E != nil && *c.E2E {
		if waiting, turnedOn, err = c.linkKey(ctx, env, rb, id, &in); err != nil {
			return err
		}
	}
	switch {
	case c.PasswordFile != nil:
		p, err := readPasswordFile(env, *c.PasswordFile)
		if err != nil {
			return err
		}
		in.Password = services.Value(p)
	case c.NoPassword:
		in.Password = services.Null[string]()
	}
	r, err := b.UpdateFileRequest(ctx, id, in)
	if err != nil {
		return err
	}
	if err := printRequest(ctx, env, r); err != nil {
		return err
	}
	if turnedOn {
		printWaiting(env, waiting, true)
	}
	return nil
}

// linkKey sets on in a new key of the link with id for --e2e, which the
// server installs only when it turns end-to-end encryption on, and
// returns the groups left waiting for a share with whether the key turns
// it on.
func (c *RequestEditCmd) linkKey(ctx context.Context, env *Env, b *RemoteBackend, id int64, in *services.FileRequestUpdate) ([]int64, bool, error) {
	r, err := b.GetFileRequest(ctx, id)
	if err != nil {
		return nil, false, err
	}
	keys := newE2EKeys(env, b, nil)
	plan, err := editPlan(ctx, keys, r)
	if err != nil {
		return nil, false, err
	}
	key, waiting, err := newLinkKey(ctx, keys, plan)
	if err != nil {
		return nil, false, err
	}
	in.E2EKey = services.Value(key)
	return waiting, !r.E2E, nil
}

// RequestDeleteCmd deletes a link.
type RequestDeleteCmd struct {
	ID            string  `arg:"" placeholder:"ID" help:"ID of the link"`
	Received      *string `placeholder:"delete|move" enum:"delete,move" help:"What to do with the received files of the link (required when it has any): delete them with it, or move them to you (in the local mode to --to-user) as received files without a link"`
	ToUser        *string `name:"to-user" placeholder:"USER" help:"User who receives the received files with --received move (local mode only, and required there)"`
	AcceptE2ELoss bool    `name:"accept-e2e-loss" help:"Accept that moved end-to-end encrypted files which the user who receives them cannot read become unreadable"`
	Yes           bool    `short:"y" help:"Do not ask for confirmation"`
}

// check checks --to-user for the mode of env: the local mode, which has no
// user of its own, needs it to move the received files; the remote mode
// moves them to the API key owner and does not take it.
func (c *RequestDeleteCmd) check(env *Env) error {
	move := c.Received != nil && *c.Received == services.ReceivedMove
	switch {
	case env.Conn.Remote && c.ToUser != nil:
		return argumentErrorf("--to-user can be used only in the local mode: the received files move to the owner of the API key")
	case c.ToUser != nil && !move:
		return argumentErrorf("--to-user can be used only with --received move")
	case !env.Conn.Remote && move && c.ToUser == nil:
		return argumentErrorf("%s", localReceiverMessage)
	}
	return nil
}

// Run deletes the link after the confirmation.
func (c *RequestDeleteCmd) Run(env *Env) error {
	ctx := context.Background()
	id, err := requestID(c.ID)
	if err != nil {
		return err
	}
	if err := c.check(env); err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	in := services.FileRequestDelete{AcceptE2ELoss: c.AcceptE2ELoss}
	if c.Received != nil {
		in.Received = *c.Received
	}
	if c.ToUser != nil {
		if in.ReceiverUserID, err = b.UserID(ctx, *c.ToUser); err != nil {
			return err
		}
	}
	question := "Delete the link " + idText(id) + "?"
	if in.Received == services.ReceivedDelete {
		question = "Delete the link " + idText(id) + " and its received files?"
	}
	if err := env.confirm(c.Yes, question); err != nil {
		return err
	}
	if err := b.DeleteFileRequest(ctx, id, in); err != nil {
		return err
	}
	env.Text("Deleted link %d.", id)
	env.Quiet(idText(id))
	return env.JSON(map[string]int64{"deleted": id})
}

// RequestRestoreCmd restores a deleted link.
type RequestRestoreCmd struct {
	ID string `arg:"" placeholder:"ID" help:"ID of the link"`
}

// Run restores the link, with the received files deleted together with
// it.
func (c *RequestRestoreCmd) Run(env *Env) error {
	ctx := context.Background()
	id, err := requestID(c.ID)
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	r, err := b.RestoreFileRequest(ctx, id)
	if err != nil {
		return err
	}
	return printRequestDone(ctx, env, r, "Restored link "+idText(r.ID)+".")
}

// RequestRegenerateLinkCmd gives a link a new URL.
type RequestRegenerateLinkCmd struct {
	ID string `arg:"" placeholder:"ID" help:"ID of the link"`
}

// Run gives the link a new URL and prints it (-q: the URL; --json: the
// link); the uploads in progress through the old URL are cancelled.
func (c *RequestRegenerateLinkCmd) Run(env *Env) error {
	ctx := context.Background()
	id, err := requestID(c.ID)
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	r, err := b.RegenerateFileRequestLink(ctx, id)
	if err != nil {
		return err
	}
	env.Text("New URL of link %d: %s", r.ID, r.URL)
	env.Quiet(r.URL)
	if env.Mode != modules.OutputJSON {
		return nil
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	return env.JSONAt(r, loc)
}

// RequestMoveToSharedCmd moves a link to the shared area.
type RequestMoveToSharedCmd struct {
	ID            string `arg:"" placeholder:"ID" help:"ID of the link"`
	AcceptE2ELoss bool   `name:"accept-e2e-loss" help:"Accept that nobody can read the end-to-end encrypted files of the link afterwards"`
}

// Run moves the link.
func (c *RequestMoveToSharedCmd) Run(env *Env) error {
	ctx := context.Background()
	id, err := requestID(c.ID)
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	var in services.MoveToShared
	if c.AcceptE2ELoss {
		in.AcceptE2ELoss = services.Value(true)
	}
	r, err := b.MoveFileRequestToShared(ctx, id, in)
	if err != nil {
		return err
	}
	return printRequestDone(ctx, env, r, "Moved link "+idText(r.ID)+" to the shared area.")
}

// RequestSetOwnerCmd gives a link to a user or a group.
type RequestSetOwnerCmd struct {
	ID            string  `arg:"" placeholder:"ID" help:"ID of the link"`
	User          *string `arg:"" optional:"" placeholder:"USER" help:"New owner, an email address or ID (or give --owner-group)"`
	OwnerGroup    *string `name:"owner-group" placeholder:"GROUP" help:"Give the link to this group, a name or ID"`
	AcceptE2ELoss bool    `name:"accept-e2e-loss" help:"Accept that nobody can read the end-to-end encrypted files of the link afterwards"`
}

// Run transfers the link.
func (c *RequestSetOwnerCmd) Run(env *Env) error {
	ctx := context.Background()
	id, err := requestID(c.ID)
	if err != nil {
		return err
	}
	if (c.User == nil) == (c.OwnerGroup == nil) {
		return argumentErrorf("give the new owner: USER or --owner-group, not both")
	}
	var in services.FileRequestTransfer
	if c.User != nil {
		email, uid, err := parseUserArg(*c.User)
		if err != nil {
			return err
		}
		if uid != 0 {
			in.OwnerUserID = services.Value(uid)
		} else {
			in.OwnerEmail = services.Value(email)
		}
	}
	if c.AcceptE2ELoss {
		in.AcceptE2ELoss = services.Value(true)
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	if c.OwnerGroup != nil {
		gid, err := b.GroupID(ctx, *c.OwnerGroup)
		if err != nil {
			return err
		}
		in.OwnerGroupID = services.Value(gid)
	}
	r, err := b.TransferFileRequest(ctx, id, in)
	if err != nil {
		return err
	}
	return printRequestDone(ctx, env, r, "Gave link "+idText(r.ID)+" to "+ownerText(r.OwnerKind, r.OwnerUser, r.OwnerGroup))
}
