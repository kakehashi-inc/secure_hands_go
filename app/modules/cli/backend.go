package cli

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/control"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/mail"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
	"secure_hands/app/modules/storage"
)

// Mode is where a command carries out its operations.
type Mode int

const (
	// ModeLocal works directly on the data directory of this machine.
	ModeLocal Mode = iota
	// ModeRemote works through the API of a server with an API key.
	ModeRemote
)

// ConnFlags are the global flags that choose the remote mode and reach its
// server: --remote, --server, --api-key-file, --ca-file and --allow-http.
type ConnFlags struct {
	Remote     bool
	Server     *string
	APIKeyFile *string
	CAFile     *string
	AllowHTTP  bool
}

// modeRule is how a command relates to the modes.
type modeRule int

const (
	// bothModes: the command runs in the local and in the remote mode.
	bothModes modeRule = iota
	// localOnly: the command runs in the local mode only ([L]).
	localOnly
	// remoteOnly: the command runs in the remote mode only ([R]).
	remoteOnly
	// connectionCommand: remote login, logout and status, which manage the
	// saved connection and take no --remote.
	connectionCommand
	// publicOperation: the command uses the public routes of a site and
	// accepts --ca-file and --allow-http without --remote.
	publicOperation
)

// modeRuler is a command with a mode rule other than bothModes.
type modeRuler interface {
	modeRule() modeRule
}

// localCommand makes the command that embeds it a command of the local
// mode only.
type localCommand struct{}

func (localCommand) modeRule() modeRule { return localOnly }

// remoteCommand makes the command that embeds it a command of the remote
// mode only.
type remoteCommand struct{}

func (remoteCommand) modeRule() modeRule { return remoteOnly }

// publicCommand makes the command that embeds it a public operation, which
// reaches a site through its public routes without an API key.
type publicCommand struct{}

func (publicCommand) modeRule() modeRule { return publicOperation }

// stdinReader is a command with file arguments that can name the standard
// input ("-").
type stdinReader interface {
	stdinArgs() []*string
}

// Messages of the mode rules.
const (
	requiresRemoteMessage = "this command requires --remote"
	localOnlyMessage      = "this command cannot be used with --remote"
	connFlagsMessage      = "--server, --api-key-file and --ca-file require --remote"
	publicFlagsMessage    = "--server and --api-key-file require --remote"
	allowHTTPMessage      = "--allow-http requires --remote or a public operation"
	serverPairMessage     = "--server and --api-key-file must be given together"
	connectionMessage     = "remote login, logout and status do not take --remote or --server"
)

// CheckCommand checks the connection flags against cmd, the selected
// command (a pointer to its structure), before it runs: --server,
// --api-key-file and --ca-file need --remote, except --ca-file of a public
// operation; --allow-http needs --remote or a public operation; --server
// and --api-key-file go together; a command of the local mode only rejects
// --remote and one of the remote mode only requires it; remote login,
// logout and status take neither --remote nor --server; and at most one
// argument names the standard input. Each failure is an ExitError with
// ExitArgument.
func CheckCommand(cmd any, conn ConnFlags) error {
	rule := bothModes
	if r, ok := cmd.(modeRuler); ok {
		rule = r.modeRule()
	}
	switch {
	case rule == connectionCommand:
		if conn.Remote || conn.Server != nil {
			return argumentErrorf("%s", connectionMessage)
		}
	case !conn.Remote && rule == publicOperation:
		if conn.Server != nil || conn.APIKeyFile != nil {
			return argumentErrorf("%s", publicFlagsMessage)
		}
	case !conn.Remote:
		if conn.Server != nil || conn.APIKeyFile != nil || conn.CAFile != nil {
			return argumentErrorf("%s", connFlagsMessage)
		}
		if conn.AllowHTTP {
			return argumentErrorf("%s", allowHTTPMessage)
		}
		if rule == remoteOnly {
			return argumentErrorf("%s", requiresRemoteMessage)
		}
	default:
		if (conn.Server == nil) != (conn.APIKeyFile == nil) {
			return argumentErrorf("%s", serverPairMessage)
		}
		if rule == localOnly {
			return argumentErrorf("%s", localOnlyMessage)
		}
	}
	n := 0
	if conn.APIKeyFile != nil && *conn.APIKeyFile == "-" {
		n++
	}
	if s, ok := cmd.(stdinReader); ok {
		for _, p := range s.stdinArgs() {
			if p != nil && *p == "-" {
				n++
			}
		}
	}
	if n > 1 {
		return argumentErrorf("%s", stdinOnceMessage)
	}
	return nil
}

// Backend carries out the operations of the commands, so that a command does
// not depend on where its operations run. Its operations take and return
// the bodies of the API (the services package) and fail with the errors of
// the operations (*services.Error in the local mode, *client.APIError in the
// remote mode) or with ExitErrors.
type Backend interface {
	// Mode reports which mode the backend works in.
	Mode() Mode
	// Close releases the backend.
	Close()
	// Location returns the time zone of the dates shown and read.
	Location(ctx context.Context) (*time.Location, error)
	// UserID returns the id of the user that the USER argument names (an
	// email address of an active user, or an id); GroupID the id of the
	// group that the GROUP argument names (the name of an active group, or
	// an id).
	UserID(ctx context.Context, arg string) (int64, error)
	GroupID(ctx context.Context, arg string) (int64, error)
	// IsAdmin reports whether the operations run with the rights of an
	// administrator.
	IsAdmin(ctx context.Context) (bool, error)

	ListUsers(ctx context.Context, q services.UserQuery) (services.AdminUserPage, error)
	GetUser(ctx context.Context, id int64) (services.AdminUserDetail, error)
	LookupUser(ctx context.Context, email string) (services.UserLookup, error)
	CreateUser(ctx context.Context, in services.UserCreate) (services.UserCreated, error)
	UpdateUser(ctx context.Context, id int64, in services.UserUpdate) (services.AdminUserDetail, error)
	SetUserPermissions(ctx context.Context, id int64, perms []string) (services.Permissions, error)
	ReissuePassword(ctx context.Context, id int64, in services.PasswordReissue) (services.GeneratedPassword, error)
	ListUserSessions(ctx context.Context, id int64) (services.SessionList, error)
	RevokeUserSessions(ctx context.Context, id int64) error
	// ResetUserTOTP turns off two-factor authentication of the user.
	ResetUserTOTP(ctx context.Context, id int64) error
	DeleteUser(ctx context.Context, id int64, in services.UserDelete) error

	ListGroups(ctx context.Context, q services.GroupQuery) (services.GroupPage, error)
	GetGroup(ctx context.Context, id int64) (services.GroupDetail, error)
	LookupGroup(ctx context.Context, name string) (services.GroupLookup, error)
	CreateGroup(ctx context.Context, in services.GroupCreate) (services.GroupDetail, error)
	UpdateGroup(ctx context.Context, id int64, in services.GroupUpdate) (services.GroupDetail, error)
	SetGroupPermissions(ctx context.Context, id int64, perms []string) (services.Permissions, error)
	ListGroupMembers(ctx context.Context, id int64, q services.GroupMemberQuery) (services.GroupMemberPage, error)
	AddGroupMember(ctx context.Context, id int64, in services.GroupMemberAdd) (services.GroupMember, error)
	RemoveGroupMember(ctx context.Context, id, userID int64, acceptE2ELoss bool) error
	DeleteGroup(ctx context.Context, id int64, in services.GroupDelete) error

	ListAPIKeys(ctx context.Context, q services.APIKeyQuery) (services.APIKeyPage, error)
	GetAPIKey(ctx context.Context, id int64) (services.APIKey, error)
	CreateAPIKey(ctx context.Context, in services.APIKeyCreate) (services.APIKeyCreated, error)
	UpdateAPIKey(ctx context.Context, id int64, in services.APIKeyUpdate) (services.APIKey, error)
	RevokeAPIKey(ctx context.Context, id int64) (services.APIKey, error)
	DeleteAPIKey(ctx context.Context, id int64) error

	SystemInfo(ctx context.Context) (services.SystemInfo, error)
	SystemConfig(ctx context.Context) (services.SystemConfig, error)
	ListTimezones(ctx context.Context) (services.Timezones, error)
	OpenAPI(ctx context.Context) ([]byte, error)

	ListFiles(ctx context.Context, query url.Values) (services.FilePage, error)
	GetFile(ctx context.Context, id int64) (services.File, error)
	UpdateFile(ctx context.Context, id int64, in services.FileUpdate) (services.File, error)
	DuplicateFile(ctx context.Context, id int64, in services.FileDuplicate) (services.File, error)
	ReplaceFile(ctx context.Context, id int64, in services.FileReplace) (services.File, error)
	TransferFile(ctx context.Context, id int64, in services.FileTransfer) (services.File, error)
	RegenerateLinks(ctx context.Context, id int64, in services.RegenerateLinks) (services.File, error)
	CreateHotlink(ctx context.Context, id int64) (services.Hotlink, error)
	DeleteHotlink(ctx context.Context, id int64) error
	BulkFiles(ctx context.Context, in services.BulkAction) (services.BulkResult, error)
	// OpenFileContent opens the content of the file with id from offset
	// (0 for all of it); etag, when not empty, is the ETag of the content
	// already read, and a file whose content changed is sent whole.
	OpenFileContent(ctx context.Context, id, offset int64, etag string) (*fileContent, error)
	// ZipFiles writes the ZIP archive of the files ids to w and returns
	// the number of files it holds.
	ZipFiles(ctx context.Context, ids []int64, w io.Writer) (int64, error)
	uploadBackend
	storageBackend
	requestBackend
	compatBackend
	adminBackend
}

// Backend returns the Backend of the run, opening it on the first call: the
// remote backend with --remote, the local backend otherwise. reauth, when
// not nil, gives the re-authentication of the important operations in the
// remote mode.
func (e *Env) Backend(reauth *ReauthFlags) (Backend, error) {
	if e.backend == nil {
		open := e.openBackend
		if open == nil {
			open = openBackend
		}
		b, err := open(e)
		if err != nil {
			return nil, err
		}
		e.backend = b
	}
	if rb, ok := e.backend.(*RemoteBackend); ok && reauth != nil {
		rb.reauth = reauth
	}
	return e.backend, nil
}

// openBackend opens the backend that the connection flags of env select.
func openBackend(env *Env) (Backend, error) {
	if env.Conn.Remote {
		return OpenRemoteBackend(env)
	}
	return OpenLocalBackend(context.Background())
}

// localBackend returns the backend of a command of the local mode only.
func (e *Env) localBackend() (*LocalBackend, error) {
	b, err := e.Backend(nil)
	if err != nil {
		return nil, err
	}
	lb, ok := b.(*LocalBackend)
	if !ok {
		return nil, argumentErrorf("%s", localOnlyMessage)
	}
	return lb, nil
}

// remoteBackend returns the backend of a command of the remote mode only.
func (e *Env) remoteBackend(reauth *ReauthFlags) (*RemoteBackend, error) {
	b, err := e.Backend(reauth)
	if err != nil {
		return nil, err
	}
	rb, ok := b.(*RemoteBackend)
	if !ok {
		return nil, argumentErrorf("%s", requiresRemoteMessage)
	}
	return rb, nil
}

// LocalBackend is the Backend working on the local data directory: it runs
// the operations of the services package as the CLI in local mode (every
// right of an administrator, no re-authentication), without the data
// directory lock.
type LocalBackend struct {
	dataDir string
	db      *sql.DB
	keyring *encryption.Keyring
	snap    *settings.Snapshot
	logs    *modules.LogFiles
	users   *services.Users
	group   *services.Groups
	keys    *services.APIKeys
	totp    *services.TOTP
	actor   *services.Actor
	// files and store are the file operations and their storage, opened
	// by the first file operation.
	files *services.Files
	store *storage.Local
	// notify tells a running server about the changes on Close; nil tells
	// nobody.
	notify func()
	// status returns the status of the running server, nil when none runs;
	// nil finds no running server.
	status func(context.Context) (*control.Status, error)
	// changed records that an operation wrote to the database.
	changed bool
}

// OpenLocalBackend checks the data directory (private, set up), loads
// secret.key, opens the database (applying pending migrations, 6.2 of the
// specification), checks that secret.key belongs to it and reads the
// settings. The audit rows are also written to the audit log file. Failures
// are ExitErrors.
func OpenLocalBackend(ctx context.Context) (*LocalBackend, error) {
	if err := modules.CheckLocalDataDir(); err != nil {
		return nil, err
	}
	dir, err := modules.DataDir()
	if err != nil {
		return nil, err
	}
	dbPath, err := modules.ResolveDBPath()
	if err != nil {
		return nil, err
	}
	completed, err := modules.ReadSetupCompleted(ctx, dbPath)
	if err != nil {
		return nil, err
	}
	if !completed {
		return nil, modules.NewExitError(modules.ExitConfig, modules.NotSetUpMessage)
	}
	keyring, err := encryption.Load(dir)
	if err != nil {
		return nil, err
	}
	db, err := modules.OpenDB(dbPath)
	if err != nil {
		return nil, err
	}
	if err := encryption.VerifyDatabase(ctx, db, keyring); err != nil {
		db.Close()
		return nil, err
	}
	snap, err := settings.Load(ctx, db)
	if err != nil {
		db.Close()
		return nil, modules.NewExitErrorf(modules.ExitConfig, "failed to read settings: %v", err)
	}
	logs := modules.OpenLogFiles(dir, slog.Default().Handler(), modules.LogAudit)
	b, err := NewLocalBackend(dir, db, keyring, snap, logs)
	if err != nil {
		logs.Close()
		db.Close()
		return nil, err
	}
	b.notify, b.status = notifyServer, runningServerStatus
	return b, nil
}

// NewLocalBackend returns the local backend of the operations on db and on
// the storage of the data directory dataDir with the keys of keyring under
// the settings snap, writing the audit rows also to logs (nil for none).
// Close closes db, the storage and logs.
func NewLocalBackend(dataDir string, db *sql.DB, keyring *encryption.Keyring, snap *settings.Snapshot, logs *modules.LogFiles) (*LocalBackend, error) {
	snapshot := func(context.Context) *settings.Snapshot { return snap }
	sessions, err := services.NewSessions(db, keyring, snapshot)
	if err != nil {
		return nil, err
	}
	users := services.NewUsers(db, snapshot, sessions, nil, nil, services.NewAudit(snapshot, logs))
	return &LocalBackend{
		dataDir: dataDir, db: db, keyring: keyring, snap: snap, logs: logs,
		users: users, group: services.NewGroups(users), keys: services.NewAPIKeys(users, keyring),
		totp: services.NewTOTP(users, keyring, nil), actor: services.LocalActor(),
	}, nil
}

// Mode reports ModeLocal.
func (b *LocalBackend) Mode() Mode { return ModeLocal }

// Close writes the usage statistics, tells a running server about the
// changes, then closes the storage, the log files and the database.
func (b *LocalBackend) Close() {
	if b.files != nil {
		b.files.SaveUsage()
	}
	if b.changed && b.notify != nil {
		b.notify()
	}
	if b.store != nil {
		_ = b.store.Close()
	}
	b.logs.Close()
	_ = b.db.Close()
}

// wrote records the outcome of a writing operation and returns err.
func (b *LocalBackend) wrote(err error) error {
	if err == nil {
		b.changed = true
	}
	return err
}

// Location returns the OS time zone.
func (b *LocalBackend) Location(context.Context) (*time.Location, error) {
	return time.Local, nil
}

// IsAdmin reports true: the local mode has every right.
func (b *LocalBackend) IsAdmin(context.Context) (bool, error) {
	return true, nil
}

// UserID resolves USER in the database: an email address names an active
// user, an id any user.
func (b *LocalBackend) UserID(ctx context.Context, arg string) (int64, error) {
	email, id, err := parseUserArg(arg)
	if err != nil || id != 0 {
		return id, err
	}
	u, err := models.GetActiveUserByEmail(ctx, b.db, email)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, userNotFound(arg)
	}
	return u.ID, err
}

// GroupID resolves GROUP in the database: a name names an active group, an
// id any group.
func (b *LocalBackend) GroupID(ctx context.Context, arg string) (int64, error) {
	fold, id, err := parseGroupArg(arg)
	if err != nil || id != 0 {
		return id, err
	}
	g, err := models.GetActiveGroupByNameFold(ctx, b.db, fold)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, groupNotFound(arg)
	}
	return g.ID, err
}

func (b *LocalBackend) ListUsers(ctx context.Context, q services.UserQuery) (services.AdminUserPage, error) {
	return b.users.ListUsers(ctx, b.actor, q)
}

func (b *LocalBackend) GetUser(ctx context.Context, id int64) (services.AdminUserDetail, error) {
	return b.users.GetUser(ctx, b.actor, id)
}

func (b *LocalBackend) LookupUser(ctx context.Context, email string) (services.UserLookup, error) {
	return b.users.Lookup(ctx, b.actor, email)
}

func (b *LocalBackend) CreateUser(ctx context.Context, in services.UserCreate) (services.UserCreated, error) {
	u, err := b.users.CreateUser(ctx, b.actor, in)
	return u, b.wrote(err)
}

func (b *LocalBackend) UpdateUser(ctx context.Context, id int64, in services.UserUpdate) (services.AdminUserDetail, error) {
	u, err := b.users.UpdateUser(ctx, b.actor, id, in, "")
	return u, b.wrote(err)
}

func (b *LocalBackend) SetUserPermissions(ctx context.Context, id int64, perms []string) (services.Permissions, error) {
	p, err := b.users.SetPermissions(ctx, b.actor, id, services.PermissionsInput{Permissions: services.Value(perms)})
	return p, b.wrote(err)
}

func (b *LocalBackend) ReissuePassword(ctx context.Context, id int64, in services.PasswordReissue) (services.GeneratedPassword, error) {
	p, err := b.users.ReissuePassword(ctx, b.actor, id, in)
	return p, b.wrote(err)
}

func (b *LocalBackend) ListUserSessions(ctx context.Context, id int64) (services.SessionList, error) {
	return b.users.ListUserSessions(ctx, b.actor, id)
}

func (b *LocalBackend) RevokeUserSessions(ctx context.Context, id int64) error {
	_, err := b.users.RevokeUserSessions(ctx, b.actor, id)
	return b.wrote(err)
}

// RevokeAllSessions removes the sessions of every user and returns how many.
func (b *LocalBackend) RevokeAllSessions(ctx context.Context) (int, error) {
	n, err := b.users.RevokeAllSessions(ctx, b.actor)
	return n, b.wrote(err)
}

func (b *LocalBackend) ResetUserTOTP(ctx context.Context, id int64) error {
	return b.wrote(b.totp.Reset(ctx, b.actor, id))
}

// ResetAllTOTP turns off two-factor authentication of every user and
// returns how many users used it.
func (b *LocalBackend) ResetAllTOTP(ctx context.Context) (int, error) {
	n, err := b.totp.ResetAll(ctx, b.actor)
	return n, b.wrote(err)
}

func (b *LocalBackend) DeleteUser(ctx context.Context, id int64, in services.UserDelete) error {
	return b.wrote(b.users.DeleteUser(ctx, b.actor, id, in, ""))
}

func (b *LocalBackend) ListGroups(ctx context.Context, q services.GroupQuery) (services.GroupPage, error) {
	return b.group.ListGroups(ctx, b.actor, q)
}

func (b *LocalBackend) GetGroup(ctx context.Context, id int64) (services.GroupDetail, error) {
	return b.group.GetGroup(ctx, b.actor, id)
}

func (b *LocalBackend) LookupGroup(ctx context.Context, name string) (services.GroupLookup, error) {
	return b.group.LookupGroup(ctx, b.actor, name)
}

func (b *LocalBackend) CreateGroup(ctx context.Context, in services.GroupCreate) (services.GroupDetail, error) {
	g, err := b.group.CreateGroup(ctx, b.actor, in)
	return g, b.wrote(err)
}

func (b *LocalBackend) UpdateGroup(ctx context.Context, id int64, in services.GroupUpdate) (services.GroupDetail, error) {
	g, err := b.group.UpdateGroup(ctx, b.actor, id, in, "")
	return g, b.wrote(err)
}

func (b *LocalBackend) SetGroupPermissions(ctx context.Context, id int64, perms []string) (services.Permissions, error) {
	p, err := b.group.SetGroupPermissions(ctx, b.actor, id, services.PermissionsInput{Permissions: services.Value(perms)})
	return p, b.wrote(err)
}

func (b *LocalBackend) ListGroupMembers(ctx context.Context, id int64, q services.GroupMemberQuery) (services.GroupMemberPage, error) {
	return b.group.ListGroupMembers(ctx, b.actor, id, q)
}

func (b *LocalBackend) AddGroupMember(ctx context.Context, id int64, in services.GroupMemberAdd) (services.GroupMember, error) {
	m, err := b.group.AddGroupMember(ctx, b.actor, id, in)
	return m, b.wrote(err)
}

func (b *LocalBackend) RemoveGroupMember(ctx context.Context, id, userID int64, acceptE2ELoss bool) error {
	return b.wrote(b.group.RemoveGroupMember(ctx, b.actor, id, userID, acceptE2ELoss))
}

func (b *LocalBackend) DeleteGroup(ctx context.Context, id int64, in services.GroupDelete) error {
	return b.wrote(b.group.DeleteGroup(ctx, b.actor, id, in, ""))
}

func (b *LocalBackend) ListAPIKeys(ctx context.Context, q services.APIKeyQuery) (services.APIKeyPage, error) {
	return b.keys.List(ctx, b.actor, q)
}

func (b *LocalBackend) GetAPIKey(ctx context.Context, id int64) (services.APIKey, error) {
	return b.keys.Get(ctx, b.actor, id)
}

func (b *LocalBackend) CreateAPIKey(ctx context.Context, in services.APIKeyCreate) (services.APIKeyCreated, error) {
	k, err := b.keys.Create(ctx, b.actor, in)
	return k, b.wrote(err)
}

func (b *LocalBackend) UpdateAPIKey(ctx context.Context, id int64, in services.APIKeyUpdate) (services.APIKey, error) {
	k, err := b.keys.Update(ctx, b.actor, id, in, "")
	return k, b.wrote(err)
}

func (b *LocalBackend) RevokeAPIKey(ctx context.Context, id int64) (services.APIKey, error) {
	k, err := b.keys.Revoke(ctx, b.actor, id)
	return k, b.wrote(err)
}

func (b *LocalBackend) DeleteAPIKey(ctx context.Context, id int64) error {
	return b.wrote(b.keys.Delete(ctx, b.actor, id, ""))
}

// ShowAPIKey returns the full value of the key with id.
func (b *LocalBackend) ShowAPIKey(ctx context.Context, id int64) (string, error) {
	return b.keys.Show(ctx, b.actor, id)
}

// RevokeAllAPIKeys revokes the keys in use of the user with userID, or of
// every user when userID is 0, and returns how many.
func (b *LocalBackend) RevokeAllAPIKeys(ctx context.Context, userID int64) (int, error) {
	n, err := b.keys.RevokeAll(ctx, b.actor, userID)
	return n, b.wrote(err)
}

// SystemInfo returns the version of this executable.
func (b *LocalBackend) SystemInfo(context.Context) (services.SystemInfo, error) {
	return services.CurrentSystemInfo(), nil
}

// SystemConfig returns the site values of the saved settings, for a site
// reached over HTTPS when the saved public URL is https, with the URL path
// of the logo under the path of the public URL.
func (b *LocalBackend) SystemConfig(ctx context.Context) (services.SystemConfig, error) {
	publicURL := b.snap.String(settings.ServerPublicURL)
	var basePath string
	if u, err := url.Parse(publicURL); err == nil {
		basePath = u.Path
	}
	logo, err := services.LogoURL(ctx, b.db, basePath)
	if err != nil {
		return services.SystemConfig{}, err
	}
	return services.NewSystemConfig(b.snap, strings.HasPrefix(publicURL, "https://"), logo), nil
}

// ListTimezones returns the time zones of the embedded IANA data.
func (b *LocalBackend) ListTimezones(context.Context) (services.Timezones, error) {
	return services.ListTimezones(), nil
}

// OpenAPI returns the API description embedded in this executable.
func (b *LocalBackend) OpenAPI(context.Context) ([]byte, error) {
	return embeddedOpenAPI()
}

// notifyServer tells a running server that the database was changed by a
// local command, through POST /reload on the control socket. When a server
// holds the data directory lock but cannot be notified, it warns that the
// server picks up the change on the next request that reads it; the command
// still succeeds.
func notifyServer() {
	client, err := newControlClient(modules.ControlNotifyTimeout)
	notified := false
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), modules.ControlNotifyTimeout)
		defer cancel()
		notified = control.Notify(ctx, client, modules.LockedByAnother)
	} else if locked, lerr := modules.LockedByAnother(); lerr == nil && !locked {
		notified = true
	}
	if !notified {
		slog.Warn("the running server was not notified; it will pick up the change on the next request that reads it")
	}
}

// parseUserArg reads a USER argument: an email address (returned
// normalized) or an id of digits only. Anything else is an ExitError with
// ExitArgument.
func parseUserArg(arg string) (email string, id int64, err error) {
	if strings.Contains(arg, "@") {
		email, err := mail.NormalizeAddress(arg)
		if err != nil {
			return "", 0, argumentErrorf("invalid USER %q: not a valid email address", arg)
		}
		return email, 0, nil
	}
	if id, ok := parseID(arg); ok {
		return "", id, nil
	}
	return "", 0, argumentErrorf("invalid USER %q: give an email address or a numeric ID", arg)
}

// parseGroupArg reads a GROUP argument: an id of digits only, or a name
// (returned in its folded form).
func parseGroupArg(arg string) (fold string, id int64, err error) {
	if id, ok := parseID(arg); ok {
		return "", id, nil
	}
	_, fold, err = services.NormalizeGroupName(arg, "GROUP")
	if err != nil {
		return "", 0, argumentErrorf("invalid GROUP %q: give a group name or a numeric ID", arg)
	}
	return fold, 0, nil
}

// parseID reads s as a positive id of ASCII digits only.
func parseID(s string) (int64, bool) {
	if s == "" || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	id, err := strconv.ParseInt(s, 10, 64)
	return id, err == nil && id > 0
}

// userNotFound and groupNotFound are the errors of a USER or GROUP that
// names nothing: not_found with ExitArgument.
func userNotFound(arg string) error {
	return &modules.ExitError{Code: modules.ExitArgument, Message: "user not found: " + arg, ErrorCode: services.CodeNotFound}
}

func groupNotFound(arg string) error {
	return &modules.ExitError{Code: modules.ExitArgument, Message: "group not found: " + arg, ErrorCode: services.CodeNotFound}
}
