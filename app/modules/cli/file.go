package cli

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/services"
)

// FileCmd groups the commands on the files.
type FileCmd struct {
	List            FileListCmd            `cmd:"" help:"List the files"`
	Show            FileShowCmd            `cmd:"" help:"Show a file"`
	Upload          FileUploadCmd          `cmd:"" help:"Send files; folders are skipped"`
	Download        FileDownloadCmd        `cmd:"" help:"Download a file by its ID or by its download link"`
	Edit            FileEditCmd            `cmd:"" help:"Change the name, expiration, download limit or password of a file"`
	Replace         FileReplaceCmd         `cmd:"" help:"Replace the content of a file; its download link stays the same"`
	Duplicate       FileDuplicateCmd       `cmd:"" help:"Copy a file into a new file with links of its own"`
	Delete          FileDeleteCmd          `cmd:"" help:"Delete files; they can be restored during the grace period"`
	Restore         FileRestoreCmd         `cmd:"" help:"Restore deleted files during the grace period"`
	MoveToShared    FileMoveToSharedCmd    `cmd:"" name:"move-to-shared" help:"Move files to the shared area"`
	SetOwner        FileSetOwnerCmd        `cmd:"" name:"set-owner" help:"Give files to a user or a group"`
	Hotlink         FileHotlinkCmd         `cmd:"" help:"Create or delete the hotlink of a file"`
	RegenerateLinks FileRegenerateLinksCmd `cmd:"" name:"regenerate-links" help:"Issue new links for a file; the old ones stop working"`
	ReissueLinks    FileReissueLinksCmd    `cmd:"" name:"reissue-links" help:"Give new links to the files of a user, a group, the shared area or all of them (local mode only)"`
	URL             FileURLCmd             `cmd:"" name:"url" help:"Print the links of files, or write the QR code of one"`
	Zip             FileZipCmd             `cmd:"" help:"Download files as one ZIP archive"`
}

// fileID reads the ID argument of a file.
func fileID(arg string) (int64, error) {
	id, ok := parseID(arg)
	if !ok {
		return 0, argumentErrorf("invalid ID %q: give the number of the file", arg)
	}
	return id, nil
}

// fileIDs reads the ID arguments of files.
func fileIDs(args []string) ([]int64, error) {
	ids := make([]int64, 0, len(args))
	for _, a := range args {
		id, err := fileID(a)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// ownerLabel renders the owner of a file: the user, "group:<name>",
// "shared", or "(deleted) ..." for a deleted user or group.
func ownerLabel(f services.File) string {
	return ownerText(f.OwnerKind, f.OwnerUser, f.OwnerGroup)
}

// ownerText renders an owner of the kind kind: the user, "group:<name>",
// the kind itself without a user or a group, and "(deleted) ..." for a
// deleted user or group.
func ownerText(kind string, user *services.UserRef, group *services.GroupRef) string {
	switch {
	case user != nil:
		return userLabel(*user)
	case group != nil:
		s := "group:" + group.Name
		if group.Deleted {
			s = "(deleted) " + s
		}
		return s
	}
	return kind
}

// fileFlags renders the flags of a file: P password, S server-side
// encryption, E end-to-end encryption, H hotlink; "-" for none.
func fileFlags(f services.File) string {
	var b strings.Builder
	for _, flag := range []struct {
		on     bool
		letter string
	}{{f.HasPassword, "P"}, {f.ServerEncryption, "S"}, {f.E2E, "E"}, {f.HotlinkURL != nil, "H"}} {
		if flag.on {
			b.WriteString(flag.letter)
		}
	}
	return valueOrDash(b.String())
}

// downloadsText renders the downloads of a file: the count and what is
// left.
func downloadsText(f services.File) string {
	if f.Downloads == nil {
		return strconv.FormatInt(f.DownloadCount, 10) + " (unlimited)"
	}
	return fmt.Sprintf("%d (%d left)", f.DownloadCount, *f.Downloads)
}

// expiresText renders the expiration of a file, "never" for none.
func expiresText(t *i18n.UTCTime, loc *time.Location) string {
	if t == nil {
		return "never"
	}
	return tableTime(t, loc)
}

// refText renders a user reference, "-" for none.
func refText(ref *services.UserRef) string {
	if ref == nil {
		return "-"
	}
	return userLabel(*ref)
}

// stringOrDash renders an optional string, "-" for none.
func stringOrDash(s *string) string {
	if s == nil {
		return "-"
	}
	return valueOrDash(*s)
}

// filePairs returns the rows of one file.
func filePairs(f services.File, loc *time.Location) [][2]string {
	comment := stringOrDash(f.Comment)
	if f.E2EComment != nil {
		comment = encryptedCell
	}
	rows := [][2]string{
		{"ID", idText(f.ID)},
		{"Name", nameCell(f)},
		{"Size", formatBytes(uint64(max(0, f.Size)))},
		{"Content type", f.ContentType},
		{"Type", f.TypeCategory},
		{"Owner", ownerLabel(f)},
		{"Uploaded by", refText(f.UploadedByUser)},
		{"Shared by", refText(f.SharedByUser)},
		{"Password", onOff(f.HasPassword)},
		{"Server encryption", onOff(f.ServerEncryption)},
		{"End-to-end encryption", onOff(f.E2E)},
		{"Expires", expiresText(f.ExpiresAt, loc)},
		{"Downloads", downloadsText(f)},
		{"Page URL", stringOrDash(f.ShareURL)},
		{"Direct URL", stringOrDash(f.DirectURL)},
		{"Hotlink URL", stringOrDash(f.HotlinkURL)},
		{"Comment", comment},
		{"Created", tableTime(&f.CreatedAt, loc)},
		{"Updated", tableTime(&f.UpdatedAt, loc)},
	}
	if f.DeletedAt != nil {
		rows = append(rows, [2]string{"Deleted", tableTime(f.DeletedAt, loc)})
	}
	return rows
}

// printFile prints one file: its rows, the ID with -q, and the file with
// --json.
func printFile(ctx context.Context, env *Env, f services.File) error {
	return printItem(ctx, env, f, idText(f.ID), func(loc *time.Location) [][2]string { return filePairs(f, loc) })
}

// ExpiryFlags are the expiration of a file or a link.
type ExpiryFlags struct {
	ExpiresIn *string `name:"expires-in" placeholder:"D" help:"Expire after this time: an integer followed by d, h or m, such as 14d"`
	ExpiresAt *string `name:"expires-at" placeholder:"T" help:"Expire at this time: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (the end of the day), without an offset in the time zone of the dates shown"`
	NoExpiry  bool    `name:"no-expiry" help:"Never expire"`
}

// count returns how many expiration arguments are given.
func (f *ExpiryFlags) count() int {
	n := 0
	for _, set := range []bool{f.ExpiresIn != nil, f.ExpiresAt != nil, f.NoExpiry} {
		if set {
			n++
		}
	}
	return n
}

// check checks that at most one expiration argument is given.
func (f *ExpiryFlags) check() error {
	if f.count() > 1 {
		return argumentErrorf("give only one of --expires-in, --expires-at and --no-expiry")
	}
	return nil
}

// expiresAt reads --expires-at in the time zone of the dates of env.
func (f *ExpiryFlags) expiresAt(ctx context.Context, env *Env) (i18n.UTCTime, error) {
	loc, err := env.Location(ctx)
	if err != nil {
		return i18n.UTCTime{}, err
	}
	at, err := parseExpiry("--expires-at", *f.ExpiresAt, loc)
	if err != nil {
		return i18n.UTCTime{}, err
	}
	return i18n.NewUTCTime(at), nil
}

// expiresIn reads --expires-in in seconds.
func (f *ExpiryFlags) expiresIn() (int64, error) {
	d, err := parseDuration("--expires-in", *f.ExpiresIn, "dhm")
	if err != nil {
		return 0, err
	}
	return int64(d / time.Second), nil
}

// FileLimitFlags are the expiration and the download limit of a file.
type FileLimitFlags struct {
	ExpiryFlags
	Downloads *int64 `placeholder:"N" help:"Number of downloads allowed"`
	Unlimited bool   `help:"Allow any number of downloads"`
}

// counts returns how many expiration and how many download limit
// arguments are given.
func (f *FileLimitFlags) counts() (expiry, downloads int) {
	for _, set := range []bool{f.Downloads != nil, f.Unlimited} {
		if set {
			downloads++
		}
	}
	return f.count(), downloads
}

// check checks that at most one expiration and one download limit are
// given, and with required exactly one of each.
func (f *FileLimitFlags) check(required bool) error {
	expiry, downloads := f.counts()
	switch {
	case expiry > 1:
		return f.ExpiryFlags.check()
	case downloads > 1:
		return argumentErrorf("give only one of --downloads and --unlimited")
	case required && expiry == 0:
		return argumentErrorf("give the expiration: --expires-in, --expires-at or --no-expiry")
	case required && downloads == 0:
		return argumentErrorf("give the download limit: --downloads or --unlimited")
	}
	return nil
}

// limits returns the limits of a new file from the arguments given.
func (f *FileLimitFlags) limits(ctx context.Context, env *Env) (services.FileLimits, error) {
	var l services.FileLimits
	switch {
	case f.ExpiresIn != nil:
		secs, err := f.expiresIn()
		if err != nil {
			return l, err
		}
		l.ExpiresIn = services.Value(secs)
	case f.ExpiresAt != nil:
		at, err := f.expiresAt(ctx, env)
		if err != nil {
			return l, err
		}
		l.ExpiresAt = services.Value(at)
	case f.NoExpiry:
		l.NoExpiry = services.Value(true)
	}
	switch {
	case f.Downloads != nil:
		l.DownloadsRemaining = services.Value(*f.Downloads)
	case f.Unlimited:
		l.UnlimitedDownloads = services.Value(true)
	}
	return l, nil
}

// update sets the changes of the arguments given on in: --no-expiry
// removes the expiration and --unlimited the download limit.
func (f *FileLimitFlags) update(ctx context.Context, env *Env, in *services.FileUpdate) error {
	switch {
	case f.ExpiresIn != nil:
		secs, err := f.expiresIn()
		if err != nil {
			return err
		}
		in.ExpiresIn = services.Value(secs)
	case f.ExpiresAt != nil:
		at, err := f.expiresAt(ctx, env)
		if err != nil {
			return err
		}
		in.ExpiresAt = services.Value(at)
	case f.NoExpiry:
		in.ExpiresAt = services.Null[i18n.UTCTime]()
	}
	switch {
	case f.Downloads != nil:
		in.DownloadsRemaining = services.Value(*f.Downloads)
	case f.Unlimited:
		in.DownloadsRemaining = services.Null[int64]()
	}
	return nil
}

// OwnerFlags choose the owner of a new file.
type OwnerFlags struct {
	Owner      *string `placeholder:"USER" help:"Owner of the new file, an email address or ID (local mode only)"`
	Shared     bool    `help:"Put the new file in the shared area"`
	OwnerGroup *string `name:"owner-group" placeholder:"GROUP" help:"Group that owns the new file, a name or ID"`
}

// apply checks the owner arguments for the mode of b and sets them with
// set: the local mode needs exactly one of them; the remote mode does not
// take --owner, and without an argument the API key owner owns the file.
func (o *OwnerFlags) apply(ctx context.Context, b Backend, set func(userID int64, shared bool, groupID *int64)) error {
	return applyOwner(ctx, b, *o, "file", set)
}

// applyOwner checks the owner arguments o of a new item (named noun in the
// messages) for the mode of b and sets them with set: the local mode needs
// exactly one of them; the remote mode does not take --owner, and without
// an argument the API key owner owns the item.
func applyOwner(ctx context.Context, b Backend, o OwnerFlags, noun string, set func(userID int64, shared bool, groupID *int64)) error {
	n := 0
	for _, given := range []bool{o.Owner != nil, o.Shared, o.OwnerGroup != nil} {
		if given {
			n++
		}
	}
	switch {
	case n > 1:
		return argumentErrorf("give only one of --owner, --shared and --owner-group")
	case b.Mode() == ModeLocal && n == 0:
		return argumentErrorf("the local mode needs one of --owner, --shared and --owner-group")
	case b.Mode() == ModeRemote && o.Owner != nil:
		return argumentErrorf("--owner can be used only in the local mode: the owner of the API key owns the new %s", noun)
	}
	var userID int64
	var groupID *int64
	if o.Owner != nil {
		id, err := b.UserID(ctx, *o.Owner)
		if err != nil {
			return err
		}
		userID = id
	}
	if o.OwnerGroup != nil {
		id, err := b.GroupID(ctx, *o.OwnerGroup)
		if err != nil {
			return err
		}
		groupID = &id
	}
	set(userID, o.Shared, groupID)
	return nil
}

// FileFilterFlags are the conditions of a file list.
type FileFilterFlags struct {
	Q                 *string  `name:"q" placeholder:"TEXT" help:"Words that the names contain"`
	Scope             *string  `placeholder:"all|mine|group|shared|others" enum:"all,mine,group,shared,others" help:"Which files: all that you see (default), your own, those of your groups, the shared area, or those of others"`
	OwnerGroup        *string  `name:"owner-group" placeholder:"GROUP" help:"Only the files of this group, a name or ID"`
	Owner             *string  `placeholder:"USER" help:"Only the files of this user, an email address or ID"`
	UploadedBy        *string  `name:"uploaded-by" placeholder:"USER" help:"Only the files uploaded by this user, an email address or ID"`
	HasExpiry         *bool    `name:"has-expiry" negatable:"" help:"Only the files with (or without) an expiration"`
	ExpiresWithinDays *int     `name:"expires-within-days" placeholder:"N" help:"Only the files that expire within N days"`
	HasPassword       *bool    `name:"has-password" negatable:"" help:"Only the files with (or without) a password"`
	HasDownloadLimit  *bool    `name:"has-download-limit" negatable:"" help:"Only the files with (or without) a download limit"`
	HasHotlink        *bool    `name:"has-hotlink" negatable:"" help:"Only the files with (or without) a hotlink"`
	RemainingLTE      *int64   `name:"remaining-lte" placeholder:"N" help:"Only the files with at most N downloads left"`
	Downloaded        *bool    `negatable:"" help:"Only the files downloaded at least once (or never)"`
	Inactive          *bool    `negatable:"" help:"Only the files that nobody downloaded for a long time (or the others)"`
	Encryption        []string `placeholder:"LIST" help:"Only these encryptions: none, server, e2e, both (repeated or comma-separated)"`
	Type              []string `placeholder:"LIST" help:"Only these types: image, video, audio, document, archive, other (repeated or comma-separated)"`
	SizeMin           *string  `name:"size-min" placeholder:"SIZE" help:"Only the files of at least this size, such as 10MiB"`
	SizeMax           *string  `name:"size-max" placeholder:"SIZE" help:"Only the files of at most this size"`
	UploadedFrom      *string  `name:"uploaded-from" placeholder:"DATE" help:"Only the files uploaded on or after this day (YYYY-MM-DD)"`
	UploadedTo        *string  `name:"uploaded-to" placeholder:"DATE" help:"Only the files uploaded on or before this day (YYYY-MM-DD)"`
	Sort              *string  `placeholder:"KEY" enum:"uploaded,expires,name,size,downloads" help:"Sort by uploaded (default), expires, name, size or downloads"`
	Order             *string  `placeholder:"asc|desc" enum:"asc,desc" help:"Sort order (default: desc for uploaded and downloads, asc for the others)"`
}

// checkLocalScope rejects the scopes that need an account in the local
// mode, which has none and belongs to no group: --scope mine, and --scope
// group without --owner-group. Each is an ExitError with ExitArgument.
func (c *FileFilterFlags) checkLocalScope() error {
	switch {
	case c.Scope == nil:
	case *c.Scope == "mine":
		return argumentErrorf("--scope mine needs --remote: the local mode has no files of its own; use --owner USER")
	case *c.Scope == "group" && c.OwnerGroup == nil:
		return argumentErrorf("--scope group in the local mode needs --owner-group GROUP: the local mode belongs to no group")
	}
	return nil
}

// query returns base with the conditions of the arguments set on it; a
// GROUP is resolved with b.
func (c *FileFilterFlags) query(ctx context.Context, b Backend, base url.Values) (url.Values, error) {
	q := base
	if c.OwnerGroup != nil {
		id, err := b.GroupID(ctx, *c.OwnerGroup)
		if err != nil {
			return nil, err
		}
		q.Set("owner_group_id", strconv.FormatInt(id, 10))
	}
	str := func(name string, v *string) {
		if v != nil {
			q.Set(name, *v)
		}
	}
	boolean := func(name string, v *bool) {
		if v != nil {
			q.Set(name, strconv.FormatBool(*v))
		}
	}
	err := listConditions{Q: c.Q, Encryption: c.Encryption, Type: c.Type, SizeMin: c.SizeMin, SizeMax: c.SizeMax,
		UploadedFrom: c.UploadedFrom, UploadedTo: c.UploadedTo, Sort: c.Sort, Order: c.Order}.set(q)
	if err != nil {
		return nil, err
	}
	str("scope", c.Scope)
	boolean("has_expiry", c.HasExpiry)
	boolean("has_password", c.HasPassword)
	boolean("has_download_limit", c.HasDownloadLimit)
	boolean("has_hotlink", c.HasHotlink)
	boolean("downloaded", c.Downloaded)
	boolean("inactive", c.Inactive)
	if c.ExpiresWithinDays != nil {
		q.Set("expires_within_days", strconv.Itoa(*c.ExpiresWithinDays))
	}
	if c.RemainingLTE != nil {
		q.Set("remaining_lte", strconv.FormatInt(*c.RemainingLTE, 10))
	}
	for _, u := range []struct {
		emailName, idName string
		v                 *string
	}{{"owner_email", "owner_user_id", c.Owner}, {"uploaded_by_email", "uploaded_by_user_id", c.UploadedBy}} {
		if u.v == nil {
			continue
		}
		email, id, err := parseUserArg(*u.v)
		if err != nil {
			return nil, err
		}
		q.Del(u.emailName)
		q.Del(u.idName)
		if id != 0 {
			q.Set(u.idName, strconv.FormatInt(id, 10))
		} else {
			q.Set(u.emailName, email)
		}
	}
	return q, nil
}

// listConditions are the conditions that the lists of sent and received
// files share.
type listConditions struct {
	Q, SizeMin, SizeMax, UploadedFrom, UploadedTo, Sort, Order *string
	Encryption, Type                                           []string
}

// set sets the conditions given on q; a size that does not parse is an
// ExitError with ExitArgument.
func (c listConditions) set(q url.Values) error {
	for _, v := range []struct {
		name string
		v    *string
	}{{"q", c.Q}, {"sort", c.Sort}, {"order", c.Order}, {"uploaded_from", c.UploadedFrom}, {"uploaded_to", c.UploadedTo}} {
		if v.v != nil {
			q.Set(v.name, *v.v)
		}
	}
	if list := splitList(c.Encryption); len(list) > 0 {
		q.Set("encryption", strings.Join(list, ","))
	}
	if list := splitList(c.Type); len(list) > 0 {
		q.Set("type", strings.Join(list, ","))
	}
	for _, s := range []struct {
		flag, name string
		v          *string
	}{{"--size-min", "size_min", c.SizeMin}, {"--size-max", "size_max", c.SizeMax}} {
		if s.v != nil {
			n, err := parseSize(s.flag, *s.v)
			if err != nil {
				return err
			}
			q.Set(s.name, strconv.FormatInt(n, 10))
		}
	}
	return nil
}

// savedQuery returns the conditions of the saved filter named name.
func savedQuery(ctx context.Context, b *RemoteBackend, name string) (url.Values, error) {
	list, err := b.ListSavedFilters(ctx)
	if err != nil {
		return nil, err
	}
	f, err := savedFilterNamed(list, name)
	if err != nil {
		return nil, err
	}
	q, err := url.ParseQuery(strings.TrimPrefix(f.Query, "?"))
	if err != nil {
		return nil, modules.NewExitErrorf(modules.ExitExec, "the saved filter %q cannot be read: %v", name, err)
	}
	return q, nil
}

// warnIgnored reports the conditions that the server left out of a list.
func warnIgnored(warnings []services.Warning) {
	for _, w := range warnings {
		var names []string
		switch v := w.Params["names"].(type) {
		case []string:
			names = v
		case []any:
			for _, n := range v {
				names = append(names, fmt.Sprint(n))
			}
		}
		slog.Warn("conditions left out of the list", "code", w.Code, "names", strings.Join(names, ","))
	}
}

// FileListCmd lists the files.
type FileListCmd struct {
	Conditions FileFilterFlags `embed:""`
	Filter     *string         `placeholder:"NAME" help:"Start from a saved filter (remote mode only); the other arguments change its conditions"`
	Page       PageFlags       `embed:""`
	E2E        E2ENamesFlags   `embed:""`
}

func (c *FileListCmd) stdinArgs() []*string {
	return c.E2E.Unlock.files()
}

// Run prints the files that match the conditions. With --e2e-names the
// names of the end-to-end encrypted files are opened, and searched with
// --q through the index of GET /files/e2e-index (openListing).
func (c *FileListCmd) Run(env *Env) error {
	ctx := context.Background()
	if err := c.E2E.check(env.Conn.Remote); err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	base := url.Values{}
	if c.Filter != nil {
		rb, ok := b.(*RemoteBackend)
		if !ok {
			return argumentErrorf("--filter requires --remote: the saved filters belong to the API key owner")
		}
		if base, err = savedQuery(ctx, rb, *c.Filter); err != nil {
			return err
		}
	}
	if _, ok := b.(*LocalBackend); ok {
		if err := c.Conditions.checkLocalScope(); err != nil {
			return err
		}
	}
	q, err := c.Conditions.query(ctx, b, base)
	if err != nil {
		return err
	}
	var warnings []services.Warning
	p, err := fetchPages(c.Page, func(limit int, cursor string, total bool) (page[services.File], error) {
		query := url.Values{}
		for k, v := range q {
			query[k] = v
		}
		for k, v := range pageQuery(limit, cursor, total) {
			query[k] = v
		}
		res, err := b.ListFiles(ctx, query)
		if len(warnings) == 0 {
			warnings = res.Warnings
		}
		return page[services.File]{Items: res.Items, NextCursor: res.NextCursor, Total: res.Total}, err
	})
	if err != nil {
		return err
	}
	warnIgnored(warnings)
	header := []string{"ID", "NAME", "SIZE", "EXPIRES", "DOWNLOADS", "OWNER", "FLAGS"}
	row := func(f services.File, loc *time.Location) []string {
		return []string{idText(f.ID), nameCell(f), formatBytes(uint64(max(0, f.Size))), expiresText(f.ExpiresAt, loc),
			downloadsText(f), ownerLabel(f), fileFlags(f)}
	}
	if !c.E2E.E2ENames {
		return printPage(ctx, env, p, header, row, func(f services.File) int64 { return f.ID })
	}
	l, err := openListing(ctx, env, b, &c.E2E.Unlock, p, q.Get("q"), nil,
		func(ctx context.Context, rb *RemoteBackend) (services.E2EIndex, error) {
			return rb.GetFileE2EIndex(ctx, indexQuery(q))
		})
	if err != nil {
		return err
	}
	return printListing(ctx, env, l, header, row)
}

// FileShowCmd shows a file.
type FileShowCmd struct {
	ID     string         `arg:"" placeholder:"ID" help:"ID of the file"`
	Unlock E2EUnlockFlags `embed:""`
}

func (c *FileShowCmd) stdinArgs() []*string {
	return c.Unlock.files()
}

// Run prints the file; in the remote mode the name and the comment of an
// end-to-end encrypted file are opened with the keys of the API key owner
// (openShownFile).
func (c *FileShowCmd) Run(env *Env) error {
	ctx := context.Background()
	id, err := fileID(c.ID)
	if err != nil {
		return err
	}
	if !env.Conn.Remote && c.Unlock.given() {
		return argumentErrorf("%s", e2eRemoteMessage)
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	f, err := b.GetFile(ctx, id)
	if err != nil {
		return err
	}
	if f, err = openShownFile(ctx, env, b, &c.Unlock, f); err != nil {
		return err
	}
	return printFile(ctx, env, f)
}

// FileEditCmd changes a file.
type FileEditCmd struct {
	ID           string         `arg:"" placeholder:"ID" help:"ID of the file"`
	Name         *string        `placeholder:"NAME" help:"New name (of an end-to-end encrypted file: remote mode only, sealed on this device)"`
	Limits       FileLimitFlags `embed:""`
	PasswordFile *string        `name:"password-file" placeholder:"FILE|-" help:"File with the new download password on its first line"`
	NoPassword   bool           `name:"no-password" help:"Remove the download password"`
	Unlock       E2EUnlockFlags `embed:""`
}

func (c *FileEditCmd) stdinArgs() []*string {
	return append([]*string{c.PasswordFile}, c.Unlock.files()...)
}

// Run applies the changes given; the encryption of a file is chosen at
// its upload and does not change. The new name of an end-to-end encrypted
// file is sealed in a new metadata envelope (e2e_meta) with the file key
// that the API key owner opens in the remote mode; the server never gets
// it in plain text, and in the local mode, or without the file key,
// nothing is sent.
func (c *FileEditCmd) Run(env *Env) error {
	ctx := context.Background()
	id, err := fileID(c.ID)
	if err != nil {
		return err
	}
	if err := c.Limits.check(false); err != nil {
		return err
	}
	expiry, downloads := c.Limits.counts()
	switch {
	case c.PasswordFile != nil && c.NoPassword:
		return argumentErrorf("give only one of --password-file and --no-password")
	case c.Name == nil && expiry == 0 && downloads == 0 && c.PasswordFile == nil && !c.NoPassword:
		return argumentErrorf("give at least one change: --name, the expiration, the download limit or the password")
	}
	if !env.Conn.Remote && c.Unlock.given() {
		return argumentErrorf("%s", e2eRemoteMessage)
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	var in services.FileUpdate
	var keys *e2eKeys
	if c.Name != nil {
		cur, err := b.GetFile(ctx, id)
		if err != nil {
			return err
		}
		if cur.E2E {
			rb, ok := b.(*RemoteBackend)
			if !ok {
				return argumentErrorf("file %d is end-to-end encrypted: its name changes in the remote mode only, where the new name is sealed on this device", id)
			}
			keys = newE2EKeys(env, rb, &c.Unlock)
			meta, err := e2eMetaFor(ctx, keys, cur, *c.Name)
			if err != nil {
				return err
			}
			in.E2EMeta = services.Value(meta)
		} else {
			in.Name = services.Value(*c.Name)
		}
	}
	if err := c.Limits.update(ctx, env, &in); err != nil {
		return err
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
	f, err := b.UpdateFile(ctx, id, in)
	if err != nil {
		return err
	}
	if keys != nil {
		if shown, err := openShown(ctx, keys, f); err == nil {
			f = shown
		}
	}
	return printFile(ctx, env, f)
}

// FileDuplicateCmd copies a file into a new file.
type FileDuplicateCmd struct {
	ID     string         `arg:"" placeholder:"ID" help:"ID of the file to copy"`
	Owner  OwnerFlags     `embed:""`
	Limits FileLimitFlags `embed:""`
	Unlock E2EUnlockFlags `embed:""`
}

func (c *FileDuplicateCmd) stdinArgs() []*string {
	return c.Unlock.files()
}

// Run copies the file; the expiration and the download limit of the copy
// are those of the original unless given, and must be given when the
// original has none that can be used. In the remote mode the copy of an
// end-to-end encrypted file gets the envelope of its file key for its
// owner (copyEnvelope), and the link of the copy with its key is printed
// after the file (--json: key_url).
func (c *FileDuplicateCmd) Run(env *Env) error {
	ctx := context.Background()
	id, err := fileID(c.ID)
	if err != nil {
		return err
	}
	if err := c.Limits.check(false); err != nil {
		return err
	}
	if !env.Conn.Remote && c.Unlock.given() {
		return argumentErrorf("%s", e2eRemoteMessage)
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	var in services.FileDuplicate
	err = c.Owner.apply(ctx, b, func(userID int64, shared bool, groupID *int64) {
		in.OwnerUserID = userID
		if shared {
			in.Shared = services.Value(true)
		}
		setOptional(&in.OwnerGroupID, groupID)
	})
	if err != nil {
		return err
	}
	if in.FileLimits, err = c.Limits.limits(ctx, env); err != nil {
		return err
	}
	var keys *e2eKeys
	var key []byte
	if rb, ok := b.(*RemoteBackend); ok {
		src, err := b.GetFile(ctx, id)
		if err != nil {
			return err
		}
		if src.E2E && !src.Received {
			keys = newE2EKeys(env, rb, &c.Unlock)
			if key, err = keys.fileKey(ctx, src); err != nil {
				return err
			}
			var groupID *int64
			if in.OwnerGroupID.Present() {
				groupID = &in.OwnerGroupID.Value
			}
			e, err := copyEnvelope(ctx, keys, groupID, key)
			if err != nil {
				return err
			}
			in.E2E = services.Value(e)
		}
	}
	f, err := b.DuplicateFile(ctx, id, in)
	if err != nil {
		return err
	}
	if keys == nil || f.ShareURL == nil {
		return printFile(ctx, env, f)
	}
	if shown, err := openShown(ctx, keys, f); err == nil {
		f = shown
	}
	link := keyLink(*f.ShareURL, key)
	if env.Mode == modules.OutputJSON {
		loc, err := env.Location(ctx)
		if err != nil {
			return err
		}
		return env.JSONAt(e2eUploaded{File: f, KeyURL: &link}, loc)
	}
	if err := printFile(ctx, env, f); err != nil {
		return err
	}
	env.Text("Link with its key: %s", link)
	return nil
}

// itemResults collects the outcomes of a command on several IDs: each
// failure is written to stderr as it comes.
type itemResults struct {
	env    *Env
	total  int
	failed int
	// first is the first failure and same whether every failure had the
	// same error code (or the same exit code without one).
	first error
	key   string
	same  bool
}

// succeeded records a success.
func (r *itemResults) succeeded() {
	r.total++
}

// fail records the failure err of the item label.
func (r *itemResults) fail(label string, err error) {
	r.total++
	r.failed++
	err = client.ExitErrorOf(err)
	code := modules.ErrorCodeOf(err)
	key := code
	if key == "" {
		key = "exit " + strconv.Itoa(modules.ExitCodeOf(err))
	}
	if r.first == nil {
		r.first, r.key, r.same = err, key, true
	} else if key != r.key {
		r.same = false
	}
	modules.WriteError(r.env.Stderr, label+": "+err.Error(), code, r.env.Mode)
}

// err returns the error of the command, whose message is empty since every
// failure was written: none when all succeeded, the exit code of the
// common error when all failed with the same error code, and ExitGeneral
// otherwise.
func (r *itemResults) err() error {
	switch {
	case r.failed == 0:
		return nil
	case r.failed == r.total && r.same:
		return &modules.ExitError{Code: modules.ExitCodeOf(r.first), ErrorCode: modules.ErrorCodeOf(r.first)}
	}
	return &modules.ExitError{Code: modules.ExitGeneral}
}

// runBulk runs action on the files of args through POST /files/bulk in
// parts of services.MaxBulkFiles, printing the result of each file:
// done names the action in the text output.
func runBulk(env *Env, args []string, action, done string) error {
	ctx := context.Background()
	ids, err := fileIDs(args)
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	results := &itemResults{env: env}
	all := []services.BulkItem{}
	for part := range slices.Chunk(ids, services.MaxBulkFiles) {
		res, err := b.BulkFiles(ctx, services.BulkAction{Action: services.Value(action), FileIDs: services.Value(part)})
		if err != nil {
			return err
		}
		for _, item := range res.Results {
			all = append(all, item)
			if item.OK {
				results.succeeded()
				env.Text("%s file %d", done, item.ID)
				env.Quiet(idText(item.ID))
				continue
			}
			e := &services.Error{Code: item.Error.Code, Message: item.Error.Message, Params: item.Error.Params}
			if e.Params == nil {
				e.Params = map[string]any{}
			}
			results.fail("file "+idText(item.ID), e)
		}
	}
	if err := env.JSON(services.BulkResult{Results: all}); err != nil {
		return err
	}
	return results.err()
}

// FileDeleteCmd deletes files.
type FileDeleteCmd struct {
	IDs []string `arg:"" name:"id" placeholder:"ID" help:"IDs of the files"`
	Yes bool     `short:"y" help:"Do not ask for confirmation"`
}

// Run deletes the files after the confirmation.
func (c *FileDeleteCmd) Run(env *Env) error {
	if _, err := fileIDs(c.IDs); err != nil {
		return err
	}
	if err := env.confirm(c.Yes, fmt.Sprintf("Delete %d file(s)?", len(c.IDs))); err != nil {
		return err
	}
	return runBulk(env, c.IDs, services.BulkDelete, "Deleted")
}

// FileRestoreCmd restores deleted files.
type FileRestoreCmd struct {
	IDs []string `arg:"" name:"id" placeholder:"ID" help:"IDs of the files"`
}

// Run restores the files.
func (c *FileRestoreCmd) Run(env *Env) error {
	return runBulk(env, c.IDs, services.BulkRestore, "Restored")
}

// FileMoveToSharedCmd moves files to the shared area.
type FileMoveToSharedCmd struct {
	IDs []string `arg:"" name:"id" placeholder:"ID" help:"IDs of the files"`
}

// Run moves the files.
func (c *FileMoveToSharedCmd) Run(env *Env) error {
	return runBulk(env, c.IDs, services.BulkMoveToShared, "Moved to the shared area:")
}

// FileSetOwnerCmd gives files to a user or a group.
type FileSetOwnerCmd struct {
	Args          []string       `arg:"" name:"id" placeholder:"ID... USER" help:"IDs of the files, then the new owner (an email address or ID) unless --owner-group is given"`
	OwnerGroup    *string        `name:"owner-group" placeholder:"GROUP" help:"Give the files to this group, a name or ID"`
	AcceptE2ELoss bool           `name:"accept-e2e-loss" help:"Accept that end-to-end encrypted received files without a link become unreadable when nobody on the side of the new owner can open them"`
	Unlock        E2EUnlockFlags `embed:""`
}

func (c *FileSetOwnerCmd) stdinArgs() []*string {
	return c.Unlock.files()
}

// Run transfers each file and prints the result of each. In the remote
// mode an end-to-end encrypted file whose envelope the API key owner opens
// gets an envelope for the new owner (rewrapTarget).
func (c *FileSetOwnerCmd) Run(env *Env) error {
	ctx := context.Background()
	args := c.Args
	var in services.FileTransfer
	if c.OwnerGroup == nil {
		if len(args) < 2 {
			return argumentErrorf("give the IDs of the files and the new owner, or --owner-group")
		}
		email, id, err := parseUserArg(args[len(args)-1])
		if err != nil {
			return err
		}
		if id != 0 {
			in.OwnerUserID = services.Value(id)
		} else {
			in.OwnerEmail = services.Value(email)
		}
		args = args[:len(args)-1]
	}
	ids, err := fileIDs(args)
	if err != nil {
		return err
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
	target := &rewrapTarget{}
	if rb, ok := b.(*RemoteBackend); ok {
		if target, err = newRewrapTarget(ctx, newE2EKeys(env, rb, &c.Unlock), in); err != nil {
			return err
		}
	} else if c.Unlock.given() {
		return argumentErrorf("%s", e2eRemoteMessage)
	}
	results := &itemResults{env: env}
	files := []services.File{}
	for _, id := range ids {
		req, err := c.transfer(ctx, b, target, id, in)
		if err != nil {
			if target.keys != nil && target.keys.unlockErr != nil {
				return err
			}
			results.fail("file "+idText(id), err)
			continue
		}
		f, err := b.TransferFile(ctx, id, req)
		if err != nil {
			results.fail("file "+idText(id), err)
			continue
		}
		results.succeeded()
		files = append(files, f)
		env.Text("Gave file %d to %s", f.ID, ownerLabel(f))
		env.Quiet(idText(f.ID))
	}
	if env.Mode == modules.OutputJSON {
		loc, err := env.Location(ctx)
		if err != nil {
			return err
		}
		if err := env.JSONAt(files, loc); err != nil {
			return err
		}
	}
	return results.err()
}

// FileHotlinkCmd groups the commands on the hotlink of a file.
type FileHotlinkCmd struct {
	Create FileHotlinkCreateCmd `cmd:"" help:"Create the hotlink of an image or a video and print it (the same one when it exists)"`
	Delete FileHotlinkDeleteCmd `cmd:"" help:"Delete the hotlink of a file"`
}

// FileHotlinkCreateCmd creates the hotlink of a file.
type FileHotlinkCreateCmd struct {
	ID string `arg:"" placeholder:"ID" help:"ID of the file"`
}

// Run creates the hotlink and prints its URL.
func (c *FileHotlinkCreateCmd) Run(env *Env) error {
	id, err := fileID(c.ID)
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	h, err := b.CreateHotlink(context.Background(), id)
	if err != nil {
		return err
	}
	env.Text("%s", h.HotlinkURL)
	env.Quiet(h.HotlinkURL)
	return env.JSON(h)
}

// FileHotlinkDeleteCmd deletes the hotlink of a file.
type FileHotlinkDeleteCmd struct {
	ID string `arg:"" placeholder:"ID" help:"ID of the file"`
}

// Run deletes the hotlink.
func (c *FileHotlinkDeleteCmd) Run(env *Env) error {
	id, err := fileID(c.ID)
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	if err := b.DeleteHotlink(context.Background(), id); err != nil {
		return err
	}
	env.Text("Deleted the hotlink of file %d.", id)
	env.Quiet(idText(id))
	return env.JSON(map[string]int64{"hotlink_deleted": id})
}

// FileRegenerateLinksCmd issues new links for a file.
type FileRegenerateLinksCmd struct {
	ID      string `arg:"" placeholder:"ID" help:"ID of the file"`
	Share   bool   `help:"Issue a new download link (the default when neither is given)"`
	Hotlink bool   `help:"Issue a new hotlink (only for a file that has one)"`
}

// Run issues the links and prints the file.
func (c *FileRegenerateLinksCmd) Run(env *Env) error {
	ctx := context.Background()
	id, err := fileID(c.ID)
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	var in services.RegenerateLinks
	if c.Share || !c.Hotlink {
		in.Share = services.Value(true)
	}
	if c.Hotlink {
		in.Hotlink = services.Value(true)
	}
	f, err := b.RegenerateLinks(ctx, id, in)
	if err != nil {
		return err
	}
	return printFile(ctx, env, f)
}

// FileReplaceCmd replaces the content of a file.
type FileReplaceCmd struct {
	ID               string         `arg:"" placeholder:"ID" help:"ID of the file to replace"`
	WithFile         *string        `name:"with-file" placeholder:"PATH" help:"Replace with this local file, sent as a new upload"`
	WithID           *string        `name:"with-id" placeholder:"ID2" help:"Replace with the content of another file"`
	Name             *string        `placeholder:"NAME" help:"Name after the replacement (default: the name of the new content)"`
	ServerEncryption *bool          `name:"server-encryption" negatable:"" help:"Encrypt the new content on the server, or not (with --with-file; default: the policy of the site)"`
	Parallel         int            `placeholder:"N" help:"Chunks sent at once with --with-file: 1 to 4 (default: the setting upload.parallel)"`
	E2E              bool           `name:"e2e" help:"Encrypt the new content end to end on this device (remote mode only); an end-to-end encrypted file keeps its key and link, as it does without this argument"`
	NoE2E            bool           `name:"no-e2e" help:"Replace an end-to-end encrypted file with plain content: its link without the key then reads it (remote mode only)"`
	NewKey           bool           `name:"new-key" help:"Encrypt the new content end to end with a new file key: the part of the link after #k= changes (remote mode only)"`
	Yes              bool           `short:"y" help:"Do not ask for confirmation"`
	Unlock           E2EUnlockFlags `embed:""`
}

func (c *FileReplaceCmd) stdinArgs() []*string {
	return append([]*string{c.WithFile}, c.Unlock.files()...)
}

// check rejects the arguments that do not go together.
func (c *FileReplaceCmd) check(remote bool) error {
	e2eArgs := c.E2E || c.NoE2E || c.NewKey || c.Unlock.given()
	switch {
	case (c.WithFile == nil) == (c.WithID == nil):
		return argumentErrorf("give exactly one of --with-file and --with-id")
	case c.ServerEncryption != nil && c.WithFile == nil:
		return argumentErrorf("--server-encryption and --no-server-encryption can be used only with --with-file")
	case c.Parallel != 0 && c.WithFile == nil:
		return argumentErrorf("--parallel can be used only with --with-file")
	case e2eArgs && c.WithFile == nil:
		return argumentErrorf("--e2e, --no-e2e, --new-key, --passphrase-file and --recovery-key-file can be used only with --with-file")
	case c.NoE2E && (c.E2E || c.NewKey):
		return argumentErrorf("give only one of --no-e2e and --e2e or --new-key")
	case c.ServerEncryption != nil && (c.E2E || c.NewKey):
		return argumentErrorf("--server-encryption and --no-server-encryption cannot be used with --e2e or --new-key")
	case e2eArgs && !remote:
		return argumentErrorf("%s", e2eRemoteMessage)
	}
	return nil
}

// replaceKind is how a replacement encrypts the new content.
type replaceKind int

const (
	// replacePlain sends plain content.
	replacePlain replaceKind = iota
	// replaceSameKey encrypts end to end with the file key of the
	// end-to-end encrypted file: its link with the key stays.
	replaceSameKey
	// replaceNewKey encrypts end to end with a new file key.
	replaceNewKey
)

// kind returns how the replacement of the file f encrypts: an end-to-end
// encrypted file stays so with its key unless --no-e2e or --new-key, and a
// plain file is encrypted end to end with --e2e or --new-key.
func (c *FileReplaceCmd) kind(f services.File) replaceKind {
	switch {
	case c.NoE2E:
		return replacePlain
	case c.NewKey:
		return replaceNewKey
	case f.E2E:
		return replaceSameKey
	case c.E2E:
		return replaceNewKey
	}
	return replacePlain
}

// Run replaces the content and prints the download link, whose path does
// not change. The file is read first: an end-to-end encrypted file is
// replaced in the remote mode only and with --with-file, so that neither
// its new name nor its content reaches the server in plain text unless
// --no-e2e is confirmed. A replacement that changes the key of the link
// (--new-key, or --e2e on a plain file) or that removes the end-to-end
// encryption (--no-e2e) asks for confirmation unless -y; with -y the
// consequence is a WARN.
func (c *FileReplaceCmd) Run(env *Env) error {
	ctx := context.Background()
	id, err := fileID(c.ID)
	if err != nil {
		return err
	}
	if err := c.check(env.Conn.Remote); err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	cur, err := b.GetFile(ctx, id)
	if err != nil {
		return err
	}
	_, remote := b.(*RemoteBackend)
	switch {
	case cur.E2E && !remote:
		return argumentErrorf("file %d is end-to-end encrypted: %s", id, e2eRemoteMessage)
	case cur.E2E && c.WithID != nil:
		return argumentErrorf("file %d is end-to-end encrypted: replace it with --with-file", id)
	}
	if c.WithID != nil {
		src, err := fileID(*c.WithID)
		if err != nil {
			return err
		}
		in := services.FileReplace{SourceFileID: services.Value(src)}
		setOptional(&in.Name, c.Name)
		f, err := b.ReplaceFile(ctx, id, in)
		if err != nil {
			return err
		}
		return printReplaced(ctx, env, f, nil)
	}
	kind := c.kind(cur)
	if kind != replacePlain && c.ServerEncryption != nil {
		return argumentErrorf("file %d is end-to-end encrypted: --server-encryption and --no-server-encryption can be used only with --no-e2e", id)
	}
	switch {
	case cur.E2E && kind == replacePlain:
		err = c.confirm(env, fmt.Sprintf("File %d is end-to-end encrypted: after the replacement its link without the key reads the new content.", id))
	case cur.E2E && kind == replaceNewKey:
		err = c.confirm(env, fmt.Sprintf("The key of the link of file %d changes: its link with the old key no longer reads the new content.", id))
	case kind == replaceNewKey:
		err = c.confirm(env, fmt.Sprintf("File %d becomes end-to-end encrypted: its link without the key no longer reads the new content.", id))
	}
	if err != nil {
		return err
	}
	sources, err := collectUploads([]string{*c.WithFile}, c.Name)
	if err != nil {
		return err
	}
	sender, err := newChunkSender(ctx, b, c.Parallel)
	if err != nil {
		return err
	}
	in := services.UploadCreate{ReplaceFileID: services.Value(id)}
	setOptional(&in.ServerEncryption, c.ServerEncryption)
	var e2e *e2eFile
	var owner *e2eOwnerCopy
	if kind != replacePlain {
		if e2e, owner, err = c.prepareE2E(ctx, env, b.(*RemoteBackend), cur, kind); err != nil {
			return err
		}
	}
	sigCtx, stop := interruptContext()
	defer stop()
	cleanup, err := spoolStdin(sigCtx, env, sources)
	defer cleanup()
	if err != nil {
		return err
	}
	if e2e == nil {
		f, err := sendSource(sigCtx, sender, sources[0], in)
		if err != nil {
			return err
		}
		return printReplaced(ctx, env, f, nil)
	}
	f, key, err := sendE2EFile(sigCtx, sender, sources[0], in, owner, e2e)
	if err != nil {
		return err
	}
	return printReplaced(ctx, env, f, key)
}

// confirm asks question, followed by "Replace it?", unless -y; with -y the
// question is a WARN.
func (c *FileReplaceCmd) confirm(env *Env, question string) error {
	if c.Yes {
		slog.Warn(question)
		return nil
	}
	return env.confirm(false, question+" Replace it?")
}

// prepareE2E returns the encryption of the new content of the file cur and
// the rule of its owner envelope (that of an upload to the owner of cur).
// replaceSameKey opens the file key of cur, which must succeed: the link
// with its key stays valid only with the same key, and --new-key is the
// way to replace a file whose key cannot be opened (a hint added to the
// failure unless the user key did not unlock).
func (c *FileReplaceCmd) prepareE2E(ctx context.Context, env *Env, b *RemoteBackend, cur services.File, kind replaceKind) (*e2eFile, *e2eOwnerCopy, error) {
	keys := newE2EKeys(env, b, &c.Unlock)
	var f *e2eFile
	var err error
	if kind == replaceSameKey {
		var key []byte
		if key, err = keys.fileKey(ctx, cur); err != nil {
			if keys.unlockErr != nil {
				return nil, nil, err
			}
			return nil, nil, fmt.Errorf("%w (--new-key replaces the content with a new key)", err)
		}
		f, err = e2eFileOf(key)
	} else {
		f, err = newE2EFile()
	}
	if err != nil {
		return nil, nil, err
	}
	var groupID *int64
	if cur.OwnerGroup != nil {
		groupID = &cur.OwnerGroup.ID
	}
	owner, err := (&E2EUploadFlags{Unlock: c.Unlock}).ownerCopy(ctx, keys, groupID)
	return f, owner, err
}

// printReplaced prints the replaced file f: "Replaced file ID: URL" with
// the link of its download page (with the file key key of an end-to-end
// encrypted replacement), the URL with -q, and the file with --json (with
// key_url for an end-to-end encrypted replacement).
func printReplaced(ctx context.Context, env *Env, f services.File, key []byte) error {
	link := stringOrDash(f.ShareURL)
	var out any = f
	if key != nil && f.ShareURL != nil {
		link = keyLink(*f.ShareURL, key)
		out = e2eUploaded{File: f, KeyURL: &link}
	}
	env.Text("Replaced file %d: %s", f.ID, link)
	env.Quiet(link)
	if env.Mode == modules.OutputJSON {
		loc, err := env.Location(ctx)
		if err != nil {
			return err
		}
		return env.JSONAt(out, loc)
	}
	return nil
}

// transfer returns the transfer of the file with id to the owner of in:
// with accept_e2e_loss for an end-to-end encrypted received file without a
// link when --accept-e2e-loss is given, and with the envelope of target
// when it can make one.
func (c *FileSetOwnerCmd) transfer(ctx context.Context, b Backend, target *rewrapTarget, id int64, in services.FileTransfer) (services.FileTransfer, error) {
	if !c.AcceptE2ELoss && !target.possible() {
		return in, nil
	}
	f, err := b.GetFile(ctx, id)
	if err != nil {
		return in, err
	}
	if c.AcceptE2ELoss && f.E2E && f.Received && f.FileRequestID == nil &&
		(f.E2EEnvelope == nil || f.E2EEnvelope.RequestKeyID != 0) {
		in.AcceptE2ELoss = services.Value(true)
	}
	if f.E2E && target.possible() {
		env, err := target.rewrap(ctx, f)
		switch {
		case err == nil:
			in.E2ERewrap = services.Value(env)
		case target.keys.unlockErr != nil:
			return in, err
		default:
			slog.Warn(fmt.Sprintf("file %d keeps its envelope: the new owner may not open it", id), "error", client.ExitErrorOf(err).Error())
		}
	}
	return in, nil
}
